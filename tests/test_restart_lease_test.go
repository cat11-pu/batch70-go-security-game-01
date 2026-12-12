package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-infra-restart-lease"
)

func restartPolicy() impl.RestartPolicy {
	return impl.RestartPolicy{
		MaxInstances:   8,
		MaxLeases:      16,
		MaxPerInstance: 1,
		DrainBudget:    1000,
		MaxConnections: 400,
		MaxDrain:       600,
		MaxCompares:    64,
	}
}

func holdRestartLease(t *testing.T, l *impl.RestartLease, instanceID string, connections, deadline int) impl.LeaseView {
	t.Helper()
	view, err := l.Admit(instanceID, connections, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%d,%d): %v", instanceID, connections, deadline, err)
	}
	return view
}

// Admission scenarios: a restart lease is held against the shared drain
// budget, repeated instance keys are rejected, and grouped admission respects
// the per-instance ceiling.
func TestApplyPolicyReplacesDrainBounds(t *testing.T) {
	l := impl.NewRestartLease(restartPolicy())
	next := impl.RestartPolicy{
		MaxInstances:   12,
		MaxLeases:      24,
		MaxPerInstance: 2,
		DrainBudget:    1500,
		MaxConnections: 500,
		MaxDrain:       900,
		MaxCompares:    96,
	}
	if err := l.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := l.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	l := impl.NewRestartLease(restartPolicy())
	cases := []impl.RestartPolicy{
		{MaxInstances: 0, MaxLeases: 16, MaxPerInstance: 1, DrainBudget: 1000, MaxConnections: 400, MaxDrain: 600, MaxCompares: 64},
		{MaxInstances: 8, MaxLeases: 0, MaxPerInstance: 1, DrainBudget: 1000, MaxConnections: 400, MaxDrain: 600, MaxCompares: 64},
		{MaxInstances: 8, MaxLeases: 16, MaxPerInstance: 0, DrainBudget: 1000, MaxConnections: 400, MaxDrain: 600, MaxCompares: 64},
		{MaxInstances: 8, MaxLeases: 16, MaxPerInstance: 1, DrainBudget: 0, MaxConnections: 400, MaxDrain: 600, MaxCompares: 64},
		{MaxInstances: 8, MaxLeases: 16, MaxPerInstance: 1, DrainBudget: 1000, MaxConnections: 0, MaxDrain: 600, MaxCompares: 64},
		{MaxInstances: 8, MaxLeases: 16, MaxPerInstance: 1, DrainBudget: 1000, MaxConnections: 400, MaxDrain: 600, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := l.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := l.Policy(); got != restartPolicy() {
		t.Fatalf("Policy = %+v, want the original bounds after every rejection", got)
	}
}

func TestAdmitHoldsLeaseAndReservesConnections(t *testing.T) {
	l := impl.NewRestartLease(restartPolicy())
	lease := holdRestartLease(t, l, "api-01", 120, 90)
	if lease.LeaseID == "" || lease.InstanceID != "api-01" || lease.Connections != 120 || lease.Generation != 1 || lease.Settled {
		t.Fatalf("Admit = %+v, want a live restart lease at generation one", lease)
	}
	if lease.Drained != 0 || lease.Deadline != 90 {
		t.Fatalf("Admit = %+v, want an untouched lease with the requested deadline", lease)
	}
	instance, ok := l.InstanceInfo("api-01")
	if !ok || instance.Connections != 120 || instance.Leases != 1 || instance.Generation != 1 {
		t.Fatalf("InstanceInfo = %+v/%v, want one live lease and its connections", instance, ok)
	}
	budget := l.Budget()
	if budget.Limit != 1000 || budget.Used != 120 || budget.Remaining != 880 || budget.Leases != 1 {
		t.Fatalf("Budget = %+v, want one hundred twenty connections reserved", budget)
	}
	if stats := l.Stats(); stats.Admitted != 1 || stats.Instances != 1 || stats.Leases != 1 {
		t.Fatalf("Stats = %+v, want one admitted lease", stats)
	}
}

func TestAdmitRejectsDuplicateInstanceAndBadRanges(t *testing.T) {
	l := impl.NewRestartLease(restartPolicy())
	holdRestartLease(t, l, "api-02", 100, 60)
	if _, err := l.Admit("api-02", 100, 60); !errors.Is(err, impl.ErrLeaseCap) {
		t.Fatalf("second lease on the same instance = %v, want ErrLeaseCap", err)
	}
	if _, err := l.Admit("api-03", 500, 60); !errors.Is(err, impl.ErrConnectionRange) {
		t.Fatalf("connections over the policy range = %v, want ErrConnectionRange", err)
	}
	if _, err := l.Admit("api-03", 0, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero connections = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.Admit("api-03", 100, 0); !errors.Is(err, impl.ErrDrainRange) {
		t.Fatalf("deadline at point zero = %v, want ErrDrainRange", err)
	}
	if _, err := l.Admit("", 100, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty instance identifier = %v, want ErrInvalidArgument", err)
	}
	if instance, ok := l.InstanceInfo("api-04"); ok || instance.Leases != 0 {
		t.Fatalf("InstanceInfo after rejected admissions = %+v/%v, want no instance", instance, ok)
	}
	if stats := l.Stats(); stats.Rejected != 5 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want five rejections and one admission", stats)
	}
}

func TestAdmitBatchHonoursPerInstanceCeiling(t *testing.T) {
	policy := restartPolicy()
	policy.MaxInstances = 4
	policy.MaxLeases = 8
	policy.MaxPerInstance = 3
	l := impl.NewRestartLease(policy)
	group, err := l.AdmitBatch("worker", 3, 40, 120)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if len(group) != 3 {
		t.Fatalf("AdmitBatch returned %d leases, want 3", len(group))
	}
	for i, lease := range group {
		if lease.InstanceID != "worker" || lease.Connections != 40 || lease.Settled {
			t.Fatalf("AdmitBatch lease %d = %+v, want a live worker lease", i, lease)
		}
	}
	if _, err := l.AdmitBatch("worker", 1, 40, 120); !errors.Is(err, impl.ErrLeaseCap) {
		t.Fatalf("batch over the per-instance ceiling = %v, want ErrLeaseCap", err)
	}
	if _, err := l.AdmitBatch("worker", 0, 40, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty batch = %v, want ErrInvalidArgument", err)
	}
	if instance, ok := l.InstanceInfo("worker"); !ok || instance.Leases != 3 {
		t.Fatalf("InstanceInfo = %+v/%v, want three live leases", instance, ok)
	}
}

// Settlement scenarios: drained connections are returned to the shared
// budget, a fully drained lease closes, and replays or overdrafts leave the
// budget alone.
func TestSettleReturnsDrainedConnections(t *testing.T) {
	l := impl.NewRestartLease(restartPolicy())
	lease := holdRestartLease(t, l, "api-05", 100, 90)
	first, err := l.Settle(lease.LeaseID, 40)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Drained != 40 || first.Remaining != 60 || first.Lease.Settled {
		t.Fatalf("Settle = %+v, want forty drained and sixty left", first)
	}
	if first.Compared < 0 || first.Compared > 64 {
		t.Fatalf("Settle compared %d records, want 0..64", first.Compared)
	}
	if budget := l.Budget(); budget.Used != 60 || budget.Remaining != 940 {
		t.Fatalf("Budget = %+v, want sixty connections still reserved", budget)
	}
	second, err := l.Settle(lease.LeaseID, 60)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || !second.Lease.Settled {
		t.Fatalf("second Settle = %+v, want the lease drained", second)
	}
	if budget := l.Budget(); budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want the whole reservation back", budget)
	}
	if stats := l.Stats(); stats.Settled != 1 || stats.Compared <= 0 {
		t.Fatalf("Stats = %+v, want one drained lease and non-zero comparisons", stats)
	}
}

func TestSettleRejectsOverdraftAndReplay(t *testing.T) {
	l := impl.NewRestartLease(restartPolicy())
	lease := holdRestartLease(t, l, "api-06", 50, 60)
	if _, err := l.Settle(lease.LeaseID, 70); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the remaining connections = %v, want ErrOverdraft", err)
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
	if budget := l.Budget(); budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want no reservation after rejected retries", budget)
	}
}

// Expiry scenarios: a lease inside its drain window survives, a lease at its
// deadline closes, and the instances with live connections are recorded.
func TestExpireKeepsLeaseWhileConnectionsRemain(t *testing.T) {
	l := impl.NewRestartLease(restartPolicy())
	lease := holdRestartLease(t, l, "api-07", 40, 60)
	view := l.Expire(50)
	if view.Now != 50 || view.Leases != 0 || view.Released != 0 || view.Forced != 0 {
		t.Fatalf("Expire before the deadline = %+v, want nothing released", view)
	}
	if live, ok := l.LeaseInfo(lease.LeaseID); !ok || live.Settled {
		t.Fatalf("LeaseInfo = %+v/%v, want the lease still draining", live, ok)
	}
	if budget := l.Budget(); budget.Used != 40 || budget.Remaining != 960 {
		t.Fatalf("Budget = %+v, want the reservation untouched", budget)
	}
	if stats := l.Stats(); stats.Expired != 0 {
		t.Fatalf("Stats = %+v, want no expiry before the deadline", stats)
	}
}

func TestExpireClosesLeaseAtDeadlineAndForcesOffline(t *testing.T) {
	l := impl.NewRestartLease(restartPolicy())
	short := holdRestartLease(t, l, "api-08", 30, 40)
	long := holdRestartLease(t, l, "api-09", 70, 90)
	view := l.Expire(60)
	if view.Now != 60 || view.Leases != 1 || view.Instances != 1 || view.Released != 30 || view.Forced != 1 {
		t.Fatalf("Expire = %+v, want one forced lease with thirty connections released", view)
	}
	if _, ok := l.LeaseInfo(short.LeaseID); ok {
		t.Fatalf("LeaseInfo(%q) still reports the expired lease", short.LeaseID)
	}
	if _, ok := l.LeaseInfo(long.LeaseID); !ok {
		t.Fatalf("LeaseInfo(%q) lost a lease inside its drain window", long.LeaseID)
	}
	if budget := l.Budget(); budget.Used != 70 || budget.Remaining != 930 || budget.Leases != 1 {
		t.Fatalf("Budget = %+v, want only the long lease reserved", budget)
	}
	if instances := l.ListInstances(); len(instances) != 1 || instances[0].InstanceID != "api-09" {
		t.Fatalf("ListInstances = %+v, want the instance still draining", instances)
	}
	if stats := l.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired lease", stats)
	}
}

func TestRotateDropsPreviousGenerationLeases(t *testing.T) {
	l := impl.NewRestartLease(restartPolicy())
	lease := holdRestartLease(t, l, "api-10", 80, 120)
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
	fresh := holdRestartLease(t, l, "api-10", 50, 90)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
}

func TestFreezeThawStopsRestartAndSettlement(t *testing.T) {
	l := impl.NewRestartLease(restartPolicy())
	frozen, err := l.FreezeState("release-hold")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "release-hold" || frozen.Generation != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen lease at generation one", frozen)
	}
	if _, err := l.Admit("api-11", 30, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen lease = %v, want ErrFrozen", err)
	}
	if _, err := l.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	thawed, err := l.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" {
		t.Fatalf("ThawState = %+v, want a running lease", thawed)
	}
	lease := holdRestartLease(t, l, "api-11", 30, 60)
	if lease.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want generation one", lease)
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
func TestSnapshotRestoreKeepsRestartState(t *testing.T) {
	policy := restartPolicy()
	policy.MaxPerInstance = 2
	l := impl.NewRestartLease(policy)
	first := holdRestartLease(t, l, "api-12", 100, 90)
	second := holdRestartLease(t, l, "api-13", 60, 120)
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

	target := impl.NewRestartLease(impl.RestartPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if budget := target.Budget(); budget.Used != 120 || budget.Remaining != 880 || budget.Limit != 1000 {
		t.Fatalf("Budget after restore = %+v, want one hundred twenty connections reserved", budget)
	}
	if lease, ok := target.LeaseInfo(first.LeaseID); !ok || lease.Drained != 40 || lease.Settled {
		t.Fatalf("LeaseInfo after restore = %+v/%v, want forty drained and still live", lease, ok)
	}
	if _, err := target.Settle(second.LeaseID, 60); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 60 || budget.Remaining != 940 {
		t.Fatalf("Budget after restoring settlement = %+v, want sixty connections reserved", budget)
	}
}

func TestSnapshotRestoreRejectsBadPayloadAtomically(t *testing.T) {
	l := impl.NewRestartLease(restartPolicy())
	lease := holdRestartLease(t, l, "api-14", 90, 90)
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewRestartLease(restartPolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-restart-lease"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 90 || budget.Leases != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous table", i, budget)
		}
		if restored, ok := target.LeaseInfo(lease.LeaseID); !ok || restored.Settled {
			t.Fatalf("LeaseInfo after rejected payload %d = %+v/%v, want the live lease", i, restored, ok)
		}
	}
}

// Concurrency scenarios use different instance keys and different leases; the
// same key is exercised only by sequential admission tests.
func TestConcurrentDistinctInstancesAdmitIndependently(t *testing.T) {
	l := impl.NewRestartLease(restartPolicy())
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = l.Admit(fmt.Sprintf("inst-%02d", n), 10, 60)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if instances := l.ListInstances(); len(instances) != writers {
		t.Fatalf("ListInstances = %+v, want %d instances", instances, writers)
	}
	if budget := l.Budget(); budget.Leases != writers || budget.Used != writers*10 {
		t.Fatalf("Budget = %+v, want %d leases reserved", budget, writers)
	}
}

func TestConcurrentDistinctLeasesSettleOnce(t *testing.T) {
	policy := restartPolicy()
	policy.MaxPerInstance = 8
	policy.MaxLeases = 8
	l := impl.NewRestartLease(policy)
	group, err := l.AdmitBatch("pool", 8, 10, 90)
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
	if budget := l.Budget(); budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want every reservation returned", budget)
	}
	if stats := l.Stats(); stats.Settled != 8 {
		t.Fatalf("Stats = %+v, want eight drained leases", stats)
	}
}

// Wide scale: admission and settlement must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideRestartLeaseMeetsLatencyBudget(t *testing.T) {
	const maxCompare = 30
	for _, instances := range []int{22500, 45000} {
		policy := impl.RestartPolicy{
			MaxInstances:   instances,
			MaxLeases:      instances * 2,
			MaxPerInstance: 2,
			DrainBudget:    instances * 8,
			MaxConnections: 400,
			MaxDrain:       1 << 30,
			MaxCompares:    maxCompare,
		}
		l := impl.NewRestartLease(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < instances; i++ {
			instanceID := fmt.Sprintf("inst-%07d", i)
			group, err := l.AdmitBatch(instanceID, 2, 10, 1000)
			if err != nil {
				t.Fatalf("%d instances: AdmitBatch(%q): %v", instances, instanceID, err)
			}
			if len(group) != 2 {
				t.Fatalf("%d instances: AdmitBatch(%q) returned %d leases, want 2", instances, instanceID, len(group))
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 92<<20 {
			t.Fatalf("%d instances use %d bytes, want at most 92 MiB", instances, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			leaseID := fmt.Sprintf("inst-%07d#1", i%instances)
			start := time.Now()
			view, err := l.Settle(leaseID, 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d instances: Settle(%q): %v", instances, leaseID, err)
			}
			if view.Compared <= 0 || view.Compared > maxCompare {
				t.Fatalf("%d instances: Settle compared %d records, want 1..%d", instances, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 330*time.Microsecond {
			t.Fatalf("%d instances p99 settle = %v, want at most 330us", instances, p99)
		}
		if stats := l.Stats(); stats.Leases != instances*2 || stats.Admitted != int64(instances*2) {
			t.Fatalf("%d instances: Stats = %+v, want every lease counted", instances, stats)
		}
	}
}
