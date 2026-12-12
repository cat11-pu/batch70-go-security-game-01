package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-infra-replica-catchup-window"
)

func catchupPolicy() impl.CatchupPolicy {
	return impl.CatchupPolicy{
		MaxReplicas:   8,
		MaxWindows:    8,
		MaxPerReplica: 2,
		MaxLag:        4000,
		BatchLimit:    8,
		CatchupBudget: 20000,
		MaxCompares:   40,
	}
}

func admitCatchup(t *testing.T, w *impl.ReplicaCatchupWindow, replicaID string, from, to, batches, deadline int) impl.CatchupTicket {
	t.Helper()
	ticket, err := w.Admit(replicaID, from, to, batches, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%d,%d,%d,%d): %v", replicaID, from, to, batches, deadline, err)
	}
	return ticket
}

// Admission scenarios: a catchup ticket reserves its lag from the shared
// budget, repeated replica keys are rejected, and grouped admission respects
// the per-replica ceiling.
func TestApplyPolicyReplacesCatchupBounds(t *testing.T) {
	w := impl.NewReplicaCatchupWindow(catchupPolicy())
	next := impl.CatchupPolicy{
		MaxReplicas:   12,
		MaxWindows:    12,
		MaxPerReplica: 3,
		MaxLag:        6000,
		BatchLimit:    10,
		CatchupBudget: 30000,
		MaxCompares:   56,
	}
	if err := w.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := w.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	w := impl.NewReplicaCatchupWindow(catchupPolicy())
	cases := []impl.CatchupPolicy{
		{MaxReplicas: 0, MaxWindows: 8, MaxPerReplica: 2, MaxLag: 4000, BatchLimit: 8, CatchupBudget: 20000, MaxCompares: 40},
		{MaxReplicas: 8, MaxWindows: 0, MaxPerReplica: 2, MaxLag: 4000, BatchLimit: 8, CatchupBudget: 20000, MaxCompares: 40},
		{MaxReplicas: 8, MaxWindows: 8, MaxPerReplica: 0, MaxLag: 4000, BatchLimit: 8, CatchupBudget: 20000, MaxCompares: 40},
		{MaxReplicas: 8, MaxWindows: 8, MaxPerReplica: 2, MaxLag: 0, BatchLimit: 8, CatchupBudget: 20000, MaxCompares: 40},
		{MaxReplicas: 8, MaxWindows: 8, MaxPerReplica: 2, MaxLag: 4000, BatchLimit: 0, CatchupBudget: 20000, MaxCompares: 40},
		{MaxReplicas: 8, MaxWindows: 8, MaxPerReplica: 2, MaxLag: 4000, BatchLimit: 8, CatchupBudget: 0, MaxCompares: 40},
		{MaxReplicas: 8, MaxWindows: 8, MaxPerReplica: 2, MaxLag: 4000, BatchLimit: 8, CatchupBudget: 20000, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := w.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := w.Policy(); got != catchupPolicy() {
		t.Fatalf("Policy = %+v, want the original bounds after every rejection", got)
	}
}

func TestAdmitIssuesCatchupTicketWithinLag(t *testing.T) {
	w := impl.NewReplicaCatchupWindow(catchupPolicy())
	ticket := admitCatchup(t, w, "replica-a", 400, 900, 5, 90)
	if ticket.TicketID == "" || ticket.ReplicaID != "replica-a" || ticket.From != 400 || ticket.To != 900 {
		t.Fatalf("Admit = %+v, want a ticket from 400 to 900", ticket)
	}
	if ticket.Batches != 5 || ticket.Pulled != 0 || ticket.Generation != 1 || ticket.Settled {
		t.Fatalf("Admit = %+v, want a live ticket at generation one", ticket)
	}
	view, ok := w.WindowInfo("replica-a")
	if !ok || view.Position != 400 || view.Target != 900 || view.Tickets != 1 || view.Batches != 5 {
		t.Fatalf("WindowInfo = %+v/%v, want one open window at position 400", view, ok)
	}
	if budget := w.Budget(); budget.Limit != 20000 || budget.Reserved != 500 || budget.Used != 0 || budget.Remaining != 19500 {
		t.Fatalf("Budget = %+v, want five hundred reserved", budget)
	}
	if stats := w.Stats(); stats.Admitted != 1 || stats.Replicas != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats = %+v, want one admitted ticket", stats)
	}
}

func TestAdmitRejectsLagOverrunAndBadRanges(t *testing.T) {
	w := impl.NewReplicaCatchupWindow(catchupPolicy())
	admitCatchup(t, w, "replica-a", 100, 500, 3, 60)
	if _, err := w.Admit("replica-a", 500, 900, 3, 60); !errors.Is(err, impl.ErrTicketExists) {
		t.Fatalf("second ticket on the same replica = %v, want ErrTicketExists", err)
	}
	if _, err := w.Admit("replica-b", 900, 400, 3, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("target behind the entry position = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("replica-b", 0, 5000, 3, 60); !errors.Is(err, impl.ErrLagRange) {
		t.Fatalf("lag over the policy window = %v, want ErrLagRange", err)
	}
	if _, err := w.Admit("replica-b", 0, 400, 0, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero batches = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("replica-b", 0, 400, 9, 60); !errors.Is(err, impl.ErrLagRange) {
		t.Fatalf("batches over the batch limit = %v, want ErrLagRange", err)
	}
	if _, err := w.Admit("replica-b", 0, 400, 3, 0); !errors.Is(err, impl.ErrPositionRange) {
		t.Fatalf("deadline at position zero = %v, want ErrPositionRange", err)
	}
	if _, err := w.Admit("", 0, 400, 3, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty replica identifier = %v, want ErrInvalidArgument", err)
	}
	if stats := w.Stats(); stats.Rejected != 6 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want six rejections and one admission", stats)
	}
}

func TestAdmitBatchRespectsPerReplicaCeiling(t *testing.T) {
	policy := catchupPolicy()
	policy.MaxReplicas = 4
	policy.MaxWindows = 4
	policy.MaxPerReplica = 4
	w := impl.NewReplicaCatchupWindow(policy)
	group, err := w.AdmitBatch("replica-bulk", 4, 0, 800, 2, 120)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if len(group) != 4 {
		t.Fatalf("AdmitBatch returned %d tickets, want 4", len(group))
	}
	for i, ticket := range group {
		if ticket.ReplicaID != "replica-bulk" || ticket.Batches != 2 || ticket.Settled {
			t.Fatalf("AdmitBatch ticket %d = %+v, want a live bulk ticket", i, ticket)
		}
	}
	if _, err := w.AdmitBatch("replica-bulk", 1, 0, 800, 2, 120); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("group over the per-replica ceiling = %v, want ErrTicketCap", err)
	}
	if _, err := w.AdmitBatch("replica-bulk", 0, 0, 800, 2, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty group = %v, want ErrInvalidArgument", err)
	}
	if view, ok := w.WindowInfo("replica-bulk"); !ok || view.Tickets != 4 {
		t.Fatalf("WindowInfo = %+v/%v, want four live tickets", view, ok)
	}
}

// Advance and settlement scenarios: the pulled position moves forward inside
// the ticket window, settlement waits for the target, and replays leave the
// reserve alone.
func TestAdvanceMovesPositionInsideWindow(t *testing.T) {
	w := impl.NewReplicaCatchupWindow(catchupPolicy())
	ticket := admitCatchup(t, w, "replica-a", 400, 900, 5, 120)
	view, err := w.Advance(ticket.TicketID, 600)
	if err != nil {
		t.Fatalf("Advance: %v", err)
	}
	if view.Position != 600 || view.Pulled != 200 || view.Remaining != 300 || view.Generation != 1 {
		t.Fatalf("Advance = %+v, want position 600 with 300 left", view)
	}
	if view.Compared <= 0 || view.Compared > 40 {
		t.Fatalf("Advance compared %d records, want 1..40", view.Compared)
	}
	if _, err := w.Advance(ticket.TicketID, 1000); !errors.Is(err, impl.ErrPositionRange) {
		t.Fatalf("advance past the target = %v, want ErrPositionRange", err)
	}
	if _, err := w.Advance(ticket.TicketID, 500); !errors.Is(err, impl.ErrPositionRange) {
		t.Fatalf("backward advance = %v, want ErrPositionRange", err)
	}
	if _, err := w.Advance("ghost#7", 600); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("advance of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if window, ok := w.WindowInfo("replica-a"); !ok || window.Position != 600 || window.CaughtUp {
		t.Fatalf("WindowInfo = %+v/%v, want position 600 and not caught up", window, ok)
	}
	if stats := w.Stats(); stats.Advanced != 1 || stats.Compares <= 0 {
		t.Fatalf("Stats = %+v, want one advance and non-zero comparisons", stats)
	}
}

func TestSettleRequiresCaughtUp(t *testing.T) {
	w := impl.NewReplicaCatchupWindow(catchupPolicy())
	ticket := admitCatchup(t, w, "replica-a", 400, 900, 5, 120)
	if _, err := w.Settle(ticket.TicketID); !errors.Is(err, impl.ErrNotCaughtUp) {
		t.Fatalf("settlement before the target = %v, want ErrNotCaughtUp", err)
	}
	if _, err := w.Advance(ticket.TicketID, 900); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	receipt, err := w.Settle(ticket.TicketID)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if !receipt.Readable || receipt.Position != 900 || receipt.ReplicaID != "replica-a" {
		t.Fatalf("Settle = %+v, want a readable replica at position 900", receipt)
	}
	if _, err := w.Settle(ticket.TicketID); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("replayed settlement = %v, want ErrTicketSettled", err)
	}
	if caught, ok := w.CaughtUp("replica-a"); !ok || !caught {
		t.Fatalf("CaughtUp = %v/%v, want a caught-up replica", caught, ok)
	}
}

func TestSettleReleasesCatchupReserve(t *testing.T) {
	w := impl.NewReplicaCatchupWindow(catchupPolicy())
	first := admitCatchup(t, w, "replica-a", 400, 900, 5, 120)
	second := admitCatchup(t, w, "replica-b", 100, 500, 4, 120)
	admitCatchup(t, w, "replica-b", 500, 900, 4, 120)
	if _, err := w.Advance(first.TicketID, 900); err != nil {
		t.Fatalf("Advance first: %v", err)
	}
	if _, err := w.Advance(second.TicketID, 500); err != nil {
		t.Fatalf("Advance second: %v", err)
	}
	receipt, err := w.Settle(second.TicketID)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if receipt.Released != 400 || !receipt.Readable {
		t.Fatalf("Settle = %+v, want four hundred released", receipt)
	}
	if budget := w.Budget(); budget.Used != 900 || budget.Reserved != 400 || budget.Remaining != 18700 {
		t.Fatalf("Budget = %+v, want nine hundred used and four hundred reserved", budget)
	}
	if _, err := w.Settle(first.TicketID); err != nil {
		t.Fatalf("Settle first after advance: %v", err)
	}
	if budget := w.Budget(); budget.Used != 900 || budget.Reserved != 400 || budget.Remaining != 18700 {
		t.Fatalf("Budget = %+v, want nine hundred used", budget)
	}
}

func TestSettleRejectsUnknownAndStaleTickets(t *testing.T) {
	w := impl.NewReplicaCatchupWindow(catchupPolicy())
	ticket := admitCatchup(t, w, "replica-a", 100, 500, 3, 120)
	if _, err := w.Settle("ghost#3"); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("settlement of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	view := w.Rotate(120)
	if view.Generation != 2 {
		t.Fatalf("Rotate = %+v, want generation two", view)
	}
	if _, err := w.Settle(ticket.TicketID); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-generation ticket = %v, want ErrStaleGeneration", err)
	}
	if budget := w.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Reserved != 0 {
		t.Fatalf("Budget = %+v, want a clean generation two budget", budget)
	}
}

// Expiry and rotation scenarios: deadlines close windows, a rotation drops the
// previous generation, and a frozen window keeps its position.
func TestExpireClosesWindowsAtDeadline(t *testing.T) {
	w := impl.NewReplicaCatchupWindow(catchupPolicy())
	short := admitCatchup(t, w, "replica-short", 0, 300, 2, 40)
	long := admitCatchup(t, w, "replica-long", 0, 700, 4, 90)
	if _, err := w.Advance(short.TicketID, 200); err != nil {
		t.Fatalf("Advance short: %v", err)
	}
	view := w.Expire(60)
	if view.Now != 60 || view.Windows != 1 || view.Tickets != 1 || view.Released != 100 {
		t.Fatalf("Expire = %+v, want one window and one hundred unused catchups released", view)
	}
	if _, ok := w.TicketInfo(short.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the expired ticket", short.TicketID)
	}
	if _, ok := w.WindowInfo("replica-short"); ok {
		t.Fatalf("WindowInfo(replica-short) still reports the expired window")
	}
	if _, ok := w.TicketInfo(long.TicketID); !ok {
		t.Fatalf("TicketInfo(%q) lost a ticket inside its deadline", long.TicketID)
	}
	if budget := w.Budget(); budget.Used != 200 || budget.Reserved != 700 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the unused reserve back", budget)
	}
	if stats := w.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired ticket", stats)
	}
}

func TestRotateDropsPreviousGenerationTickets(t *testing.T) {
	w := impl.NewReplicaCatchupWindow(catchupPolicy())
	ticket := admitCatchup(t, w, "replica-a", 200, 600, 3, 120)
	view := w.Rotate(120)
	if view.Generation != 2 || view.Released != 1 || view.Budget != 20000 {
		t.Fatalf("Rotate = %+v, want generation two and one released ticket", view)
	}
	if w.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", w.Generation())
	}
	if _, err := w.Advance(ticket.TicketID, 600); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("advance of an old-generation ticket = %v, want ErrStaleGeneration", err)
	}
	if windows := w.ListWindows(); len(windows) != 0 {
		t.Fatalf("ListWindows = %+v, want no window in generation two", windows)
	}
	fresh := admitCatchup(t, w, "replica-a", 200, 600, 3, 90)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
}

func TestFreezeThawStopsCatchup(t *testing.T) {
	w := impl.NewReplicaCatchupWindow(catchupPolicy())
	ticket := admitCatchup(t, w, "replica-a", 0, 500, 3, 120)
	frozen, err := w.FreezeState("replica-a")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.ReplicaID != "replica-a" || frozen.Generation != 1 || frozen.Tickets != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen window at generation one", frozen)
	}
	if _, err := w.Admit("replica-b", 0, 400, 2, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.Advance(ticket.TicketID, 200); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("advance on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.FreezeState("replica-a"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	thawed, err := w.ThawState("replica-a")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.ReplicaID != "replica-a" {
		t.Fatalf("ThawState = %+v, want a running window", thawed)
	}
	if _, err := w.Advance(ticket.TicketID, 200); err != nil {
		t.Fatalf("advance after thaw: %v", err)
	}
	if _, err := w.ThawState("replica-a"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := w.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and one admission", stats)
	}
}

// Recovery scenarios: a snapshot resumes on another instance and a malformed
// payload leaves the previous window untouched.
func TestSnapshotRestoreKeepsCatchupState(t *testing.T) {
	w := impl.NewReplicaCatchupWindow(catchupPolicy())
	first := admitCatchup(t, w, "replica-a", 400, 900, 5, 120)
	second := admitCatchup(t, w, "replica-b", 100, 500, 4, 120)
	if _, err := w.Advance(first.TicketID, 600); err != nil {
		t.Fatalf("Advance: %v", err)
	}
	payload, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(payload) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	target := impl.NewReplicaCatchupWindow(impl.CatchupPolicy{})
	if err := target.Restore(payload); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 {
		t.Fatalf("restored generation = %d, want 1", target.Generation())
	}
	if budget := target.Budget(); budget.Reserved != 700 || budget.Used != 200 || budget.Remaining != 19100 {
		t.Fatalf("Budget after restore = %+v, want two hundred used", budget)
	}
	if window, ok := target.WindowInfo("replica-a"); !ok || window.Position != 600 || window.Target != 900 {
		t.Fatalf("WindowInfo after restore = %+v/%v, want position 600", window, ok)
	}
	if _, err := target.Advance(second.TicketID, 500); err != nil {
		t.Fatalf("Advance after restore: %v", err)
	}
	if _, err := target.Settle(second.TicketID); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Reserved != 300 || budget.Used != 600 {
		t.Fatalf("Budget after settling = %+v, want six hundred used", budget)
	}
}

func TestSnapshotRestoreRejectsBadPayloadAtomically(t *testing.T) {
	w := impl.NewReplicaCatchupWindow(catchupPolicy())
	ticket := admitCatchup(t, w, "replica-a", 0, 500, 3, 90)
	payload, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewReplicaCatchupWindow(catchupPolicy())
	if err := target.Restore(payload); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, bad := range [][]byte{nil, {}, []byte("not-a-catchup-window"), []byte("{")} {
		if err := target.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Tickets != 1 || budget.Reserved != 500 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous window", i, budget)
		}
		if restored, ok := target.TicketInfo(ticket.TicketID); !ok || restored.Settled {
			t.Fatalf("TicketInfo after rejected payload %d = %+v/%v, want the live ticket", i, restored, ok)
		}
	}
}

// Concurrency scenarios use different replica keys and different tickets; the
// same key is exercised only by sequential admission tests.
func TestConcurrentDistinctReplicasAdvanceIndependently(t *testing.T) {
	w := impl.NewReplicaCatchupWindow(catchupPolicy())
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = w.Admit(fmt.Sprintf("replica-%02d", n), 0, 400, 2, 60)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if windows := w.ListWindows(); len(windows) != writers {
		t.Fatalf("ListWindows = %d windows, want %d", len(windows), writers)
	}
	if budget := w.Budget(); budget.Tickets != writers || budget.Reserved != writers*400 {
		t.Fatalf("Budget = %+v, want %d reserved tickets", budget, writers)
	}
}

func TestConcurrentDistinctTicketsSettleOnce(t *testing.T) {
	policy := catchupPolicy()
	policy.MaxReplicas = 8
	policy.MaxWindows = 8
	policy.MaxPerReplica = 8
	w := impl.NewReplicaCatchupWindow(policy)
	group, err := w.AdmitBatch("replica-salvo", 8, 0, 800, 1, 120)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	for i, ticket := range group {
		if _, err := w.Advance(ticket.TicketID, 800); err != nil {
			t.Fatalf("Advance ticket %d: %v", i, err)
		}
	}
	var wg sync.WaitGroup
	errs := make([]error, len(group))
	for i, ticket := range group {
		wg.Add(1)
		go func(n int, ticketID string) {
			defer wg.Done()
			_, errs[n] = w.Settle(ticketID)
		}(i, ticket.TicketID)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("settler %d: Settle: %v", i, err)
		}
	}
	if budget := w.Budget(); budget.Used != 6400 || budget.Remaining != 13600 {
		t.Fatalf("Budget = %+v, want sixty-four hundred used", budget)
	}
	if stats := w.Stats(); stats.Settled != 8 {
		t.Fatalf("Stats = %+v, want eight settled tickets", stats)
	}
}

// Wide scale: admission and advance must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideCatchupWindowMeetsLatencyAndMemoryBudget(t *testing.T) {
	const maxCompare = 40
	const probes = 2000
	for _, total := range []int{40000, 80000} {
		policy := impl.CatchupPolicy{
			MaxReplicas:   total,
			MaxWindows:    total,
			MaxPerReplica: 1,
			MaxLag:        1000,
			BatchLimit:    2,
			CatchupBudget: total * 1000,
			MaxCompares:   maxCompare,
		}
		w := impl.NewReplicaCatchupWindow(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		admissions := make([]time.Duration, 0, total)
		for i := 0; i < total; i++ {
			start := time.Now()
			if _, err := w.Admit(fmt.Sprintf("replica-%07d", i), 0, 1000, 1, 1000); err != nil {
				t.Fatalf("%d replicas: Admit: %v", total, err)
			}
			admissions = append(admissions, time.Since(start))
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 56<<20 {
			t.Fatalf("%d replicas use %d bytes, want at most 56 MiB", total, used)
		}
		sort.Slice(admissions, func(i, j int) bool { return admissions[i] < admissions[j] })
		if p99 := admissions[len(admissions)*99/100-1]; p99 > 240*time.Microsecond {
			t.Fatalf("%d replicas admit p99 = %v, want at most 240us", total, p99)
		}

		advances := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			start := time.Now()
			view, err := w.Advance(fmt.Sprintf("replica-%07d#1", i), 1000)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d replicas: Advance(%d): %v", total, i, err)
			}
			if view.Compared <= 0 || view.Compared > maxCompare {
				t.Fatalf("%d replicas: Advance compared %d records, want 1..%d", total, view.Compared, maxCompare)
			}
			advances = append(advances, elapsed)
		}
		sort.Slice(advances, func(i, j int) bool { return advances[i] < advances[j] })
		if p99 := advances[len(advances)*99/100-1]; p99 > 240*time.Microsecond {
			t.Fatalf("%d replicas advance p99 = %v, want at most 240us", total, p99)
		}
		if stats := w.Stats(); stats.Tickets != total || stats.Admitted != int64(total) {
			t.Fatalf("%d replicas: Stats = %+v, want every ticket counted", total, stats)
		}
	}
}
