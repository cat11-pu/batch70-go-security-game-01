package task

import (
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-game-caption-replay-gate"
)

// Concurrency scenarios use distinct paragraph keys and distinct tickets; the
// same key is exercised only by the sequential admission tests.
func TestConcurrentDistinctParagraphsSettleIndependently(t *testing.T) {
	g := impl.NewCaptionReplayGate(replayPolicy())
	const workers = 8
	for i := 0; i < workers; i++ {
		queueReplay(t, g, fmt.Sprintf("para-%02d", i), 0, 9, 120)
	}
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = g.Settle(fmt.Sprintf("para-%02d#1", n), 10)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d: Settle: %v", i, err)
		}
	}
	for i := 0; i < workers; i++ {
		paragraph, ok := g.ParagraphInfo(fmt.Sprintf("para-%02d", i))
		if !ok || paragraph.Cursor != 10 {
			t.Fatalf("paragraph %d cursor = %+v/%v, want 10", i, paragraph, ok)
		}
	}
	if budget := g.Budget(); budget.Used != workers*10 || budget.Remaining != 1000-workers*10 {
		t.Fatalf("Budget = %+v, want %d cues used", budget, workers*10)
	}
	if stats := g.Stats(); stats.Settled != workers {
		t.Fatalf("Stats = %+v, want %d settled tickets", stats, workers)
	}
}

func TestConcurrentDistinctTicketsAdmitIndependently(t *testing.T) {
	g := impl.NewCaptionReplayGate(replayPolicy())
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = g.Admit(fmt.Sprintf("para-%02d", n), 0, 4, 90)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if paragraphs := g.ListParagraphs(); len(paragraphs) != writers {
		t.Fatalf("ListParagraphs = %+v, want %d paragraphs", paragraphs, writers)
	}
	if budget := g.Budget(); budget.Tickets != writers || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want %d live tickets and no replay", budget, writers)
	}
	if stats := g.Stats(); stats.Admitted != writers {
		t.Fatalf("Stats = %+v, want %d admissions", stats, writers)
	}
}

// Wide scale: replay must stay inside the p99, memory and comparison budgets
// at both target sizes.
func TestWideReplayGateMeetsLatencyAndCompareBudget(t *testing.T) {
	const maxCompare = 12
	for _, total := range []int{30000, 60000} {
		policy := impl.ReplayPolicy{
			MaxParagraphs:   total,
			MaxTickets:      total,
			MaxPerParagraph: 1,
			ReplayBudget:    total * 4,
			MaxCues:         1 << 20,
			MaxDeadline:     1 << 30,
			CompareBudget:   maxCompare,
		}
		g := impl.NewCaptionReplayGate(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			paragraphID := fmt.Sprintf("para-%07d", i)
			if _, err := g.Admit(paragraphID, 0, 3, 1<<30); err != nil {
				t.Fatalf("%d tickets: Admit(%q): %v", total, paragraphID, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 40<<20 {
			t.Fatalf("%d tickets use %d bytes, want at most 40 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			ticketID := fmt.Sprintf("para-%07d#1", i)
			start := time.Now()
			receipt, err := g.Settle(ticketID, 4)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d tickets: Settle(%q): %v", total, ticketID, err)
			}
			if receipt.Cursor != 4 || !receipt.Ticket.Settled {
				t.Fatalf("%d tickets: receipt = %+v, want a fully read paragraph", total, receipt)
			}
			if receipt.Compared <= 0 || receipt.Compared > maxCompare {
				t.Fatalf("%d tickets: replay compared %d records, want 1..%d", total, receipt.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 220*time.Microsecond {
			t.Fatalf("%d tickets p99 replay = %v, want at most 220us", total, p99)
		}
		if stats := g.Stats(); stats.Tickets != total || stats.Admitted != int64(total) {
			t.Fatalf("%d tickets: Stats = %+v, want every ticket counted", total, stats)
		}
	}
}

func TestWideSnapshotRoundTripKeepsReplayBudget(t *testing.T) {
	const paragraphs = 3000
	policy := impl.ReplayPolicy{
		MaxParagraphs:   paragraphs,
		MaxTickets:      paragraphs,
		MaxPerParagraph: 1,
		ReplayBudget:    paragraphs * 10,
		MaxCues:         4096,
		MaxDeadline:     1 << 30,
		CompareBudget:   12,
	}
	g := impl.NewCaptionReplayGate(policy)
	for i := 0; i < paragraphs; i++ {
		paragraphID := fmt.Sprintf("para-%05d", i)
		if _, err := g.Admit(paragraphID, 0, 3, 1<<30); err != nil {
			t.Fatalf("Admit(%q): %v", paragraphID, err)
		}
		if _, err := g.Settle(paragraphID+"#1", 1); err != nil {
			t.Fatalf("Settle(%q): %v", paragraphID+"#1", err)
		}
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewCaptionReplayGate(impl.ReplayPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if budget := target.Budget(); budget.Used != paragraphs || budget.Tickets != paragraphs {
		t.Fatalf("Budget after restore = %+v, want %d cues used on %d tickets", budget, paragraphs, paragraphs)
	}
	if list := target.ListParagraphs(); len(list) != paragraphs {
		t.Fatalf("ListParagraphs after restore returned %d paragraphs, want %d", len(list), paragraphs)
	}
	receipt, err := target.Settle("para-00000#1", 2)
	if err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if receipt.Cursor != 3 || receipt.Remaining != 1 || receipt.Ticket.Settled {
		t.Fatalf("Settle after restore = %+v, want the third cue read and one left", receipt)
	}
	if budget := target.Budget(); budget.Used != paragraphs+2 {
		t.Fatalf("Budget after restoring replay = %+v, want %d cues used", budget, paragraphs+2)
	}
}
