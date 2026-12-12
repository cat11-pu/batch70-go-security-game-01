package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-infra-health-probe-window"
)

// Renewal and freeze scenarios: a deadline moves inside the policy window and
// a frozen window keeps the current verdict.
func TestRenewTicketExtendsJudgementWindow(t *testing.T) {
	w := impl.NewHealthProbeWindow(probePolicy())
	ticket := openJudgementTicket(t, w, "edge-09", 3, 60)
	renewed, err := w.RenewTicket(ticket.TicketID, 120)
	if err != nil {
		t.Fatalf("RenewTicket: %v", err)
	}
	if renewed.Deadline != 120 || renewed.TicketID != ticket.TicketID {
		t.Fatalf("RenewTicket = %+v, want the deadline moved to 120", renewed)
	}
	if _, err := w.RenewTicket(ticket.TicketID, 601); !errors.Is(err, impl.ErrHoldRange) {
		t.Fatalf("renewal past the policy window = %v, want ErrHoldRange", err)
	}
	if _, err := w.RenewTicket("ghost#1", 120); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("renewal of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if _, err := w.Settle(ticket.TicketID, 3, 0); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	usage, err := w.Usage("edge-09")
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	if usage.Observed != 3 || usage.Required != 3 || usage.Streak != 3 {
		t.Fatalf("Usage = %+v, want three judged probes", usage)
	}
	if _, err := w.RenewTicket(ticket.TicketID, 200); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("renewal of a settled ticket = %v, want ErrTicketSettled", err)
	}
}

func TestFreezeThawKeepsCurrentVerdict(t *testing.T) {
	w := impl.NewHealthProbeWindow(probePolicy())
	frozen, err := w.FreezeState("probe-hold")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "probe-hold" || frozen.Generation != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen window at generation one", frozen)
	}
	if _, err := w.Admit("edge-10", 3, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	thawed, err := w.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" {
		t.Fatalf("ThawState = %+v, want a running window", thawed)
	}
	ticket := openJudgementTicket(t, w, "edge-10", 3, 60)
	if ticket.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want generation one", ticket)
	}
	if _, err := w.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := w.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and one admission", stats)
	}
}

// Recovery scenarios: a snapshot resumes on another instance and a malformed
// payload leaves the previous window untouched.
func TestSnapshotRestoreKeepsProbeState(t *testing.T) {
	policy := probePolicy()
	policy.MaxPerTarget = 2
	w := impl.NewHealthProbeWindow(policy)
	first := openJudgementTicket(t, w, "edge-11", 4, 90)
	second := openJudgementTicket(t, w, "edge-12", 4, 120)
	if _, err := w.Settle(first.TicketID, 2, 0); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewHealthProbeWindow(impl.ProbePolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if budget := target.Budget(); budget.Used != 2 || budget.Remaining != 998 || budget.Limit != 1000 {
		t.Fatalf("Budget after restore = %+v, want two probes used", budget)
	}
	if ticket, ok := target.TicketInfo(first.TicketID); !ok || ticket.Observed != 2 || ticket.Settled {
		t.Fatalf("TicketInfo after restore = %+v/%v, want two judged probes and still open", ticket, ok)
	}
	if streak := target.Streak("edge-11"); streak != 2 {
		t.Fatalf("Streak after restore = %d, want 2", streak)
	}
	if _, err := target.Settle(second.TicketID, 3, 0); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 5 || budget.Remaining != 995 {
		t.Fatalf("Budget after restoring settlement = %+v, want five probes used", budget)
	}
}

func TestSnapshotRestoreRejectsBadPayloadAtomically(t *testing.T) {
	w := impl.NewHealthProbeWindow(probePolicy())
	ticket := openJudgementTicket(t, w, "edge-13", 4, 90)
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewHealthProbeWindow(probePolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-probe-window"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 0 || budget.Tickets != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous window", i, budget)
		}
		if restored, ok := target.TicketInfo(ticket.TicketID); !ok || restored.Settled {
			t.Fatalf("TicketInfo after rejected payload %d = %+v/%v, want the open ticket", i, restored, ok)
		}
	}
}

// Concurrency scenarios use different target keys and different tickets; the
// same key is exercised only by sequential admission tests.
func TestConcurrentDistinctTargetsAndTicketsStayIndependent(t *testing.T) {
	w := impl.NewHealthProbeWindow(probePolicy())
	const writers = 8
	views := make([]impl.TicketView, writers)
	admitErrs := make([]error, writers)
	var wg sync.WaitGroup
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			views[n], admitErrs[n] = w.Admit(fmt.Sprintf("tgt-%02d", n), 2, 60)
		}(i)
	}
	wg.Wait()
	for i, err := range admitErrs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	settleErrs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int, ticketID string) {
			defer wg.Done()
			_, settleErrs[n] = w.Settle(ticketID, 2, 0)
		}(i, views[i].TicketID)
	}
	wg.Wait()
	for i, err := range settleErrs {
		if err != nil {
			t.Fatalf("settler %d: Settle: %v", i, err)
		}
	}
	if targets := w.ListTargets(); len(targets) != writers {
		t.Fatalf("ListTargets = %+v, want %d targets", targets, writers)
	}
	if budget := w.Budget(); budget.Used != writers*2 || budget.Remaining != 1000-writers*2 {
		t.Fatalf("Budget = %+v, want %d judged probes", budget, writers*2)
	}
	if stats := w.Stats(); stats.Settled != writers || stats.Promoted != writers {
		t.Fatalf("Stats = %+v, want %d settled windows and promotions", stats, writers)
	}
}

// Wide scale: admission and settlement must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideProbeWindowMeetsMemoryBudget(t *testing.T) {
	const maxCompare = 18
	for _, targets := range []int{30000, 60000} {
		policy := impl.ProbePolicy{
			MaxTargets:   targets,
			MaxTickets:   targets * 2,
			MaxPerTarget: 2,
			ProbeBudget:  targets * 8,
			MaxStreak:    4,
			MaxHold:      1 << 30,
			MaxCompares:  maxCompare,
		}
		w := impl.NewHealthProbeWindow(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < targets; i++ {
			targetID := fmt.Sprintf("tgt-%07d", i)
			group, err := w.AdmitBatch(targetID, 2, 4, 1000)
			if err != nil {
				t.Fatalf("%d targets: AdmitBatch(%q): %v", targets, targetID, err)
			}
			if len(group) != 2 {
				t.Fatalf("%d targets: AdmitBatch(%q) returned %d tickets, want 2", targets, targetID, len(group))
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 48<<20 {
			t.Fatalf("%d targets use %d bytes, want at most 48 MiB", targets, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			ticketID := fmt.Sprintf("tgt-%07d#1", i%targets)
			start := time.Now()
			view, err := w.Settle(ticketID, 1, 0)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d targets: Settle(%q): %v", targets, ticketID, err)
			}
			if view.Compared <= 0 || view.Compared > maxCompare {
				t.Fatalf("%d targets: Settle compared %d records, want 1..%d", targets, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 280*time.Microsecond {
			t.Fatalf("%d targets p99 settle = %v, want at most 280us", targets, p99)
		}
		if info := w.WindowInfo(); info.Targets != targets || info.Tickets != targets*2 {
			t.Fatalf("%d targets: WindowInfo = %+v, want every window counted", targets, info)
		}
		if stats := w.Stats(); stats.Tickets != targets*2 || stats.Admitted != int64(targets*2) {
			t.Fatalf("%d targets: Stats = %+v, want every ticket counted", targets, stats)
		}
	}
}
