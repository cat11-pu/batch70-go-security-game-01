package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-infra-archive-restore-gate"
)

// Expiry and rotation scenarios: deadlines cancel tickets, a rotation drops the
// previous generation, and a frozen task holds its parts in place.
func TestExpireCancelsTicketsAtDeadline(t *testing.T) {
	g := impl.NewArchiveRestoreGate(restorePolicy())
	short := admitRestore(t, g, "archive-short", 300, 40)
	long := admitRestore(t, g, "archive-long", 200, 90)
	if _, err := g.Pull(short.TicketID, 200); err != nil {
		t.Fatalf("Pull short: %v", err)
	}
	view := g.Expire(60)
	if view.Now != 60 || view.Tasks != 1 || view.Tickets != 1 || view.Released != 100 {
		t.Fatalf("Expire = %+v, want one task and one hundred unused parts released", view)
	}
	if _, ok := g.TicketInfo(short.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the expired ticket", short.TicketID)
	}
	if _, ok := g.TicketInfo(long.TicketID); !ok {
		t.Fatalf("TicketInfo(%q) lost a ticket inside its deadline", long.TicketID)
	}
	if budget := g.Budget(); budget.Reserved != 200 || budget.Used != 200 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the short reservation back", budget)
	}
	if stats := g.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired ticket", stats)
	}
}

func TestRotateDropsPreviousGenerationTickets(t *testing.T) {
	g := impl.NewArchiveRestoreGate(restorePolicy())
	ticket := admitRestore(t, g, "archive-a", 100, 120)
	view := g.Rotate(120)
	if view.Generation != 2 || view.Released != 1 || view.Budget != 16000 {
		t.Fatalf("Rotate = %+v, want generation two and one released ticket", view)
	}
	if g.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", g.Generation())
	}
	if _, err := g.Settle(ticket.TicketID); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-generation ticket = %v, want ErrStaleGeneration", err)
	}
	if tasks := g.ListTasks(); len(tasks) != 0 {
		t.Fatalf("ListTasks = %+v, want no task in generation two", tasks)
	}
	fresh := admitRestore(t, g, "archive-a", 100, 90)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
}

func TestFreezeThawPausesRestore(t *testing.T) {
	g := impl.NewArchiveRestoreGate(restorePolicy())
	ticket := admitRestore(t, g, "archive-a", 200, 120)
	frozen, err := g.FreezeState("archive-a")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.ArchiveID != "archive-a" || frozen.Generation != 1 || frozen.Tickets != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen task at generation one", frozen)
	}
	if _, err := g.Admit("archive-a", 100, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen task = %v, want ErrFrozen", err)
	}
	if _, err := g.Admit("archive-b", 100, 60); err != nil {
		t.Fatalf("admission on an open task: %v", err)
	}
	if _, err := g.Pull(ticket.TicketID, 50); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("pull on a frozen task = %v, want ErrFrozen", err)
	}
	if _, err := g.Settle(ticket.TicketID); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("settlement on a frozen task = %v, want ErrFrozen", err)
	}
	if _, err := g.FreezeState("archive-a"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	if frozenTasks := g.FrozenTasks(); len(frozenTasks) != 1 || frozenTasks[0] != "archive-a" {
		t.Fatalf("FrozenTasks = %+v, want archive-a", frozenTasks)
	}
	thawed, err := g.ThawState("archive-a")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.ArchiveID != "archive-a" {
		t.Fatalf("ThawState = %+v, want a running task", thawed)
	}
	if _, err := g.Pull(ticket.TicketID, 50); err != nil {
		t.Fatalf("pull after thaw: %v", err)
	}
	if _, err := g.ThawState("archive-a"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := g.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 2 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and two admissions", stats)
	}
}

// Recovery scenarios: a snapshot resumes on another instance and a malformed
// payload leaves the previous gate untouched.
func TestSnapshotRestoreKeepsRestoreState(t *testing.T) {
	g := impl.NewArchiveRestoreGate(restorePolicy())
	first := admitRestore(t, g, "archive-a", 300, 120)
	admitRestore(t, g, "archive-b", 200, 120)
	if _, err := g.Pull(first.TicketID, 120); err != nil {
		t.Fatalf("Pull: %v", err)
	}
	payload, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(payload) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	target := impl.NewArchiveRestoreGate(impl.RestorePolicy{})
	if err := target.Restore(payload); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 {
		t.Fatalf("restored generation = %d, want 1", target.Generation())
	}
	if budget := target.Budget(); budget.Reserved != 380 || budget.Used != 120 || budget.Remaining != 15500 {
		t.Fatalf("Budget after restore = %+v, want one hundred twenty used", budget)
	}
	if task, ok := target.TaskInfo("archive-a"); !ok || task.Pulled != 120 || task.Parts != 300 {
		t.Fatalf("TaskInfo after restore = %+v/%v, want 120 pulled", task, ok)
	}
	if _, err := target.Pull(first.TicketID, 180); err != nil {
		t.Fatalf("Pull after restore: %v", err)
	}
	if _, err := target.Settle(first.TicketID); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Reserved != 200 || budget.Used != 300 {
		t.Fatalf("Budget after settling = %+v, want three hundred used", budget)
	}
}

func TestSnapshotRestoreRejectsBadPayloadAtomically(t *testing.T) {
	g := impl.NewArchiveRestoreGate(restorePolicy())
	ticket := admitRestore(t, g, "archive-a", 100, 90)
	payload, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewArchiveRestoreGate(restorePolicy())
	if err := target.Restore(payload); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, bad := range [][]byte{nil, {}, []byte("not-a-restore-gate"), []byte("{")} {
		if err := target.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Tickets != 1 || budget.Reserved != 100 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous gate", i, budget)
		}
		if restored, ok := target.TicketInfo(ticket.TicketID); !ok || restored.Settled {
			t.Fatalf("TicketInfo after rejected payload %d = %+v/%v, want the live ticket", i, restored, ok)
		}
	}
}

// Concurrency scenarios use different archive keys and different tickets; the
// same key is exercised only by sequential admission tests.
func TestConcurrentDistinctArchivesPullIndependently(t *testing.T) {
	g := impl.NewArchiveRestoreGate(restorePolicy())
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = g.Admit(fmt.Sprintf("archive-%02d", n), 100, 60)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if tasks := g.ListTasks(); len(tasks) != writers {
		t.Fatalf("ListTasks = %d tasks, want %d", len(tasks), writers)
	}
	if budget := g.Budget(); budget.Tickets != writers || budget.Reserved != writers*100 {
		t.Fatalf("Budget = %+v, want %d reserved tickets", budget, writers)
	}
}

func TestConcurrentDistinctTicketsSettleOnce(t *testing.T) {
	policy := restorePolicy()
	policy.MaxTasks = 8
	policy.MaxTickets = 8
	policy.MaxPerTask = 8
	g := impl.NewArchiveRestoreGate(policy)
	group, err := g.AdmitBatch("archive-salvo", 8, 100, 120)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	for i, ticket := range group {
		if _, err := g.Pull(ticket.TicketID, 100); err != nil {
			t.Fatalf("Pull ticket %d: %v", i, err)
		}
	}
	var wg sync.WaitGroup
	errs := make([]error, len(group))
	for i, ticket := range group {
		wg.Add(1)
		go func(n int, ticketID string) {
			defer wg.Done()
			_, errs[n] = g.Settle(ticketID)
		}(i, ticket.TicketID)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("settler %d: Settle: %v", i, err)
		}
	}
	if budget := g.Budget(); budget.Used != 800 || budget.Remaining != 15200 {
		t.Fatalf("Budget = %+v, want eight hundred used", budget)
	}
	if stats := g.Stats(); stats.Settled != 8 {
		t.Fatalf("Stats = %+v, want eight settled tickets", stats)
	}
}

// Wide scale: admission and pull must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideRestoreGateMeetsLatencyAndMemoryBudget(t *testing.T) {
	const maxCompare = 48
	const probes = 2000
	for _, total := range []int{50000, 100000} {
		policy := impl.RestorePolicy{
			MaxTasks:      total,
			MaxTickets:    total,
			MaxPerTask:    1,
			MaxParts:      100,
			MaxBytes:      1 << 20,
			RestoreBudget: total * 100,
			MaxCompares:   maxCompare,
		}
		g := impl.NewArchiveRestoreGate(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		admissions := make([]time.Duration, 0, total)
		for i := 0; i < total; i++ {
			start := time.Now()
			if _, err := g.Admit(fmt.Sprintf("archive-%07d", i), 100, 1000); err != nil {
				t.Fatalf("%d tickets: Admit: %v", total, err)
			}
			admissions = append(admissions, time.Since(start))
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 72<<20 {
			t.Fatalf("%d tickets use %d bytes, want at most 72 MiB", total, used)
		}
		sort.Slice(admissions, func(i, j int) bool { return admissions[i] < admissions[j] })
		if p99 := admissions[len(admissions)*99/100-1]; p99 > 280*time.Microsecond {
			t.Fatalf("%d tickets admit p99 = %v, want at most 280us", total, p99)
		}

		pulls := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			start := time.Now()
			view, err := g.Pull(fmt.Sprintf("archive-%07d#1", i), 100)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d tickets: Pull(%d): %v", total, i, err)
			}
			if view.Compared <= 0 || view.Compared > maxCompare {
				t.Fatalf("%d tickets: Pull compared %d records, want 1..%d", total, view.Compared, maxCompare)
			}
			pulls = append(pulls, elapsed)
		}
		sort.Slice(pulls, func(i, j int) bool { return pulls[i] < pulls[j] })
		if p99 := pulls[len(pulls)*99/100-1]; p99 > 280*time.Microsecond {
			t.Fatalf("%d tickets pull p99 = %v, want at most 280us", total, p99)
		}
		if stats := g.Stats(); stats.Tickets != total || stats.Admitted != int64(total) {
			t.Fatalf("%d tickets: Stats = %+v, want every ticket counted", total, stats)
		}
	}
}
