package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-security-capability-lease"
)

func leasePolicy() impl.CapabilityPolicy {
	return impl.CapabilityPolicy{
		MaxSubjects:   8,
		MaxLeases:     16,
		MaxPerSubject: 4,
		LeaseBudget:   1000,
		MaxUnits:      200,
		MaxTTL:        600,
		MaxBatch:      4,
		MaxCompares:   12,
	}
}

func grantCapability(t *testing.T, l *impl.CapabilityLease, subjectID, capability string, units, ttl int) impl.LeaseView {
	t.Helper()
	lease, err := l.Admit(subjectID, capability, units, ttl)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d): %v", subjectID, capability, units, ttl, err)
	}
	return lease
}

// Grant scenarios: a capability lease carries units and a deadline, repeated
// subject-capability pairs are refused, and a batch respects the ceiling.
func TestApplyPolicyReplacesAndRejectsBounds(t *testing.T) {
	l := impl.NewCapabilityLease(leasePolicy())
	next := impl.CapabilityPolicy{
		MaxSubjects:   12,
		MaxLeases:     24,
		MaxPerSubject: 6,
		LeaseBudget:   1500,
		MaxUnits:      300,
		MaxTTL:        900,
		MaxBatch:      6,
		MaxCompares:   20,
	}
	if err := l.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := l.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
	cases := []impl.CapabilityPolicy{
		{MaxSubjects: 0, MaxLeases: 24, MaxPerSubject: 6, LeaseBudget: 1500, MaxUnits: 300, MaxTTL: 900, MaxBatch: 6, MaxCompares: 20},
		{MaxSubjects: 12, MaxLeases: 0, MaxPerSubject: 6, LeaseBudget: 1500, MaxUnits: 300, MaxTTL: 900, MaxBatch: 6, MaxCompares: 20},
		{MaxSubjects: 12, MaxLeases: 24, MaxPerSubject: 0, LeaseBudget: 1500, MaxUnits: 300, MaxTTL: 900, MaxBatch: 6, MaxCompares: 20},
		{MaxSubjects: 12, MaxLeases: 24, MaxPerSubject: 6, LeaseBudget: 0, MaxUnits: 300, MaxTTL: 900, MaxBatch: 6, MaxCompares: 20},
		{MaxSubjects: 12, MaxLeases: 24, MaxPerSubject: 6, LeaseBudget: 1500, MaxUnits: 300, MaxTTL: 0, MaxBatch: 6, MaxCompares: 20},
		{MaxSubjects: 12, MaxLeases: 24, MaxPerSubject: 6, LeaseBudget: 1500, MaxUnits: 300, MaxTTL: 900, MaxBatch: 0, MaxCompares: 20},
		{MaxSubjects: 12, MaxLeases: 24, MaxPerSubject: 6, LeaseBudget: 1500, MaxUnits: 300, MaxTTL: 900, MaxBatch: 6, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := l.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := l.Policy(); got != next {
		t.Fatalf("Policy = %+v, want the accepted bounds after every rejection", got)
	}
}

func TestAdmitGrantsCapabilityLease(t *testing.T) {
	l := impl.NewCapabilityLease(leasePolicy())
	lease := grantCapability(t, l, "svc-auth", "read", 100, 120)
	if lease.LeaseID != "svc-auth#read" || lease.SubjectID != "svc-auth" || lease.Capability != "read" {
		t.Fatalf("Admit = %+v, want the read lease of svc-auth", lease)
	}
	if lease.Units != 100 || lease.Consumed != 0 || lease.Deadline != 120 || lease.Generation != 1 || lease.Exhausted {
		t.Fatalf("Admit = %+v, want a fresh generation-one lease", lease)
	}
	subject, ok := l.SubjectInfo("svc-auth")
	if !ok || subject.Leases != 1 || subject.Consumed != 0 || subject.Generation != 1 {
		t.Fatalf("SubjectInfo = %+v/%v, want one live lease", subject, ok)
	}
	if budget := l.Budget(); budget.Limit != 1000 || budget.Used != 0 || budget.Remaining != 1000 || budget.Subjects != 1 || budget.Leases != 1 {
		t.Fatalf("Budget = %+v, want the untouched lease budget", budget)
	}
	if stats := l.Stats(); stats.Granted != 1 || stats.Subjects != 1 || stats.Leases != 1 {
		t.Fatalf("Stats = %+v, want one granted lease", stats)
	}
}

func TestAdmitRejectsDuplicateSubjectCapability(t *testing.T) {
	l := impl.NewCapabilityLease(leasePolicy())
	grantCapability(t, l, "svc-auth", "read", 100, 120)
	cases := []struct {
		subjectID  string
		capability string
		units      int
		ttl        int
		want       error
	}{
		{"svc-auth", "read", 50, 120, impl.ErrLeaseExists},
		{"", "read", 50, 120, impl.ErrInvalidArgument},
		{"svc-auth", "", 50, 120, impl.ErrInvalidArgument},
		{"svc-auth", "write", 0, 120, impl.ErrInvalidArgument},
		{"svc-auth", "write", 50, 0, impl.ErrInvalidArgument},
		{"svc-auth", "write", 50, 601, impl.ErrDeadlineRange},
	}
	for i, item := range cases {
		if _, err := l.Admit(item.subjectID, item.capability, item.units, item.ttl); !errors.Is(err, item.want) {
			t.Fatalf("case %d: Admit = %v, want %v", i, err, item.want)
		}
	}
	if subject, ok := l.SubjectInfo("svc-auth"); !ok || subject.Leases != 1 {
		t.Fatalf("SubjectInfo = %+v/%v, want the single accepted lease", subject, ok)
	}
	if stats := l.Stats(); stats.Rejected != 6 || stats.Granted != 1 {
		t.Fatalf("Stats = %+v, want six rejections and one grant", stats)
	}
}

func TestAdmitBatchHonoursPerSubjectCeiling(t *testing.T) {
	policy := leasePolicy()
	policy.MaxSubjects = 4
	policy.MaxLeases = 8
	policy.MaxPerSubject = 3
	l := impl.NewCapabilityLease(policy)
	batch, err := l.AdmitBatch("svc-batch", []string{"read", "write", "exec"}, 50, 120)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if len(batch) != 3 {
		t.Fatalf("AdmitBatch returned %d leases, want 3", len(batch))
	}
	for i, lease := range batch {
		if lease.SubjectID != "svc-batch" || lease.Capability == "" || lease.Units != 50 || lease.Exhausted {
			t.Fatalf("AdmitBatch lease %d = %+v, want a live batch lease", i, lease)
		}
	}
	if _, err := l.AdmitBatch("svc-batch", []string{"audit"}, 50, 120); !errors.Is(err, impl.ErrSubjectCap) {
		t.Fatalf("batch over the per-subject ceiling = %v, want ErrSubjectCap", err)
	}
	if _, err := l.AdmitBatch("svc-batch", nil, 50, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty batch = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.AdmitBatch("svc-batch", []string{"read", "read"}, 50, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("batch with a repeated capability = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.AdmitBatch("svc-batch", []string{"a", "b", "c", "d"}, 50, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("batch wider than the policy = %v, want ErrInvalidArgument", err)
	}
	if subject, ok := l.SubjectInfo("svc-batch"); !ok || subject.Leases != 3 {
		t.Fatalf("SubjectInfo = %+v/%v, want three live leases", subject, ok)
	}
}

// Use scenarios: a use event consumes units and extends the deadline, a replay
// or overdraft leaves the budget alone, and a subject settles as a unit.
func TestSettleConsumesLeaseUnits(t *testing.T) {
	l := impl.NewCapabilityLease(leasePolicy())
	lease := grantCapability(t, l, "svc-impact", "write", 100, 90)
	first, err := l.Settle(lease.LeaseID, 40, 180)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Consumed != 40 || first.Remaining != 60 || first.Lease.Deadline != 180 || first.Lease.Exhausted {
		t.Fatalf("Settle = %+v, want forty used and the deadline moved", first)
	}
	if first.Compared < 0 || first.Compared > 12 {
		t.Fatalf("Settle compared %d records, want 0..12", first.Compared)
	}
	if budget := l.Budget(); budget.Used != 40 || budget.Remaining != 960 {
		t.Fatalf("Budget = %+v, want forty used", budget)
	}
	second, err := l.Settle(lease.LeaseID, 60, 240)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || !second.Lease.Exhausted || second.Lease.Deadline != 240 {
		t.Fatalf("second Settle = %+v, want the lease exhausted", second)
	}
	if budget := l.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget = %+v, want one hundred used", budget)
	}
	if stats := l.Stats(); stats.Settled != 1 || stats.Compares <= 0 {
		t.Fatalf("Stats = %+v, want one settled lease and non-zero comparisons", stats)
	}
}

func TestSettleRejectsOverdraftAndReplay(t *testing.T) {
	l := impl.NewCapabilityLease(leasePolicy())
	lease := grantCapability(t, l, "svc-recoil", "exec", 50, 60)
	if _, err := l.Settle(lease.LeaseID, 70, 120); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("use event over the lease units = %v, want ErrOverdraft", err)
	}
	if _, err := l.Settle("ghost#read", 10, 120); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("use event on an unknown lease = %v, want ErrLeaseMissing", err)
	}
	if _, err := l.Settle(lease.LeaseID, 0, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero use event = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.Settle(lease.LeaseID, 10, 60); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("deadline that does not advance = %v, want ErrDeadlineRange", err)
	}
	if _, err := l.Settle(lease.LeaseID, 50, 120); err != nil {
		t.Fatalf("full use event: %v", err)
	}
	if _, err := l.Settle(lease.LeaseID, 10, 180); !errors.Is(err, impl.ErrLeaseExhausted) {
		t.Fatalf("use event after exhaustion = %v, want ErrLeaseExhausted", err)
	}
	if budget := l.Budget(); budget.Used != 50 || budget.Remaining != 950 {
		t.Fatalf("Budget = %+v, want fifty used after rejected retries", budget)
	}
}

func TestSettleSubjectSettlesLiveLeases(t *testing.T) {
	policy := leasePolicy()
	policy.MaxPerSubject = 3
	l := impl.NewCapabilityLease(policy)
	if _, err := l.AdmitBatch("svc-multi", []string{"read", "write", "exec"}, 30, 90); err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	views, err := l.SettleSubject("svc-multi", 10, 150)
	if err != nil {
		t.Fatalf("SettleSubject: %v", err)
	}
	if len(views) != 3 {
		t.Fatalf("SettleSubject returned %d settlements, want 3", len(views))
	}
	for i, view := range views {
		if view.Consumed != 10 || view.Remaining != 20 || view.Lease.Deadline != 150 {
			t.Fatalf("settlement %d = %+v, want ten used and the deadline moved", i, view)
		}
	}
	if budget := l.Budget(); budget.Used != 30 || budget.Remaining != 970 {
		t.Fatalf("Budget = %+v, want thirty used across the subject", budget)
	}
	if _, err := l.SettleSubject("svc-missing", 10, 150); !errors.Is(err, impl.ErrSubjectMissing) {
		t.Fatalf("settlement of an unknown subject = %v, want ErrSubjectMissing", err)
	}
	if _, err := l.SettleSubject("svc-multi", 0, 150); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero subject settlement = %v, want ErrInvalidArgument", err)
	}
}

// Expiry and rotation scenarios: a deadline revokes the lease, a new
// generation drops the old one, and freezing holds the whole table.
func TestExpireRevokesLeasesAndReclaimsUnits(t *testing.T) {
	l := impl.NewCapabilityLease(leasePolicy())
	short := grantCapability(t, l, "svc-a", "read", 30, 40)
	long := grantCapability(t, l, "svc-b", "write", 70, 90)
	if _, err := l.Settle(long.LeaseID, 20, 120); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	view, err := l.Expire(60)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if view.Now != 60 || view.Leases != 1 || view.Subjects != 1 || view.Released != 30 || view.Generation != 1 {
		t.Fatalf("Expire = %+v, want one lease and thirty units released", view)
	}
	if _, ok := l.LeaseInfo(short.LeaseID); ok {
		t.Fatalf("LeaseInfo(%q) still reports the revoked lease", short.LeaseID)
	}
	if _, ok := l.LeaseInfo(long.LeaseID); !ok {
		t.Fatalf("LeaseInfo(%q) lost a lease inside its deadline", long.LeaseID)
	}
	if budget := l.Budget(); budget.Used != 20 || budget.Remaining != 980 || budget.Leases != 1 {
		t.Fatalf("Budget = %+v, want twenty used and the released units back", budget)
	}
	subjects := l.ListSubjects()
	if len(subjects) != 1 || subjects[0].SubjectID != "svc-b" {
		t.Fatalf("ListSubjects = %+v, want the subject with a live lease", subjects)
	}
	if stats := l.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired lease", stats)
	}
}

func TestRotateDropsPreviousGenerationLeases(t *testing.T) {
	l := impl.NewCapabilityLease(leasePolicy())
	lease := grantCapability(t, l, "svc-c", "write", 80, 120)
	view, err := l.Rotate(120)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if view.Generation != 2 || view.Released != 1 || view.Budget != 1000 || view.Now != 120 {
		t.Fatalf("Rotate = %+v, want generation two and one released lease", view)
	}
	if l.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", l.Generation())
	}
	if _, err := l.Settle(lease.LeaseID, 10, 180); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("use event on an old-generation lease = %v, want ErrStaleGeneration", err)
	}
	if budget := l.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want a clean generation two budget", budget)
	}
	fresh := grantCapability(t, l, "svc-c", "write", 50, 90)
	if fresh.Generation != 2 || fresh.LeaseID != "svc-c#write" {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
}

func TestFreezeThawStopsNewCapabilities(t *testing.T) {
	l := impl.NewCapabilityLease(leasePolicy())
	frozen, err := l.FreezeState("cap-incident")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "cap-incident" || frozen.Generation != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen table at generation one", frozen)
	}
	if _, err := l.Admit("svc-d", "read", 10, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("grant on a frozen table = %v, want ErrFrozen", err)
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
	lease := grantCapability(t, l, "svc-d", "read", 40, 60)
	if lease.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want generation one", lease)
	}
	if _, err := l.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := l.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Granted != 1 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and one grant", stats)
	}
}

// Recovery scenarios: an opaque snapshot resumes on another instance and a
// malformed payload leaves the previous table untouched.
func TestSnapshotRestoreKeepsLeaseState(t *testing.T) {
	policy := leasePolicy()
	policy.MaxPerSubject = 2
	l := impl.NewCapabilityLease(policy)
	first := grantCapability(t, l, "svc-x", "read", 100, 90)
	second := grantCapability(t, l, "svc-y", "write", 60, 120)
	if _, err := l.Settle(first.LeaseID, 40, 180); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewCapabilityLease(impl.CapabilityPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if budget := target.Budget(); budget.Used != 40 || budget.Remaining != 960 || budget.Limit != 1000 {
		t.Fatalf("Budget after restore = %+v, want forty used", budget)
	}
	if lease, ok := target.LeaseInfo(first.LeaseID); !ok || lease.Consumed != 40 || lease.Deadline != 180 || lease.Exhausted {
		t.Fatalf("LeaseInfo after restore = %+v/%v, want forty used and still live", lease, ok)
	}
	if _, err := target.Settle(second.LeaseID, 60, 240); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget after restoring settlement = %+v, want one hundred used", budget)
	}
}

func TestSnapshotRestoreRejectsBadPayloadAtomically(t *testing.T) {
	l := impl.NewCapabilityLease(leasePolicy())
	lease := grantCapability(t, l, "svc-x", "read", 100, 90)
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewCapabilityLease(leasePolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-capability-lease"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 0 || budget.Leases != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous table", i, budget)
		}
		if restored, ok := target.LeaseInfo(lease.LeaseID); !ok || restored.Exhausted {
			t.Fatalf("LeaseInfo after rejected payload %d = %+v/%v, want the live lease", i, restored, ok)
		}
	}
}

// Concurrency scenarios use different subjects; the repeated subject-capability
// pair is the only same-key case.
func TestConcurrentDistinctSubjectsAdmitIndependently(t *testing.T) {
	l := impl.NewCapabilityLease(leasePolicy())
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = l.Admit(fmt.Sprintf("svc-%02d", n), "read", 10, 60)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if subjects := l.ListSubjects(); len(subjects) != writers {
		t.Fatalf("ListSubjects = %+v, want %d subjects", subjects, writers)
	}
	if budget := l.Budget(); budget.Leases != writers || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want %d live leases and no settlement", budget, writers)
	}
}

func TestConcurrentSameSubjectCapabilityIsGrantedOnce(t *testing.T) {
	l := impl.NewCapabilityLease(leasePolicy())
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = l.Admit("svc-dup", "read", 50, 90)
		}(i)
	}
	wg.Wait()
	granted, refused := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			granted++
		case errors.Is(err, impl.ErrLeaseExists):
			refused++
		default:
			t.Fatalf("concurrent grant = %v, want nil or ErrLeaseExists", err)
		}
	}
	if granted != 1 || refused != 1 {
		t.Fatalf("concurrent grants = %d granted / %d refused, want 1/1", granted, refused)
	}
	if subject, ok := l.SubjectInfo("svc-dup"); !ok || subject.Leases != 1 {
		t.Fatalf("SubjectInfo = %+v/%v, want the capability granted once", subject, ok)
	}
	if budget := l.Budget(); budget.Leases != 1 {
		t.Fatalf("Budget = %+v, want one live lease", budget)
	}
}

// Wide scale: grants and use events must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideCapabilityLeaseMeetsMemoryBudget(t *testing.T) {
	const maxCompare = 7
	for _, total := range []int{40000, 80000} {
		policy := impl.CapabilityPolicy{
			MaxSubjects:   total,
			MaxLeases:     total,
			MaxPerSubject: 1,
			LeaseBudget:   total * 4,
			MaxUnits:      1 << 30,
			MaxTTL:        1 << 30,
			MaxBatch:      1,
			MaxCompares:   maxCompare,
		}
		l := impl.NewCapabilityLease(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			subjectID := fmt.Sprintf("subject-%07d", i)
			if _, err := l.Admit(subjectID, "read", 2, 1000); err != nil {
				t.Fatalf("%d leases: Admit(%q): %v", total, subjectID, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 136<<20 {
			t.Fatalf("%d leases use %d bytes, want at most 136 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			leaseID := fmt.Sprintf("subject-%07d#read", i%total)
			start := time.Now()
			view, err := l.Settle(leaseID, 1, 2000)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d leases: Settle(%q): %v", total, leaseID, err)
			}
			if view.Compared <= 0 || view.Compared > maxCompare {
				t.Fatalf("%d leases: Settle compared %d records, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 520*time.Microsecond {
			t.Fatalf("%d leases p99 settle = %v, want at most 520us", total, p99)
		}
		if stats := l.Stats(); stats.Leases != total || stats.Granted != int64(total) {
			t.Fatalf("%d leases: Stats = %+v, want every lease counted", total, stats)
		}
	}
}
