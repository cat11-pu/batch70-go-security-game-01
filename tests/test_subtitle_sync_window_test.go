package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch70-go-game-subtitle-sync-window"
)

func syncPolicy() impl.SyncPolicy {
	return impl.SyncPolicy{
		WindowTicks: 40,
		MaxSegments: 8,
		MaxTickets:  32,
		MaxDrift:    6,
		MaxBatch:    4,
		MaxCompares: 64,
	}
}

func alignSegment(t *testing.T, s *impl.SubtitleSyncWindow, segmentID, windowID string, start, end int) impl.SyncTicket {
	t.Helper()
	ticket, err := s.Admit(segmentID, windowID, start, end)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d): %v", segmentID, windowID, start, end, err)
	}
	return ticket
}

// Admission scenarios: the policy is adopted, a segment becomes a sync ticket,
// duplicates are refused and a batch is tiled across the window.
func TestApplyPolicyAdoptsSyncBounds(t *testing.T) {
	s := impl.NewSubtitleSyncWindow(syncPolicy())
	next := impl.SyncPolicy{
		WindowTicks: 80,
		MaxSegments: 16,
		MaxTickets:  128,
		MaxDrift:    10,
		MaxBatch:    6,
		MaxCompares: 96,
	}
	if err := s.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := s.Policy(); got != next {
		t.Fatalf("Policy() = %+v, want %+v", got, next)
	}
	bad := next
	bad.MaxDrift = 0
	if err := s.ApplyPolicy(bad); !errors.Is(err, impl.ErrInvalidPolicy) {
		t.Fatalf("ApplyPolicy with a zero drift tolerance = %v, want ErrInvalidPolicy", err)
	}
	if got := s.Policy(); got != next {
		t.Fatalf("Policy() after a rejected ApplyPolicy = %+v, want the previous bounds %+v", got, next)
	}
	if got := s.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
	if segments := s.ListSegments(); len(segments) != 0 {
		t.Fatalf("ListSegments() = %+v, want none", segments)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	s := impl.NewSubtitleSyncWindow(syncPolicy())
	cases := []impl.SyncPolicy{
		{WindowTicks: 0, MaxSegments: 8, MaxTickets: 32, MaxDrift: 6, MaxBatch: 4, MaxCompares: 64},
		{WindowTicks: 40, MaxSegments: 0, MaxTickets: 32, MaxDrift: 6, MaxBatch: 4, MaxCompares: 64},
		{WindowTicks: 40, MaxSegments: 8, MaxTickets: 0, MaxDrift: 6, MaxBatch: 4, MaxCompares: 64},
		{WindowTicks: 40, MaxSegments: 8, MaxTickets: 32, MaxDrift: 0, MaxBatch: 4, MaxCompares: 64},
		{WindowTicks: 40, MaxSegments: 8, MaxTickets: 32, MaxDrift: 6, MaxBatch: 0, MaxCompares: 64},
		{WindowTicks: 40, MaxSegments: 8, MaxTickets: 32, MaxDrift: 6, MaxBatch: 4, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := s.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := s.Policy(); got != syncPolicy() {
		t.Fatalf("Policy() = %+v, want the original bounds after every rejection", got)
	}
	if stats := s.Stats(); stats.Admitted != 0 || stats.Rejected != int64(len(cases)) {
		t.Fatalf("Stats() = %+v, want %d rejections and no admissions", stats, len(cases))
	}
}

func TestAdmitIssuesSyncTicket(t *testing.T) {
	s := impl.NewSubtitleSyncWindow(syncPolicy())
	ticket := alignSegment(t, s, "seg-1", "win-a", 100, 130)
	want := impl.SyncTicket{
		TicketID:   "win-a:seg-1",
		SegmentID:  "seg-1",
		WindowID:   "win-a",
		Start:      100,
		End:        130,
		Drift:      0,
		Generation: 1,
	}
	if ticket != want {
		t.Fatalf("Admit = %+v, want %+v", ticket, want)
	}
	stored, ok := s.TicketInfo("win-a:seg-1")
	if !ok || stored != want {
		t.Fatalf("TicketInfo = %+v/%v, want the admitted ticket", stored, ok)
	}
	wantView := impl.SegmentView{
		SegmentID:  "seg-1",
		WindowID:   "win-a",
		Start:      100,
		End:        130,
		Drift:      0,
		Anchored:   false,
		Generation: 1,
	}
	if view, ok := s.SegmentInfo("seg-1"); !ok || view != wantView {
		t.Fatalf("SegmentInfo = %+v/%v, want %+v", view, ok, wantView)
	}
	if stats := s.Stats(); stats.Segments != 1 || stats.Pending != 1 || stats.Admitted != 1 {
		t.Fatalf("Stats() = %+v, want one segment with one admitted ticket", stats)
	}
	budget := s.Budget()
	if budget.Pending != 1 || budget.PendingLimit != 32 {
		t.Fatalf("Budget() = %+v, want one pending of thirty-two", budget)
	}
	if budget.CompareUsed <= 0 || budget.CompareUsed > syncPolicy().MaxCompares {
		t.Fatalf("Budget() compared %d of %d segments, want a positive count inside the limit", budget.CompareUsed, syncPolicy().MaxCompares)
	}
}

func TestAdmitRejectsDuplicateSegment(t *testing.T) {
	s := impl.NewSubtitleSyncWindow(syncPolicy())
	first := alignSegment(t, s, "seg-1", "win-a", 100, 130)
	if _, err := s.Admit("seg-1", "win-a", 100, 130); !errors.Is(err, impl.ErrSegmentExists) {
		t.Fatalf("Admit with the same segment in one window = %v, want ErrSegmentExists", err)
	}
	if _, err := s.Admit("", "win-a", 100, 130); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("Admit with an empty segment identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := s.Admit("seg-2", "", 100, 130); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("Admit with an empty window identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := s.Admit("seg-2", "win-a", 120, 120); !errors.Is(err, impl.ErrWindowRange) {
		t.Fatalf("Admit with an empty span = %v, want ErrWindowRange", err)
	}
	if _, err := s.Admit("seg-2", "win-a", 100, 141); !errors.Is(err, impl.ErrWindowRange) {
		t.Fatalf("Admit beyond the window span = %v, want ErrWindowRange", err)
	}
	if _, err := s.Admit("seg-2", "win-a", -1, 20); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("Admit with a negative start = %v, want ErrInvalidArgument", err)
	}
	other := alignSegment(t, s, "seg-1", "win-b", 100, 130)
	if other.WindowID != "win-b" || other.Generation != 1 {
		t.Fatalf("Admit of the same segment in a second window = %+v, want its own window", other)
	}
	if view, ok := s.SegmentInfo(first.SegmentID); !ok || view.WindowID != "win-a" || view.Drift != 0 {
		t.Fatalf("SegmentInfo after rejected admissions = %+v/%v, want the untouched segment", view, ok)
	}
	if stats := s.Stats(); stats.Admitted != 2 || stats.Rejected != 6 || stats.Pending != 2 {
		t.Fatalf("Stats() = %+v, want two admitted and six rejected tickets", stats)
	}
}

func TestAdmitBatchAlignsWindow(t *testing.T) {
	s := impl.NewSubtitleSyncWindow(syncPolicy())
	tickets, err := s.AdmitBatch("win-b", 3, 200, 30)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if len(tickets) != 3 {
		t.Fatalf("AdmitBatch returned %d tickets, want 3", len(tickets))
	}
	for i, ticket := range tickets {
		wantStart := 200 + i*10
		if ticket.SegmentID != fmt.Sprintf("seg-%d", i+1) || ticket.Start != wantStart || ticket.End != wantStart+10 {
			t.Fatalf("ticket %d = %+v, want segment seg-%d spanning %d..%d", i, ticket, i+1, wantStart, wantStart+10)
		}
	}
	if _, err := s.AdmitBatch("win-c", 0, 300, 30); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty batch = %v, want ErrInvalidArgument", err)
	}
	if _, err := s.AdmitBatch("win-c", 5, 300, 30); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("batch above the policy ceiling = %v, want ErrInvalidArgument", err)
	}
	if _, err := s.AdmitBatch("win-c", 2, 300, 41); !errors.Is(err, impl.ErrWindowRange) {
		t.Fatalf("batch beyond the window span = %v, want ErrWindowRange", err)
	}
	pending, err := s.Pending("win-b")
	if err != nil || len(pending) != 3 {
		t.Fatalf("Pending = %+v/%v, want the three accepted tickets", pending, err)
	}
	if stats := s.Stats(); stats.Admitted != 3 || stats.Pending != 3 {
		t.Fatalf("Stats() = %+v, want three admitted and three pending tickets", stats)
	}
}

// Drift scenarios: a nudge inside the tolerance adjusts the segment, a nudge
// beyond it is refused, and the segment is re-anchored instead.
func TestAlignToNudgesDriftWithinWindow(t *testing.T) {
	s := impl.NewSubtitleSyncWindow(syncPolicy())
	ticket := alignSegment(t, s, "seg-1", "win-a", 100, 130)
	report, err := s.AlignTo(ticket.TicketID, 4)
	if err != nil {
		t.Fatalf("AlignTo: %v", err)
	}
	if report.Drift != 4 || !report.Adjusted || report.Reanchored || report.SegmentID != "seg-1" {
		t.Fatalf("AlignTo = %+v, want a four tick nudge without a re-anchor", report)
	}
	if report.Compares <= 0 || report.Compares > syncPolicy().MaxCompares {
		t.Fatalf("AlignTo compared %d segments, want a positive count inside the limit", report.Compares)
	}
	view, ok := s.SegmentInfo("seg-1")
	if !ok || view.Drift != 4 || view.Anchored {
		t.Fatalf("SegmentInfo = %+v/%v, want drift four without an anchor", view, ok)
	}
	negative, err := s.AlignTo(ticket.TicketID, -6)
	if err != nil {
		t.Fatalf("AlignTo with a negative drift: %v", err)
	}
	if negative.Drift != -6 || !negative.Adjusted {
		t.Fatalf("AlignTo = %+v, want a negative six tick nudge", negative)
	}
	if _, err := s.AlignTo("win-a:missing", 1); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("AlignTo on an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if _, err := s.AlignTo("", 1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("AlignTo with an empty ticket = %v, want ErrInvalidArgument", err)
	}
	if stats := s.Stats(); stats.Adjusted != 2 {
		t.Fatalf("Stats() = %+v, want two adjustments", stats)
	}
}

func TestAlignToRejectsDriftBeyondWindow(t *testing.T) {
	s := impl.NewSubtitleSyncWindow(syncPolicy())
	ticket := alignSegment(t, s, "seg-1", "win-a", 100, 130)
	if _, err := s.AlignTo(ticket.TicketID, 7); !errors.Is(err, impl.ErrDriftRange) {
		t.Fatalf("AlignTo above the tolerance = %v, want ErrDriftRange", err)
	}
	if _, err := s.AlignTo(ticket.TicketID, -7); !errors.Is(err, impl.ErrDriftRange) {
		t.Fatalf("AlignTo below the tolerance = %v, want ErrDriftRange", err)
	}
	view, ok := s.SegmentInfo("seg-1")
	if !ok || view.Drift != 0 {
		t.Fatalf("SegmentInfo after refused nudges = %+v/%v, want the untouched segment", view, ok)
	}
	if _, err := s.AlignTo(ticket.TicketID, 6); err != nil {
		t.Fatalf("AlignTo at the tolerance: %v", err)
	}
	if stats := s.Stats(); stats.Rejected != 2 || stats.Adjusted != 1 {
		t.Fatalf("Stats() = %+v, want two rejected nudges and one adjustment", stats)
	}
}

func TestReanchorMovesToNearestSegment(t *testing.T) {
	s := impl.NewSubtitleSyncWindow(syncPolicy())
	alignSegment(t, s, "seg-1", "win-a", 100, 130)
	alignSegment(t, s, "seg-2", "win-a", 200, 230)
	report, err := s.Reanchor("seg-2", 195)
	if err != nil {
		t.Fatalf("Reanchor: %v", err)
	}
	if !report.Reanchored || !report.Adjusted || report.Drift != -5 || report.SegmentID != "seg-2" {
		t.Fatalf("Reanchor = %+v, want seg-2 moved five ticks earlier", report)
	}
	view, ok := s.SegmentInfo("seg-2")
	if !ok || view.Start != 195 || view.Drift != 0 || !view.Anchored {
		t.Fatalf("SegmentInfo after re-anchor = %+v/%v, want the segment anchored at 195", view, ok)
	}
	if _, err := s.Reanchor("seg-404", 195); !errors.Is(err, impl.ErrSegmentMissing) {
		t.Fatalf("Reanchor on an unknown segment = %v, want ErrSegmentMissing", err)
	}
	if _, err := s.Reanchor("seg-1", -1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("Reanchor at a negative anchor = %v, want ErrInvalidArgument", err)
	}
	if stats := s.Stats(); stats.Reanchored != 1 {
		t.Fatalf("Stats() = %+v, want one re-anchor", stats)
	}
}

func TestSegmentInfoTracksWindow(t *testing.T) {
	s := impl.NewSubtitleSyncWindow(syncPolicy())
	alignSegment(t, s, "seg-a", "win-a", 100, 120)
	alignSegment(t, s, "seg-b", "win-a", 130, 150)
	alignSegment(t, s, "seg-c", "win-b", 100, 120)
	if _, ok := s.SegmentInfo("seg-ghost"); ok {
		t.Fatal("SegmentInfo reported an unknown segment")
	}
	list := s.ListSegments()
	if len(list) != 3 || list[0].SegmentID != "seg-a" || list[1].SegmentID != "seg-b" || list[2].SegmentID != "seg-c" {
		t.Fatalf("ListSegments() = %+v, want three segments ordered by identifier", list)
	}
	pending, err := s.Pending("win-a")
	if err != nil || len(pending) != 2 {
		t.Fatalf("Pending(win-a) = %+v/%v, want two tickets", pending, err)
	}
	if _, err := s.Pending("win-ghost"); !errors.Is(err, impl.ErrWindowMissing) {
		t.Fatalf("Pending on an unknown window = %v, want ErrWindowMissing", err)
	}
	if stats := s.Stats(); stats.Segments != 3 || stats.Pending != 3 || stats.Admitted != 3 {
		t.Fatalf("Stats() = %+v, want three segments with three pending tickets", stats)
	}
	if budget := s.Budget(); budget.Pending != 3 || budget.PendingLimit != 32 {
		t.Fatalf("Budget() = %+v, want three pending of thirty-two", budget)
	}
}

func TestConcurrentAdmitOnDistinctSegments(t *testing.T) {
	policy := syncPolicy()
	policy.MaxSegments = 8
	s := impl.NewSubtitleSyncWindow(policy)
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = s.Admit(fmt.Sprintf("seg-%d", n), "win-0", 300+n*10, 310+n*10)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	for i := 0; i < writers; i++ {
		view, ok := s.SegmentInfo(fmt.Sprintf("seg-%d", i))
		if !ok || view.WindowID != "win-0" || view.Drift != 0 {
			t.Fatalf("SegmentInfo(seg-%d) after the race = %+v/%v, want one aligned segment", i, view, ok)
		}
	}
	if stats := s.Stats(); stats.Segments != writers || stats.Admitted != writers {
		t.Fatalf("Stats() = %+v, want %d segments with one admission each", stats, writers)
	}
}
