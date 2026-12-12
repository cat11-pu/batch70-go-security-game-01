package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"testing"
	"time"

	impl "gsb/batch70-go-game-subtitle-sync-window"
)

// Settlement scenarios: one ticket settles once, expiry follows the segment
// end, and a rotation retires the whole previous generation.
func TestSettleConsumesSyncTicketOnce(t *testing.T) {
	s := impl.NewSubtitleSyncWindow(syncPolicy())
	ticket := alignSegment(t, s, "seg-1", "win-a", 100, 130)
	receipt, err := s.Settle(ticket.TicketID)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	want := impl.SettleReceipt{
		TicketID:   "win-a:seg-1",
		SegmentID:  "seg-1",
		Drift:      0,
		Generation: 1,
		Pending:    0,
	}
	if receipt != want {
		t.Fatalf("Settle = %+v, want %+v", receipt, want)
	}
	if _, err := s.Settle(ticket.TicketID); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("second Settle = %v, want ErrTicketSettled", err)
	}
	if _, err := s.Settle("win-a:seg-404"); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("Settle on an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if _, err := s.Settle(""); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("Settle with an empty ticket = %v, want ErrInvalidArgument", err)
	}
	report, err := s.Rotate(140)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if report.Generation != 2 {
		t.Fatalf("Rotate = %+v, want generation two", report)
	}
	if _, err := s.Settle(ticket.TicketID); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("Settle on a rotated ticket = %v, want ErrGenerationStale", err)
	}
	if stats := s.Stats(); stats.Settled != 1 || stats.Rotated != 1 {
		t.Fatalf("Stats() = %+v, want one settlement and one rotation", stats)
	}
}

func TestExpireDropsSegmentsOutsideWindow(t *testing.T) {
	s := impl.NewSubtitleSyncWindow(syncPolicy())
	alignSegment(t, s, "seg-1", "win-a", 100, 130)
	alignSegment(t, s, "seg-2", "win-a", 140, 160)
	report, err := s.Expire(130)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if report.Expired != 1 || report.Pending != 1 || report.Segments != 1 {
		t.Fatalf("Expire = %+v, want one segment expired and one pending", report)
	}
	again, err := s.Expire(130)
	if err != nil {
		t.Fatalf("second Expire: %v", err)
	}
	if again.Expired != 0 {
		t.Fatalf("second Expire expired %d segments, want 0", again.Expired)
	}
	if _, ok := s.SegmentInfo("seg-1"); ok {
		t.Fatal("SegmentInfo reported an expired segment")
	}
	final, err := s.Expire(161)
	if err != nil {
		t.Fatalf("final Expire: %v", err)
	}
	if final.Expired != 1 || final.Pending != 0 {
		t.Fatalf("final Expire = %+v, want every segment expired", final)
	}
	if stats := s.Stats(); stats.Expired != 2 || stats.Pending != 0 || stats.Segments != 0 {
		t.Fatalf("Stats() = %+v, want two expired segments", stats)
	}
}

func TestRotateAdvancesGeneration(t *testing.T) {
	s := impl.NewSubtitleSyncWindow(syncPolicy())
	alignSegment(t, s, "seg-1", "win-a", 100, 130)
	alignSegment(t, s, "seg-2", "win-b", 140, 160)
	report, err := s.Rotate(200)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if report.Generation != 2 || report.Expired != 2 || report.Pending != 0 {
		t.Fatalf("Rotate = %+v, want generation two with two expired segments", report)
	}
	if got := s.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if _, err := s.Rotate(2); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("Rotate to the current generation = %v, want ErrGenerationStale", err)
	}
	ticket := alignSegment(t, s, "seg-3", "win-a", 200, 230)
	if ticket.Generation != 2 || ticket.WindowID != "win-a" {
		t.Fatalf("Admit after rotate = %+v, want a segment of generation two", ticket)
	}
	if stats := s.Stats(); stats.Rotated != 1 || stats.Pending != 1 || stats.Admitted != 3 {
		t.Fatalf("Stats() = %+v, want one rotation and one pending ticket", stats)
	}
}

// Freeze scenarios: a frozen table stops every adjustment and resumes the
// drift it captured.
func TestFreezeStateStopsAdjustment(t *testing.T) {
	s := impl.NewSubtitleSyncWindow(syncPolicy())
	ticket := alignSegment(t, s, "seg-1", "win-a", 100, 130)
	view, err := s.FreezeState("seek")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !view.Frozen || view.Segments != 1 || view.Drift != 0 || view.Reason != "seek" {
		t.Fatalf("FreezeState = %+v, want one segment held at drift zero", view)
	}
	if _, err := s.Admit("seg-2", "win-a", 130, 150); !errors.Is(err, impl.ErrWindowFrozen) {
		t.Fatalf("Admit while frozen = %v, want ErrWindowFrozen", err)
	}
	if _, err := s.AlignTo(ticket.TicketID, 3); !errors.Is(err, impl.ErrWindowFrozen) {
		t.Fatalf("AlignTo while frozen = %v, want ErrWindowFrozen", err)
	}
	if _, err := s.Reanchor("seg-1", 120); !errors.Is(err, impl.ErrWindowFrozen) {
		t.Fatalf("Reanchor while frozen = %v, want ErrWindowFrozen", err)
	}
	held, ok := s.SegmentInfo("seg-1")
	if !ok || held.Drift != 0 || held.Start != 100 {
		t.Fatalf("SegmentInfo while frozen = %+v/%v, want the untouched segment", held, ok)
	}
	if stats := s.Stats(); stats.Frozen != 1 || stats.Rejected != 3 || stats.Pending != 1 {
		t.Fatalf("Stats() = %+v, want one freeze, three rejections and one pending ticket", stats)
	}
}

func TestThawStateResumesAdjustment(t *testing.T) {
	s := impl.NewSubtitleSyncWindow(syncPolicy())
	ticket := alignSegment(t, s, "seg-1", "win-a", 100, 130)
	if _, err := s.FreezeState("seek"); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	view, err := s.ThawState("seek done")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if view.Frozen || view.Generation != 1 || view.Segments != 1 {
		t.Fatalf("ThawState = %+v, want the segment resumed at generation one", view)
	}
	report, err := s.AlignTo(ticket.TicketID, 5)
	if err != nil {
		t.Fatalf("AlignTo after thaw: %v", err)
	}
	if report.Drift != 5 || !report.Adjusted {
		t.Fatalf("AlignTo after thaw = %+v, want a five tick nudge", report)
	}
	if _, err := s.ThawState("again"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("ThawState on an unfrozen table = %v, want ErrNotFrozen", err)
	}
	if stats := s.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Adjusted != 1 {
		t.Fatalf("Stats() = %+v, want one freeze, one thaw and one adjustment", stats)
	}
}

// Recovery scenarios: the opaque payload restores segments, tickets, drift and
// generation; malformed payloads leave the table untouched.
func TestCaptureRestoreKeepsSegmentsAndTickets(t *testing.T) {
	src := impl.NewSubtitleSyncWindow(syncPolicy())
	alignSegment(t, src, "seg-1", "win-a", 100, 130)
	alignSegment(t, src, "seg-2", "win-a", 140, 170)
	alignSegment(t, src, "seg-3", "win-b", 200, 230)
	if _, err := src.Settle("win-a:seg-2"); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if _, err := src.AlignTo("win-a:seg-1", 3); err != nil {
		t.Fatalf("AlignTo: %v", err)
	}
	payload, err := src.CaptureState()
	if err != nil {
		t.Fatalf("CaptureState: %v", err)
	}
	if len(payload) == 0 {
		t.Fatal("CaptureState returned an empty payload")
	}

	target := impl.NewSubtitleSyncWindow(impl.SyncPolicy{WindowTicks: 1, MaxSegments: 1, MaxTickets: 1, MaxDrift: 1, MaxBatch: 1, MaxCompares: 1})
	if err := target.RestoreState(payload); err != nil {
		t.Fatalf("RestoreState: %v", err)
	}
	if got := target.Policy(); got != src.Policy() {
		t.Fatalf("Policy() after restore = %+v, want %+v", got, src.Policy())
	}
	if got := target.Generation(); got != src.Generation() {
		t.Fatalf("Generation() after restore = %d, want %d", got, src.Generation())
	}
	if segments := target.ListSegments(); len(segments) != 3 {
		t.Fatalf("ListSegments() after restore = %+v, want three segments", segments)
	}
	view, ok := target.SegmentInfo("seg-1")
	if !ok || view.Drift != 3 || view.Start != 100 {
		t.Fatalf("SegmentInfo after restore = %+v/%v, want drift three at start 100", view, ok)
	}
	pending, err := target.Pending("win-a")
	if err != nil || len(pending) != 1 || pending[0].SegmentID != "seg-1" {
		t.Fatalf("Pending after restore = %+v/%v, want only seg-1", pending, err)
	}
	if stats := target.Stats(); stats.Segments != 3 || stats.Admitted != 3 || stats.Settled != 1 {
		t.Fatalf("Stats() after restore = %+v, want three segments and one settlement", stats)
	}
	next := alignSegment(t, target, "seg-4", "win-b", 240, 270)
	if next.Generation != 1 || next.WindowID != "win-b" {
		t.Fatalf("Admit after restore = %+v, want a segment of generation one in win-b", next)
	}
}

func TestRestoreRejectsMalformedPayloadAtomically(t *testing.T) {
	s := impl.NewSubtitleSyncWindow(syncPolicy())
	alignSegment(t, s, "seg-keep", "win-keep", 100, 140)
	payloads := [][]byte{
		nil,
		{},
		[]byte("not-a-subtitle-sync-table"),
		[]byte("{"),
		[]byte(`{"segments":[],"tickets":[]}`),
	}
	for i, payload := range payloads {
		if err := s.RestoreState(payload); !errors.Is(err, impl.ErrBadState) {
			t.Fatalf("RestoreState(payload %d) = %v, want ErrBadState", i, err)
		}
		view, ok := s.SegmentInfo("seg-keep")
		if !ok || view.Start != 100 || view.Drift != 0 {
			t.Fatalf("SegmentInfo after payload %d = %+v/%v, want the untouched segment", i, view, ok)
		}
		if stats := s.Stats(); stats.Admitted != 1 || stats.Pending != 1 {
			t.Fatalf("Stats() after payload %d = %+v, want the untouched counters", i, stats)
		}
	}
}

func TestWideScaleSyncComparesMeetBudget(t *testing.T) {
	policy := impl.SyncPolicy{
		WindowTicks: 64,
		MaxSegments: 60000,
		MaxTickets:  60000,
		MaxDrift:    8,
		MaxBatch:    8,
		MaxCompares: 128,
	}
	s := impl.NewSubtitleSyncWindow(policy)
	const windows = 8
	const perWindow = 7500

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)

	durations := make([]time.Duration, 0, windows*perWindow)
	for seq := 1; seq <= perWindow; seq++ {
		for w := 0; w < windows; w++ {
			windowID := fmt.Sprintf("win-%d", w)
			start := time.Now()
			ticket, err := s.Admit(fmt.Sprintf("seg-%d-%d", w, seq), windowID, seq*10, seq*10+8)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%s segment %d: Admit: %v", windowID, seq, err)
			}
			if ticket.Generation != 1 || ticket.End-ticket.Start != 8 {
				t.Fatalf("%s segment %d: ticket = %+v, want an eight tick segment of generation one", windowID, seq, ticket)
			}
			budget := s.Budget()
			if budget.CompareUsed <= 0 || budget.CompareUsed > policy.MaxCompares {
				t.Fatalf("%s segment %d: admission compared %d segments, want 1..%d", windowID, seq, budget.CompareUsed, policy.MaxCompares)
			}
			durations = append(durations, elapsed)
		}
	}

	runtime.GC()
	runtime.ReadMemStats(&after)
	if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 64<<20 {
		t.Fatalf("%d segments use %d bytes, want at most 64 MiB", windows*perWindow, used)
	}

	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	p99 := durations[len(durations)*99/100-1]
	if p99 > 200*time.Microsecond {
		t.Fatalf("p99 admission = %v, want at most 200us", p99)
	}

	report, err := s.Expire(perWindow*10 + 100)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if report.Expired != windows*perWindow || report.Pending != 0 || report.Segments != 0 {
		t.Fatalf("Expire = %+v, want every segment expired", report)
	}
	if stats := s.Stats(); stats.Admitted != windows*perWindow || stats.Pending != 0 || stats.Segments != 0 {
		t.Fatalf("Stats() = %+v, want %d admissions and no pending segment", stats, windows*perWindow)
	}
	if stats := s.Stats(); stats.Compares <= 0 {
		t.Fatalf("Stats().Compares = %d, want a positive count", stats.Compares)
	}
}
