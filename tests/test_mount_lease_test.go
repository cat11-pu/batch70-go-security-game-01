package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-security-mount-lease"
)

func leasePolicy() impl.LeasePolicy {
	return impl.LeasePolicy{
		MaxNamespaces:         8,
		MaxLeases:             16,
		MaxLeasesPerNamespace: 1,
		MountBudget:           1400,
		MaxPriority:           7,
		MaxTerm:               900,
		MaxCompares:           40,
	}
}

func takeLease(t *testing.T, m *impl.MountLease, namespaceID, mountPoint string, priority, reserved, expiresAt int) impl.LeaseView {
	t.Helper()
	view, err := m.Admit(namespaceID, mountPoint, priority, reserved, expiresAt)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d,%d): %v", namespaceID, mountPoint, priority, reserved, expiresAt, err)
	}
	return view
}

// Policy and admission scenarios: bounds replace as a unit, one namespace key
// holds one live lease, and grouped admission respects the namespace ceiling.
func TestApplyPolicyReplacementKeepsBoundsOnReject(t *testing.T) {
	m := impl.NewMountLease(leasePolicy())
	next := impl.LeasePolicy{
		MaxNamespaces:         16,
		MaxLeases:             32,
		MaxLeasesPerNamespace: 2,
		MountBudget:           2400,
		MaxPriority:           10,
		MaxTerm:               1200,
		MaxCompares:           80,
	}
	if err := m.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := m.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
	bad := []impl.LeasePolicy{
		{MaxNamespaces: 0, MaxLeases: 16, MaxLeasesPerNamespace: 1, MountBudget: 1400, MaxPriority: 7, MaxTerm: 900, MaxCompares: 40},
		{MaxNamespaces: 8, MaxLeases: 0, MaxLeasesPerNamespace: 1, MountBudget: 1400, MaxPriority: 7, MaxTerm: 900, MaxCompares: 40},
		{MaxNamespaces: 8, MaxLeases: 16, MaxLeasesPerNamespace: 0, MountBudget: 1400, MaxPriority: 7, MaxTerm: 900, MaxCompares: 40},
		{MaxNamespaces: 8, MaxLeases: 16, MaxLeasesPerNamespace: 1, MountBudget: 0, MaxPriority: 7, MaxTerm: 900, MaxCompares: 40},
		{MaxNamespaces: 8, MaxLeases: 16, MaxLeasesPerNamespace: 1, MountBudget: 1400, MaxPriority: 7, MaxTerm: 900, MaxCompares: 0},
	}
	for i, policy := range bad {
		if err := m.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := m.Policy(); got != next {
		t.Fatalf("Policy = %+v, want the replaced bounds after every rejection", got)
	}
}

func TestAdmitTakesNamespaceLease(t *testing.T) {
	m := impl.NewMountLease(leasePolicy())
	lease := takeLease(t, m, "tenant-a", "/srv/data", 4, 90, 300)
	if lease.LeaseID == "" || lease.NamespaceID != "tenant-a" || lease.MountPoint != "/srv/data" {
		t.Fatalf("Admit = %+v, want a lease tied to the namespace and the mount point", lease)
	}
	if lease.Priority != 4 || lease.Reserved != 90 || lease.Generation != 1 || lease.Settled {
		t.Fatalf("Admit = %+v, want a live lease at generation one", lease)
	}
	if lease.Renewals != 0 || lease.ExpiresAt != 300 {
		t.Fatalf("Admit = %+v, want a fresh lease with the requested expiry", lease)
	}
	namespace, ok := m.NamespaceInfo("tenant-a")
	if !ok || namespace.Leases != 1 || namespace.Reserved != 90 || namespace.Generation != 1 {
		t.Fatalf("NamespaceInfo = %+v/%v, want one live lease at generation one", namespace, ok)
	}
	budget := m.Budget()
	if budget.Limit != 1400 || budget.Used != 0 || budget.Remaining != 1400 || budget.Leases != 1 {
		t.Fatalf("Budget = %+v, want the untouched mount budget", budget)
	}
	if stats := m.Stats(); stats.Admitted != 1 || stats.Namespaces != 1 || stats.Leases != 1 {
		t.Fatalf("Stats = %+v, want one admitted lease", stats)
	}
	if info := m.WindowInfo(); info.Namespaces != 1 || info.Leases != 1 || info.Frozen {
		t.Fatalf("WindowInfo = %+v, want one live namespace and no freeze", info)
	}
}

func TestAdmitRejectsDuplicateNamespaceAndRanges(t *testing.T) {
	m := impl.NewMountLease(leasePolicy())
	takeLease(t, m, "tenant-b", "/srv/logs", 3, 60, 240)
	if _, err := m.Admit("tenant-b", "/srv/logs", 3, 30, 240); !errors.Is(err, impl.ErrLeaseCap) {
		t.Fatalf("second lease on the same namespace = %v, want ErrLeaseCap", err)
	}
	if _, err := m.Admit("tenant-c", "/srv/cache", 99, 30, 240); !errors.Is(err, impl.ErrPriorityRange) {
		t.Fatalf("priority over the policy range = %v, want ErrPriorityRange", err)
	}
	if _, err := m.Admit("tenant-c", "/srv/cache", 3, 0, 240); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero reservation = %v, want ErrInvalidArgument", err)
	}
	if _, err := m.Admit("tenant-c", "/srv/cache", 3, 30, 901); !errors.Is(err, impl.ErrTermRange) {
		t.Fatalf("term past the policy bound = %v, want ErrTermRange", err)
	}
	if _, err := m.Admit("", "/srv/cache", 3, 30, 240); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty namespace identifier = %v, want ErrInvalidArgument", err)
	}
	if namespace, ok := m.NamespaceInfo("tenant-c"); ok || namespace.Leases != 0 {
		t.Fatalf("NamespaceInfo after rejected admissions = %+v/%v, want no namespace", namespace, ok)
	}
	if stats := m.Stats(); stats.Rejected != 5 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want five rejections and one admission", stats)
	}
}

func TestAdmitBatchHonoursPerNamespaceCeiling(t *testing.T) {
	policy := leasePolicy()
	policy.MaxNamespaces = 4
	policy.MaxLeases = 8
	policy.MaxLeasesPerNamespace = 3
	m := impl.NewMountLease(policy)
	group, err := m.AdmitBatch("tenant-d", "/srv/shard", 3, 2, 40, 360)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if len(group) != 3 {
		t.Fatalf("AdmitBatch returned %d leases, want 3", len(group))
	}
	for i, lease := range group {
		if lease.NamespaceID != "tenant-d" || lease.MountPoint != "/srv/shard" || lease.Reserved != 40 || lease.Settled {
			t.Fatalf("AdmitBatch lease %d = %+v, want a live shard lease", i, lease)
		}
	}
	if _, err := m.AdmitBatch("tenant-d", "/srv/shard", 2, 2, 40, 360); !errors.Is(err, impl.ErrLeaseCap) {
		t.Fatalf("batch over the namespace ceiling = %v, want ErrLeaseCap", err)
	}
	if _, err := m.AdmitBatch("tenant-d", "/srv/shard", 0, 2, 40, 360); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty batch = %v, want ErrInvalidArgument", err)
	}
	if namespace, ok := m.NamespaceInfo("tenant-d"); !ok || namespace.Leases != 3 {
		t.Fatalf("NamespaceInfo = %+v/%v, want three live leases", namespace, ok)
	}
}

func TestRenewHeartbeatMovesExpiry(t *testing.T) {
	m := impl.NewMountLease(leasePolicy())
	lease := takeLease(t, m, "tenant-e", "/srv/work", 2, 35, 200)
	renewed, err := m.Renew(lease.LeaseID, 500)
	if err != nil {
		t.Fatalf("Renew: %v", err)
	}
	if renewed.LeaseID != lease.LeaseID || renewed.ExpiresAt != 500 || renewed.Renewals != 1 || !renewed.Extended {
		t.Fatalf("Renew = %+v, want one heartbeat moving the expiry to 500", renewed)
	}
	again, err := m.Renew(lease.LeaseID, 700)
	if err != nil {
		t.Fatalf("second Renew: %v", err)
	}
	if again.ExpiresAt != 700 || again.Renewals != 2 {
		t.Fatalf("second Renew = %+v, want two heartbeats", again)
	}
	if info, ok := m.LeaseInfo(lease.LeaseID); !ok || info.ExpiresAt != 700 || info.Renewals != 2 {
		t.Fatalf("LeaseInfo = %+v/%v, want the renewed expiry", info, ok)
	}
	if stats := m.Stats(); stats.Renewed != 2 {
		t.Fatalf("Stats = %+v, want two renewals", stats)
	}
}

func TestRenewRejectsOutOfWindow(t *testing.T) {
	m := impl.NewMountLease(leasePolicy())
	lease := takeLease(t, m, "tenant-f", "/srv/work", 2, 35, 400)
	if _, err := m.Renew(lease.LeaseID, 901); !errors.Is(err, impl.ErrTermRange) {
		t.Fatalf("renewal past the policy bound = %v, want ErrTermRange", err)
	}
	if _, err := m.Renew(lease.LeaseID, 300); !errors.Is(err, impl.ErrTermRange) {
		t.Fatalf("renewal that shortens the term = %v, want ErrTermRange", err)
	}
	if _, err := m.Renew(lease.LeaseID, 400); !errors.Is(err, impl.ErrTermRange) {
		t.Fatalf("renewal at the same expiry = %v, want ErrTermRange", err)
	}
	if _, err := m.Renew("ghost#1", 600); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("renewal of an unknown lease = %v, want ErrLeaseMissing", err)
	}
	if info, ok := m.LeaseInfo(lease.LeaseID); !ok || info.ExpiresAt != 400 || info.Renewals != 0 {
		t.Fatalf("LeaseInfo after rejected renewals = %+v/%v, want the lease untouched", info, ok)
	}
}

// Settlement scenarios: partial settlement accumulates, batch settlement
// charges every lease once, and replays or overdrafts leave the budget alone.
func TestSettleChargesSharedMountBudget(t *testing.T) {
	m := impl.NewMountLease(leasePolicy())
	lease := takeLease(t, m, "tenant-g", "/srv/blob", 3, 100, 300)
	first, err := m.Settle(lease.LeaseID, 40)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Consumed != 40 || first.Remaining != 60 || first.Lease.Settled {
		t.Fatalf("Settle = %+v, want forty consumed and sixty left", first)
	}
	if first.Compared < 0 || first.Compared > 40 {
		t.Fatalf("Settle compared %d records, want 0..40", first.Compared)
	}
	if budget := m.Budget(); budget.Used != 40 || budget.Remaining != 1360 {
		t.Fatalf("Budget = %+v, want forty used", budget)
	}
	second, err := m.Settle(lease.LeaseID, 60)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || !second.Lease.Settled {
		t.Fatalf("second Settle = %+v, want the lease settled", second)
	}
	if budget := m.Budget(); budget.Used != 100 || budget.Remaining != 1300 {
		t.Fatalf("Budget = %+v, want one hundred used", budget)
	}
	if pending := m.Pending(); pending != 0 {
		t.Fatalf("Pending() = %d, want no unsettled lease", pending)
	}
	if stats := m.Stats(); stats.Settled != 1 || stats.Compared <= 0 {
		t.Fatalf("Stats = %+v, want one settled lease and non-zero comparisons", stats)
	}
}

func TestSettleRejectsOverdraftAndReplay(t *testing.T) {
	m := impl.NewMountLease(leasePolicy())
	lease := takeLease(t, m, "tenant-h", "/srv/index", 2, 50, 300)
	if _, err := m.Settle(lease.LeaseID, 51); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the lease reservation = %v, want ErrOverdraft", err)
	}
	if _, err := m.Settle("ghost#1", 5); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("settlement of an unknown lease = %v, want ErrLeaseMissing", err)
	}
	if _, err := m.Settle(lease.LeaseID, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero settlement = %v, want ErrInvalidArgument", err)
	}
	if _, err := m.Settle(lease.LeaseID, 50); err != nil {
		t.Fatalf("full settlement: %v", err)
	}
	if _, err := m.Settle(lease.LeaseID, 5); !errors.Is(err, impl.ErrLeaseSettled) {
		t.Fatalf("replayed settlement = %v, want ErrLeaseSettled", err)
	}
	if budget := m.Budget(); budget.Used != 50 || budget.Remaining != 1350 {
		t.Fatalf("Budget = %+v, want fifty used after rejected retries", budget)
	}
}

func TestSettleBatchChargesEveryLease(t *testing.T) {
	policy := leasePolicy()
	policy.MaxLeasesPerNamespace = 3
	m := impl.NewMountLease(policy)
	if _, err := m.AdmitBatch("tenant-i", "/srv/shard", 3, 2, 30, 300); err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	settled, err := m.SettleBatch("tenant-i", 10)
	if err != nil {
		t.Fatalf("SettleBatch: %v", err)
	}
	if len(settled) != 3 {
		t.Fatalf("SettleBatch returned %d settlements, want 3", len(settled))
	}
	if budget := m.Budget(); budget.Used != 30 || budget.Remaining != 1370 {
		t.Fatalf("Budget after batch = %+v, want thirty used", budget)
	}
	if _, err := m.SettleBatch("ghost", 10); !errors.Is(err, impl.ErrNamespaceMissing) {
		t.Fatalf("batch settlement of an unknown namespace = %v, want ErrNamespaceMissing", err)
	}
}

// Expiry and generation scenarios: an expired lease unmounts, a rotation drops
// the previous generation, and the frozen table holds still.
func TestExpireUnmountsAtDeadline(t *testing.T) {
	m := impl.NewMountLease(leasePolicy())
	short := takeLease(t, m, "short", "/srv/short", 1, 25, 60)
	long := takeLease(t, m, "long", "/srv/long", 1, 70, 150)
	view, err := m.Expire(90)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if view.Now != 90 || view.Leases != 1 || view.Namespaces != 1 || view.Released != 25 {
		t.Fatalf("Expire = %+v, want one lease and twenty-five reservation released", view)
	}
	if _, ok := m.LeaseInfo(short.LeaseID); ok {
		t.Fatalf("LeaseInfo(%q) still reports the expired lease", short.LeaseID)
	}
	if _, ok := m.LeaseInfo(long.LeaseID); !ok {
		t.Fatalf("LeaseInfo(%q) lost a lease inside its term", long.LeaseID)
	}
	if budget := m.Budget(); budget.Used != 0 || budget.Remaining != 1400 || budget.Leases != 1 {
		t.Fatalf("Budget = %+v, want the released reservation back", budget)
	}
	if namespaces := m.ListNamespaces(); len(namespaces) != 1 || namespaces[0].NamespaceID != "long" {
		t.Fatalf("ListNamespaces = %+v, want the namespace with a live lease", namespaces)
	}
	if stats := m.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired lease", stats)
	}
}

func TestRotateDropsPreviousGeneration(t *testing.T) {
	m := impl.NewMountLease(leasePolicy())
	lease := takeLease(t, m, "tenant-j", "/srv/secure", 5, 80, 400)
	view, err := m.Rotate(400)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if view.Generation != 2 || view.Released != 1 || view.Budget != 1400 {
		t.Fatalf("Rotate = %+v, want generation two and one released lease", view)
	}
	if m.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", m.Generation())
	}
	if _, err := m.Settle(lease.LeaseID, 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-generation lease = %v, want ErrStaleGeneration", err)
	}
	if budget := m.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1400 {
		t.Fatalf("Budget = %+v, want a clean generation two budget", budget)
	}
	fresh := takeLease(t, m, "tenant-j", "/srv/secure", 4, 45, 300)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
}

func TestFreezeThawStopsMountAndSettlement(t *testing.T) {
	m := impl.NewMountLease(leasePolicy())
	held := takeLease(t, m, "tenant-k", "/srv/held", 4, 55, 300)
	frozen, err := m.FreezeState("storage-audit")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "storage-audit" || frozen.Generation != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen table at generation one", frozen)
	}
	if !m.Frozen() {
		t.Fatal("Frozen() = false on a frozen table")
	}
	if _, err := m.Admit("tenant-l", "/srv/new", 3, 30, 240); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("mount admission on a frozen table = %v, want ErrFrozen", err)
	}
	if _, err := m.Renew(held.LeaseID, 600); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("renewal on a frozen table = %v, want ErrFrozen", err)
	}
	if _, err := m.Settle(held.LeaseID, 10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("settlement on a frozen table = %v, want ErrFrozen", err)
	}
	if _, err := m.Expire(500); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("expiry on a frozen table = %v, want ErrFrozen", err)
	}
	if _, err := m.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	thawed, err := m.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" {
		t.Fatalf("ThawState = %+v, want a running table", thawed)
	}
	if info, ok := m.LeaseInfo(held.LeaseID); !ok || info.ExpiresAt != 300 {
		t.Fatalf("LeaseInfo after thaw = %+v/%v, want the lease kept with its expiry", info, ok)
	}
	if _, err := m.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := m.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and one admission", stats)
	}
}

// Recovery scenarios: a snapshot resumes on another instance and a malformed
// payload leaves the previous table untouched.
func TestSnapshotRestoreKeepsLeaseState(t *testing.T) {
	policy := leasePolicy()
	policy.MaxLeasesPerNamespace = 2
	m := impl.NewMountLease(policy)
	first := takeLease(t, m, "alpha", "/srv/alpha", 4, 100, 300)
	second := takeLease(t, m, "beta", "/srv/beta", 2, 60, 400)
	if _, err := m.Settle(first.LeaseID, 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewMountLease(impl.LeasePolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if budget := target.Budget(); budget.Used != 40 || budget.Remaining != 1360 || budget.Limit != 1400 {
		t.Fatalf("Budget after restore = %+v, want forty used", budget)
	}
	if lease, ok := target.LeaseInfo(first.LeaseID); !ok || lease.Consumed != 40 || lease.Settled {
		t.Fatalf("LeaseInfo after restore = %+v/%v, want forty consumed and still live", lease, ok)
	}
	if _, err := target.Settle(second.LeaseID, 60); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Remaining != 1300 {
		t.Fatalf("Budget after restoring settlement = %+v, want one hundred used", budget)
	}
}

func TestSnapshotRestoreRejectsBadPayloadAtomically(t *testing.T) {
	m := impl.NewMountLease(leasePolicy())
	lease := takeLease(t, m, "alpha", "/srv/alpha", 4, 100, 300)
	data, err := m.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewMountLease(leasePolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-mount-lease"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 0 || budget.Leases != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous table", i, budget)
		}
		if restored, ok := target.LeaseInfo(lease.LeaseID); !ok || restored.Settled {
			t.Fatalf("LeaseInfo after rejected payload %d = %+v/%v, want the live lease", i, restored, ok)
		}
	}
}

// Concurrency scenarios use different namespace keys; the same key is
// exercised only by sequential admission tests.
func TestConcurrentDistinctNamespacesMountIndependently(t *testing.T) {
	m := impl.NewMountLease(leasePolicy())
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = m.Admit(fmt.Sprintf("ns-%02d", n), "/srv/mount", 2, 10, 300)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if namespaces := m.ListNamespaces(); len(namespaces) != writers {
		t.Fatalf("ListNamespaces = %+v, want %d namespaces", namespaces, writers)
	}
	if leases := m.ListLeases(); len(leases) != writers {
		t.Fatalf("ListLeases = %+v, want %d leases", leases, writers)
	}
	if budget := m.Budget(); budget.Leases != writers || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want %d live leases and no settlement", budget, writers)
	}
}

func TestMountsAndUsageFollowNamespace(t *testing.T) {
	policy := leasePolicy()
	policy.MaxLeasesPerNamespace = 2
	m := impl.NewMountLease(policy)
	if _, err := m.AdmitBatch("tenant-m", "/srv/shard", 2, 3, 35, 300); err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if mounts := m.Mounts("tenant-m"); len(mounts) != 2 {
		t.Fatalf("Mounts = %+v, want two live leases", mounts)
	}
	usage, err := m.Usage("tenant-m")
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	if usage.NamespaceID != "tenant-m" || usage.Leases != 2 || usage.Reserved != 70 || usage.Remaining != 70 {
		t.Fatalf("Usage = %+v, want two leases and seventy reserved", usage)
	}
	if _, err := m.Usage("ghost"); !errors.Is(err, impl.ErrNamespaceMissing) {
		t.Fatalf("usage of an unknown namespace = %v, want ErrNamespaceMissing", err)
	}
}

// Wide scale: mount admission and settlement must stay inside the p99, memory
// and comparison budgets at both target sizes.
func TestWideMountLeaseMeetsCompareBudget(t *testing.T) {
	const maxCompare = 28
	for _, total := range []int{70000, 140000} {
		policy := impl.LeasePolicy{
			MaxNamespaces:         total,
			MaxLeases:             total,
			MaxLeasesPerNamespace: 1,
			MountBudget:           total * 4,
			MaxPriority:           10,
			MaxTerm:               1 << 30,
			MaxCompares:           maxCompare,
		}
		m := impl.NewMountLease(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			namespaceID := fmt.Sprintf("ns-%07d", i)
			if _, err := m.Admit(namespaceID, "/srv/mount", i%10, 2, 2000); err != nil {
				t.Fatalf("%d leases: Admit(%q): %v", total, namespaceID, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 108<<20 {
			t.Fatalf("%d leases use %d bytes, want at most 108 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			leaseID := fmt.Sprintf("ns-%07d#1", i%total)
			start := time.Now()
			view, err := m.Settle(leaseID, 1)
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
		if p99 > 400*time.Microsecond {
			t.Fatalf("%d leases p99 settle = %v, want at most 400us", total, p99)
		}
		if stats := m.Stats(); stats.Leases != total || stats.Admitted != int64(total) {
			t.Fatalf("%d leases: Stats = %+v, want every lease counted", total, stats)
		}
	}
}
