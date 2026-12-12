package task

import (
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-security-rate-anomaly-gate"
)

// Concurrency scenarios use distinct flow keys and distinct tickets; the same
// flow is exercised only by the sequential admission tests.
func TestConcurrentDistinctFlowsAdmitAndSettle(t *testing.T) {
	policy := ratePolicy()
	policy.MaxFlows = 8
	policy.MaxTickets = 8
	policy.MaxPerFlow = 1
	g := impl.NewRateAnomalyGate(policy)
	const workers = 8
	tickets := make([]impl.TicketView, workers)
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			tickets[n], errs[n] = g.Admit(fmt.Sprintf("flow-%02d", n), 20, 10, 60)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if flows := g.ListFlows(); len(flows) != workers {
		t.Fatalf("ListFlows = %+v, want %d flows", flows, workers)
	}
	if budget := g.Budget(); budget.Tickets != workers || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want %d live tickets and no settlement", budget, workers)
	}

	var settleWG sync.WaitGroup
	settleErrs := make([]error, workers)
	for i, ticket := range tickets {
		settleWG.Add(1)
		go func(n int, ticketID string) {
			defer settleWG.Done()
			_, settleErrs[n] = g.Settle(ticketID, 10)
		}(i, ticket.TicketID)
	}
	settleWG.Wait()
	for i, err := range settleErrs {
		if err != nil {
			t.Fatalf("settler %d: Settle: %v", i, err)
		}
	}
	if budget := g.Budget(); budget.Used != 80 || budget.Remaining != 920 {
		t.Fatalf("Budget = %+v, want eighty used", budget)
	}
	if stats := g.Stats(); stats.Settled != 8 || stats.Admitted != 8 {
		t.Fatalf("Stats = %+v, want eight admissions and eight settlements", stats)
	}
}

// Wide scale: admission and settlement must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideRateAnomalyGateMeetsMemoryBudget(t *testing.T) {
	const maxCompare = 32
	for _, total := range []int{30000, 60000} {
		policy := impl.RateAnomalyPolicy{
			MaxFlows:       total,
			MaxTickets:     total,
			MaxPerFlow:     1,
			ThrottleBudget: total * 4,
			MaxRate:        10,
			MaxBurst:       8,
			MaxDeadline:    1 << 30,
			MaxCompares:    maxCompare,
		}
		g := impl.NewRateAnomalyGate(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			flowID := fmt.Sprintf("flow-%07d", i)
			if _, err := g.Admit(flowID, i%10+1, 2, 1000); err != nil {
				t.Fatalf("%d flows: Admit(%q): %v", total, flowID, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 72<<20 {
			t.Fatalf("%d flows use %d bytes, want at most 72 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			ticketID := fmt.Sprintf("flow-%07d#1", i%total)
			start := time.Now()
			view, err := g.Settle(ticketID, 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d flows: Settle(%q): %v", total, ticketID, err)
			}
			if view.Compared < 1 || view.Compared > maxCompare {
				t.Fatalf("%d flows: Settle compared %d records, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 400*time.Microsecond {
			t.Fatalf("%d flows p99 settle = %v, want at most 400us", total, p99)
		}
		if stats := g.Stats(); stats.Tickets != total || stats.Admitted != int64(total) {
			t.Fatalf("%d flows: Stats = %+v, want every ticket counted", total, stats)
		}
	}
}
