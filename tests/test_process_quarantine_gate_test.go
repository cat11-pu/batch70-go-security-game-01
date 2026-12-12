package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-security-process-quarantine-gate"
)

func quarantinePolicy() impl.QuarantinePolicy {
	return impl.QuarantinePolicy{
		MaxProcesses:     8,
		MaxTickets:       16,
		MaxPerProcess:    1,
		QuarantineBudget: 900,
		MaxSeverity:      8,
		MaxObservation:   720,
		MaxCompares:      48,
	}
}

func quarantineProcess(t *testing.T, g *impl.QuarantineGate, processID, reason string, severity, allowance, watchUntil int) impl.TicketView {
	t.Helper()
	view, err := g.Admit(processID, reason, severity, allowance, watchUntil)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d,%d): %v", processID, reason, severity, allowance, watchUntil, err)
	}
	return view
}

// Policy and admission scenarios: bounds replace as a unit, one process key
// carries one live quarantine ticket, and grouped admission respects the
// process ceiling.
func TestApplyPolicyReplacesQuarantineBounds(t *testing.T) {
	g := impl.NewQuarantineGate(quarantinePolicy())
	next := impl.QuarantinePolicy{
		MaxProcesses:     16,
		MaxTickets:       32,
		MaxPerProcess:    2,
		QuarantineBudget: 1500,
		MaxSeverity:      10,
		MaxObservation:   960,
		MaxCompares:      128,
	}
	if err := g.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := g.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	g := impl.NewQuarantineGate(quarantinePolicy())
	bad := []impl.QuarantinePolicy{
		{MaxProcesses: 0, MaxTickets: 16, MaxPerProcess: 1, QuarantineBudget: 900, MaxSeverity: 8, MaxObservation: 720, MaxCompares: 48},
		{MaxProcesses: 8, MaxTickets: 0, MaxPerProcess: 1, QuarantineBudget: 900, MaxSeverity: 8, MaxObservation: 720, MaxCompares: 48},
		{MaxProcesses: 8, MaxTickets: 16, MaxPerProcess: 0, QuarantineBudget: 900, MaxSeverity: 8, MaxObservation: 720, MaxCompares: 48},
		{MaxProcesses: 8, MaxTickets: 16, MaxPerProcess: 1, QuarantineBudget: 0, MaxSeverity: 8, MaxObservation: 720, MaxCompares: 48},
		{MaxProcesses: 8, MaxTickets: 16, MaxPerProcess: 1, QuarantineBudget: 900, MaxSeverity: 8, MaxObservation: 720, MaxCompares: 0},
	}
	for i, policy := range bad {
		if err := g.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := g.Policy(); got != quarantinePolicy() {
		t.Fatalf("Policy = %+v, want the original bounds after every rejection", got)
	}
}

func TestAdmitQuarantinesProcess(t *testing.T) {
	g := impl.NewQuarantineGate(quarantinePolicy())
	ticket := quarantineProcess(t, g, "crawler", "port-scan", 5, 70, 240)
	if ticket.TicketID == "" || ticket.ProcessID != "crawler" || ticket.Reason != "port-scan" {
		t.Fatalf("Admit = %+v, want a ticket tied to the process and the behaviour reason", ticket)
	}
	if ticket.Severity != 5 || ticket.Allowance != 70 || ticket.Generation != 1 || ticket.Settled {
		t.Fatalf("Admit = %+v, want a live quarantine at generation one", ticket)
	}
	if ticket.Consumed != 0 || ticket.WatchUntil != 240 {
		t.Fatalf("Admit = %+v, want a fresh ticket with the requested watch end", ticket)
	}
	process, ok := g.ProcessInfo("crawler")
	if !ok || process.Tickets != 1 || process.Severity != 5 || process.Generation != 1 {
		t.Fatalf("ProcessInfo = %+v/%v, want one live quarantine at generation one", process, ok)
	}
	budget := g.Budget()
	if budget.Limit != 900 || budget.Used != 0 || budget.Remaining != 900 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the untouched quarantine budget", budget)
	}
	if stats := g.Stats(); stats.Admitted != 1 || stats.Processes != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats = %+v, want one admitted quarantine", stats)
	}
	if pending := g.Pending(); pending != 1 {
		t.Fatalf("Pending() = %d, want one unsettled quarantine", pending)
	}
}

func TestAdmitRejectsDuplicateProcessAndRanges(t *testing.T) {
	g := impl.NewQuarantineGate(quarantinePolicy())
	quarantineProcess(t, g, "miner", "cpu-spike", 3, 50, 180)
	if _, err := g.Admit("miner", "cpu-spike", 3, 25, 180); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("second quarantine on the same process = %v, want ErrTicketCap", err)
	}
	if _, err := g.Admit("backup", "write-burst", 99, 25, 180); !errors.Is(err, impl.ErrSeverityRange) {
		t.Fatalf("severity over the policy range = %v, want ErrSeverityRange", err)
	}
	if _, err := g.Admit("backup", "write-burst", 3, 0, 180); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero quota = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Admit("backup", "write-burst", 3, 25, 721); !errors.Is(err, impl.ErrObservationRange) {
		t.Fatalf("watch end past the policy bound = %v, want ErrObservationRange", err)
	}
	if _, err := g.Admit("", "write-burst", 3, 25, 180); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty process identifier = %v, want ErrInvalidArgument", err)
	}
	if process, ok := g.ProcessInfo("backup"); ok || process.Tickets != 0 {
		t.Fatalf("ProcessInfo after rejected admissions = %+v/%v, want no process", process, ok)
	}
	if stats := g.Stats(); stats.Rejected != 5 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want five rejections and one admission", stats)
	}
}

func TestAdmitBatchHonoursPerProcessCeiling(t *testing.T) {
	policy := quarantinePolicy()
	policy.MaxProcesses = 4
	policy.MaxTickets = 8
	policy.MaxPerProcess = 3
	g := impl.NewQuarantineGate(policy)
	group, err := g.AdmitBatch("sweeper", "fork-storm", 3, 2, 40, 300)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if len(group) != 3 {
		t.Fatalf("AdmitBatch returned %d tickets, want 3", len(group))
	}
	for i, ticket := range group {
		if ticket.ProcessID != "sweeper" || ticket.Reason != "fork-storm" || ticket.Allowance != 40 || ticket.Settled {
			t.Fatalf("AdmitBatch ticket %d = %+v, want a live quarantine ticket", i, ticket)
		}
	}
	if _, err := g.AdmitBatch("sweeper", "fork-storm", 2, 2, 40, 300); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("batch over the process ceiling = %v, want ErrTicketCap", err)
	}
	if _, err := g.AdmitBatch("sweeper", "fork-storm", 0, 2, 40, 300); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty batch = %v, want ErrInvalidArgument", err)
	}
	if process, ok := g.ProcessInfo("sweeper"); !ok || process.Tickets != 3 {
		t.Fatalf("ProcessInfo = %+v/%v, want three live tickets", process, ok)
	}
}

func TestObserveExtendsWatchWindow(t *testing.T) {
	g := impl.NewQuarantineGate(quarantinePolicy())
	ticket := quarantineProcess(t, g, "proxy", "tls-mismatch", 2, 35, 200)
	observed, err := g.Observe(ticket.TicketID, 480)
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if observed.TicketID != ticket.TicketID || observed.WatchUntil != 480 || !observed.Extended {
		t.Fatalf("Observe = %+v, want the watch window moved to 480", observed)
	}
	if _, err := g.Observe(ticket.TicketID, 721); !errors.Is(err, impl.ErrObservationRange) {
		t.Fatalf("observation past the policy bound = %v, want ErrObservationRange", err)
	}
	if _, err := g.Observe(ticket.TicketID, 150); !errors.Is(err, impl.ErrObservationRange) {
		t.Fatalf("observation backwards = %v, want ErrObservationRange", err)
	}
	if _, err := g.Observe("ghost#1", 300); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("observation of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if info, ok := g.TicketInfo(ticket.TicketID); !ok || info.WatchUntil != 480 {
		t.Fatalf("TicketInfo = %+v/%v, want the extended watch end", info, ok)
	}
	if stats := g.Stats(); stats.Observed != 1 {
		t.Fatalf("Stats = %+v, want one observation", stats)
	}
}

// Settlement scenarios: partial settlement accumulates, batch settlement
// charges every ticket once, and replays or overdrafts leave the budget alone.
func TestSettleReleasesSharedQuarantineBudget(t *testing.T) {
	g := impl.NewQuarantineGate(quarantinePolicy())
	ticket := quarantineProcess(t, g, "scanner", "syn-flood", 3, 60, 240)
	first, err := g.Settle(ticket.TicketID, 20)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Consumed != 20 || first.Remaining != 40 || first.Ticket.Settled {
		t.Fatalf("Settle = %+v, want twenty consumed and forty left", first)
	}
	if first.Compared < 0 || first.Compared > 48 {
		t.Fatalf("Settle compared %d records, want 0..48", first.Compared)
	}
	if budget := g.Budget(); budget.Used != 20 || budget.Remaining != 880 {
		t.Fatalf("Budget = %+v, want twenty used", budget)
	}
	second, err := g.Settle(ticket.TicketID, 40)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || !second.Ticket.Settled {
		t.Fatalf("second Settle = %+v, want the ticket settled", second)
	}
	if budget := g.Budget(); budget.Used != 60 || budget.Remaining != 840 {
		t.Fatalf("Budget = %+v, want sixty used", budget)
	}
	if pending := g.Pending(); pending != 0 {
		t.Fatalf("Pending() = %d, want no unsettled quarantine", pending)
	}
	if stats := g.Stats(); stats.Settled != 1 || stats.Compared <= 0 {
		t.Fatalf("Stats = %+v, want one settled ticket and non-zero comparisons", stats)
	}
}

func TestSettleRejectsOverdraftAndReplay(t *testing.T) {
	g := impl.NewQuarantineGate(quarantinePolicy())
	ticket := quarantineProcess(t, g, "relay", "credential-mismatch", 2, 45, 180)
	if _, err := g.Settle(ticket.TicketID, 46); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the ticket quota = %v, want ErrOverdraft", err)
	}
	if _, err := g.Settle("ghost#1", 5); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("settlement of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if _, err := g.Settle(ticket.TicketID, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero settlement = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Settle(ticket.TicketID, 45); err != nil {
		t.Fatalf("full settlement: %v", err)
	}
	if _, err := g.Settle(ticket.TicketID, 5); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("replayed settlement = %v, want ErrTicketSettled", err)
	}
	if budget := g.Budget(); budget.Used != 45 || budget.Remaining != 855 {
		t.Fatalf("Budget = %+v, want forty-five used after rejected retries", budget)
	}
}

func TestSettleBatchChargesEveryTicket(t *testing.T) {
	policy := quarantinePolicy()
	policy.MaxPerProcess = 3
	g := impl.NewQuarantineGate(policy)
	if _, err := g.AdmitBatch("farm", "outbound-burst", 3, 2, 30, 240); err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	settled, err := g.SettleBatch("farm", 10)
	if err != nil {
		t.Fatalf("SettleBatch: %v", err)
	}
	if len(settled) != 3 {
		t.Fatalf("SettleBatch returned %d settlements, want 3", len(settled))
	}
	if budget := g.Budget(); budget.Used != 30 || budget.Remaining != 870 {
		t.Fatalf("Budget after batch = %+v, want thirty used", budget)
	}
	if _, err := g.SettleBatch("ghost", 10); !errors.Is(err, impl.ErrProcessMissing) {
		t.Fatalf("batch settlement of an unknown process = %v, want ErrProcessMissing", err)
	}
}

// Expiry and generation scenarios: the watch end releases quarantine, a
// rotation drops the previous generation, and the frozen gate holds still.
func TestExpireReleasesQuarantineAtWatchEnd(t *testing.T) {
	g := impl.NewQuarantineGate(quarantinePolicy())
	short := quarantineProcess(t, g, "short", "beacon", 1, 20, 60)
	long := quarantineProcess(t, g, "long", "beacon", 1, 55, 120)
	view, err := g.Expire(90)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if view.Now != 90 || view.Tickets != 1 || view.Processes != 1 || view.Released != 20 {
		t.Fatalf("Expire = %+v, want one quarantine and twenty quota released", view)
	}
	if _, ok := g.TicketInfo(short.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the expired quarantine", short.TicketID)
	}
	if _, ok := g.TicketInfo(long.TicketID); !ok {
		t.Fatalf("TicketInfo(%q) lost a quarantine inside its watch window", long.TicketID)
	}
	if budget := g.Budget(); budget.Used != 0 || budget.Remaining != 900 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the released quota back", budget)
	}
	if processes := g.ListProcesses(); len(processes) != 1 || processes[0].ProcessID != "long" {
		t.Fatalf("ListProcesses = %+v, want the process with a live quarantine", processes)
	}
	if stats := g.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired quarantine", stats)
	}
}

func TestRotateDropsPreviousGeneration(t *testing.T) {
	g := impl.NewQuarantineGate(quarantinePolicy())
	ticket := quarantineProcess(t, g, "rootkit", "kernel-write", 6, 65, 300)
	view, err := g.Rotate(300)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if view.Generation != 2 || view.Released != 1 || view.Budget != 900 {
		t.Fatalf("Rotate = %+v, want generation two and one released quarantine", view)
	}
	if g.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", g.Generation())
	}
	if _, err := g.Settle(ticket.TicketID, 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-generation quarantine = %v, want ErrStaleGeneration", err)
	}
	if budget := g.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 900 {
		t.Fatalf("Budget = %+v, want a clean generation two budget", budget)
	}
	fresh := quarantineProcess(t, g, "rootkit", "kernel-write", 4, 30, 200)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
}

func TestFreezeThawStopsAdmissionAndSettlement(t *testing.T) {
	g := impl.NewQuarantineGate(quarantinePolicy())
	held := quarantineProcess(t, g, "held", "lateral-move", 4, 50, 240)
	frozen, err := g.FreezeState("shift-handover")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "shift-handover" || frozen.Generation != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen gate at generation one", frozen)
	}
	if !g.Frozen() {
		t.Fatal("Frozen() = false on a frozen gate")
	}
	if _, err := g.Admit("fresh", "beacon", 3, 30, 180); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.Settle(held.TicketID, 10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("settlement on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.Expire(400); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("expiry on a frozen gate = %v, want ErrFrozen", err)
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
	if info, ok := g.TicketInfo(held.TicketID); !ok || info.WatchUntil != 240 {
		t.Fatalf("TicketInfo after thaw = %+v/%v, want the quarantine kept with its watch end", info, ok)
	}
	if _, err := g.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := g.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and one admission", stats)
	}
}

// Recovery scenarios: a snapshot resumes on another instance and a malformed
// payload leaves the previous gate untouched.
func TestSnapshotRestoreKeepsQuarantineState(t *testing.T) {
	policy := quarantinePolicy()
	policy.MaxPerProcess = 2
	g := impl.NewQuarantineGate(policy)
	first := quarantineProcess(t, g, "alpha", "dns-tunnel", 4, 80, 240)
	second := quarantineProcess(t, g, "beta", "dns-tunnel", 2, 50, 300)
	if _, err := g.Settle(first.TicketID, 30); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewQuarantineGate(impl.QuarantinePolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if budget := target.Budget(); budget.Used != 30 || budget.Remaining != 870 || budget.Limit != 900 {
		t.Fatalf("Budget after restore = %+v, want thirty used", budget)
	}
	if ticket, ok := target.TicketInfo(first.TicketID); !ok || ticket.Consumed != 30 || ticket.Settled {
		t.Fatalf("TicketInfo after restore = %+v/%v, want thirty consumed and still live", ticket, ok)
	}
	if _, err := target.Settle(second.TicketID, 50); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 80 || budget.Remaining != 820 {
		t.Fatalf("Budget after restoring settlement = %+v, want eighty used", budget)
	}
}

func TestSnapshotRestoreRejectsBadPayloadAtomically(t *testing.T) {
	g := impl.NewQuarantineGate(quarantinePolicy())
	ticket := quarantineProcess(t, g, "alpha", "dns-tunnel", 4, 80, 240)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewQuarantineGate(quarantinePolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-quarantine-gate"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 0 || budget.Tickets != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous gate", i, budget)
		}
		if restored, ok := target.TicketInfo(ticket.TicketID); !ok || restored.Settled {
			t.Fatalf("TicketInfo after rejected payload %d = %+v/%v, want the live quarantine", i, restored, ok)
		}
	}
}

// Concurrency scenarios use different process keys; the same key is exercised
// only by sequential admission tests.
func TestConcurrentDistinctProcessesQuarantineIndependently(t *testing.T) {
	g := impl.NewQuarantineGate(quarantinePolicy())
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = g.Admit(fmt.Sprintf("process-%02d", n), "beacon", 2, 10, 240)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if processes := g.ListProcesses(); len(processes) != writers {
		t.Fatalf("ListProcesses = %+v, want %d processes", processes, writers)
	}
	if budget := g.Budget(); budget.Tickets != writers || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want %d live quarantines and no settlement", budget, writers)
	}
}

// Wide scale: quarantine admission and settlement must stay inside the p99,
// memory and comparison budgets at both target sizes.
func TestWideQuarantineGateMeetsMemoryBudget(t *testing.T) {
	const maxCompare = 18
	for _, total := range []int{50000, 100000} {
		policy := impl.QuarantinePolicy{
			MaxProcesses:     total,
			MaxTickets:       total,
			MaxPerProcess:    1,
			QuarantineBudget: total * 4,
			MaxSeverity:      10,
			MaxObservation:   1 << 30,
			MaxCompares:      maxCompare,
		}
		g := impl.NewQuarantineGate(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			processID := fmt.Sprintf("process-%07d", i)
			if _, err := g.Admit(processID, "beacon", i%10, 2, 2000); err != nil {
				t.Fatalf("%d tickets: Admit(%q): %v", total, processID, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 56<<20 {
			t.Fatalf("%d tickets use %d bytes, want at most 56 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			ticketID := fmt.Sprintf("process-%07d#1", i%total)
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
		if p99 > 280*time.Microsecond {
			t.Fatalf("%d tickets p99 settle = %v, want at most 280us", total, p99)
		}
		if stats := g.Stats(); stats.Tickets != total || stats.Admitted != int64(total) {
			t.Fatalf("%d tickets: Stats = %+v, want every quarantine counted", total, stats)
		}
	}
}
