package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-game-camera-shake-gate"
)

// Recovery scenarios: a frozen gate keeps its window and a snapshot resumes on
// another instance.
func TestFreezeThawBlocksThenResumesAdmission(t *testing.T) {
	g := impl.NewCameraShakeGate(gatePolicy())
	frozen, err := g.FreezeState("boss-cutscene")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "boss-cutscene" || frozen.Generation != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen gate at generation one", frozen)
	}
	if _, err := g.Admit("blast", 3, 40, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.Settle("blast#1", 10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("settlement on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	thawed, err := g.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" {
		t.Fatalf("ThawState = %+v, want a running gate", thawed)
	}
	ticket := admitShake(t, g, "blast", 3, 40, 60)
	if ticket.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want generation one", ticket)
	}
	if _, err := g.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := g.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and one admission", stats)
	}
}

func TestSnapshotRestoreKeepsGenerationAndBudget(t *testing.T) {
	policy := gatePolicy()
	policy.MaxPerSource = 2
	g := impl.NewCameraShakeGate(policy)
	first := admitShake(t, g, "blast", 4, 100, 90)
	second := admitShake(t, g, "rumble", 2, 60, 120)
	if _, err := g.Settle(first.TicketID, 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewCameraShakeGate(impl.ShakePolicy{})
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
	for i, payload := range [][]byte{nil, {}, []byte("not-a-shake-gate"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 100 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous state", i, budget)
		}
		if ticket, ok := target.TicketInfo(second.TicketID); !ok || !ticket.Settled {
			t.Fatalf("TicketInfo after rejected payload %d = %+v/%v, want the settled ticket", i, ticket, ok)
		}
	}
}

// Concurrency scenarios use different sources and different tickets; the same
// source is exercised only by sequential admission tests.
func TestConcurrentDistinctSourcesAdmitIndependently(t *testing.T) {
	g := impl.NewCameraShakeGate(gatePolicy())
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = g.Admit(fmt.Sprintf("src-%02d", n), 2, 10, 60)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if sources := g.ListSources(); len(sources) != writers {
		t.Fatalf("ListSources = %+v, want %d sources", sources, writers)
	}
	if budget := g.Budget(); budget.Tickets != writers || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want %d live tickets and no settlement", budget, writers)
	}
}

func TestConcurrentDistinctTicketsSettleOnlyOnce(t *testing.T) {
	policy := gatePolicy()
	policy.MaxPerSource = 8
	policy.MaxTickets = 8
	g := impl.NewCameraShakeGate(policy)
	group, err := g.AdmitGroup("salvo", 8, 3, 10, 90)
	if err != nil {
		t.Fatalf("AdmitGroup: %v", err)
	}
	var wg sync.WaitGroup
	errs := make([]error, len(group))
	for i, ticket := range group {
		wg.Add(1)
		go func(n int, ticketID string) {
			defer wg.Done()
			_, errs[n] = g.Settle(ticketID, 10)
		}(i, ticket.TicketID)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("settler %d: Settle: %v", i, err)
		}
	}
	if budget := g.Budget(); budget.Used != 80 || budget.Remaining != 920 {
		t.Fatalf("Budget = %+v, want eighty used", budget)
	}
	if live := g.LiveTickets(); len(live) != 0 {
		t.Fatalf("LiveTickets = %+v, want every distinct ticket settled", live)
	}
	if stats := g.Stats(); stats.Settled != 8 {
		t.Fatalf("Stats = %+v, want eight settled tickets", stats)
	}
}

// Wide scale: admission and settlement must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideGateMeetsMemoryLatencyAndCompareBudget(t *testing.T) {
	const maxCompare = 64
	for _, total := range []int{60000, 120000} {
		policy := impl.ShakePolicy{
			MaxSources:     total,
			MaxTickets:     total,
			MaxPerSource:   1,
			StrengthBudget: total * 4,
			MaxPriority:    10,
			MaxDeadline:    1 << 30,
			MaxCompares:    maxCompare,
		}
		g := impl.NewCameraShakeGate(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			sourceID := fmt.Sprintf("source-%07d", i)
			if _, err := g.Admit(sourceID, i%10, 2, 1000); err != nil {
				t.Fatalf("%d tickets: Admit(%q): %v", total, sourceID, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 96<<20 {
			t.Fatalf("%d tickets use %d bytes, want at most 96 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			ticketID := fmt.Sprintf("source-%07d#1", i%total)
			start := time.Now()
			view, err := g.Settle(ticketID, 1)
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
		if p99 > 900*time.Microsecond {
			t.Fatalf("%d tickets p99 settle = %v, want at most 900us", total, p99)
		}
		if stats := g.Stats(); stats.Tickets != total || stats.Admitted != int64(total) {
			t.Fatalf("%d tickets: Stats = %+v, want every ticket counted", total, stats)
		}
	}
}
