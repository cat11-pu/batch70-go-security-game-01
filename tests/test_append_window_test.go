package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-infra-append-window"
)

func appendPolicy() impl.AppendPolicy {
	return impl.AppendPolicy{
		MaxStreams:      6,
		MaxWindows:      6,
		MaxTickets:      12,
		MaxBytes:        1000,
		MaxWindowBytes:  400,
		MaxSegmentBytes: 300,
		WindowLife:      100,
		MaxCompares:     32,
	}
}

func mustAdmitAppend(t *testing.T, window *impl.AppendWindow, streamID, ticketID string, bytes int, at int64) impl.AppendTicketView {
	t.Helper()
	view, err := window.Admit(streamID, impl.AppendRequest{TicketID: ticketID, Bytes: bytes}, at)
	if err != nil {
		t.Fatalf("Admit(%s/%s,%d): %v", streamID, ticketID, bytes, err)
	}
	return view
}

// 场景：策略
func TestApplyPolicyReplacesAppendBounds(t *testing.T) {
	window := impl.NewAppendWindow(appendPolicy())
	next := impl.AppendPolicy{
		MaxStreams:      9,
		MaxWindows:      9,
		MaxTickets:      18,
		MaxBytes:        1600,
		MaxWindowBytes:  600,
		MaxSegmentBytes: 480,
		WindowLife:      160,
		MaxCompares:     48,
	}
	if err := window.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := window.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	window := impl.NewAppendWindow(appendPolicy())
	cases := []impl.AppendPolicy{
		{MaxStreams: 0, MaxWindows: 6, MaxTickets: 12, MaxBytes: 1000, MaxWindowBytes: 400, MaxSegmentBytes: 300, WindowLife: 100, MaxCompares: 32},
		{MaxStreams: 6, MaxWindows: 0, MaxTickets: 12, MaxBytes: 1000, MaxWindowBytes: 400, MaxSegmentBytes: 300, WindowLife: 100, MaxCompares: 32},
		{MaxStreams: 6, MaxWindows: 6, MaxTickets: 0, MaxBytes: 1000, MaxWindowBytes: 400, MaxSegmentBytes: 300, WindowLife: 100, MaxCompares: 32},
		{MaxStreams: 6, MaxWindows: 6, MaxTickets: 12, MaxBytes: 0, MaxWindowBytes: 400, MaxSegmentBytes: 300, WindowLife: 100, MaxCompares: 32},
		{MaxStreams: 6, MaxWindows: 6, MaxTickets: 12, MaxBytes: 1000, MaxWindowBytes: 0, MaxSegmentBytes: 300, WindowLife: 100, MaxCompares: 32},
		{MaxStreams: 6, MaxWindows: 6, MaxTickets: 12, MaxBytes: 1000, MaxWindowBytes: 400, MaxSegmentBytes: 0, WindowLife: 100, MaxCompares: 32},
		{MaxStreams: 6, MaxWindows: 6, MaxTickets: 12, MaxBytes: 1000, MaxWindowBytes: 400, MaxSegmentBytes: 300, WindowLife: 0, MaxCompares: 32},
		{MaxStreams: 6, MaxWindows: 6, MaxTickets: 12, MaxBytes: 1000, MaxWindowBytes: 400, MaxSegmentBytes: 300, WindowLife: 100, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := window.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := window.Policy(); got != appendPolicy() {
		t.Fatalf("Policy = %+v, want the original bounds after every rejection", got)
	}
}

// 场景：准入
func TestAdmitAggregatesIntoOpenWindow(t *testing.T) {
	window := impl.NewAppendWindow(appendPolicy())
	first := mustAdmitAppend(t, window, "stream-a", "ticket-a1", 120, 1000)
	if first.TicketID != "ticket-a1" || first.StreamID != "stream-a" || first.State != impl.TicketPending {
		t.Fatalf("Admit = %+v, want a pending ticket on stream-a", first)
	}
	if first.WindowID == "" || first.Offset != 0 || first.Bytes != 120 || first.Generation != 1 {
		t.Fatalf("Admit = %+v, want offset zero at generation one", first)
	}
	if first.AdmittedAt != 1000 || first.ExpiresAt != 1100 {
		t.Fatalf("Admit = %+v, want an admission time of 1000 and a deadline of 1100", first)
	}
	view, ok := window.WindowInfo("stream-a")
	if !ok || view.State != impl.WindowOpen || view.Tickets != 1 || view.Bytes != 120 || view.NextOffset != 0 || view.ExpiresAt != 1100 {
		t.Fatalf("WindowInfo = %+v/%v, want one open window holding 120 bytes", view, ok)
	}
	second := mustAdmitAppend(t, window, "stream-a", "ticket-a2", 80, 1010)
	if second.WindowID != first.WindowID {
		t.Fatalf("second Admit opened %q, want the existing window %q", second.WindowID, first.WindowID)
	}
	if second.Offset != 120 || second.Bytes != 80 {
		t.Fatalf("second Admit = %+v, want offset 120", second)
	}
	if ids := window.WindowTickets(first.WindowID); len(ids) != 2 || ids[0] != "ticket-a1" || ids[1] != "ticket-a2" {
		t.Fatalf("WindowTickets = %v, want [ticket-a1 ticket-a2]", ids)
	}
	budget := window.Budget()
	if budget.Limit != 1000 || budget.Reserved != 200 || budget.Sealed != 0 || budget.Remaining != 800 || budget.Windows != 1 || budget.Tickets != 2 {
		t.Fatalf("Budget = %+v, want 200 reserved in one window", budget)
	}
	if stats := window.Stats(); stats.Admitted != 2 || stats.Windows != 1 || stats.Tickets != 2 {
		t.Fatalf("Stats = %+v, want two admitted tickets in one window", stats)
	}
	if pending := window.PendingBytes(); pending != 200 {
		t.Fatalf("PendingBytes() = %d, want 200", pending)
	}
	if pending := window.PendingTickets(); pending != 2 {
		t.Fatalf("PendingTickets() = %d, want 2", pending)
	}
}

func TestAdmitRejectsInvalidRequests(t *testing.T) {
	window := impl.NewAppendWindow(appendPolicy())
	mustAdmitAppend(t, window, "stream-b", "ticket-b1", 100, 1000)
	if _, err := window.Admit("", impl.AppendRequest{TicketID: "ticket-x", Bytes: 10}, 1000); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty stream identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := window.Admit("stream-b", impl.AppendRequest{TicketID: "", Bytes: 10}, 1000); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty ticket identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := window.Admit("stream-b", impl.AppendRequest{TicketID: "ticket-b0", Bytes: 0}, 1000); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero append bytes = %v, want ErrInvalidArgument", err)
	}
	if _, err := window.Admit("stream-c", impl.AppendRequest{TicketID: "ticket-b1", Bytes: 10}, 1000); !errors.Is(err, impl.ErrTicketExists) {
		t.Fatalf("duplicate ticket identifier = %v, want ErrTicketExists", err)
	}
	if _, err := window.Admit("stream-b", impl.AppendRequest{TicketID: "ticket-b2", Bytes: 500}, 1000); !errors.Is(err, impl.ErrWindowBytes) {
		t.Fatalf("append over the window byte ceiling = %v, want ErrWindowBytes", err)
	}
	if _, err := window.Admit("stream-d", impl.AppendRequest{TicketID: "ticket-d1", Bytes: 500}, 1000); !errors.Is(err, impl.ErrWindowBytes) {
		t.Fatalf("first append over the window byte ceiling = %v, want ErrWindowBytes", err)
	}
	if stats := window.Stats(); stats.Rejections != 6 || stats.Admitted != 1 || stats.Windows != 1 {
		t.Fatalf("Stats = %+v, want six rejections and one admission", stats)
	}

	tight := appendPolicy()
	tight.MaxBytes = 100
	budgetWindow := impl.NewAppendWindow(tight)
	mustAdmitAppend(t, budgetWindow, "stream-e", "ticket-e1", 90, 1000)
	if _, err := budgetWindow.Admit("stream-f", impl.AppendRequest{TicketID: "ticket-f1", Bytes: 20}, 1000); !errors.Is(err, impl.ErrBufferExhausted) {
		t.Fatalf("append over the shared byte budget = %v, want ErrBufferExhausted", err)
	}

	narrow := appendPolicy()
	narrow.MaxStreams = 1
	narrow.MaxWindows = 1
	streamWindow := impl.NewAppendWindow(narrow)
	mustAdmitAppend(t, streamWindow, "stream-g", "ticket-g1", 10, 1000)
	if _, err := streamWindow.Admit("stream-h", impl.AppendRequest{TicketID: "ticket-h1", Bytes: 10}, 1000); !errors.Is(err, impl.ErrStreamCap) {
		t.Fatalf("append on a new stream beyond the stream ceiling = %v, want ErrStreamCap", err)
	}
	if stats := streamWindow.Stats(); stats.Rejections != 1 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want one rejection and one admission", stats)
	}
}

func TestAdmitBatchKeepsOrderAndReleaseReturnsBytes(t *testing.T) {
	window := impl.NewAppendWindow(appendPolicy())
	group, err := window.AdmitBatch("stream-i", []impl.AppendRequest{
		{TicketID: "ticket-i1", Bytes: 30},
		{TicketID: "ticket-i2", Bytes: 40},
		{TicketID: "ticket-i3", Bytes: 50},
	}, 1000)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if len(group) != 3 {
		t.Fatalf("AdmitBatch returned %d tickets, want 3", len(group))
	}
	for i, ticket := range group {
		if ticket.TicketID != fmt.Sprintf("ticket-i%d", i+1) {
			t.Fatalf("batch ticket %d = %+v, want the published order", i, ticket)
		}
	}
	if group[0].Offset != 0 || group[1].Offset != 30 || group[2].Offset != 70 {
		t.Fatalf("batch offsets = %d/%d/%d, want 0/30/70", group[0].Offset, group[1].Offset, group[2].Offset)
	}
	released, err := window.ReleaseTicket("ticket-i2", 1005)
	if err != nil {
		t.Fatalf("ReleaseTicket: %v", err)
	}
	if released.State != impl.TicketReleased || released.Bytes != 40 {
		t.Fatalf("ReleaseTicket = %+v, want the released ticket", released)
	}
	windowID := group[0].WindowID
	if ids := window.WindowTickets(windowID); len(ids) != 2 || ids[0] != "ticket-i1" || ids[1] != "ticket-i3" {
		t.Fatalf("WindowTickets after release = %v, want the remaining two", ids)
	}
	if budget := window.Budget(); budget.Reserved != 80 || budget.Tickets != 2 {
		t.Fatalf("Budget = %+v, want eighty reserved after the release", budget)
	}
	mustAdmitAppend(t, window, "stream-i", "ticket-i4", 20, 1006)
	if _, err := window.AdmitBatch("stream-i", nil, 1007); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty batch = %v, want ErrInvalidArgument", err)
	}
	if _, err := window.AdmitBatch("stream-i", []impl.AppendRequest{
		{TicketID: "ticket-i5", Bytes: 10},
		{TicketID: "ticket-i1", Bytes: 10},
	}, 1008); !errors.Is(err, impl.ErrTicketExists) {
		t.Fatalf("batch with a duplicate ticket = %v, want ErrTicketExists", err)
	}
	if budget := window.Budget(); budget.Reserved != 100 || budget.Tickets != 3 {
		t.Fatalf("Budget = %+v, want the rejected batch to leave the window alone", budget)
	}
}

// 场景：关窗
func TestSettleSealsWindowIntoContiguousSegment(t *testing.T) {
	window := impl.NewAppendWindow(appendPolicy())
	first := mustAdmitAppend(t, window, "stream-j", "ticket-j1", 100, 1000)
	mustAdmitAppend(t, window, "stream-j", "ticket-j2", 60, 1001)
	segment, err := window.Settle(first.WindowID, 1050)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if segment.StreamID != "stream-j" || segment.WindowID != first.WindowID || segment.State != impl.SegmentSealed {
		t.Fatalf("Settle = %+v, want the sealed segment of stream-j", segment)
	}
	if segment.Offset != 0 || segment.Bytes != 160 || segment.Tickets != 2 || segment.Truncated != 0 || segment.SealedAt != 1050 {
		t.Fatalf("Settle = %+v, want 160 contiguous bytes and no truncation", segment)
	}
	if segment.Compared <= 0 || segment.Compared > 32 {
		t.Fatalf("Settle compared %d records, want 1..32", segment.Compared)
	}
	if _, ok := window.WindowInfo("stream-j"); ok {
		t.Fatalf("WindowInfo(stream-j) still reports the closed window")
	}
	if ticket, ok := window.TicketInfo("ticket-j2"); !ok || ticket.State != impl.TicketSealed {
		t.Fatalf("TicketInfo(ticket-j2) = %+v/%v, want the sealed ticket", ticket, ok)
	}
	if stored, ok := window.SegmentInfo(segment.SegmentID); !ok || stored.Bytes != 160 {
		t.Fatalf("SegmentInfo = %+v/%v, want the recorded segment", stored, ok)
	}
	if budget := window.Budget(); budget.Sealed != 160 || budget.Reserved != 0 || budget.Remaining != 840 || budget.Windows != 0 {
		t.Fatalf("Budget = %+v, want 160 sealed and nothing reserved", budget)
	}
	next := mustAdmitAppend(t, window, "stream-j", "ticket-j3", 40, 1060)
	if next.WindowID == first.WindowID || next.Offset != 160 {
		t.Fatalf("Admit after seal = %+v, want a new window at offset 160", next)
	}
	nextSegment, err := window.Settle(next.WindowID, 1070)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if nextSegment.Offset != 160 || nextSegment.Bytes != 40 {
		t.Fatalf("second Settle = %+v, want the next contiguous segment", nextSegment)
	}
	if _, err := window.Settle(first.WindowID, 1080); !errors.Is(err, impl.ErrWindowSealed) {
		t.Fatalf("settlement of a closed window = %v, want ErrWindowSealed", err)
	}
	if stats := window.Stats(); stats.Sealed != 2 || stats.Segments != 2 {
		t.Fatalf("Stats = %+v, want two sealed segments", stats)
	}
}

func TestSettleTruncatesOversizedTail(t *testing.T) {
	policy := appendPolicy()
	policy.MaxSegmentBytes = 120
	window := impl.NewAppendWindow(policy)
	first := mustAdmitAppend(t, window, "stream-k", "ticket-k1", 100, 1000)
	mustAdmitAppend(t, window, "stream-k", "ticket-k2", 60, 1000)
	segment, err := window.Settle(first.WindowID, 1020)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if segment.Bytes != 120 || segment.Truncated != 40 || segment.Tickets != 2 {
		t.Fatalf("Settle = %+v, want 120 sealed bytes with 40 truncated", segment)
	}
	if segment.Offset != 0 {
		t.Fatalf("Settle offset = %d, want zero", segment.Offset)
	}
	if budget := window.Budget(); budget.Sealed != 120 || budget.Reserved != 0 || budget.Remaining != 880 {
		t.Fatalf("Budget = %+v, want the truncated tail left unsealed", budget)
	}
	if stats := window.Stats(); stats.Truncated != 40 {
		t.Fatalf("Stats = %+v, want forty truncated bytes", stats)
	}
	next := mustAdmitAppend(t, window, "stream-k", "ticket-k3", 30, 1030)
	if next.Offset != 120 {
		t.Fatalf("Admit after truncation = %+v, want the offset to follow the sealed length", next)
	}
}

func TestSettleRejectsMissingEmptyAndSealedWindows(t *testing.T) {
	window := impl.NewAppendWindow(appendPolicy())
	if _, err := window.Settle("stream-missing#w1", 1000); !errors.Is(err, impl.ErrWindowMissing) {
		t.Fatalf("settlement of an unknown window = %v, want ErrWindowMissing", err)
	}
	empty := mustAdmitAppend(t, window, "stream-l", "ticket-l1", 10, 1000)
	if _, err := window.ReleaseTicket("ticket-l1", 1001); err != nil {
		t.Fatalf("ReleaseTicket: %v", err)
	}
	if _, err := window.Settle(empty.WindowID, 1002); !errors.Is(err, impl.ErrWindowEmpty) {
		t.Fatalf("settlement of an empty window = %v, want ErrWindowEmpty", err)
	}
	late := mustAdmitAppend(t, window, "stream-m", "ticket-m1", 10, 1000)
	if _, err := window.Settle(late.WindowID, 1101); !errors.Is(err, impl.ErrWindowExpired) {
		t.Fatalf("settlement after the window deadline = %v, want ErrWindowExpired", err)
	}
	if _, err := window.FreezeState("drain"); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if _, err := window.Settle(late.WindowID, 1010); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("settlement on a frozen window = %v, want ErrFrozen", err)
	}
}

// 场景：到期与轮换
func TestExpireDropsOpenWindowsAndReleasesBytes(t *testing.T) {
	window := impl.NewAppendWindow(appendPolicy())
	mustAdmitAppend(t, window, "stream-n", "ticket-n1", 30, 1000)
	mustAdmitAppend(t, window, "stream-o", "ticket-o1", 70, 1020)
	view := window.Expire(1100)
	if view.At != 1100 || view.Windows != 1 || view.Tickets != 1 || view.Released != 30 || view.Generation != 1 {
		t.Fatalf("Expire = %+v, want one window and thirty bytes released", view)
	}
	if ticket, ok := window.TicketInfo("ticket-n1"); !ok || ticket.State != impl.TicketExpired {
		t.Fatalf("TicketInfo(ticket-n1) = %+v/%v, want the expired ticket", ticket, ok)
	}
	if _, ok := window.WindowInfo("stream-n"); ok {
		t.Fatalf("WindowInfo(stream-n) keeps the expired window")
	}
	if _, ok := window.WindowInfo("stream-o"); !ok {
		t.Fatalf("WindowInfo(stream-o) lost a window inside its deadline")
	}
	if budget := window.Budget(); budget.Reserved != 70 || budget.Remaining != 930 || budget.Windows != 1 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want only ticket-o1 reserved", budget)
	}
	if stats := window.Stats(); stats.Expired != 1 || stats.Released != 30 {
		t.Fatalf("Stats = %+v, want one expiry releasing thirty bytes", stats)
	}
}

func TestRotateVoidsWindowsAndResetsBudget(t *testing.T) {
	window := impl.NewAppendWindow(appendPolicy())
	old := mustAdmitAppend(t, window, "stream-p", "ticket-p1", 40, 1000)
	segmentSource := mustAdmitAppend(t, window, "stream-q", "ticket-q1", 60, 1000)
	if _, err := window.Settle(segmentSource.WindowID, 1010); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	view := window.Rotate(1100)
	if view.Generation != 2 || view.Windows != 1 || view.Tickets != 1 || view.Released != 40 {
		t.Fatalf("Rotate = %+v, want generation two with one pending ticket released", view)
	}
	if window.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", window.Generation())
	}
	if _, ok := window.WindowInfo("stream-p"); ok {
		t.Fatalf("WindowInfo(stream-p) survived the rotation")
	}
	if _, err := window.ReleaseTicket(old.TicketID, 1105); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("release of an old-generation ticket = %v, want ErrStaleGeneration", err)
	}
	if ticket, ok := window.TicketInfo(old.TicketID); !ok || ticket.Generation != 1 {
		t.Fatalf("TicketInfo(old) = %+v/%v, want the generation-one record", ticket, ok)
	}
	if segments := window.ListSegments(); len(segments) != 0 {
		t.Fatalf("ListSegments = %+v, want the rotation to drop old segments", segments)
	}
	budget := window.Budget()
	if budget.Generation != 2 || budget.Reserved != 0 || budget.Sealed != 0 || budget.Remaining != 1000 || budget.Windows != 0 || budget.Tickets != 0 {
		t.Fatalf("Budget = %+v, want a clean generation two budget", budget)
	}
	fresh := mustAdmitAppend(t, window, "stream-p", "ticket-p2", 25, 1110)
	if fresh.Generation != 2 || fresh.Offset != 0 {
		t.Fatalf("Admit after rotation = %+v, want generation two at offset zero", fresh)
	}
	if stats := window.Stats(); stats.Rotations != 1 || stats.Admitted != 3 {
		t.Fatalf("Stats = %+v, want one rotation and three admissions", stats)
	}
}

// 场景：冻结
func TestFreezeThawStopsAppendWork(t *testing.T) {
	window := impl.NewAppendWindow(appendPolicy())
	ticket := mustAdmitAppend(t, window, "stream-r", "ticket-r1", 20, 1000)
	frozen, err := window.FreezeState("flush-maintenance")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "flush-maintenance" || frozen.Generation != 1 || frozen.Tickets != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen window holding one ticket", frozen)
	}
	if _, err := window.Admit("stream-s", impl.AppendRequest{TicketID: "ticket-s1", Bytes: 10}, 1005); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := window.Settle(ticket.WindowID, 1006); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("settlement on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := window.ReleaseTicket("ticket-r1", 1007); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("release on a frozen window = %v, want ErrFrozen", err)
	}
	if view := window.Expire(2000); view.Tickets != 0 || view.Released != 0 {
		t.Fatalf("Expire on a frozen window = %+v, want no expiry", view)
	}
	if view := window.Rotate(2000); view.Generation != 0 {
		t.Fatalf("Rotate on a frozen window = %+v, want no rotation", view)
	}
	if _, err := window.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	thawed, err := window.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" {
		t.Fatalf("ThawState = %+v, want a running window", thawed)
	}
	if _, err := window.Settle(ticket.WindowID, 1010); err != nil {
		t.Fatalf("Settle after thaw: %v", err)
	}
	if _, err := window.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := window.Stats(); stats.Freezes != 1 || stats.Thaws != 1 || stats.Sealed != 1 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and one seal", stats)
	}
}

// 场景：恢复
func TestSnapshotRestoreKeepsAppendState(t *testing.T) {
	window := impl.NewAppendWindow(appendPolicy())
	pending := mustAdmitAppend(t, window, "stream-t", "ticket-t1", 120, 1000)
	sealed := mustAdmitAppend(t, window, "stream-u", "ticket-u1", 80, 1000)
	segment, err := window.Settle(sealed.WindowID, 1010)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if _, err := window.FreezeState("transfer"); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	data, err := window.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewAppendWindow(impl.AppendPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || !target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/true", target.Generation(), target.Frozen())
	}
	budget := target.Budget()
	if budget.Sealed != 80 || budget.Reserved != 120 || budget.Remaining != 800 || budget.Windows != 1 || budget.Tickets != 1 {
		t.Fatalf("Budget after restore = %+v, want 80 sealed and 120 reserved", budget)
	}
	if view, ok := target.WindowInfo("stream-t"); !ok || view.WindowID != pending.WindowID || view.Bytes != 120 {
		t.Fatalf("WindowInfo after restore = %+v/%v, want the pending window", view, ok)
	}
	if stored, ok := target.SegmentInfo(segment.SegmentID); !ok || stored.Bytes != 80 {
		t.Fatalf("SegmentInfo after restore = %+v/%v, want the sealed segment", stored, ok)
	}
	if _, err := target.ThawState("resume"); err != nil {
		t.Fatalf("ThawState after restore: %v", err)
	}
	restored, err := target.Settle(pending.WindowID, 1020)
	if err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if restored.Offset != 0 || restored.Bytes != 120 {
		t.Fatalf("Settle after restore = %+v, want the restored window to seal at zero", restored)
	}
}

func TestRestoreRejectsBadPayloadAtomically(t *testing.T) {
	window := impl.NewAppendWindow(appendPolicy())
	ticket := mustAdmitAppend(t, window, "stream-v", "ticket-v1", 50, 1000)
	for i, payload := range [][]byte{nil, {}, []byte("not-an-append-window"), []byte("{")} {
		if err := window.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := window.Budget(); budget.Reserved != 50 || budget.Tickets != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous window", i, budget)
		}
		if stored, ok := window.TicketInfo(ticket.TicketID); !ok || stored.State != impl.TicketPending {
			t.Fatalf("TicketInfo after rejected payload %d = %+v/%v, want the pending ticket", i, stored, ok)
		}
	}
}

// 场景：并发
func TestConcurrentDistinctStreamsSealIndependently(t *testing.T) {
	policy := appendPolicy()
	policy.MaxStreams = 8
	policy.MaxWindows = 8
	policy.MaxTickets = 8
	window := impl.NewAppendWindow(policy)
	const workers = 8
	var wg sync.WaitGroup
	tickets := make([]impl.AppendTicketView, workers)
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			tickets[n], errs[n] = window.Admit(fmt.Sprintf("stream-%02d", n), impl.AppendRequest{
				TicketID: fmt.Sprintf("ticket-%02d", n),
				Bytes:    10,
			}, 1000)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if views := window.ListWindows(); len(views) != workers {
		t.Fatalf("ListWindows = %+v, want %d open windows", views, workers)
	}
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = window.Settle(tickets[n].WindowID, 1010)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("settler %d: Settle: %v", i, err)
		}
	}
	segments := window.ListSegments()
	if len(segments) != workers {
		t.Fatalf("ListSegments = %+v, want %d segments", segments, workers)
	}
	for i, segment := range segments {
		if segment.Offset != 0 || segment.Bytes != 10 {
			t.Fatalf("segment %d = %+v, want ten bytes at offset zero", i, segment)
		}
	}
	if budget := window.Budget(); budget.Sealed != 80 || budget.Reserved != 0 || budget.Remaining != 920 {
		t.Fatalf("Budget = %+v, want eighty sealed bytes", budget)
	}
	if stats := window.Stats(); stats.Admitted != workers || stats.Sealed != int64(workers) {
		t.Fatalf("Stats = %+v, want %d admissions and seals", stats, workers)
	}
}

// 场景：宽规模
func TestWideAppendWindowMeetsLatencyBudget(t *testing.T) {
	const maxCompare = 32
	for _, total := range []int{50000, 100000} {
		policy := impl.AppendPolicy{
			MaxStreams:      total,
			MaxWindows:      total,
			MaxTickets:      total,
			MaxBytes:        total * 2,
			MaxWindowBytes:  total * 2,
			MaxSegmentBytes: 1 << 30,
			WindowLife:      1 << 40,
			MaxCompares:     maxCompare,
		}
		window := impl.NewAppendWindow(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			streamID := fmt.Sprintf("stream-%07d", i)
			if _, err := window.Admit(streamID, impl.AppendRequest{TicketID: fmt.Sprintf("ticket-%07d", i), Bytes: 1}, 1000); err != nil {
				t.Fatalf("%d tickets: Admit(%q): %v", total, streamID, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 64<<20 {
			t.Fatalf("%d tickets use %d bytes, want at most 64 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			streamID := fmt.Sprintf("stream-%07d", i%total)
			view, ok := window.WindowInfo(streamID)
			if !ok {
				t.Fatalf("%d tickets: WindowInfo(%q) missing", total, streamID)
			}
			start := time.Now()
			segment, err := window.Settle(view.WindowID, 1010)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d tickets: Settle(%q): %v", total, view.WindowID, err)
			}
			if segment.Compared <= 0 || segment.Compared > maxCompare {
				t.Fatalf("%d tickets: Settle compared %d records, want 1..%d", total, segment.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 250*time.Microsecond {
			t.Fatalf("%d tickets p99 settle = %v, want at most 250us", total, p99)
		}
		if stats := window.Stats(); stats.Tickets != total-probes || stats.Admitted != int64(total) || stats.Sealed != probes {
			t.Fatalf("%d tickets: Stats = %+v, want every ticket counted", total, stats)
		}
	}
}
