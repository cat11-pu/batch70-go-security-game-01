package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch70-go-security-audit-replay-window"
)

func replayPolicy() impl.AuditPolicy {
	return impl.AuditPolicy{
		MaxStreams:   8,
		WindowWidth:  64,
		MaxTickets:   32,
		MaxPerStream: 4,
		ReplayBudget: 1000,
		MaxBatch:     8,
		MaxCompares:  16,
	}
}

func replayEvent(t *testing.T, w *impl.AuditReplayWindow, streamID string, seq, size, deadline int) impl.ReplayTicketView {
	t.Helper()
	ticket, err := w.Admit(streamID, seq, size, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%d,%d,%d): %v", streamID, seq, size, deadline, err)
	}
	return ticket
}

// Window admission scenarios: a late sequence inside the window is accepted, a
// repeated sequence is refused, and a range is admitted as one unit.
func TestApplyPolicyReplacesAndRejectsBounds(t *testing.T) {
	w := impl.NewAuditReplayWindow(replayPolicy())
	next := impl.AuditPolicy{
		MaxStreams:   12,
		WindowWidth:  96,
		MaxTickets:   48,
		MaxPerStream: 6,
		ReplayBudget: 1500,
		MaxBatch:     10,
		MaxCompares:  24,
	}
	if err := w.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := w.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
	cases := []impl.AuditPolicy{
		{MaxStreams: 0, WindowWidth: 96, MaxTickets: 48, MaxPerStream: 6, ReplayBudget: 1500, MaxBatch: 10, MaxCompares: 24},
		{MaxStreams: 12, WindowWidth: 0, MaxTickets: 48, MaxPerStream: 6, ReplayBudget: 1500, MaxBatch: 10, MaxCompares: 24},
		{MaxStreams: 12, WindowWidth: 96, MaxTickets: 0, MaxPerStream: 6, ReplayBudget: 1500, MaxBatch: 10, MaxCompares: 24},
		{MaxStreams: 12, WindowWidth: 96, MaxTickets: 48, MaxPerStream: 0, ReplayBudget: 1500, MaxBatch: 10, MaxCompares: 24},
		{MaxStreams: 12, WindowWidth: 96, MaxTickets: 48, MaxPerStream: 6, ReplayBudget: 0, MaxBatch: 10, MaxCompares: 24},
		{MaxStreams: 12, WindowWidth: 96, MaxTickets: 48, MaxPerStream: 6, ReplayBudget: 1500, MaxBatch: 0, MaxCompares: 24},
		{MaxStreams: 12, WindowWidth: 96, MaxTickets: 48, MaxPerStream: 6, ReplayBudget: 1500, MaxBatch: 10, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := w.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := w.Policy(); got != next {
		t.Fatalf("Policy = %+v, want the accepted bounds after every rejection", got)
	}
}

func TestAdmitReplaysLateEventInsideWindow(t *testing.T) {
	w := impl.NewAuditReplayWindow(replayPolicy())
	ticket := replayEvent(t, w, "audit-login", 40, 100, 90)
	if ticket.TicketID != "audit-login#40" || ticket.StreamID != "audit-login" || ticket.Seq != 40 {
		t.Fatalf("Admit = %+v, want the ticket for sequence forty", ticket)
	}
	if ticket.Size != 100 || ticket.Consumed != 0 || ticket.Deadline != 90 || ticket.Generation != 1 || ticket.Settled {
		t.Fatalf("Admit = %+v, want a fresh generation-one ticket", ticket)
	}
	stream, ok := w.StreamInfo("audit-login")
	if !ok || stream.StartSeq != 0 || stream.EndSeq != 64 || stream.Tickets != 1 || stream.Settled != 0 || stream.Generation != 1 {
		t.Fatalf("StreamInfo = %+v/%v, want one ticket inside the window", stream, ok)
	}
	if budget := w.Budget(); budget.Limit != 1000 || budget.Used != 0 || budget.Remaining != 1000 || budget.Streams != 1 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the untouched replay budget", budget)
	}
	late := replayEvent(t, w, "audit-login", 10, 60, 90)
	if late.Seq != 10 || late.Generation != 1 {
		t.Fatalf("Admit late event = %+v, want sequence ten at generation one", late)
	}
	if stream, ok := w.StreamInfo("audit-login"); !ok || stream.Tickets != 2 {
		t.Fatalf("StreamInfo = %+v/%v, want two replayed sequences", stream, ok)
	}
	if stats := w.Stats(); stats.Admitted != 2 || stats.Streams != 1 || stats.Tickets != 2 {
		t.Fatalf("Stats = %+v, want two admitted events", stats)
	}
}

func TestAdmitRejectsReplayedAndOutOfWindowSeq(t *testing.T) {
	w := impl.NewAuditReplayWindow(replayPolicy())
	replayEvent(t, w, "audit-login", 40, 100, 90)
	cases := []struct {
		streamID string
		seq      int
		size     int
		deadline int
		want     error
	}{
		{"audit-login", 40, 10, 90, impl.ErrSeqReplayed},
		{"audit-login", 64, 10, 90, impl.ErrSeqAboveWindow},
		{"audit-login", -1, 10, 90, impl.ErrSeqBelowWindow},
		{"", 1, 10, 90, impl.ErrInvalidArgument},
		{"audit-login", 41, 0, 90, impl.ErrInvalidArgument},
		{"audit-login", 41, 10, 0, impl.ErrInvalidArgument},
	}
	for i, item := range cases {
		if _, err := w.Admit(item.streamID, item.seq, item.size, item.deadline); !errors.Is(err, item.want) {
			t.Fatalf("case %d: Admit = %v, want %v", i, err, item.want)
		}
	}
	if stream, ok := w.StreamInfo("audit-login"); !ok || stream.Tickets != 1 {
		t.Fatalf("StreamInfo = %+v/%v, want the single accepted sequence", stream, ok)
	}
	if stats := w.Stats(); stats.Rejected != 6 || stats.Replayed != 1 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want six rejections and one admission", stats)
	}
}

func TestAdmitRangeIsAtomicAcrossWindow(t *testing.T) {
	policy := replayPolicy()
	policy.MaxStreams = 4
	policy.MaxTickets = 16
	policy.MaxPerStream = 5
	w := impl.NewAuditReplayWindow(policy)
	group, err := w.AdmitRange("audit-svc", 5, 3, 10, 90)
	if err != nil {
		t.Fatalf("AdmitRange: %v", err)
	}
	if len(group) != 3 {
		t.Fatalf("AdmitRange returned %d tickets, want 3", len(group))
	}
	for i, ticket := range group {
		if ticket.StreamID != "audit-svc" || ticket.Seq != 5+i || ticket.TicketID != fmt.Sprintf("audit-svc#%d", 5+i) {
			t.Fatalf("AdmitRange ticket %d = %+v, want sequence %d", i, ticket, 5+i)
		}
	}
	if _, err := w.AdmitRange("audit-svc", 7, 2, 10, 90); !errors.Is(err, impl.ErrSeqReplayed) {
		t.Fatalf("overlapping range = %v, want ErrSeqReplayed", err)
	}
	if _, err := w.AdmitRange("audit-svc", 0, 0, 10, 90); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty range = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.AdmitRange("audit-svc", 8, 4, 10, 90); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("range over the per-stream ceiling = %v, want ErrTicketCap", err)
	}
	if _, err := w.AdmitRange("audit-svc", 60, 8, 10, 90); !errors.Is(err, impl.ErrSeqAboveWindow) {
		t.Fatalf("range crossing the window end = %v, want ErrSeqAboveWindow", err)
	}
	if stream, ok := w.StreamInfo("audit-svc"); !ok || stream.Tickets != 3 || stream.Settled != 0 {
		t.Fatalf("StreamInfo = %+v/%v, want three replayed events", stream, ok)
	}
}

// Window expiry and rotation scenarios: a deadline releases the ticket, a new
// generation invalidates the old one, and freezing holds the whole window.
func TestExpireReleasesReplayTickets(t *testing.T) {
	w := impl.NewAuditReplayWindow(replayPolicy())
	short := replayEvent(t, w, "audit-a", 1, 30, 40)
	long := replayEvent(t, w, "audit-b", 1, 70, 90)
	view, err := w.Expire(60)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if view.Now != 60 || view.Tickets != 1 || view.Streams != 1 || view.Released != 30 || view.Generation != 1 {
		t.Fatalf("Expire = %+v, want one ticket and thirty payload released", view)
	}
	if _, ok := w.TicketInfo(short.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the expired ticket", short.TicketID)
	}
	if _, ok := w.TicketInfo(long.TicketID); !ok {
		t.Fatalf("TicketInfo(%q) lost a ticket inside its deadline", long.TicketID)
	}
	if budget := w.Budget(); budget.Used != 0 || budget.Remaining != 1000 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the released payload back", budget)
	}
	streams := w.ListStreams()
	if len(streams) != 1 || streams[0].StreamID != "audit-b" {
		t.Fatalf("ListStreams = %+v, want the stream with a live ticket", streams)
	}
	if stats := w.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired ticket", stats)
	}
}

func TestRotateDropsPreviousGenerationTickets(t *testing.T) {
	w := impl.NewAuditReplayWindow(replayPolicy())
	ticket := replayEvent(t, w, "audit-c", 5, 80, 120)
	view, err := w.Rotate(120)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if view.Generation != 2 || view.Released != 1 || view.Budget != 1000 || view.Now != 120 {
		t.Fatalf("Rotate = %+v, want generation two and one released ticket", view)
	}
	if w.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", w.Generation())
	}
	if _, err := w.Settle(ticket.TicketID, 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-generation ticket = %v, want ErrStaleGeneration", err)
	}
	if budget := w.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want a clean generation two budget", budget)
	}
	fresh := replayEvent(t, w, "audit-c", 5, 50, 90)
	if fresh.Generation != 2 || fresh.TicketID != "audit-c#5" {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
}

func TestFreezeThawStopsReplay(t *testing.T) {
	w := impl.NewAuditReplayWindow(replayPolicy())
	frozen, err := w.FreezeState("audit-incident")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "audit-incident" || frozen.Generation != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen window at generation one", frozen)
	}
	if _, err := w.Admit("audit-d", 3, 40, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("replay on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	thawed, err := w.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" {
		t.Fatalf("ThawState = %+v, want a running window", thawed)
	}
	ticket := replayEvent(t, w, "audit-d", 3, 40, 60)
	if ticket.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want generation one", ticket)
	}
	if _, err := w.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := w.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and one admission", stats)
	}
}

// Recovery scenarios: an opaque snapshot resumes on another instance and a
// malformed payload leaves the previous window untouched.
func TestSnapshotRestoreKeepsReplayWindow(t *testing.T) {
	policy := replayPolicy()
	policy.MaxPerStream = 2
	w := impl.NewAuditReplayWindow(policy)
	first := replayEvent(t, w, "audit-x", 1, 100, 90)
	second := replayEvent(t, w, "audit-y", 1, 60, 120)
	if _, err := w.Settle(first.TicketID, 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewAuditReplayWindow(impl.AuditPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if budget := target.Budget(); budget.Used != 40 || budget.Remaining != 960 || budget.Limit != 1000 {
		t.Fatalf("Budget after restore = %+v, want forty used", budget)
	}
	if ticket, ok := target.TicketInfo(first.TicketID); !ok || ticket.Consumed != 40 || ticket.Settled {
		t.Fatalf("TicketInfo after restore = %+v/%v, want forty consumed and still live", ticket, ok)
	}
	if _, err := target.Settle(second.TicketID, 60); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget after restoring settlement = %+v, want one hundred used", budget)
	}
}

func TestSnapshotRestoreRejectsBadPayloadAtomically(t *testing.T) {
	w := impl.NewAuditReplayWindow(replayPolicy())
	ticket := replayEvent(t, w, "audit-x", 1, 100, 90)
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewAuditReplayWindow(replayPolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-an-audit-replay-window"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 0 || budget.Tickets != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous window", i, budget)
		}
		if restored, ok := target.TicketInfo(ticket.TicketID); !ok || restored.Settled {
			t.Fatalf("TicketInfo after rejected payload %d = %+v/%v, want the live ticket", i, restored, ok)
		}
	}
}

// Concurrency scenarios use different stream keys; a repeated sequence on one
// stream is exercised by the settlement-side tests.
func TestConcurrentDistinctStreamsReplayIndependently(t *testing.T) {
	w := impl.NewAuditReplayWindow(replayPolicy())
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = w.Admit(fmt.Sprintf("audit-%02d", n), 1, 10, 60)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if streams := w.ListStreams(); len(streams) != writers {
		t.Fatalf("ListStreams = %+v, want %d streams", streams, writers)
	}
	if budget := w.Budget(); budget.Tickets != writers || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want %d live tickets and no settlement", budget, writers)
	}
}
