package task

import (
	"fmt"
	"runtime"
	"sort"
	"testing"
	"time"

	impl "gsb/batch70-go-game-overlay-compose-window"
)

func wideComposePolicy(total int) impl.ComposePolicy {
	return impl.ComposePolicy{
		MaxScenes:   16,
		MaxTickets:  total,
		MaxLayers:   total,
		MaxOrder:    total,
		MaxFrame:    1 << 30,
		FrameBudget: total,
		MaxCompares: 64,
	}
}

// Wide scale memory: every admitted layer of both target sizes keeps the
// window resident inside the memory budget.
func TestWideComposeMemoryBudget(t *testing.T) {
	for _, total := range []int{8000, 16000} {
		w := impl.NewOverlayComposeWindow(wideComposePolicy(total))
		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			sceneID := fmt.Sprintf("scene-%02d", i%16)
			layerID := fmt.Sprintf("layer-%06d", i)
			if _, err := w.Admit(sceneID, layerID, i, 1, 1<<20); err != nil {
				t.Fatalf("%d layers: Admit(%q,%q): %v", total, sceneID, layerID, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 32<<20 {
			t.Fatalf("%d layers use %d bytes, want at most 32 MiB", total, used)
		}
		if scenes := w.ListScenes(); len(scenes) != 16 {
			t.Fatalf("%d layers: ListScenes returned %d scenes, want 16", total, len(scenes))
		}
	}
}

// Wide scale latency: settlement keeps its p99 inside the budget at both
// target sizes.
func TestWideComposeSettlementLatency(t *testing.T) {
	for _, total := range []int{8000, 16000} {
		w := impl.NewOverlayComposeWindow(wideComposePolicy(total))
		tickets := make([]string, 0, total)
		for i := 0; i < total; i++ {
			sceneID := fmt.Sprintf("scene-%02d", i%16)
			layerID := fmt.Sprintf("layer-%06d", i)
			ticket, err := w.Admit(sceneID, layerID, i, 1, 1<<20)
			if err != nil {
				t.Fatalf("%d layers: Admit(%q,%q): %v", total, sceneID, layerID, err)
			}
			tickets = append(tickets, ticket.TicketID)
		}
		durations := make([]time.Duration, 0, total)
		for _, ticketID := range tickets {
			start := time.Now()
			receipt, err := w.Settle(ticketID)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d layers: Settle(%q): %v", total, ticketID, err)
			}
			if receipt.Compared <= 0 || receipt.Compared > 64 {
				t.Fatalf("%d layers: Settle compared %d records, want 1..64", total, receipt.Compared)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 180*time.Microsecond {
			t.Fatalf("%d layers p99 settle = %v, want at most 180us", total, p99)
		}
	}
}

// Wide scale comparison budget: one settlement never walks more than the
// configured number of layer records.
func TestWideComposeCompareBudget(t *testing.T) {
	const maxCompare = 64
	for _, total := range []int{8000, 16000} {
		w := impl.NewOverlayComposeWindow(wideComposePolicy(total))
		for i := 0; i < total; i++ {
			sceneID := fmt.Sprintf("scene-%02d", i%16)
			layerID := fmt.Sprintf("layer-%06d", i)
			ticket, err := w.Admit(sceneID, layerID, i, 1, 1<<20)
			if err != nil {
				t.Fatalf("%d layers: Admit(%q,%q): %v", total, sceneID, layerID, err)
			}
			receipt, err := w.Settle(ticket.TicketID)
			if err != nil {
				t.Fatalf("%d layers: Settle(%q): %v", total, ticket.TicketID, err)
			}
			if receipt.Compared <= 0 || receipt.Compared > maxCompare {
				t.Fatalf("%d layers: settled layer compared %d records, want 1..%d", total, receipt.Compared, maxCompare)
			}
		}
		compared, ceiling := w.CompareBudget()
		if compared <= 0 || compared > maxCompare || ceiling != maxCompare {
			t.Fatalf("%d layers: CompareBudget = %d/%d, want 1..%d over a ceiling of %d", total, compared, ceiling, maxCompare, maxCompare)
		}
		if stats := w.Stats(); stats.Settled != int64(total) {
			t.Fatalf("%d layers: Stats = %+v, want every layer settled", total, stats)
		}
	}
}
