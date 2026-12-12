package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-security-scan-lease"
)

func leasePolicy() impl.LeasePolicy {
	return impl.LeasePolicy{
		MaxTargets:   8,
		MaxLeases:    16,
		MaxPerTarget: 3,
		ProbeBudget:  1000,
		MaxDepth:     10,
		MaxFindings:  600,
		MaxTerm:      900,
		MaxCompares:  64,
	}
}

func takeLease(t *testing.T, l *impl.ScanLease, targetID, taskID string, depth, findings, deadline int) impl.LeaseView {
	t.Helper()
	view, err := l.Admit(targetID, taskID, depth, findings, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d,%d): %v", targetID, taskID, depth, findings, deadline, err)
	}
	return view
}

// Admission scenarios: a task takes one target lease, a repeated task on the
// same target is rejected, and batches honour the per-target ceiling.
func TestApplyPolicyReplacesLeaseBounds(t *testing.T) {
	l := impl.NewScanLease(leasePolicy())
	next := impl.LeasePolicy{
		MaxTargets:   12,
		MaxLeases:    24,
		MaxPerTarget: 4,
		ProbeBudget:  1500,
		MaxDepth:     12,
		MaxFindings:  800,
		MaxTerm:      1200,
		MaxCompares:  96,
	}
	if err := l.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := l.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	l := impl.NewScanLease(leasePolicy())
	cases := []impl.LeasePolicy{
		{MaxTargets: 0, MaxLeases: 16, MaxPerTarget: 3, ProbeBudget: 1000, MaxDepth: 10, MaxFindings: 600, MaxTerm: 900, MaxCompares: 64},
		{MaxTargets: 8, MaxLeases: 0, MaxPerTarget: 3, ProbeBudget: 1000, MaxDepth: 10, MaxFindings: 600, MaxTerm: 900, MaxCompares: 64},
		{MaxTargets: 8, MaxLeases: 16, MaxPerTarget: 0, ProbeBudget: 1000, MaxDepth: 10, MaxFindings: 600, MaxTerm: 900, MaxCompares: 64},
		{MaxTargets: 8, MaxLeases: 16, MaxPerTarget: 3, ProbeBudget: 0, MaxDepth: 10, MaxFindings: 600, MaxTerm: 900, MaxCompares: 64},
		{MaxTargets: 8, MaxLeases: 16, MaxPerTarget: 3, ProbeBudget: 1000, MaxDepth: 10, MaxFindings: 600, MaxTerm: 900, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := l.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := l.Policy(); got != leasePolicy() {
		t.Fatalf("Policy = %+v, want the original bounds after every rejection", got)
	}
}

func TestAdmitTakesTargetLease(t *testing.T) {
	l := impl.NewScanLease(leasePolicy())
	lease := takeLease(t, l, "web-01", "task-a", 5, 120, 90)
	if lease.LeaseID == "" || lease.TargetID != "web-01" || lease.TaskID != "task-a" {
		t.Fatalf("Admit = %+v, want a lease bound to the target and task", lease)
	}
	if lease.Depth != 5 || lease.Findings != 120 || lease.Generation != 1 || lease.Released {
		t.Fatalf("Admit = %+v, want a live lease at generation one", lease)
	}
	if lease.Consumed != 0 || lease.Deadline != 90 {
		t.Fatalf("Admit = %+v, want a fresh lease with the requested term", lease)
	}
	target, ok := l.TargetInfo("web-01")
	if !ok || target.Leases != 1 || target.Depth != 5 || target.Findings != 120 || target.Covered != 0 {
		t.Fatalf("TargetInfo = %+v/%v, want one live lease and one hundred twenty findings", target, ok)
	}
	budget := l.Budget()
	if budget.Limit != 1000 || budget.Used != 0 || budget.Remaining != 1000 || budget.Leases != 1 {
		t.Fatalf("Budget = %+v, want the untouched probe budget", budget)
	}
	if stats := l.Stats(); stats.Admitted != 1 || stats.Targets != 1 || stats.Leases != 1 {
		t.Fatalf("Stats = %+v, want one admitted lease", stats)
	}
}

func TestAdmitRejectsDuplicateTaskAndBadRanges(t *testing.T) {
	l := impl.NewScanLease(leasePolicy())
	takeLease(t, l, "web-01", "task-a", 3, 80, 60)
	if _, err := l.Admit("web-01", "task-a", 3, 40, 60); !errors.Is(err, impl.ErrLeaseExists) {
		t.Fatalf("second lease for the same task = %v, want ErrLeaseExists", err)
	}
	if _, err := l.Admit("", "task-b", 4, 40, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty target identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.Admit("db-01", "", 4, 40, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty task identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.Admit("db-01", "task-b", 99, 40, 60); !errors.Is(err, impl.ErrDepthRange) {
		t.Fatalf("depth over the policy range = %v, want ErrDepthRange", err)
	}
	if _, err := l.Admit("db-01", "task-b", 4, 0, 60); !errors.Is(err, impl.ErrFindingsRange) {
		t.Fatalf("zero findings = %v, want ErrFindingsRange", err)
	}
	if _, err := l.Admit("db-01", "task-b", 4, 40, 0); !errors.Is(err, impl.ErrTermRange) {
		t.Fatalf("term at frame zero = %v, want ErrTermRange", err)
	}
	if target, ok := l.TargetInfo("db-01"); ok || target.Leases != 0 {
		t.Fatalf("TargetInfo after rejected admissions = %+v/%v, want no target", target, ok)
	}
	if stats := l.Stats(); stats.Rejected != 6 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want six rejections and one admission", stats)
	}
}

func TestAdmitBatchHonoursTargetCeiling(t *testing.T) {
	policy := leasePolicy()
	policy.MaxTargets = 4
	policy.MaxLeases = 12
	policy.MaxPerTarget = 4
	l := impl.NewScanLease(policy)
	group, err := l.AdmitBatch("egress", []string{"a", "b", "c"}, 4, 50, 120)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if len(group) != 3 {
		t.Fatalf("AdmitBatch returned %d leases, want 3", len(group))
	}
	for i, lease := range group {
		if lease.TargetID != "egress" || lease.Findings != 50 || lease.Released {
			t.Fatalf("AdmitBatch lease %d = %+v, want a live egress lease", i, lease)
		}
	}
	if _, err := l.AdmitBatch("egress", []string{"d", "e"}, 4, 50, 120); !errors.Is(err, impl.ErrLeaseCap) {
		t.Fatalf("batch over the per-target ceiling = %v, want ErrLeaseCap", err)
	}
	if _, err := l.AdmitBatch("egress", nil, 4, 50, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty batch = %v, want ErrInvalidArgument", err)
	}
	if target, ok := l.TargetInfo("egress"); !ok || target.Leases != 3 || target.Findings != 150 {
		t.Fatalf("TargetInfo = %+v/%v, want three live leases", target, ok)
	}
}

// Lease term scenarios: renewal moves the deadline and release returns the
// target to the pool with its unsettled findings.
func TestRenewExtendsLeaseTerm(t *testing.T) {
	l := impl.NewScanLease(leasePolicy())
	lease := takeLease(t, l, "web-02", "task-a", 3, 45, 60)
	renewed, err := l.Renew(lease.LeaseID, 120)
	if err != nil {
		t.Fatalf("Renew: %v", err)
	}
	if renewed.Deadline != 120 || renewed.LeaseID != lease.LeaseID {
		t.Fatalf("Renew = %+v, want the deadline moved to 120", renewed)
	}
	if _, err := l.Renew(lease.LeaseID, 901); !errors.Is(err, impl.ErrTermRange) {
		t.Fatalf("renewal past the policy window = %v, want ErrTermRange", err)
	}
	if _, err := l.Renew("ghost#1", 120); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("renewal of an unknown lease = %v, want ErrLeaseMissing", err)
	}
	if stats := l.Stats(); stats.Renewed != 1 {
		t.Fatalf("Stats = %+v, want one renewal", stats)
	}
}

func TestReleaseReturnsTargetAndRefunds(t *testing.T) {
	l := impl.NewScanLease(leasePolicy())
	lease := takeLease(t, l, "web-03", "task-a", 3, 45, 60)
	released, err := l.Release(lease.LeaseID)
	if err != nil {
		t.Fatalf("Release: %v", err)
	}
	if released.LeaseID != lease.LeaseID || released.Findings != 45 {
		t.Fatalf("Release = %+v, want the released lease", released)
	}
	if _, ok := l.LeaseInfo(lease.LeaseID); ok {
		t.Fatalf("LeaseInfo(%q) still reports the released lease", lease.LeaseID)
	}
	if _, ok := l.TargetInfo("web-03"); ok {
		t.Fatal("TargetInfo still reports a target without live leases")
	}
	if budget := l.Budget(); budget.Used != 0 || budget.Remaining != 1000 || budget.Leases != 0 {
		t.Fatalf("Budget = %+v, want the release to return all findings", budget)
	}
	if _, err := l.Release(lease.LeaseID); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("released lease repeated = %v, want ErrLeaseMissing", err)
	}
	if stats := l.Stats(); stats.Released != 1 || stats.Leases != 0 {
		t.Fatalf("Stats = %+v, want one release and no live lease", stats)
	}
}

// Settlement scenarios: partial settlement accumulates, the target usage
// follows the settled findings, and replays or overdrafts leave the budget
// alone.
func TestSettleChargesSharedProbeBudget(t *testing.T) {
	l := impl.NewScanLease(leasePolicy())
	lease := takeLease(t, l, "ids-07", "task-a", 5, 100, 90)
	first, err := l.Settle(lease.LeaseID, 40)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Consumed != 40 || first.Remaining != 60 || first.Lease.Released {
		t.Fatalf("Settle = %+v, want forty consumed and sixty left", first)
	}
	if first.Compared < 0 || first.Compared > 64 {
		t.Fatalf("Settle compared %d records, want 0..64", first.Compared)
	}
	if budget := l.Budget(); budget.Used != 40 || budget.Remaining != 960 {
		t.Fatalf("Budget = %+v, want forty used", budget)
	}
	if usage, err := l.Usage("ids-07"); err != nil || usage.Settled != 40 || usage.Remaining != 60 {
		t.Fatalf("Usage = %+v/%v, want forty settled and sixty left", usage, err)
	}
	second, err := l.Settle(lease.LeaseID, 60)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || !second.Lease.Released {
		t.Fatalf("second Settle = %+v, want the lease settled", second)
	}
	if budget := l.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget = %+v, want one hundred used", budget)
	}
	if target, _ := l.TargetInfo("ids-07"); target.Covered != 100 {
		t.Fatalf("TargetInfo = %+v, want the whole findings covered", target)
	}
	if stats := l.Stats(); stats.Settled != 1 || stats.Compares <= 0 {
		t.Fatalf("Stats = %+v, want one settled lease and non-zero comparisons", stats)
	}
}

func TestSettleRejectsOverdraftAndReplay(t *testing.T) {
	l := impl.NewScanLease(leasePolicy())
	lease := takeLease(t, l, "dns-02", "task-a", 2, 50, 60)
	if _, err := l.Settle(lease.LeaseID, 70); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the lease findings = %v, want ErrOverdraft", err)
	}
	if _, err := l.Settle("ghost#1", 10); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("settlement of an unknown lease = %v, want ErrLeaseMissing", err)
	}
	if _, err := l.Settle(lease.LeaseID, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero settlement = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.Settle(lease.LeaseID, 50); err != nil {
		t.Fatalf("full settlement: %v", err)
	}
	if _, err := l.Settle(lease.LeaseID, 10); !errors.Is(err, impl.ErrLeaseSettled) {
		t.Fatalf("replayed settlement = %v, want ErrLeaseSettled", err)
	}
	if budget := l.Budget(); budget.Used != 50 || budget.Remaining != 950 {
		t.Fatalf("Budget = %+v, want fifty used after rejected retries", budget)
	}
}

// Expiry scenarios: deadlines return targets to the pool, a rotation drops the
// previous generation, and a frozen table keeps every lease intact.
func TestExpireReleasesTargetsAtDeadline(t *testing.T) {
	l := impl.NewScanLease(leasePolicy())
	short := takeLease(t, l, "short-01", "task-a", 1, 30, 40)
	long := takeLease(t, l, "long-01", "task-a", 1, 70, 90)
	view := l.Expire(60)
	if view.Now != 60 || view.Leases != 1 || view.Targets != 1 || view.Released != 30 {
		t.Fatalf("Expire = %+v, want one lease and thirty findings released", view)
	}
	if _, ok := l.LeaseInfo(short.LeaseID); ok {
		t.Fatalf("LeaseInfo(%q) still reports the expired lease", short.LeaseID)
	}
	if _, ok := l.LeaseInfo(long.LeaseID); !ok {
		t.Fatalf("LeaseInfo(%q) lost a lease inside its term", long.LeaseID)
	}
	if budget := l.Budget(); budget.Used != 0 || budget.Remaining != 1000 || budget.Leases != 1 {
		t.Fatalf("Budget = %+v, want the released findings back", budget)
	}
	if targets := l.ListTargets(); len(targets) != 1 || targets[0].TargetID != "long-01" {
		t.Fatalf("ListTargets = %+v, want the target with a live lease", targets)
	}
	if stats := l.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired lease", stats)
	}
}

func TestRotateDropsPreviousGenerationLeases(t *testing.T) {
	l := impl.NewScanLease(leasePolicy())
	lease := takeLease(t, l, "core-01", "task-a", 4, 80, 120)
	view := l.Rotate(120)
	if view.Generation != 2 || view.Released != 1 || view.Budget != 1000 {
		t.Fatalf("Rotate = %+v, want generation two and one released lease", view)
	}
	if l.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", l.Generation())
	}
	if _, err := l.Settle(lease.LeaseID, 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-generation lease = %v, want ErrStaleGeneration", err)
	}
	if budget := l.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want a clean generation two budget", budget)
	}
	if _, ok := l.TargetInfo("core-01"); ok {
		t.Fatal("TargetInfo still reports a target of the previous generation")
	}
	fresh := takeLease(t, l, "core-01", "task-b", 4, 50, 90)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
}

func TestFreezeThawPausesScanning(t *testing.T) {
	l := impl.NewScanLease(leasePolicy())
	lease := takeLease(t, l, "web-04", "task-a", 3, 40, 60)
	frozen, err := l.FreezeState("containment")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "containment" || frozen.Generation != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen table at generation one", frozen)
	}
	if _, err := l.Admit("web-05", "task-b", 3, 40, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen table = %v, want ErrFrozen", err)
	}
	if _, err := l.Settle(lease.LeaseID, 10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("settlement on a frozen table = %v, want ErrFrozen", err)
	}
	if _, err := l.Renew(lease.LeaseID, 120); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("renewal on a frozen table = %v, want ErrFrozen", err)
	}
	if _, err := l.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	thawed, err := l.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" {
		t.Fatalf("ThawState = %+v, want a running table", thawed)
	}
	if _, err := l.Settle(lease.LeaseID, 40); err != nil {
		t.Fatalf("Settle after thaw: %v", err)
	}
	if _, err := l.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := l.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and one admission", stats)
	}
}

// Recovery scenarios: a snapshot resumes on another instance and a malformed
// payload leaves the previous lease table untouched.
func TestSnapshotRestoreKeepsLeaseState(t *testing.T) {
	policy := leasePolicy()
	policy.MaxPerTarget = 2
	l := impl.NewScanLease(policy)
	first := takeLease(t, l, "ids-07", "task-a", 4, 100, 90)
	second := takeLease(t, l, "dns-02", "task-a", 2, 60, 120)
	if _, err := l.Settle(first.LeaseID, 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewScanLease(impl.LeasePolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if budget := target.Budget(); budget.Used != 40 || budget.Remaining != 960 || budget.Limit != 1000 {
		t.Fatalf("Budget after restore = %+v, want forty used", budget)
	}
	if lease, ok := target.LeaseInfo(first.LeaseID); !ok || lease.Consumed != 40 || lease.Released {
		t.Fatalf("LeaseInfo after restore = %+v/%v, want forty consumed and still live", lease, ok)
	}
	if _, err := target.Settle(second.LeaseID, 60); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget after restoring settlement = %+v, want one hundred used", budget)
	}
}

func TestSnapshotRestoreRejectsBadPayloadAtomically(t *testing.T) {
	l := impl.NewScanLease(leasePolicy())
	lease := takeLease(t, l, "ids-07", "task-a", 4, 100, 90)
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewScanLease(leasePolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-scan-lease"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 0 || budget.Leases != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous table", i, budget)
		}
		if restored, ok := target.LeaseInfo(lease.LeaseID); !ok || restored.Released {
			t.Fatalf("LeaseInfo after rejected payload %d = %+v/%v, want the live lease", i, restored, ok)
		}
	}
}

// Concurrency scenarios use different target and task keys; the same key is
// exercised only by sequential admission tests.
func TestConcurrentDistinctTargetsScanIndependently(t *testing.T) {
	l := impl.NewScanLease(leasePolicy())
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = l.Admit(fmt.Sprintf("target-%02d", n), fmt.Sprintf("task-%02d", n), 2, 10, 60)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if targets := l.ListTargets(); len(targets) != writers {
		t.Fatalf("ListTargets = %+v, want %d targets", targets, writers)
	}
	if budget := l.Budget(); budget.Leases != writers || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want %d live leases and no settlement", budget, writers)
	}
}

func TestConcurrentDistinctLeasesSettleOnce(t *testing.T) {
	policy := leasePolicy()
	policy.MaxPerTarget = 8
	policy.MaxLeases = 8
	l := impl.NewScanLease(policy)
	tasks := []string{"k0", "k1", "k2", "k3", "k4", "k5", "k6", "k7"}
	group, err := l.AdmitBatch("salvo", tasks, 3, 10, 90)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	var wg sync.WaitGroup
	errs := make([]error, len(group))
	for i, lease := range group {
		wg.Add(1)
		go func(n int, leaseID string) {
			defer wg.Done()
			_, errs[n] = l.Settle(leaseID, 10)
		}(i, lease.LeaseID)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("settler %d: Settle: %v", i, err)
		}
	}
	if budget := l.Budget(); budget.Used != 80 || budget.Remaining != 920 {
		t.Fatalf("Budget = %+v, want eighty used", budget)
	}
	if stats := l.Stats(); stats.Settled != 8 {
		t.Fatalf("Stats = %+v, want eight settled leases", stats)
	}
}

// Wide scale: admission and settlement must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideScanLeaseMeetsLatencyAndMemoryBudget(t *testing.T) {
	const maxCompare = 36
	for _, targets := range []int{10000, 20000} {
		leases := targets * 3
		policy := impl.LeasePolicy{
			MaxTargets:   targets,
			MaxLeases:    leases,
			MaxPerTarget: 3,
			ProbeBudget:  leases * 4,
			MaxDepth:     10,
			MaxFindings:  1000,
			MaxTerm:      1 << 30,
			MaxCompares:  maxCompare,
		}
		l := impl.NewScanLease(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for tgt := 0; tgt < targets; tgt++ {
			targetID := fmt.Sprintf("target-%07d", tgt)
			for task := 0; task < 3; task++ {
				if _, err := l.Admit(targetID, fmt.Sprintf("task-%d", task), task+1, 2, 1000); err != nil {
					t.Fatalf("%d leases: Admit(%q,task-%d): %v", leases, targetID, task, err)
				}
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 80<<20 {
			t.Fatalf("%d leases use %d bytes, want at most 80 MiB", leases, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			slot := i % leases
			leaseID := fmt.Sprintf("target-%07d#task-%d", slot/3, slot%3)
			start := time.Now()
			view, err := l.Settle(leaseID, 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d leases: Settle(%q): %v", leases, leaseID, err)
			}
			if view.Compared <= 0 || view.Compared > maxCompare {
				t.Fatalf("%d leases: Settle compared %d records, want 1..%d", leases, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 340*time.Microsecond {
			t.Fatalf("%d leases p99 settle = %v, want at most 340us", leases, p99)
		}
		if stats := l.Stats(); stats.Leases != leases || stats.Admitted != int64(leases) {
			t.Fatalf("%d leases: Stats = %+v, want every lease counted", leases, stats)
		}
	}
}
