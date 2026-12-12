package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-security-audit-replay-window"
)

// Settlement scenarios: partial settlement accumulates, a stream settles as a
// unit, and replays or overdrafts leave the shared budget alone.
func TestSettleChargesSharedReplayBudget(t *testing.T) {
	w := impl.NewAuditReplayWindow(replayPolicy())
	ticket := replayEvent(t, w, "audit-impact", 5, 100, 90)
	first, err := w.Settle(ticket.TicketID, 40)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Consumed != 40 || first.Remaining != 60 || first.Ticket.Settled {
		t.Fatalf("Settle = %+v, want forty consumed and sixty left", first)
	}
	if first.Compared < 0 || first.Compared > 16 {
		t.Fatalf("Settle compared %d records, want 0..16", first.Compared)
	}
	if budget := w.Budget(); budget.Used != 40 || budget.Remaining != 960 {
		t.Fatalf("Budget = %+v, want forty used", budget)
	}
	second, err := w.Settle(ticket.TicketID, 60)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || !second.Ticket.Settled {
		t.Fatalf("second Settle = %+v, want the ticket settled", second)
	}
	if budget := w.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget = %+v, want one hundred used", budget)
	}
	if stats := w.Stats(); stats.Settled != 1 || stats.Compares <= 0 {
		t.Fatalf("Stats = %+v, want one settled ticket and non-zero comparisons", stats)
	}
}

func TestSettleRejectsOverdraftAndReplay(t *testing.T) {
	w := impl.NewAuditReplayWindow(replayPolicy())
	ticket := replayEvent(t, w, "audit-recoil", 2, 50, 60)
	if _, err := w.Settle(ticket.TicketID, 70); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the ticket payload = %v, want ErrOverdraft", err)
	}
	if _, err := w.Settle("ghost#1", 10); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("settlement of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if _, err := w.Settle(ticket.TicketID, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero settlement = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Settle(ticket.TicketID, 50); err != nil {
		t.Fatalf("full settlement: %v", err)
	}
	if _, err := w.Settle(ticket.TicketID, 10); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("replayed settlement = %v, want ErrTicketSettled", err)
	}
	if budget := w.Budget(); budget.Used != 50 || budget.Remaining != 950 {
		t.Fatalf("Budget = %+v, want fifty used after rejected retries", budget)
	}
}

func TestSettleStreamSettlesLiveTicketsInOrder(t *testing.T) {
	policy := replayPolicy()
	policy.MaxPerStream = 4
	policy.MaxTickets = 8
	w := impl.NewAuditReplayWindow(policy)
	group, err := w.AdmitRange("audit-batch", 0, 3, 20, 90)
	if err != nil {
		t.Fatalf("AdmitRange: %v", err)
	}
	views, err := w.SettleStream("audit-batch", 10)
	if err != nil {
		t.Fatalf("SettleStream: %v", err)
	}
	if len(views) != len(group) {
		t.Fatalf("SettleStream returned %d settlements, want %d", len(views), len(group))
	}
	for i, view := range views {
		if view.Ticket.Seq != i || view.Consumed != 10 || view.Remaining != 10 || view.Ticket.Settled {
			t.Fatalf("settlement %d = %+v, want sequence %d with ten consumed", i, view, i)
		}
	}
	if budget := w.Budget(); budget.Used != 30 || budget.Remaining != 970 {
		t.Fatalf("Budget = %+v, want thirty used across the batch", budget)
	}
	if _, err := w.SettleStream("audit-missing", 10); !errors.Is(err, impl.ErrStreamMissing) {
		t.Fatalf("settlement of an unknown stream = %v, want ErrStreamMissing", err)
	}
	if _, err := w.SettleStream("audit-batch", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero stream settlement = %v, want ErrInvalidArgument", err)
	}
}

func TestUsageReportsStreamBudget(t *testing.T) {
	policy := replayPolicy()
	policy.MaxPerStream = 2
	w := impl.NewAuditReplayWindow(policy)
	first := replayEvent(t, w, "audit-usage", 1, 40, 90)
	replayEvent(t, w, "audit-usage", 2, 60, 120)
	if _, err := w.Settle(first.TicketID, 10); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	usage, err := w.Usage("audit-usage")
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	if usage.StreamID != "audit-usage" || usage.Tickets != 2 || usage.Consumed != 10 || usage.Remaining != 90 || usage.Generation != 1 {
		t.Fatalf("Usage = %+v, want two tickets and ninety payload left", usage)
	}
	if _, err := w.Usage("audit-missing"); !errors.Is(err, impl.ErrStreamMissing) {
		t.Fatalf("usage of an unknown stream = %v, want ErrStreamMissing", err)
	}
}

func TestWindowInfoAggregatesLiveState(t *testing.T) {
	w := impl.NewAuditReplayWindow(replayPolicy())
	first := replayEvent(t, w, "audit-window", 1, 10, 90)
	replayEvent(t, w, "audit-window", 2, 10, 90)
	if _, err := w.Settle(first.TicketID, 10); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	info := w.WindowInfo()
	if info.Generation != 1 || info.Streams != 1 || info.Tickets != 2 || info.Admitted != 2 || info.Settled != 1 || info.Frozen {
		t.Fatalf("WindowInfo = %+v, want one stream with one settled ticket", info)
	}
	if _, err := w.FreezeState("audit-window-hold"); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if info := w.WindowInfo(); !info.Frozen || info.Tickets != 2 {
		t.Fatalf("WindowInfo after freeze = %+v, want the same tickets frozen", info)
	}
}

// Concurrency scenarios use different tickets; the repeated sequence on one
// stream is the only same-key case.
func TestConcurrentDistinctTicketsSettleOnce(t *testing.T) {
	policy := replayPolicy()
	policy.MaxPerStream = 8
	policy.MaxTickets = 8
	w := impl.NewAuditReplayWindow(policy)
	group, err := w.AdmitRange("audit-salvo", 0, 8, 10, 90)
	if err != nil {
		t.Fatalf("AdmitRange: %v", err)
	}
	var wg sync.WaitGroup
	errs := make([]error, len(group))
	for i, ticket := range group {
		wg.Add(1)
		go func(n int, ticketID string) {
			defer wg.Done()
			_, errs[n] = w.Settle(ticketID, 10)
		}(i, ticket.TicketID)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("settler %d: Settle: %v", i, err)
		}
	}
	if budget := w.Budget(); budget.Used != 80 || budget.Remaining != 920 {
		t.Fatalf("Budget = %+v, want eighty used", budget)
	}
	if stats := w.Stats(); stats.Settled != 8 {
		t.Fatalf("Stats = %+v, want eight settled tickets", stats)
	}
}

func TestConcurrentSameStreamSequenceReplaysOnce(t *testing.T) {
	w := impl.NewAuditReplayWindow(replayPolicy())
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = w.Admit("audit-dup", 5, 50, 90)
		}(i)
	}
	wg.Wait()
	admitted, replayed := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			admitted++
		case errors.Is(err, impl.ErrSeqReplayed):
			replayed++
		default:
			t.Fatalf("concurrent admission = %v, want nil or ErrSeqReplayed", err)
		}
	}
	if admitted != 1 || replayed != 1 {
		t.Fatalf("concurrent admissions = %d admitted / %d replayed, want 1/1", admitted, replayed)
	}
	if stream, ok := w.StreamInfo("audit-dup"); !ok || stream.Tickets != 1 {
		t.Fatalf("StreamInfo = %+v/%v, want the sequence replayed once", stream, ok)
	}
	if budget := w.Budget(); budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want one charged ticket", budget)
	}
}

// Wide scale: replay and settlement must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideReplayWindowMeetsLatencyAndMemoryBudget(t *testing.T) {
	const maxCompare = 9
	for _, total := range []int{40000, 80000} {
		policy := impl.AuditPolicy{
			MaxStreams:   total,
			WindowWidth:  1,
			MaxTickets:   total,
			MaxPerStream: 1,
			ReplayBudget: total * 4,
			MaxBatch:     1,
			MaxCompares:  maxCompare,
		}
		w := impl.NewAuditReplayWindow(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			streamID := fmt.Sprintf("audit-%07d", i)
			if _, err := w.Admit(streamID, 0, 2, 1000); err != nil {
				t.Fatalf("%d tickets: Admit(%q): %v", total, streamID, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 112<<20 {
			t.Fatalf("%d tickets use %d bytes, want at most 112 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			ticketID := fmt.Sprintf("audit-%07d#0", i%total)
			start := time.Now()
			view, err := w.Settle(ticketID, 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d tickets: Settle(%q): %v", total, ticketID, err)
			}
			if view.Compared <= 0 || view.Compared > maxCompare {
				t.Fatalf("%d tickets: Settle compared %d records, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 460*time.Microsecond {
			t.Fatalf("%d tickets p99 settle = %v, want at most 460us", total, p99)
		}
		if stats := w.Stats(); stats.Tickets != total || stats.Admitted != int64(total) {
			t.Fatalf("%d tickets: Stats = %+v, want every ticket counted", total, stats)
		}
	}
}
