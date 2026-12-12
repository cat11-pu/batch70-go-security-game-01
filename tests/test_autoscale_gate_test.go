package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-infra-autoscale-gate"
)

func scalePolicy() impl.ScalePolicy {
	return impl.ScalePolicy{
		MaxWorkloads:   8,
		MaxTickets:     16,
		MaxPerWorkload: 1,
		ReplicaBudget:  1000,
		MaxReplicas:    200,
		MaxCooldown:    300,
		MaxDeadline:    600,
		MaxCompares:    64,
	}
}

func scaleUp(t *testing.T, g *impl.AutoscaleGate, workloadID string, replicas, cooldown, deadline int) impl.TicketView {
	t.Helper()
	ticket, err := g.Admit(workloadID, replicas, cooldown, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%d,%d,%d): %v", workloadID, replicas, cooldown, deadline, err)
	}
	return ticket
}

// Admission scenarios cover policy replacement, one live ticket per workload,
// batch scaling waves and the cooldown suppression window.
func TestApplyPolicyReplacesScaleBounds(t *testing.T) {
	g := impl.NewAutoscaleGate(scalePolicy())
	next := impl.ScalePolicy{
		MaxWorkloads:   12,
		MaxTickets:     24,
		MaxPerWorkload: 2,
		ReplicaBudget:  1500,
		MaxReplicas:    300,
		MaxCooldown:    450,
		MaxDeadline:    900,
		MaxCompares:    96,
	}
	if err := g.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := g.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	g := impl.NewAutoscaleGate(scalePolicy())
	cases := []impl.ScalePolicy{
		{MaxWorkloads: 0, MaxTickets: 16, MaxPerWorkload: 1, ReplicaBudget: 1000, MaxReplicas: 200, MaxCooldown: 300, MaxDeadline: 600, MaxCompares: 64},
		{MaxWorkloads: 8, MaxTickets: 0, MaxPerWorkload: 1, ReplicaBudget: 1000, MaxReplicas: 200, MaxCooldown: 300, MaxDeadline: 600, MaxCompares: 64},
		{MaxWorkloads: 8, MaxTickets: 16, MaxPerWorkload: 0, ReplicaBudget: 1000, MaxReplicas: 200, MaxCooldown: 300, MaxDeadline: 600, MaxCompares: 64},
		{MaxWorkloads: 8, MaxTickets: 16, MaxPerWorkload: 1, ReplicaBudget: 0, MaxReplicas: 200, MaxCooldown: 300, MaxDeadline: 600, MaxCompares: 64},
		{MaxWorkloads: 8, MaxTickets: 16, MaxPerWorkload: 1, ReplicaBudget: 1000, MaxReplicas: 0, MaxCooldown: 300, MaxDeadline: 600, MaxCompares: 64},
		{MaxWorkloads: 8, MaxTickets: 16, MaxPerWorkload: 1, ReplicaBudget: 1000, MaxReplicas: 200, MaxCooldown: 0, MaxDeadline: 600, MaxCompares: 64},
		{MaxWorkloads: 8, MaxTickets: 16, MaxPerWorkload: 1, ReplicaBudget: 1000, MaxReplicas: 200, MaxCooldown: 300, MaxDeadline: 0, MaxCompares: 64},
		{MaxWorkloads: 8, MaxTickets: 16, MaxPerWorkload: 1, ReplicaBudget: 1000, MaxReplicas: 200, MaxCooldown: 300, MaxDeadline: 600, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := g.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := g.Policy(); got != scalePolicy() {
		t.Fatalf("Policy = %+v, want the original bounds after every rejection", got)
	}
}

func TestAdmitIssuesScalingTicket(t *testing.T) {
	g := impl.NewAutoscaleGate(scalePolicy())
	ticket := scaleUp(t, g, "api-gateway", 3, 60, 120)
	if ticket.TicketID == "" || ticket.WorkloadID != "api-gateway" || ticket.Replicas != 3 {
		t.Fatalf("Admit = %+v, want a three replica ticket for api-gateway", ticket)
	}
	if ticket.Applied != 0 || ticket.Cooldown != 60 || ticket.Deadline != 120 || ticket.Generation != 1 || ticket.Settled {
		t.Fatalf("Admit = %+v, want a fresh generation-one ticket inside its cooldown window", ticket)
	}
	workload, ok := g.WorkloadInfo("api-gateway")
	if !ok || workload.Replicas != 0 || workload.Tickets != 1 || workload.Generation != 1 {
		t.Fatalf("WorkloadInfo = %+v/%v, want one live ticket and no applied replicas", workload, ok)
	}
	if budget := g.Budget(); budget.Limit != 1000 || budget.Used != 0 || budget.Remaining != 1000 || budget.Workloads != 1 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the untouched replica budget", budget)
	}
	if stats := g.Stats(); stats.Admitted != 1 || stats.Workloads != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats = %+v, want one admitted ticket", stats)
	}
}

func TestAdmitRejectsDuplicateWorkloadAndBadRanges(t *testing.T) {
	g := impl.NewAutoscaleGate(scalePolicy())
	scaleUp(t, g, "api-gateway", 3, 60, 120)
	cases := []struct {
		workloadID string
		replicas   int
		cooldown   int
		deadline   int
		want       error
	}{
		{"api-gateway", 2, 60, 120, impl.ErrTicketExists},
		{"worker", 0, 60, 120, impl.ErrInvalidArgument},
		{"worker", 201, 60, 120, impl.ErrReplicaRange},
		{"worker", 2, 0, 120, impl.ErrCooldownRange},
		{"worker", 2, 301, 120, impl.ErrCooldownRange},
		{"worker", 2, 60, 0, impl.ErrDeadlineRange},
		{"worker", 2, 60, 601, impl.ErrDeadlineRange},
		{"", 2, 60, 120, impl.ErrInvalidArgument},
	}
	for i, c := range cases {
		if _, err := g.Admit(c.workloadID, c.replicas, c.cooldown, c.deadline); !errors.Is(err, c.want) {
			t.Fatalf("case %d: Admit(%q,%d,%d,%d) = %v, want %v", i, c.workloadID, c.replicas, c.cooldown, c.deadline, err, c.want)
		}
	}
	if workload, ok := g.WorkloadInfo("worker"); ok || workload.Tickets != 0 {
		t.Fatalf("WorkloadInfo(worker) after every rejection = %+v/%v, want no workload", workload, ok)
	}
	if stats := g.Stats(); stats.Rejected != 8 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want eight rejections and one admission", stats)
	}
}

func TestAdmitBatchScalesWaveAtomically(t *testing.T) {
	policy := scalePolicy()
	policy.MaxWorkloads = 4
	policy.MaxTickets = 8
	policy.MaxPerWorkload = 2
	g := impl.NewAutoscaleGate(policy)
	wave, err := g.AdmitBatch([]string{"cart", "search", "checkout"}, 2, 60, 120)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if len(wave) != 3 {
		t.Fatalf("AdmitBatch returned %d tickets, want 3", len(wave))
	}
	for i, ticket := range wave {
		if ticket.WorkloadID != []string{"cart", "search", "checkout"}[i] || ticket.Replicas != 2 || ticket.Settled {
			t.Fatalf("AdmitBatch ticket %d = %+v, want a live two replica ticket", i, ticket)
		}
	}
	if _, err := g.Admit("cart", 1, 60, 120); err != nil {
		t.Fatalf("second live ticket on cart: %v", err)
	}
	if _, err := g.Admit("cart", 1, 60, 120); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("ticket over the per-workload ceiling = %v, want ErrTicketCap", err)
	}
	if _, err := g.AdmitBatch([]string{"cart", "cart"}, 2, 60, 120); !errors.Is(err, impl.ErrTicketExists) {
		t.Fatalf("wave with a repeated workload = %v, want ErrTicketExists", err)
	}
	if _, err := g.AdmitBatch([]string{"pay", "ship"}, 2, 60, 120); !errors.Is(err, impl.ErrWorkloadCap) {
		t.Fatalf("wave over the workload ceiling = %v, want ErrWorkloadCap", err)
	}
	if _, err := g.AdmitBatch(nil, 2, 60, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty wave = %v, want ErrInvalidArgument", err)
	}
	if workload, ok := g.WorkloadInfo("cart"); !ok || workload.Tickets != 2 {
		t.Fatalf("WorkloadInfo = %+v/%v, want two live tickets", workload, ok)
	}
	if budget := g.Budget(); budget.Tickets != 4 || budget.Workloads != 3 || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want four live tickets across three workloads", budget)
	}
	if stats := g.Stats(); stats.Admitted != 4 || stats.Rejected != 4 {
		t.Fatalf("Stats = %+v, want four admissions and four rejections", stats)
	}
}

// Settlement scenarios cover partial application against the shared budget,
// replay and overdraft rejection, and one batch for a whole workload.
func TestSettleAppliesReplicasAndChargesBudget(t *testing.T) {
	g := impl.NewAutoscaleGate(scalePolicy())
	ticket := scaleUp(t, g, "api-gateway", 5, 60, 120)
	first, err := g.Settle(ticket.TicketID, 2)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Applied != 2 || first.Remaining != 3 || first.Ticket.Applied != 2 || first.Ticket.Settled {
		t.Fatalf("Settle = %+v, want two applied and three left", first)
	}
	if first.Compared < 1 || first.Compared > 64 {
		t.Fatalf("Settle compared %d ticket records, want 1..64", first.Compared)
	}
	if budget := g.Budget(); budget.Used != 2 || budget.Remaining != 998 {
		t.Fatalf("Budget = %+v, want two replicas applied", budget)
	}
	if workload, ok := g.WorkloadInfo("api-gateway"); !ok || workload.Replicas != 2 {
		t.Fatalf("WorkloadInfo = %+v/%v, want two applied replicas", workload, ok)
	}
	second, err := g.Settle(ticket.TicketID, 3)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || !second.Ticket.Settled || second.Ticket.Applied != 5 {
		t.Fatalf("second Settle = %+v, want the ticket fully applied", second)
	}
	if budget := g.Budget(); budget.Used != 5 || budget.Remaining != 995 {
		t.Fatalf("Budget = %+v, want five replicas applied", budget)
	}
	if stats := g.Stats(); stats.Settled != 2 || stats.Compares <= 0 {
		t.Fatalf("Stats = %+v, want two settlements and non-zero comparisons", stats)
	}
}

func TestSettleRejectsOverdraftAndReplay(t *testing.T) {
	g := impl.NewAutoscaleGate(scalePolicy())
	ticket := scaleUp(t, g, "recoil", 5, 60, 120)
	if _, err := g.Settle(ticket.TicketID, 6); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the ticket target = %v, want ErrOverdraft", err)
	}
	if _, err := g.Settle("ticket-ghost-1", 1); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("settlement of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if _, err := g.Settle(ticket.TicketID, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero settlement = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Settle(ticket.TicketID, 5); err != nil {
		t.Fatalf("full settlement: %v", err)
	}
	if _, err := g.Settle(ticket.TicketID, 1); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("replayed settlement = %v, want ErrTicketSettled", err)
	}
	if _, err := g.RenewTicket(ticket.TicketID, 300); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("renewal of a settled ticket = %v, want ErrTicketSettled", err)
	}
	if budget := g.Budget(); budget.Used != 5 || budget.Remaining != 995 {
		t.Fatalf("Budget = %+v, want five replicas used after rejected retries", budget)
	}

	tight := scalePolicy()
	tight.ReplicaBudget = 3
	small := impl.NewAutoscaleGate(tight)
	spare := scaleUp(t, small, "tight", 5, 60, 120)
	if _, err := small.Settle(spare.TicketID, 4); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("settlement past the replica budget = %v, want ErrBudgetExhausted", err)
	}
	if budget := small.Budget(); budget.Used != 0 || budget.Remaining != 3 {
		t.Fatalf("Budget after a rejected settlement = %+v, want the replica budget untouched", budget)
	}
}

func TestSettleBatchAppliesEveryTicket(t *testing.T) {
	policy := scalePolicy()
	policy.MaxPerWorkload = 2
	policy.MaxTickets = 8
	g := impl.NewAutoscaleGate(policy)
	if _, err := g.Admit("stream", 2, 60, 120); err != nil {
		t.Fatalf("Admit: %v", err)
	}
	if _, err := g.Admit("stream", 3, 60, 120); err != nil {
		t.Fatalf("second Admit: %v", err)
	}
	views, err := g.SettleBatch("stream", 1)
	if err != nil {
		t.Fatalf("SettleBatch: %v", err)
	}
	if len(views) != 2 {
		t.Fatalf("SettleBatch returned %d settlements, want 2", len(views))
	}
	if views[0].Applied != 1 || views[0].Remaining != 1 || views[1].Applied != 1 || views[1].Remaining != 2 {
		t.Fatalf("SettleBatch settlements = %+v, want one applied from each ticket", views)
	}
	if budget := g.Budget(); budget.Used != 2 || budget.Remaining != 998 {
		t.Fatalf("Budget = %+v, want two replicas applied", budget)
	}
	if workload, ok := g.WorkloadInfo("stream"); !ok || workload.Replicas != 2 || workload.Tickets != 2 {
		t.Fatalf("WorkloadInfo = %+v/%v, want two applied replicas and two tickets", workload, ok)
	}
	if _, err := g.SettleBatch("stream", 4); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("batch settlement over the ticket targets = %v, want ErrOverdraft", err)
	}
	if budget := g.Budget(); budget.Used != 2 {
		t.Fatalf("Budget after a rejected batch = %+v, want no partial charge", budget)
	}
	if _, err := g.SettleBatch("missing", 1); !errors.Is(err, impl.ErrWorkloadMissing) {
		t.Fatalf("batch settlement of an unknown workload = %v, want ErrWorkloadMissing", err)
	}
	if _, err := g.SettleBatch("stream", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty batch settlement = %v, want ErrInvalidArgument", err)
	}
}

// Expiry, rotation and freeze scenarios: deadlines release unapplied replicas,
// a rotation drops the previous generation, and a freeze holds the replica
// count at the value reached before the freeze.
func TestExpireReleasesUnappliedReplicas(t *testing.T) {
	g := impl.NewAutoscaleGate(scalePolicy())
	short := scaleUp(t, g, "short-svc", 3, 60, 40)
	long := scaleUp(t, g, "long-svc", 7, 60, 90)
	view := g.Expire(60)
	if view.Now != 60 || view.Tickets != 1 || view.Workloads != 1 || view.Released != 3 || view.Generation != 1 {
		t.Fatalf("Expire = %+v, want one ticket and three unapplied replicas released", view)
	}
	if _, ok := g.TicketInfo(short.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the expired ticket", short.TicketID)
	}
	if _, ok := g.TicketInfo(long.TicketID); !ok {
		t.Fatalf("TicketInfo(%q) lost a ticket inside its deadline", long.TicketID)
	}
	if budget := g.Budget(); budget.Used != 0 || budget.Remaining != 1000 || budget.Workloads != 1 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want one live ticket and an untouched replica budget", budget)
	}
	if workloads := g.ListWorkloads(); len(workloads) != 1 || workloads[0].WorkloadID != "long-svc" {
		t.Fatalf("ListWorkloads = %+v, want only the workload with a live ticket", workloads)
	}
	if stats := g.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired ticket", stats)
	}
	again := g.Expire(60)
	if again.Tickets != 0 || again.Workloads != 0 || again.Released != 0 {
		t.Fatalf("second Expire = %+v, want nothing left to release", again)
	}
}

func TestRotateDropsPreviousGenerationTickets(t *testing.T) {
	g := impl.NewAutoscaleGate(scalePolicy())
	ticket := scaleUp(t, g, "edge-cdn", 4, 60, 120)
	view := g.Rotate(120)
	if view.Now != 120 || view.Generation != 2 || view.Released != 1 || view.Budget != 1000 {
		t.Fatalf("Rotate = %+v, want generation two and one dropped ticket", view)
	}
	if g.Generation() != 2 || g.Frozen() {
		t.Fatalf("Generation/Frozen = %d/%v, want 2/false", g.Generation(), g.Frozen())
	}
	if _, err := g.Settle(ticket.TicketID, 1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-generation ticket = %v, want ErrStaleGeneration", err)
	}
	if budget := g.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1000 || budget.Tickets != 0 {
		t.Fatalf("Budget = %+v, want a clean generation two budget", budget)
	}
	fresh := scaleUp(t, g, "edge-cdn", 2, 60, 90)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
	if stats := g.Stats(); stats.Rotated != 1 {
		t.Fatalf("Stats = %+v, want one rotation", stats)
	}
}

func TestFreezeThawHoldsReplicaCount(t *testing.T) {
	g := impl.NewAutoscaleGate(scalePolicy())
	ticket := scaleUp(t, g, "api-gateway", 4, 60, 120)
	if _, err := g.Settle(ticket.TicketID, 2); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	frozen, err := g.FreezeState("drain")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "drain" || frozen.Generation != 1 || frozen.Replicas != 2 || frozen.Tickets != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen gate holding two replicas", frozen)
	}
	if _, err := g.Admit("other-svc", 2, 60, 120); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	if workload, ok := g.WorkloadInfo("api-gateway"); !ok || workload.Replicas != 2 {
		t.Fatalf("WorkloadInfo during freeze = %+v/%v, want the replica count held", workload, ok)
	}
	thawed, err := g.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" {
		t.Fatalf("ThawState = %+v, want a running gate", thawed)
	}
	if _, err := g.Settle(ticket.TicketID, 2); err != nil {
		t.Fatalf("Settle after thaw: %v", err)
	}
	if budget := g.Budget(); budget.Used != 4 {
		t.Fatalf("Budget = %+v, want the settlement after thaw charged", budget)
	}
	if workload, ok := g.WorkloadInfo("api-gateway"); !ok || workload.Replicas != 4 {
		t.Fatalf("WorkloadInfo after thaw = %+v/%v, want four applied replicas", workload, ok)
	}
	if _, err := g.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := g.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and one admission", stats)
	}
}

// Recovery scenarios: an opaque snapshot resumes on another instance and a
// malformed payload leaves the running gate untouched.
func TestSnapshotRestoreKeepsGateState(t *testing.T) {
	g := impl.NewAutoscaleGate(scalePolicy())
	edge := scaleUp(t, g, "edge", 6, 60, 90)
	batch := scaleUp(t, g, "batch", 4, 60, 120)
	if _, err := g.Settle(edge.TicketID, 2); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewAutoscaleGate(impl.ScalePolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if budget := target.Budget(); budget.Used != 2 || budget.Remaining != 998 || budget.Limit != 1000 {
		t.Fatalf("Budget after restore = %+v, want two replicas applied", budget)
	}
	if restored, ok := target.TicketInfo(edge.TicketID); !ok || restored.Applied != 2 || restored.Settled {
		t.Fatalf("TicketInfo after restore = %+v/%v, want two applied and still live", restored, ok)
	}
	if _, err := target.Settle(batch.TicketID, 4); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 6 || budget.Remaining != 994 {
		t.Fatalf("Budget after restoring a settlement = %+v, want six replicas applied", budget)
	}
	if workload, ok := target.WorkloadInfo("edge"); !ok || workload.Replicas != 2 {
		t.Fatalf("WorkloadInfo after restore = %+v/%v, want two applied replicas", workload, ok)
	}
	if workloads := target.ListWorkloads(); len(workloads) != 2 {
		t.Fatalf("ListWorkloads after restore = %+v, want both workloads", workloads)
	}
}

func TestSnapshotRestoreRejectsBadPayloadAtomically(t *testing.T) {
	g := impl.NewAutoscaleGate(scalePolicy())
	ticket := scaleUp(t, g, "edge", 10, 60, 90)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewAutoscaleGate(scalePolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-an-autoscale-gate"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 0 || budget.Tickets != 1 || budget.Workloads != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous state", i, budget)
		}
		if held, ok := target.TicketInfo(ticket.TicketID); !ok || held.Settled || held.Applied != 0 {
			t.Fatalf("TicketInfo after rejected payload %d = %+v/%v, want the live ticket", i, held, ok)
		}
	}
}

// Concurrency scenarios use different workloads; the same workload is
// exercised only by sequential admission tests.
func TestConcurrentDistinctWorkloadsAdmitIndependently(t *testing.T) {
	g := impl.NewAutoscaleGate(scalePolicy())
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = g.Admit(fmt.Sprintf("svc-%02d", n), 2, 60, 60)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if workloads := g.ListWorkloads(); len(workloads) != writers {
		t.Fatalf("ListWorkloads = %+v, want %d workloads", workloads, writers)
	}
	if budget := g.Budget(); budget.Tickets != writers || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want %d live tickets and no settlement", budget, writers)
	}
}

// Wide scale: admission and settlement must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideAutoscaleGateMeetsLatencyAndMemoryBudget(t *testing.T) {
	const maxCompare = 32
	for _, total := range []int{40000, 80000} {
		policy := impl.ScalePolicy{
			MaxWorkloads:   total,
			MaxTickets:     total,
			MaxPerWorkload: 1,
			ReplicaBudget:  total * 4,
			MaxReplicas:    8,
			MaxCooldown:    1 << 30,
			MaxDeadline:    1 << 30,
			MaxCompares:    maxCompare,
		}
		g := impl.NewAutoscaleGate(policy)
		tickets := make([]string, 0, total)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			workloadID := fmt.Sprintf("svc-%07d", i)
			ticket, err := g.Admit(workloadID, 2, 10, 1000)
			if err != nil {
				t.Fatalf("%d tickets: Admit(%q): %v", total, workloadID, err)
			}
			tickets = append(tickets, ticket.TicketID)
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 64<<20 {
			t.Fatalf("%d tickets use %d bytes, want at most 64 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			ticketID := tickets[i%total]
			start := time.Now()
			view, err := g.Settle(ticketID, 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d tickets: Settle(%q): %v", total, ticketID, err)
			}
			if view.Compared < 1 || view.Compared > maxCompare {
				t.Fatalf("%d tickets: Settle compared %d records, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 300*time.Microsecond {
			t.Fatalf("%d tickets p99 settle = %v, want at most 300us", total, p99)
		}
		if stats := g.Stats(); stats.Tickets != total || stats.Admitted != int64(total) {
			t.Fatalf("%d tickets: Stats = %+v, want every ticket counted", total, stats)
		}
	}
}
