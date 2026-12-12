package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-game-chapter-marker-window"
)

func TestSnapshotRestoreKeepsMarkerState(t *testing.T) {
	policy := markerPolicy()
	policy.MaxPerWindow = 2
	m := impl.NewChapterMarkerWindow(policy)
	closed := placeMarker(t, m, "cut-14", "opening", 100, 40)
	if _, err := m.Settle(closed.TicketID, 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if _, err := m.CloseWindow("cut-14", 140); err != nil {
		t.Fatalf("CloseWindow: %v", err)
	}
	pending := placeMarker(t, m, "cut-15", "credits", 300, 60)
	if _, err := m.Settle(pending.TicketID, 20); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewChapterMarkerWindow(impl.MarkerPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	chapter, ok := target.ChapterInfo(1)
	if !ok || chapter.WindowID != "cut-14" || chapter.Name != "opening" || chapter.Markers != 1 {
		t.Fatalf("ChapterInfo after restore = %+v/%v, want the opening chapter", chapter, ok)
	}
	view, ok := target.WindowInfo("cut-15")
	if !ok || view.Settled != 20 || view.Closed || view.Markers != 1 {
		t.Fatalf("WindowInfo after restore = %+v/%v, want twenty settled frames", view, ok)
	}
	ticket, ok := target.TicketInfo(pending.TicketID)
	if !ok || ticket.Consumed != 20 || ticket.Settled {
		t.Fatalf("TicketInfo after restore = %+v/%v, want a live marker with twenty consumed", ticket, ok)
	}
	if _, err := target.Settle(pending.TicketID, 40); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if view, ok := target.WindowInfo("cut-15"); !ok || view.Settled != 60 {
		t.Fatalf("WindowInfo after restoring settlement = %+v/%v, want sixty settled frames", view, ok)
	}
}

func TestSnapshotRejectsBadPayloadAtomically(t *testing.T) {
	m := impl.NewChapterMarkerWindow(markerPolicy())
	ticket := placeMarker(t, m, "cut-16", "teaser", 40, 30)
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewChapterMarkerWindow(markerPolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	payloads := [][]byte{nil, {}, []byte("not-a-chapter-window"), []byte("{")}
	for i, payload := range payloads {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if target.TicketCount() != 1 || target.WindowCount() != 1 {
			t.Fatalf("counts after rejected payload %d = %d/%d, want 1/1", i, target.TicketCount(), target.WindowCount())
		}
		if restored, ok := target.TicketInfo(ticket.TicketID); !ok || restored.Settled {
			t.Fatalf("TicketInfo after rejected payload %d = %+v/%v, want the live marker", i, restored, ok)
		}
	}
}

func TestWindowQueriesReportTimeline(t *testing.T) {
	m := impl.NewChapterMarkerWindow(markerPolicy())
	placeMarker(t, m, "cut-c", "second", 300, 20)
	placeMarker(t, m, "cut-a", "first", 120, 20)
	placeMarker(t, m, "cut-c", "middle", 200, 20)
	windows := m.ListWindows()
	if len(windows) != 2 || windows[0].WindowID != "cut-a" || windows[1].WindowID != "cut-c" {
		t.Fatalf("ListWindows = %+v, want cut-a before cut-c", windows)
	}
	if windows[1].Start != 200 || windows[1].End != 320 || windows[1].Markers != 2 {
		t.Fatalf("ListWindows[cut-c] = %+v, want two markers spanning two hundred to three twenty", windows[1])
	}
	pending, err := m.PendingMarkers("cut-c")
	if err != nil {
		t.Fatalf("PendingMarkers: %v", err)
	}
	if len(pending) != 2 || pending[0].Name != "middle" || pending[1].Name != "second" {
		t.Fatalf("PendingMarkers = %+v, want middle before second", pending)
	}
	if start, end, ok := m.WindowSpan("cut-a"); !ok || start != 120 || end != 140 {
		t.Fatalf("WindowSpan(cut-a) = %d/%d/%v, want 120/140/true", start, end, ok)
	}
	if chapters := m.ListChapters(); len(chapters) != 0 {
		t.Fatalf("ListChapters = %+v, want none before a window closes", chapters)
	}
	if _, ok := m.WindowInfo("cut-z"); ok {
		t.Fatal("WindowInfo(cut-z) reports an unknown window")
	}
}

func TestChapterOrderFollowsWindowStart(t *testing.T) {
	m := impl.NewChapterMarkerWindow(markerPolicy())
	later := placeMarker(t, m, "cut-b", "closing", 500, 40)
	if _, err := m.Settle(later.TicketID, 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	first, err := m.CloseWindow("cut-b", 540)
	if err != nil {
		t.Fatalf("CloseWindow(cut-b): %v", err)
	}
	earlier := placeMarker(t, m, "cut-a", "opening", 100, 30)
	if _, err := m.Settle(earlier.TicketID, 30); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	second, err := m.CloseWindow("cut-a", 130)
	if err != nil {
		t.Fatalf("CloseWindow(cut-a): %v", err)
	}
	if first.Published != 1 || second.Published != 2 {
		t.Fatalf("Published sequence = %d/%d, want 1/2 in close order", first.Published, second.Published)
	}
	chapters := m.ListChapters()
	if len(chapters) != 2 || chapters[0].WindowID != "cut-a" || chapters[1].WindowID != "cut-b" {
		t.Fatalf("ListChapters = %+v, want cut-a before cut-b by timeline start", chapters)
	}
	if got, ok := m.ChapterInfo(1); !ok || got.WindowID != "cut-b" {
		t.Fatalf("ChapterInfo(1) = %+v/%v, want the chapter closed first", got, ok)
	}
	if _, ok := m.ChapterInfo(3); ok {
		t.Fatal("ChapterInfo(3) reports a chapter that was never published")
	}
}

func TestConcurrentDistinctWindowsMarkIndependently(t *testing.T) {
	m := impl.NewChapterMarkerWindow(markerPolicy())
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = m.Admit(fmt.Sprintf("cut-%02d", n), "chapter", 10*n, 30)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if windows := m.ListWindows(); len(windows) != writers {
		t.Fatalf("ListWindows = %+v, want %d windows", windows, writers)
	}
	if m.TicketCount() != writers || m.WindowCount() != writers {
		t.Fatalf("TicketCount/WindowCount = %d/%d, want %d/%d", m.TicketCount(), m.WindowCount(), writers, writers)
	}
	if stats := m.Stats(); stats.Admitted != int64(writers) || stats.Rejected != 0 {
		t.Fatalf("Stats = %+v, want %d admissions and no rejections", stats, writers)
	}
}

func TestConcurrentDistinctTicketsSettleOnce(t *testing.T) {
	policy := markerPolicy()
	policy.MaxWindows = 4
	policy.MaxTickets = 8
	policy.MaxPerWindow = 8
	m := impl.NewChapterMarkerWindow(policy)
	group, err := m.AdmitGroup("cut-17", "cue", 8, 40, 20)
	if err != nil {
		t.Fatalf("AdmitGroup: %v", err)
	}
	var wg sync.WaitGroup
	errs := make([]error, len(group))
	for i, ticket := range group {
		wg.Add(1)
		go func(n int, ticketID string) {
			defer wg.Done()
			_, errs[n] = m.Settle(ticketID, 5)
		}(i, ticket.TicketID)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("settler %d: Settle: %v", i, err)
		}
	}
	if view, ok := m.WindowInfo("cut-17"); !ok || view.Settled != 40 {
		t.Fatalf("WindowInfo = %+v/%v, want forty settled frames", view, ok)
	}
	if stats := m.Stats(); stats.Settled != 8 || stats.Rejected != 0 {
		t.Fatalf("Stats = %+v, want eight settled markers", stats)
	}
}

func TestWideMarkerTimelineMeetsBudgets(t *testing.T) {
	const maxCompare = 24
	for _, total := range []int{40000, 80000} {
		policy := impl.MarkerPolicy{
			MaxWindows:   total,
			MaxTickets:   total,
			MaxPerWindow: 2,
			WindowSpan:   1 << 20,
			MaxOffset:    1 << 30,
			MaxCompares:  maxCompare,
		}
		m := impl.NewChapterMarkerWindow(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			windowID := fmt.Sprintf("cut-%07d", i)
			if _, err := m.Admit(windowID, "chapter", 2*i, 12); err != nil {
				t.Fatalf("%d markers: Admit(%q): %v", total, windowID, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 48<<20 {
			t.Fatalf("%d markers use %d bytes, want at most 48 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			ticketID := fmt.Sprintf("cut-%07d/chapter#1", i%total)
			start := time.Now()
			view, err := m.Settle(ticketID, 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d markers: Settle(%q): %v", total, ticketID, err)
			}
			if view.Compared <= 0 || view.Compared > maxCompare {
				t.Fatalf("%d markers: Settle compared %d markers, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 260*time.Microsecond {
			t.Fatalf("%d markers p99 settle = %v, want at most 260us", total, p99)
		}
		if stats := m.Stats(); stats.Tickets != total || stats.Admitted != int64(total) {
			t.Fatalf("%d markers: Stats = %+v, want every marker counted", total, stats)
		}
	}
}
