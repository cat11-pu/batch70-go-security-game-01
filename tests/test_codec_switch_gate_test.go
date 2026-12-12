package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-game-codec-switch-gate"
)

func codecPolicy() impl.GatePolicy {
	return impl.GatePolicy{
		MaxStreams:      72,
		KeyframeSpan:    24,
		MaxBuffered:     10,
		TicketTTL:       96,
		MaxCompareSpans: 12,
	}
}

func issueBuffer(t *testing.T, g *impl.CodecSwitchGate, stream, ticketID string, frame, at int64) impl.TicketView {
	t.Helper()
	view, err := g.IssueTicket(stream, ticketID, frame, at)
	if err != nil {
		t.Fatalf("IssueTicket(%q,%q,%d,%d): %v", stream, ticketID, frame, at, err)
	}
	return view
}

func admitSwitch(t *testing.T, g *impl.CodecSwitchGate, stream, requestID, target string, frame, at int64) impl.SwitchView {
	t.Helper()
	view, err := g.Admit(stream, requestID, target, frame, at)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%q,%d,%d): %v", stream, requestID, target, frame, at, err)
	}
	return view
}

// Policy scenarios: replacement bounds and rejection of unusable bounds.
func TestApplyPolicyReplacesGateBoundsAndRejectsInvalid(t *testing.T) {
	g := impl.NewCodecSwitchGate(codecPolicy())
	next := impl.GatePolicy{
		MaxStreams:      90,
		KeyframeSpan:    32,
		MaxBuffered:     12,
		TicketTTL:       120,
		MaxCompareSpans: 16,
	}
	if err := g.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy(next) = %v, want nil", err)
	}
	if got := g.Policy(); got != next {
		t.Fatalf("Policy() = %+v, want %+v", got, next)
	}
	invalid := []impl.GatePolicy{
		{MaxStreams: 0, KeyframeSpan: 24, MaxBuffered: 10, TicketTTL: 96, MaxCompareSpans: 12},
		{MaxStreams: 72, KeyframeSpan: 0, MaxBuffered: 10, TicketTTL: 96, MaxCompareSpans: 12},
		{MaxStreams: 72, KeyframeSpan: 24, MaxBuffered: 0, TicketTTL: 96, MaxCompareSpans: 12},
		{MaxStreams: 72, KeyframeSpan: 24, MaxBuffered: 10, TicketTTL: 0, MaxCompareSpans: 12},
		{MaxStreams: 72, KeyframeSpan: 24, MaxBuffered: 10, TicketTTL: 96, MaxCompareSpans: 0},
	}
	for i, policy := range invalid {
		if err := g.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidGatePolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidGatePolicy", i, policy, err)
		}
	}
	if got := g.Policy(); got != next {
		t.Fatalf("Policy() after rejected bounds = %+v, want %+v", got, next)
	}
}

// Admission scenarios: a switch at a keyframe, buffered frames blocking the
// switch, and frozen streams.
func TestAdmitSwitchesCodecAtKeyframe(t *testing.T) {
	g := impl.NewCodecSwitchGate(codecPolicy())
	view := admitSwitch(t, g, "stream-a", "switch-01", "av1", 10, 1000)
	if !view.Admitted || view.Reason != impl.ReasonCodecSwitched || view.Stream != "stream-a" || view.Frame != 10 {
		t.Fatalf("Admit = %+v, want an admitted switch at frame ten", view)
	}
	if view.Generation != 1 || view.Codec != "av1" || view.Target != "av1" || view.KeyframeStart != 0 || view.KeyframeEnd != 24 || view.Compared != 1 {
		t.Fatalf("Admit = %+v, want the first keyframe window at generation one", view)
	}
	stream, ok := g.Stream("stream-a")
	if !ok || stream.State != impl.StreamActive || stream.Codec != "av1" || stream.Buffered != 0 || stream.Tickets != 0 {
		t.Fatalf("Stream = %+v/%v, want one active stream on the new codec", stream, ok)
	}
	window, ok := g.Window("stream-a")
	if !ok || window.Start != 0 || window.End != 24 || window.Occupied != 1 || window.Tickets != 0 {
		t.Fatalf("Window = %+v/%v, want the first keyframe window with one switch", window, ok)
	}
	if admitted, err := g.FrameAdmitted("stream-a", 10); err != nil || !admitted {
		t.Fatalf("FrameAdmitted(10) = %v/%v, want the switched frame", admitted, err)
	}
	if admitted, err := g.FrameAdmitted("stream-a", 11); err != nil || admitted {
		t.Fatalf("FrameAdmitted(11) = %v/%v, want the free frame", admitted, err)
	}
	if budget := g.Budget(); budget.Capacity != 720 || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want no buffer charged by the switch", budget)
	}
	if stats := g.Stats(); stats.Admitted != 1 || stats.Switches != 1 {
		t.Fatalf("Stats = %+v, want one admitted switch", stats)
	}
}

func TestAdmitRejectsSwitchWithPendingBuffer(t *testing.T) {
	g := impl.NewCodecSwitchGate(codecPolicy())
	issueBuffer(t, g, "stream-a", "buffer-01", 10, 1000)
	if _, err := g.Admit("stream-a", "switch-01", "hevc", 10, 1010); !errors.Is(err, impl.ErrBufferPending) {
		t.Fatalf("switch with pending buffer = %v, want ErrBufferPending", err)
	}
	stream, ok := g.Stream("stream-a")
	if !ok || stream.Codec != impl.CodecInitial || stream.Buffered != 1 {
		t.Fatalf("Stream = %+v/%v, want the old codec with one buffered frame", stream, ok)
	}
	settled, err := g.Settle("buffer-01", 1011)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if !settled.Released || settled.Frame != 10 {
		t.Fatalf("Settle = %+v, want the buffered frame released", settled)
	}
	switchView := admitSwitch(t, g, "stream-a", "switch-01", "hevc", 10, 1012)
	if !switchView.Admitted || switchView.Codec != "hevc" {
		t.Fatalf("Admit after settlement = %+v, want the switch released", switchView)
	}
	if stats := g.Stats(); stats.BufferPending != 1 || stats.Switches != 1 {
		t.Fatalf("Stats = %+v, want one pending rejection and one switch", stats)
	}
}

func TestAdmitRejectsDuplicateSwitchRequest(t *testing.T) {
	g := impl.NewCodecSwitchGate(codecPolicy())
	admitSwitch(t, g, "stream-a", "switch-01", "av1", 10, 1000)
	if _, err := g.Admit("stream-a", "switch-01", "hevc", 12, 1010); !errors.Is(err, impl.ErrSwitchReplayed) {
		t.Fatalf("replayed switch request = %v, want ErrSwitchReplayed", err)
	}
	if _, err := g.Admit("stream-a", "switch-02", "hevc", 10, 1010); !errors.Is(err, impl.ErrFrameReplayed) {
		t.Fatalf("second switch on one keyframe = %v, want ErrFrameReplayed", err)
	}
	if _, err := g.Slide("stream-a", 12); err != nil {
		t.Fatalf("Slide: %v", err)
	}
	if _, err := g.Admit("stream-a", "switch-03", "hevc", 10, 1020); !errors.Is(err, impl.ErrFrameBelowWindow) {
		t.Fatalf("switch below the window = %v, want ErrFrameBelowWindow", err)
	}
	if stream, ok := g.Stream("stream-a"); !ok || stream.Codec != "av1" {
		t.Fatalf("Stream = %+v/%v, want the first codec kept", stream, ok)
	}
}

func TestAdmitRejectsFrozenStream(t *testing.T) {
	g := impl.NewCodecSwitchGate(codecPolicy())
	if _, err := g.FreezeState("stream-a"); !errors.Is(err, impl.ErrStreamMissing) {
		t.Fatalf("freeze of an unknown stream = %v, want ErrStreamMissing", err)
	}
	issueBuffer(t, g, "stream-a", "buffer-01", 100, 1000)
	if _, err := g.FreezeState("stream-a"); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if _, err := g.Admit("stream-a", "switch-01", "av1", 5, 1010); !errors.Is(err, impl.ErrStreamFrozen) {
		t.Fatalf("switch on a frozen stream = %v, want ErrStreamFrozen", err)
	}
	if _, err := g.IssueTicket("stream-a", "buffer-02", 120, 1010); !errors.Is(err, impl.ErrStreamFrozen) {
		t.Fatalf("buffer on a frozen stream = %v, want ErrStreamFrozen", err)
	}
	stream, ok := g.Stream("stream-a")
	if !ok || stream.State != impl.StreamFrozen || stream.Codec != impl.CodecInitial || stream.KeyframeStart != 0 {
		t.Fatalf("Stream = %+v/%v, want the old codec and window kept", stream, ok)
	}
	if budget := g.Budget(); budget.Used != 1 {
		t.Fatalf("Budget = %+v, want only the first buffered frame", budget)
	}
}

// Buffer scenarios: issuing and settling buffered frames, voiding them and
// reclaiming them at TTL.
func TestIssueTicketAndSettleReleaseBuffer(t *testing.T) {
	g := impl.NewCodecSwitchGate(codecPolicy())
	ticket := issueBuffer(t, g, "stream-a", "buffer-01", 5, 1000)
	if ticket.Stream != "stream-a" || ticket.Frame != 5 || ticket.State != impl.TicketIssued || ticket.Generation != 1 || ticket.SettledAt != 0 {
		t.Fatalf("IssueTicket = %+v, want a live buffered frame", ticket)
	}
	if tickets := g.Tickets("stream-a"); len(tickets) != 1 || tickets[0] != "buffer-01" {
		t.Fatalf("Tickets = %+v, want the issued ticket", tickets)
	}
	if stream, ok := g.Stream("stream-a"); !ok || stream.Buffered != 1 || stream.Tickets != 1 {
		t.Fatalf("Stream = %+v/%v, want the buffered frame counted", stream, ok)
	}
	if window, ok := g.Window("stream-a"); !ok || window.Tickets != 1 || window.Occupied != 0 {
		t.Fatalf("Window = %+v/%v, want the buffer ticket inside the window", window, ok)
	}
	if budget := g.Budget(); budget.Capacity != 720 || budget.Used != 1 || budget.Remaining != 719 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want one slot charged", budget)
	}
	if count, err := g.TicketCount("stream-a"); err != nil || count != 1 {
		t.Fatalf("TicketCount = %d/%v, want one live ticket", count, err)
	}
	if oldest, ok := g.OldestTicket("stream-a"); !ok || oldest.TicketID != "buffer-01" {
		t.Fatalf("OldestTicket = %+v/%v, want the only live ticket", oldest, ok)
	}
	settled, err := g.Settle("buffer-01", 1011)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if !settled.Released || settled.At != 1011 || settled.Generation != 1 {
		t.Fatalf("Settle = %+v, want the buffered frame released", settled)
	}
	if stream, ok := g.Stream("stream-a"); !ok || stream.Buffered != 0 {
		t.Fatalf("Stream after settle = %+v/%v, want the buffer cleared", stream, ok)
	}
	if budget := g.Budget(); budget.Used != 0 || budget.Remaining != 720 {
		t.Fatalf("Budget = %+v, want the slot returned", budget)
	}
	if record, ok := g.Settlement("buffer-01"); !ok || record.Frame != 5 {
		t.Fatalf("Settlement = %+v/%v, want the recorded settlement", record, ok)
	}
	if _, err := g.Settle("buffer-01", 1012); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("second settle = %v, want ErrTicketSettled", err)
	}
	if stats := g.Stats(); stats.Settled != 1 || stats.ExpiredTickets != 0 {
		t.Fatalf("Stats = %+v, want one settlement and no expiry", stats)
	}
}

func TestIssueTicketRejectsDuplicateAndOverCap(t *testing.T) {
	policy := codecPolicy()
	policy.MaxBuffered = 2
	g := impl.NewCodecSwitchGate(policy)
	issueBuffer(t, g, "stream-a", "buffer-01", 1, 1000)
	issueBuffer(t, g, "stream-a", "buffer-02", 2, 1000)
	if _, err := g.IssueTicket("stream-a", "buffer-03", 3, 1000); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("third buffered frame = %v, want ErrTicketCap", err)
	}
	if _, err := g.IssueTicket("stream-a", "buffer-01", 4, 1000); !errors.Is(err, impl.ErrTicketExists) {
		t.Fatalf("reissue of a ticket identifier = %v, want ErrTicketExists", err)
	}
	if _, err := g.IssueTicket("stream-a", "buffer-04", -1, 1000); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative frame = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Slide("stream-a", 5); err != nil {
		t.Fatalf("Slide: %v", err)
	}
	if _, err := g.IssueTicket("stream-a", "buffer-05", 3, 1000); !errors.Is(err, impl.ErrFrameBelowWindow) {
		t.Fatalf("buffer below the window = %v, want ErrFrameBelowWindow", err)
	}
	if err := g.Rotate(2); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if _, err := g.IssueTicket("stream-a", "buffer-06", 30, 1000); !errors.Is(err, impl.ErrStreamMissing) {
		t.Fatalf("buffer after rotation = %v, want ErrStreamMissing", err)
	}
	if stats := g.Stats(); stats.Issued != 2 || stats.BelowWindow != 1 {
		t.Fatalf("Stats = %+v, want two issued and one below-window rejection", stats)
	}
}

func TestVoidTicketReturnsBuffer(t *testing.T) {
	g := impl.NewCodecSwitchGate(codecPolicy())
	issueBuffer(t, g, "stream-a", "buffer-01", 7, 1000)
	voided, err := g.VoidTicket("buffer-01", "keyframe-wait", 1015)
	if err != nil {
		t.Fatalf("VoidTicket: %v", err)
	}
	if voided.State != impl.TicketVoided || voided.SettledAt != 1015 {
		t.Fatalf("VoidTicket = %+v, want a voided ticket", voided)
	}
	if budget := g.Budget(); budget.Used != 0 || budget.Remaining != 720 {
		t.Fatalf("Budget = %+v, want the slot returned by the void", budget)
	}
	if _, err := g.VoidTicket("buffer-01", "keyframe-wait", 1016); !errors.Is(err, impl.ErrTicketVoided) {
		t.Fatalf("second void = %v, want ErrTicketVoided", err)
	}
	if _, err := g.VoidTicket("ghost", "keyframe-wait", 1016); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("void of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if stats := g.Stats(); stats.Voided != 1 || stats.Tickets != 0 {
		t.Fatalf("Stats = %+v, want one voided ticket", stats)
	}
}

func TestExpireReclaimsTimedOutTickets(t *testing.T) {
	g := impl.NewCodecSwitchGate(codecPolicy())
	issueBuffer(t, g, "stream-a", "buffer-01", 5, 1000)
	issueBuffer(t, g, "stream-b", "buffer-02", 6, 1050)
	reclaimed, err := g.Expire(1100)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if len(reclaimed) != 1 || reclaimed[0] != "buffer-01" {
		t.Fatalf("Expire = %+v, want only the first ticket reclaimed", reclaimed)
	}
	if _, ok := g.Ticket("buffer-01"); ok {
		t.Fatal("Ticket still reports the expired buffer")
	}
	if ticket, ok := g.Ticket("buffer-02"); !ok || ticket.State != impl.TicketIssued {
		t.Fatalf("Ticket(buffer-02) = %+v/%v, want the live buffer", ticket, ok)
	}
	if budget := g.Budget(); budget.Used != 1 || budget.Remaining != 719 {
		t.Fatalf("Budget = %+v, want the expired slot released", budget)
	}
	if stats := g.Stats(); stats.ExpiredTickets != 1 {
		t.Fatalf("Stats = %+v, want one expired ticket", stats)
	}
}

// Window scenarios: sliding the keyframe window forward and rejecting stale
// frames.
func TestSlideAdvancesKeyframeWindow(t *testing.T) {
	g := impl.NewCodecSwitchGate(codecPolicy())
	admitSwitch(t, g, "stream-a", "switch-01", "av1", 2, 1000)
	stream, err := g.Slide("stream-a", 12)
	if err != nil {
		t.Fatalf("Slide: %v", err)
	}
	if stream.KeyframeStart != 12 || stream.KeyframeEnd != 36 || stream.Codec != "av1" {
		t.Fatalf("Slide = %+v, want the window advanced to frame twelve", stream)
	}
	if _, err := g.Slide("stream-a", 8); !errors.Is(err, impl.ErrWindowOrder) {
		t.Fatalf("backward slide = %v, want ErrWindowOrder", err)
	}
	stream, err = g.Slide("stream-a", 36)
	if err != nil {
		t.Fatalf("Slide to the window end: %v", err)
	}
	if stream.KeyframeStart != 36 || stream.KeyframeEnd != 60 {
		t.Fatalf("Slide to the window end = %+v, want the next span", stream)
	}
	if window, ok := g.Window("stream-a"); !ok || window.Start != 36 || window.End != 60 || window.Occupied != 0 {
		t.Fatalf("Window = %+v/%v, want the old occupancy discarded", window, ok)
	}
}

func TestAdmitRejectsBelowKeyframeWindow(t *testing.T) {
	g := impl.NewCodecSwitchGate(codecPolicy())
	issueBuffer(t, g, "stream-a", "buffer-01", 100, 1000)
	if _, err := g.Slide("stream-a", 20); err != nil {
		t.Fatalf("Slide: %v", err)
	}
	if _, err := g.IssueTicket("stream-a", "buffer-02", 10, 1010); !errors.Is(err, impl.ErrFrameBelowWindow) {
		t.Fatalf("buffer below the window = %v, want ErrFrameBelowWindow", err)
	}
	if _, err := g.Admit("stream-a", "switch-01", "av1", 10, 1010); !errors.Is(err, impl.ErrFrameBelowWindow) {
		t.Fatalf("switch below the window = %v, want ErrFrameBelowWindow", err)
	}
	switchView := admitSwitch(t, g, "stream-a", "switch-02", "av1", 20, 1011)
	if switchView.KeyframeStart != 20 || switchView.KeyframeEnd != 44 {
		t.Fatalf("Admit at the window start = %+v, want the current window adopted", switchView)
	}
	if stats := g.Stats(); stats.BelowWindow != 2 {
		t.Fatalf("Stats = %+v, want two below-window rejections", stats)
	}
}

// Recovery scenarios: freezing keeps the old codec, and a snapshot resumes on
// another instance.
func TestFreezeThawKeepsOldCodec(t *testing.T) {
	g := impl.NewCodecSwitchGate(codecPolicy())
	admitSwitch(t, g, "stream-a", "switch-01", "av1", 5, 1000)
	frozen, err := g.FreezeState("stream-a")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if frozen.State != impl.StreamFrozen || frozen.Codec != "av1" || frozen.KeyframeStart != 0 || frozen.KeyframeEnd != 24 {
		t.Fatalf("FreezeState = %+v, want the current codec and window locked", frozen)
	}
	if _, err := g.Admit("stream-a", "switch-02", "hevc", 6, 1010); !errors.Is(err, impl.ErrStreamFrozen) {
		t.Fatalf("switch on the frozen stream = %v, want ErrStreamFrozen", err)
	}
	if _, err := g.FreezeState("stream-a"); !errors.Is(err, impl.ErrStreamFrozen) {
		t.Fatalf("second freeze = %v, want ErrStreamFrozen", err)
	}
	thawed, err := g.ThawState("stream-a")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.State != impl.StreamActive || thawed.Codec != "av1" || thawed.KeyframeStart != 0 {
		t.Fatalf("ThawState = %+v, want the same codec and window restored", thawed)
	}
	if _, err := g.ThawState("stream-a"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := g.Stats(); stats.Frozen != 1 || stats.Thawed != 1 {
		t.Fatalf("Stats = %+v, want one freeze and one thaw", stats)
	}
}

func TestRotateAdvancesGenerationAndDropsStreams(t *testing.T) {
	g := impl.NewCodecSwitchGate(codecPolicy())
	admitSwitch(t, g, "stream-a", "switch-01", "av1", 10, 1000)
	issueBuffer(t, g, "stream-a", "buffer-01", 20, 1010)
	if err := g.Rotate(2); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if g.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", g.Generation())
	}
	if _, ok := g.Stream("stream-a"); ok {
		t.Fatal("Stream still reports a stream of the old generation")
	}
	if _, ok := g.Ticket("buffer-01"); ok {
		t.Fatal("Ticket still reports a ticket of the old generation")
	}
	if record, ok := g.Settlement("buffer-01"); ok {
		t.Fatalf("Settlement = %+v/%v, want no settlement across the rotation", record, ok)
	}
	fresh := admitSwitch(t, g, "stream-a", "switch-02", "hevc", 3, 1100)
	if fresh.Generation != 2 || fresh.Codec != "hevc" || fresh.KeyframeStart != 0 {
		t.Fatalf("Admit after rotation = %+v, want a fresh stream at generation two", fresh)
	}
	if budget := g.Budget(); budget.Generation != 2 || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want a clean generation two budget", budget)
	}
	replacement := codecPolicy()
	replacement.MaxStreams = 48
	replacement.KeyframeSpan = 16
	if err := g.ApplyPolicy(replacement); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if current := g.Policy(); current.MaxStreams != 48 || current.KeyframeSpan != 16 || current.MaxBuffered != 10 {
		t.Fatalf("Policy = %+v, want the replacement bounds", current)
	}
}

func TestSnapshotRestoreKeepsWindowAndBudget(t *testing.T) {
	g := impl.NewCodecSwitchGate(codecPolicy())
	admitSwitch(t, g, "stream-a", "switch-01", "av1", 10, 1000)
	issueBuffer(t, g, "stream-a", "buffer-01", 20, 1010)
	issueBuffer(t, g, "stream-b", "buffer-02", 5, 1020)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewCodecSwitchGate(impl.GatePolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 {
		t.Fatalf("Generation() = %d, want 1", target.Generation())
	}
	if budget := target.Budget(); budget.Used != 2 || budget.Remaining != 718 || budget.Tickets != 2 {
		t.Fatalf("Budget after restore = %+v, want both buffered frames", budget)
	}
	stream, ok := target.Stream("stream-a")
	if !ok || stream.Codec != "av1" || stream.KeyframeStart != 0 || stream.KeyframeEnd != 24 || stream.Buffered != 1 {
		t.Fatalf("Stream after restore = %+v/%v, want the switched codec and window", stream, ok)
	}
	if ticket, ok := target.Ticket("buffer-01"); !ok || ticket.State != impl.TicketIssued || ticket.Frame != 20 {
		t.Fatalf("Ticket after restore = %+v/%v, want the live buffer ticket", ticket, ok)
	}
	if usage, err := target.Usage("stream-a"); err != nil {
		t.Fatalf("Usage after restore: %v", err)
	} else if usage.Buffered != 1 || usage.KeyframeEnd != 24 {
		t.Fatalf("Usage after restore = %+v, want the restored usage", usage)
	}
	settled, err := target.Settle("buffer-01", 1200)
	if err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if !settled.Released {
		t.Fatalf("Settle after restore = %+v, want the restored buffer released", settled)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-codec-gate"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrCorruptSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrCorruptSnapshot", i, err)
		}
		if stream, ok := target.Stream("stream-b"); !ok || stream.Buffered != 1 {
			t.Fatalf("Stream after rejected payload %d = %+v/%v, want the previous stream", i, stream, ok)
		}
	}
}

// Concurrency scenarios use different streams; the same stream is exercised
// only by sequential settlement tests.
func TestConcurrentDistinctStreamsSwitchIndependently(t *testing.T) {
	g := impl.NewCodecSwitchGate(codecPolicy())
	const streams = 8
	var wg sync.WaitGroup
	bufferErrs := make([]error, streams)
	for i := 0; i < streams; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, bufferErrs[n] = g.IssueTicket(fmt.Sprintf("stream-%02d", n), fmt.Sprintf("buffer-%02d", n), int64(1000+n), 1000)
		}(i)
	}
	wg.Wait()
	for i, err := range bufferErrs {
		if err != nil {
			t.Fatalf("stream %d: IssueTicket: %v", i, err)
		}
	}
	settleErrs := make([]error, streams)
	for i := 0; i < streams; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, settleErrs[n] = g.Settle(fmt.Sprintf("buffer-%02d", n), 1010)
		}(i)
	}
	wg.Wait()
	for i, err := range settleErrs {
		if err != nil {
			t.Fatalf("stream %d: Settle: %v", i, err)
		}
	}
	switchErrs := make([]error, streams)
	for i := 0; i < streams; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, switchErrs[n] = g.Admit(fmt.Sprintf("stream-%02d", n), fmt.Sprintf("switch-%02d", n), fmt.Sprintf("codec-%02d", n), 10, 1020)
		}(i)
	}
	wg.Wait()
	for i, err := range switchErrs {
		if err != nil {
			t.Fatalf("stream %d: Admit: %v", i, err)
		}
	}
	if budget := g.Budget(); budget.Used != 0 || budget.Remaining != 720 {
		t.Fatalf("Budget = %+v, want every buffered frame released", budget)
	}
	if stats := g.Stats(); stats.Switches != streams || stats.Settled != streams {
		t.Fatalf("Stats = %+v, want eight switches and eight settlements", stats)
	}
}

// Wide scale: switching must stay inside the p99, memory and keyframe span
// budgets at the target size.
func TestWideCodecSwitchesMeetMemory(t *testing.T) {
	const streams = 30000
	const total = 240000
	policy := impl.GatePolicy{
		MaxStreams:      streams,
		KeyframeSpan:    24,
		MaxBuffered:     12,
		TicketTTL:       1 << 30,
		MaxCompareSpans: 12,
	}
	g := impl.NewCodecSwitchGate(policy)

	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for i := 0; i < total; i++ {
		stream := fmt.Sprintf("stream-%05d", i%streams)
		ticketID := fmt.Sprintf("buffer-%06d", i)
		if _, err := g.IssueTicket(stream, ticketID, int64(1000+i), 1000); err != nil {
			t.Fatalf("ticket %d: IssueTicket(%q,%q): %v", i, stream, ticketID, err)
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 72<<20 {
		t.Fatalf("%d tickets use %d bytes, want at most 72 MiB", total, used)
	}

	const probes = 2000
	durations := make([]time.Duration, 0, probes)
	for i := 0; i < probes; i++ {
		stream := fmt.Sprintf("stream-%05d", i%streams)
		requestID := fmt.Sprintf("switch-%04d", i)
		start := time.Now()
		view, err := g.Admit(stream, requestID, "av1", 10, int64(2000+i))
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("probe %d: Admit(%q): %v", i, stream, err)
		}
		if !view.Admitted || view.Compared < 1 || view.Compared > 12 {
			t.Fatalf("probe %d: Admit = %+v, want an admitted switch inside the span budget", i, view)
		}
		durations = append(durations, elapsed)
	}
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	p99 := durations[len(durations)*99/100-1]
	if p99 > 560*time.Microsecond {
		t.Fatalf("p99 switch = %v, want at most 560us", p99)
	}
	if stats := g.Stats(); stats.Admitted != probes || stats.Compared > 12 {
		t.Fatalf("Stats = %+v, want every probe admitted within the span budget", stats)
	}
}
