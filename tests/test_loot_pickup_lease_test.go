package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-game-loot-pickup-lease"
)

func lootPolicy() impl.LootPolicy {
	return impl.LootPolicy{
		MaxLoot:      8,
		MaxLeases:    16,
		MaxPerPicker: 4,
		PickupBudget: 1000,
		LeaseTTL:     60,
		MaxCompare:   64,
	}
}

func claimLoot(t *testing.T, l *impl.LootPickupLease, lootID, pickerID string, units int, now int64) impl.LeaseView {
	t.Helper()
	view, err := l.Admit(lootID, pickerID, units, now)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d): %v", lootID, pickerID, units, now, err)
	}
	return view
}

// Admission scenarios: a lease is issued against the pickup budget, a second
// picker on the same loot instance is rejected, and renewal keeps the
// ownership window alive.
func TestApplyPolicyReplacesLeaseBounds(t *testing.T) {
	l := impl.NewLootPickupLease(lootPolicy())
	next := impl.LootPolicy{
		MaxLoot:      12,
		MaxLeases:    24,
		MaxPerPicker: 6,
		PickupBudget: 1500,
		LeaseTTL:     90,
		MaxCompare:   96,
	}
	if err := l.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := l.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	l := impl.NewLootPickupLease(lootPolicy())
	cases := []impl.LootPolicy{
		{MaxLoot: 0, MaxLeases: 16, MaxPerPicker: 4, PickupBudget: 1000, LeaseTTL: 60, MaxCompare: 64},
		{MaxLoot: 8, MaxLeases: 0, MaxPerPicker: 4, PickupBudget: 1000, LeaseTTL: 60, MaxCompare: 64},
		{MaxLoot: 8, MaxLeases: 16, MaxPerPicker: 0, PickupBudget: 1000, LeaseTTL: 60, MaxCompare: 64},
		{MaxLoot: 8, MaxLeases: 16, MaxPerPicker: 4, PickupBudget: 0, LeaseTTL: 60, MaxCompare: 64},
		{MaxLoot: 8, MaxLeases: 16, MaxPerPicker: 4, PickupBudget: 1000, LeaseTTL: 0, MaxCompare: 64},
	}
	for i, policy := range cases {
		if err := l.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := l.Policy(); got != lootPolicy() {
		t.Fatalf("Policy = %+v, want the original bounds after every rejection", got)
	}
}

func TestAdmitIssuesOwnershipLease(t *testing.T) {
	l := impl.NewLootPickupLease(lootPolicy())
	lease := claimLoot(t, l, "sword-01", "player-a", 40, 1000)
	if lease.LeaseID == "" || lease.LootID != "sword-01" || lease.PickerID != "player-a" {
		t.Fatalf("Admit = %+v, want a lease bound to sword-01 and player-a", lease)
	}
	if lease.State != impl.LeaseActive || lease.Units != 40 || lease.Generation != 1 || lease.ExpiresAt != 1060 {
		t.Fatalf("Admit = %+v, want an active generation-1 lease expiring at 1060", lease)
	}
	loot, ok := l.LootInfo("sword-01")
	if !ok || loot.State != impl.LootLeased || loot.Leases != 1 || loot.Pooled || loot.Generation != 1 {
		t.Fatalf("LootInfo = %+v/%v, want one leased instance", loot, ok)
	}
	pool := l.Pool()
	if pool.Capacity != 1000 || pool.Used != 0 || pool.Remaining != 1000 || pool.Leases != 1 || pool.Available != 0 {
		t.Fatalf("Pool = %+v, want one active lease and no pooled instance", pool)
	}
	if stats := l.Stats(); stats.Admitted != 1 || stats.Loot != 1 || stats.Leases != 1 {
		t.Fatalf("Stats = %+v, want one admitted lease", stats)
	}
}

func TestAdmitRejectsSecondPickerOnSameLoot(t *testing.T) {
	l := impl.NewLootPickupLease(lootPolicy())
	claimLoot(t, l, "shield-02", "player-a", 30, 1000)
	if _, err := l.Admit("shield-02", "player-b", 30, 1010); !errors.Is(err, impl.ErrLeaseExists) {
		t.Fatalf("second picker on the same loot = %v, want ErrLeaseExists", err)
	}
	if _, err := l.Admit("", "player-b", 30, 1010); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty loot identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.Admit("shield-02", "", 30, 1010); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty picker identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.Admit("shield-02", "player-b", 0, 1010); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero lease units = %v, want ErrInvalidArgument", err)
	}
	if loot, ok := l.LootInfo("shield-02"); !ok || loot.Leases != 1 {
		t.Fatalf("LootInfo after rejected claims = %+v/%v, want the original lease", loot, ok)
	}
	if picker, ok := l.PickerInfo("player-b"); ok || picker.Leases != 0 {
		t.Fatalf("PickerInfo after rejected claims = %+v/%v, want no picker", picker, ok)
	}
	if stats := l.Stats(); stats.Rejected != 4 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want four rejections and one admission", stats)
	}
}

func TestRenewExtendsLeaseInsideWindow(t *testing.T) {
	l := impl.NewLootPickupLease(lootPolicy())
	lease := claimLoot(t, l, "potion-03", "player-a", 10, 1000)
	renewed, err := l.Renew(lease.LeaseID, 1100)
	if err != nil {
		t.Fatalf("Renew: %v", err)
	}
	if renewed.ExpiresAt != 1160 || renewed.Renewals != 1 || renewed.State != impl.LeaseActive {
		t.Fatalf("Renew = %+v, want one renewal expiring at 1160", renewed)
	}
	if renewed.Units != lease.Units || renewed.PickerID != lease.PickerID || renewed.Generation != lease.Generation {
		t.Fatalf("Renew = %+v, want the lease identity and units preserved", renewed)
	}
	if _, err := l.Renew("ghost-lease", 1100); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("renewal of an unknown lease = %v, want ErrLeaseMissing", err)
	}
	if view := l.Expire(1200); view.Leases != 1 || view.Released != 10 {
		t.Fatalf("Expire(1200) = %+v, want the renewed lease released at its deadline", view)
	}
	if _, err := l.Renew(lease.LeaseID, 1300); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("renewal of an expired lease = %v, want ErrLeaseExpired", err)
	}
}

// Settlement scenarios: a pickup consumes budget, a picker settles as a unit,
// and replays leave both the pool and the budget alone.
func TestSettleFinalizesPickupAndChargesBudget(t *testing.T) {
	l := impl.NewLootPickupLease(lootPolicy())
	lease := claimLoot(t, l, "gem-04", "player-a", 40, 1000)
	view, err := l.Settle(lease.LeaseID, 1060)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if view.Units != 40 || !view.Released || view.Remaining != 960 || view.Compared < 0 || view.Compared > 64 {
		t.Fatalf("Settle = %+v, want forty units charged and 960 left", view)
	}
	if view.Lease.State != impl.LeaseSettled || view.Lease.LeaseID != lease.LeaseID {
		t.Fatalf("Settle lease = %+v, want the settled lease", view.Lease)
	}
	if _, ok := l.LeaseInfo(lease.LeaseID); ok {
		t.Fatalf("LeaseInfo(%q) still reports the settled lease", lease.LeaseID)
	}
	if loot, ok := l.LootInfo("gem-04"); !ok || loot.State != impl.LootSettled || loot.Settled != 1 || loot.Pooled {
		t.Fatalf("LootInfo = %+v/%v, want a settled instance outside the pool", loot, ok)
	}
	if picker, ok := l.PickerInfo("player-a"); !ok || picker.Settled != 1 || picker.Leases != 0 || picker.Units != 40 {
		t.Fatalf("PickerInfo = %+v/%v, want one settled lease", picker, ok)
	}
	if pool := l.Pool(); pool.Used != 40 || pool.Remaining != 960 || pool.Leases != 0 || pool.Available != 0 {
		t.Fatalf("Pool = %+v, want forty used and nothing available", pool)
	}
	if stats := l.Stats(); stats.Settled != 1 || stats.Compares <= 0 {
		t.Fatalf("Stats = %+v, want one settlement and non-zero comparisons", stats)
	}
}

func TestSettleRejectsReplayAndUnknownLease(t *testing.T) {
	l := impl.NewLootPickupLease(lootPolicy())
	lease := claimLoot(t, l, "ring-05", "player-a", 50, 1000)
	if _, err := l.Settle(lease.LeaseID, 1060); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if _, err := l.Settle(lease.LeaseID, 1060); !errors.Is(err, impl.ErrLeaseSettled) {
		t.Fatalf("replayed settlement = %v, want ErrLeaseSettled", err)
	}
	if _, err := l.Settle("ghost-lease", 1060); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("settlement of an unknown lease = %v, want ErrLeaseMissing", err)
	}
	if pool := l.Pool(); pool.Used != 50 || pool.Remaining != 950 {
		t.Fatalf("Pool = %+v, want fifty used after rejected retries", pool)
	}
	if stats := l.Stats(); stats.Settled != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats = %+v, want one settlement and two rejections", stats)
	}
}

func TestSettlePickerAggregatesLeases(t *testing.T) {
	policy := lootPolicy()
	policy.MaxPerPicker = 3
	l := impl.NewLootPickupLease(policy)
	claimLoot(t, l, "ore-06", "player-a", 30, 1000)
	claimLoot(t, l, "ore-07", "player-a", 30, 1000)
	claimLoot(t, l, "ore-08", "player-a", 30, 1000)
	view, err := l.SettlePicker("player-a", 1060)
	if err != nil {
		t.Fatalf("SettlePicker: %v", err)
	}
	if view.Units != 90 || !view.Released || view.Remaining != 910 {
		t.Fatalf("SettlePicker = %+v, want ninety units charged", view)
	}
	if picker, ok := l.PickerInfo("player-a"); !ok || picker.Settled != 3 || picker.Leases != 0 {
		t.Fatalf("PickerInfo = %+v/%v, want three settled leases", picker, ok)
	}
	if pool := l.Pool(); pool.Used != 90 || pool.Leases != 0 {
		t.Fatalf("Pool = %+v, want ninety used and no live lease", pool)
	}
	if _, err := l.SettlePicker("player-a", 1060); !errors.Is(err, impl.ErrLeaseSettled) {
		t.Fatalf("second SettlePicker = %v, want ErrLeaseSettled", err)
	}
	if _, err := l.SettlePicker("ghost", 1060); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("SettlePicker on an unknown picker = %v, want ErrLeaseMissing", err)
	}
}

func TestReleaseReturnsLootToPool(t *testing.T) {
	l := impl.NewLootPickupLease(lootPolicy())
	lease := claimLoot(t, l, "herb-09", "player-a", 20, 1000)
	released, err := l.Release(lease.LeaseID)
	if err != nil {
		t.Fatalf("Release: %v", err)
	}
	if released.State != impl.LeaseReleased || released.LeaseID != lease.LeaseID {
		t.Fatalf("Release = %+v, want the released lease", released)
	}
	if _, ok := l.LeaseInfo(lease.LeaseID); ok {
		t.Fatalf("LeaseInfo(%q) still reports the released lease", lease.LeaseID)
	}
	if loot, ok := l.LootInfo("herb-09"); !ok || loot.State != impl.LootPooled || !loot.Pooled || loot.Leases != 0 {
		t.Fatalf("LootInfo = %+v/%v, want the loot back in the pool", loot, ok)
	}
	if pool := l.ListPool(); len(pool) != 1 || pool[0] != "herb-09" {
		t.Fatalf("ListPool = %+v, want [herb-09]", pool)
	}
	if budget := l.Budget(); budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want the release to return all units", budget)
	}
	if _, err := l.Release(lease.LeaseID); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("released lease repeated = %v, want ErrLeaseMissing", err)
	}
}

// Expiry and rotation scenarios: a timed-out lease returns to the pool and a
// new generation drops every old-generation lease.
func TestExpireReturnsTimedOutLeaseToPool(t *testing.T) {
	l := impl.NewLootPickupLease(lootPolicy())
	short := claimLoot(t, l, "short-10", "player-a", 30, 1000)
	long := claimLoot(t, l, "long-11", "player-b", 70, 1100)
	view := l.Expire(1100)
	if view.Now != 1100 || view.Leases != 1 || view.Loot != 1 || view.Released != 30 {
		t.Fatalf("Expire = %+v, want one lease and thirty units released", view)
	}
	if _, ok := l.LeaseInfo(short.LeaseID); ok {
		t.Fatalf("LeaseInfo(%q) still reports the expired lease", short.LeaseID)
	}
	if _, ok := l.LeaseInfo(long.LeaseID); !ok {
		t.Fatalf("LeaseInfo(%q) lost a lease inside its deadline", long.LeaseID)
	}
	if loot, ok := l.LootInfo("short-10"); !ok || !loot.Pooled || loot.State != impl.LootPooled {
		t.Fatalf("LootInfo = %+v/%v, want the expired loot back in the pool", loot, ok)
	}
	if budget := l.Budget(); budget.Used != 0 || budget.Remaining != 1000 || budget.Leases != 1 {
		t.Fatalf("Budget = %+v, want the released units back", budget)
	}
	if stats := l.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired lease", stats)
	}
}

func TestRotateDropsOldGenerationLeases(t *testing.T) {
	l := impl.NewLootPickupLease(lootPolicy())
	lease := claimLoot(t, l, "relic-12", "player-a", 80, 1000)
	view := l.Rotate(2000)
	if view.Generation != 2 || view.Released != 1 || view.Budget != 1000 {
		t.Fatalf("Rotate = %+v, want generation two and one released lease", view)
	}
	if l.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", l.Generation())
	}
	if _, err := l.Settle(lease.LeaseID, 2000); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-generation lease = %v, want ErrStaleGeneration", err)
	}
	if pool := l.Pool(); pool.Generation != 2 || pool.Used != 0 || pool.Remaining != 1000 {
		t.Fatalf("Pool = %+v, want a clean generation two pool", pool)
	}
	fresh := claimLoot(t, l, "relic-12", "player-b", 50, 2000)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
}

// Recovery scenarios: a frozen table keeps its leases and a snapshot resumes on
// another instance.
func TestFreezeThawStopsNewLeases(t *testing.T) {
	l := impl.NewLootPickupLease(lootPolicy())
	frozen, err := l.FreezeState("world-event")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "world-event" || frozen.Generation != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen table at generation one", frozen)
	}
	if _, err := l.Admit("blade-13", "player-a", 10, 1000); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen table = %v, want ErrFrozen", err)
	}
	if _, err := l.Settle("ghost-lease", 1000); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("settlement on a frozen table = %v, want ErrFrozen", err)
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
	lease := claimLoot(t, l, "blade-13", "player-a", 10, 1000)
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

func TestSnapshotRestoreKeepsLeaseAndPool(t *testing.T) {
	policy := lootPolicy()
	policy.MaxPerPicker = 2
	l := impl.NewLootPickupLease(policy)
	first := claimLoot(t, l, "gem-14", "player-a", 40, 1000)
	second := claimLoot(t, l, "gem-15", "player-b", 60, 1000)
	if _, err := l.Settle(first.LeaseID, 1060); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewLootPickupLease(impl.LootPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if budget := target.Budget(); budget.Used != 40 || budget.Remaining != 960 || budget.Capacity != 1000 {
		t.Fatalf("Budget after restore = %+v, want forty used", budget)
	}
	if lease, ok := target.LeaseInfo(second.LeaseID); !ok || lease.State != impl.LeaseActive || lease.Units != 60 {
		t.Fatalf("LeaseInfo after restore = %+v/%v, want the active lease", lease, ok)
	}
	if _, err := target.Settle(second.LeaseID, 1060); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget after restoring settlement = %+v, want one hundred used", budget)
	}
}

func TestSnapshotRestoreRejectsBadPayload(t *testing.T) {
	l := impl.NewLootPickupLease(lootPolicy())
	lease := claimLoot(t, l, "gem-16", "player-a", 40, 1000)
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewLootPickupLease(lootPolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-loot-lease"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 0 || budget.Leases != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous table", i, budget)
		}
		if current, ok := target.LeaseInfo(lease.LeaseID); !ok || current.State != impl.LeaseActive {
			t.Fatalf("LeaseInfo after rejected payload %d = %+v/%v, want the active lease", i, current, ok)
		}
	}
}

// Concurrency scenarios use different loot instances and different leases; the
// same loot instance is exercised only by sequential admission tests.
func TestConcurrentDistinctLootAdmitIndependently(t *testing.T) {
	policy := lootPolicy()
	policy.MaxLoot = 8
	policy.MaxLeases = 8
	policy.MaxPerPicker = 1
	l := impl.NewLootPickupLease(policy)
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = l.Admit(fmt.Sprintf("loot-%02d", n), fmt.Sprintf("picker-%02d", n), 10, 1000)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if loot := l.ListLoot(); len(loot) != writers {
		t.Fatalf("ListLoot = %+v, want %d instances", loot, writers)
	}
	if pool := l.Pool(); pool.Leases != writers || pool.Used != 0 {
		t.Fatalf("Pool = %+v, want %d live leases and no settlement", pool, writers)
	}
}

func TestConcurrentDistinctLeasesSettleOnce(t *testing.T) {
	policy := lootPolicy()
	policy.MaxLoot = 8
	policy.MaxLeases = 8
	policy.MaxPerPicker = 8
	l := impl.NewLootPickupLease(policy)
	leases := make([]impl.LeaseView, 0, 8)
	for i := 0; i < 8; i++ {
		leases = append(leases, claimLoot(t, l, fmt.Sprintf("loot-%02d", i), "player-a", 10, 1000))
	}
	var wg sync.WaitGroup
	errs := make([]error, len(leases))
	for i, lease := range leases {
		wg.Add(1)
		go func(n int, leaseID string) {
			defer wg.Done()
			_, errs[n] = l.Settle(leaseID, 1060)
		}(i, lease.LeaseID)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("settler %d: Settle: %v", i, err)
		}
	}
	if pool := l.Pool(); pool.Used != 80 || pool.Remaining != 920 {
		t.Fatalf("Pool = %+v, want eighty used", pool)
	}
	if stats := l.Stats(); stats.Settled != 8 {
		t.Fatalf("Stats = %+v, want eight settled leases", stats)
	}
}

// Wide scale: admission and settlement must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideLootLeaseMeetsCompareBudget(t *testing.T) {
	const maxCompare = 40
	for _, total := range []int{50000, 100000} {
		policy := impl.LootPolicy{
			MaxLoot:      total,
			MaxLeases:    total,
			MaxPerPicker: 1,
			PickupBudget: total * 4,
			LeaseTTL:     1 << 30,
			MaxCompare:   maxCompare,
		}
		l := impl.NewLootPickupLease(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		admitDurations := make([]time.Duration, 0, total)
		leaseIDs := make([]string, 0, total)
		for i := 0; i < total; i++ {
			lootID := fmt.Sprintf("loot-%07d", i)
			start := time.Now()
			lease, err := l.Admit(lootID, fmt.Sprintf("picker-%07d", i), 2, 1000)
			admitDurations = append(admitDurations, time.Since(start))
			if err != nil {
				t.Fatalf("%d leases: Admit(%q): %v", total, lootID, err)
			}
			leaseIDs = append(leaseIDs, lease.LeaseID)
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 72<<20 {
			t.Fatalf("%d leases use %d bytes, want at most 72 MiB", total, used)
		}
		sort.Slice(admitDurations, func(i, j int) bool { return admitDurations[i] < admitDurations[j] })
		admitP99 := admitDurations[len(admitDurations)*99/100-1]
		if admitP99 > 350*time.Microsecond {
			t.Fatalf("%d leases p99 admit = %v, want at most 350us", total, admitP99)
		}

		const probes = 2000
		settleDurations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			start := time.Now()
			view, err := l.Settle(leaseIDs[i], 1060)
			settleDurations = append(settleDurations, time.Since(start))
			if err != nil {
				t.Fatalf("%d leases: Settle(%q): %v", total, leaseIDs[i], err)
			}
			if view.Compared <= 0 || view.Compared > maxCompare {
				t.Fatalf("%d leases: Settle compared %d records, want 1..%d", total, view.Compared, maxCompare)
			}
		}
		sort.Slice(settleDurations, func(i, j int) bool { return settleDurations[i] < settleDurations[j] })
		settleP99 := settleDurations[len(settleDurations)*99/100-1]
		if settleP99 > 350*time.Microsecond {
			t.Fatalf("%d leases p99 settle = %v, want at most 350us", total, settleP99)
		}
		if stats := l.Stats(); stats.Leases != total-probes || stats.Admitted != int64(total) {
			t.Fatalf("%d leases: Stats = %+v, want every lease counted", total, stats)
		}
	}
}
