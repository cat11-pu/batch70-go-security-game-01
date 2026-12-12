package task

import (
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-game-chat-rate-gate"
)

// Concurrency scenarios use different channels and different speakers; the
// same channel is exercised only by the sequential tests.
func TestConcurrentDistinctChannelsAdmitIndependently(t *testing.T) {
	policy := impl.ChatPolicy{
		MaxChannels:   8,
		MaxTickets:    8,
		MaxPerSpeaker: 1,
		WindowSpan:    60,
		MaxDeadline:   600,
		RateBudget:    1000,
		MaxCompares:   32,
	}
	g := impl.NewChatRateGate(policy)
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = g.Admit(fmt.Sprintf("chan-%02d", n), fmt.Sprintf("speaker-%02d", n), 10, 5, 500)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if channels := g.ListChannels(); len(channels) != writers {
		t.Fatalf("ListChannels = %+v, want %d channels", channels, writers)
	}
	if budget := g.Budget(); budget.Tickets != writers || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want %d live tickets and no settlement", budget, writers)
	}
	if stats := g.Stats(); stats.Admitted != writers || stats.Channels != writers {
		t.Fatalf("Stats = %+v, want %d admissions across %d channels", stats, writers, writers)
	}
}

// Wide scale: admission and settlement must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideChatRateGateMeetsMemoryAndCompareBudget(t *testing.T) {
	const maxCompare = 24
	for _, total := range []int{30000, 60000} {
		policy := impl.ChatPolicy{
			MaxChannels:   total,
			MaxTickets:    total,
			MaxPerSpeaker: 1,
			WindowSpan:    1000,
			MaxDeadline:   1 << 30,
			RateBudget:    total * 4,
			MaxCompares:   maxCompare,
		}
		g := impl.NewChatRateGate(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			channelID := fmt.Sprintf("chan-%07d", i)
			if _, err := g.Admit(channelID, "speaker", 2, 1, 1000); err != nil {
				t.Fatalf("%d channels: Admit(%q): %v", total, channelID, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 48<<20 {
			t.Fatalf("%d channels use %d bytes, want at most 48 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			ticketID := fmt.Sprintf("chan-%07d:speaker#1", i%total)
			start := time.Now()
			view, err := g.Settle(ticketID, 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d channels: Settle(%q): %v", total, ticketID, err)
			}
			if view.Compared < 1 || view.Compared > maxCompare {
				t.Fatalf("%d channels: Settle compared %d records, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 250*time.Microsecond {
			t.Fatalf("%d channels p99 settle = %v, want at most 250us", total, p99)
		}
		if stats := g.Stats(); stats.Channels != total || stats.Admitted != int64(total) {
			t.Fatalf("%d channels: Stats = %+v, want every channel counted", total, stats)
		}
		if count := g.CompareCount(); count <= 0 {
			t.Fatalf("%d channels: CompareCount() = %d, want a positive count", total, count)
		}
	}
}
