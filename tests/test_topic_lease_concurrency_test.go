package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-infra-topic-subscribe-lease"
)

// Freeze and view scenarios: a frozen table suspends every lease entry, and
// group and lease views stay in identifier order.
func TestFreezeThawSuspendsSubscriptions(t *testing.T) {
	l := impl.NewTopicSubscribeLease(leasePolicy())
	frozen, err := l.FreezeState("broker-drain")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "broker-drain" || frozen.Generation != 1 || frozen.Leases != 0 {
		t.Fatalf("FreezeState = %+v, want a frozen empty table at generation one", frozen)
	}
	if _, err := l.Admit("orders", "topic-a", "p0", 40, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen table = %v, want ErrFrozen", err)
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
	lease := subscribe(t, l, "orders", "topic-a", "p0", 40, 60)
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

func TestGroupAndSubscriptionViewsOrder(t *testing.T) {
	policy := leasePolicy()
	policy.MaxGroups = 8
	policy.MaxLeases = 10
	policy.MaxPerGroup = 3
	l := impl.NewTopicSubscribeLease(policy)
	subscribe(t, l, "orders", "topic-a", "p2", 10, 90)
	subscribe(t, l, "orders", "topic-a", "p1", 20, 90)
	subscribe(t, l, "billing", "topic-b", "p1", 10, 90)
	leases, err := l.SubscriptionsFor("orders", "topic-a")
	if err != nil {
		t.Fatalf("SubscriptionsFor: %v", err)
	}
	if len(leases) != 2 {
		t.Fatalf("SubscriptionsFor returned %d leases, want 2", len(leases))
	}
	if leases[0].LeaseID > leases[1].LeaseID {
		t.Fatalf("SubscriptionsFor order = %q,%q, want lease identifiers ascending", leases[0].LeaseID, leases[1].LeaseID)
	}
	if group, ok := l.GroupInfo("orders", "topic-a"); !ok || group.Weight != 30 || group.Leases != 2 {
		t.Fatalf("GroupInfo = %+v/%v, want two leases worth thirty", group, ok)
	}
	if _, err := l.SubscriptionsFor("missing", "topic-a"); !errors.Is(err, impl.ErrGroupMissing) {
		t.Fatalf("SubscriptionsFor of an unknown group = %v, want ErrGroupMissing", err)
	}
	groups := l.ListGroups()
	if len(groups) != 2 || groups[0].GroupID != "billing" || groups[1].GroupID != "orders" {
		t.Fatalf("ListGroups = %+v, want billing before orders", groups)
	}
}

// Concurrency scenarios use different consumer-group keys and different leases;
// the same key is exercised only by sequential admission tests.
func TestConcurrentDistinctGroupKeysAdmit(t *testing.T) {
	l := impl.NewTopicSubscribeLease(leasePolicy())
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = l.Admit(fmt.Sprintf("group-%02d", n), "topic-a", "p0", 10, 60)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if groups := l.ListGroups(); len(groups) != writers {
		t.Fatalf("ListGroups = %+v, want %d groups", groups, writers)
	}
	if budget := l.Budget(); budget.Leases != writers || budget.Held != 80 || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want eight live leases and no settlement", budget)
	}
}

func TestConcurrentDistinctLeasesSettleOnce(t *testing.T) {
	policy := leasePolicy()
	policy.MaxPerGroup = 8
	policy.MaxLeases = 8
	l := impl.NewTopicSubscribeLease(policy)
	batch, err := l.AdmitBatch("salvo", "topic-l", 8, 10, 90)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	var wg sync.WaitGroup
	errs := make([]error, len(batch))
	for i, lease := range batch {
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
	if budget := l.Budget(); budget.Used != 80 || budget.Held != 0 || budget.Remaining != 920 {
		t.Fatalf("Budget = %+v, want eighty used", budget)
	}
	if stats := l.Stats(); stats.Settled != 8 {
		t.Fatalf("Stats = %+v, want eight settled leases", stats)
	}
}

func TestAdmitRejectsGroupAndLeaseCapacity(t *testing.T) {
	groupPolicy := leasePolicy()
	groupPolicy.MaxGroups = 2
	groupPolicy.MaxLeases = 10
	groupPolicy.MaxPerGroup = 3
	groupLimited := impl.NewTopicSubscribeLease(groupPolicy)
	subscribe(t, groupLimited, "group-a", "topic-a", "p0", 10, 60)
	subscribe(t, groupLimited, "group-b", "topic-a", "p0", 10, 60)
	if _, err := groupLimited.Admit("group-c", "topic-a", "p0", 10, 60); !errors.Is(err, impl.ErrGroupCap) {
		t.Fatalf("admission past the group ceiling = %v, want ErrGroupCap", err)
	}

	capPolicy := leasePolicy()
	capPolicy.MaxGroups = 4
	capPolicy.MaxLeases = 3
	capPolicy.MaxPerGroup = 2
	leaseLimited := impl.NewTopicSubscribeLease(capPolicy)
	subscribe(t, leaseLimited, "group-a", "topic-a", "p0", 10, 60)
	subscribe(t, leaseLimited, "group-a", "topic-a", "p1", 10, 60)
	subscribe(t, leaseLimited, "group-b", "topic-a", "p0", 10, 60)
	if _, err := leaseLimited.Admit("group-c", "topic-a", "p0", 10, 60); !errors.Is(err, impl.ErrLeaseCap) {
		t.Fatalf("admission past the lease ceiling = %v, want ErrLeaseCap", err)
	}
	if budget := leaseLimited.Budget(); budget.Leases != 3 || budget.Held != 30 {
		t.Fatalf("Budget = %+v, want the three accepted leases only", budget)
	}
}

// Wide scale: subscription and settlement must stay inside the comparison,
// latency and memory budgets at both target sizes.
func TestWideLeaseSettlementComparesBudget(t *testing.T) {
	const maxCompare = 24
	for _, total := range []int{20000, 60000} {
		policy := impl.LeasePolicy{
			MaxGroups:    total,
			MaxLeases:    total,
			MaxPerGroup:  1,
			LeaseBudget:  total * 2,
			MaxHeartbeat: 1 << 30,
			MaxCompares:  maxCompare,
		}
		l := impl.NewTopicSubscribeLease(policy)
		ids := make([]string, total)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			lease := subscribe(t, l, fmt.Sprintf("group-%07d", i), "topic-wide", "p0", 1, 1000)
			ids[i] = lease.LeaseID
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 48<<20 {
			t.Fatalf("%d leases use %d bytes, want at most 48 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			start := time.Now()
			view, err := l.Settle(ids[i], 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d leases: Settle(%q): %v", total, ids[i], err)
			}
			if view.Compared <= 0 || view.Compared > maxCompare {
				t.Fatalf("%d leases: Settle compared %d leases, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 350*time.Microsecond {
			t.Fatalf("%d leases p99 settle = %v, want at most 350us", total, p99)
		}
		if stats := l.Stats(); stats.Leases != total || stats.Admitted != int64(total) {
			t.Fatalf("%d leases: Stats = %+v, want every lease counted", total, stats)
		}
	}
}
