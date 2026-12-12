package task

import (
	"errors"
	"testing"

	impl "gsb/batch70-go-infra-topic-subscribe-lease"
)

func leasePolicy() impl.LeasePolicy {
	return impl.LeasePolicy{
		MaxGroups:    8,
		MaxLeases:    16,
		MaxPerGroup:  2,
		LeaseBudget:  1000,
		MaxHeartbeat: 600,
		MaxCompares:  64,
	}
}

func subscribe(t *testing.T, l *impl.TopicSubscribeLease, group, topic, partition string, weight, deadline int) impl.LeaseView {
	t.Helper()
	view, err := l.Admit(group, topic, partition, weight, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%q,%d,%d): %v", group, topic, partition, weight, deadline, err)
	}
	return view
}

func settleLease(t *testing.T, l *impl.TopicSubscribeLease, leaseID string, amount int) impl.SettleView {
	t.Helper()
	view, err := l.Settle(leaseID, amount)
	if err != nil {
		t.Fatalf("Settle(%q,%d): %v", leaseID, amount, err)
	}
	return view
}

// Admission scenarios: policy replacement, lease issuance, duplicate keys and
// grouped subscription ceilings.
func TestApplyPolicyReplacesLeaseBounds(t *testing.T) {
	l := impl.NewTopicSubscribeLease(leasePolicy())
	next := impl.LeasePolicy{
		MaxGroups:    12,
		MaxLeases:    24,
		MaxPerGroup:  4,
		LeaseBudget:  1500,
		MaxHeartbeat: 900,
		MaxCompares:  96,
	}
	if err := l.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := l.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
}

func TestApplyPolicyRejectsInvalidPolicyValues(t *testing.T) {
	l := impl.NewTopicSubscribeLease(leasePolicy())
	cases := []impl.LeasePolicy{
		{MaxGroups: 0, MaxLeases: 16, MaxPerGroup: 2, LeaseBudget: 1000, MaxHeartbeat: 600, MaxCompares: 64},
		{MaxGroups: 8, MaxLeases: 0, MaxPerGroup: 2, LeaseBudget: 1000, MaxHeartbeat: 600, MaxCompares: 64},
		{MaxGroups: 8, MaxLeases: 16, MaxPerGroup: 0, LeaseBudget: 1000, MaxHeartbeat: 600, MaxCompares: 64},
		{MaxGroups: 8, MaxLeases: 16, MaxPerGroup: 2, LeaseBudget: 0, MaxHeartbeat: 600, MaxCompares: 64},
		{MaxGroups: 8, MaxLeases: 16, MaxPerGroup: 2, LeaseBudget: 1000, MaxHeartbeat: 0, MaxCompares: 64},
		{MaxGroups: 8, MaxLeases: 16, MaxPerGroup: 2, LeaseBudget: 1000, MaxHeartbeat: 600, MaxCompares: 0},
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

func TestAdmitIssuesSubscriptionLease(t *testing.T) {
	l := impl.NewTopicSubscribeLease(leasePolicy())
	lease := subscribe(t, l, "orders", "topic-a", "p0", 120, 90)
	if lease.LeaseID == "" || lease.GroupID != "orders" || lease.TopicID != "topic-a" || lease.Partition != "p0" {
		t.Fatalf("Admit = %+v, want a lease bound to orders/topic-a/p0", lease)
	}
	if lease.Weight != 120 || lease.Consumed != 0 || lease.Deadline != 90 || lease.Generation != 1 || lease.Settled {
		t.Fatalf("Admit = %+v, want a fresh lease at generation one", lease)
	}
	group, ok := l.GroupInfo("orders", "topic-a")
	if !ok || group.Leases != 1 || group.Weight != 120 || group.Settled != 0 || group.Generation != 1 {
		t.Fatalf("GroupInfo = %+v/%v, want one live lease at generation one", group, ok)
	}
	budget := l.Budget()
	if budget.Limit != 1000 || budget.Used != 0 || budget.Held != 120 || budget.Remaining != 880 {
		t.Fatalf("Budget = %+v, want one hundred twenty held and nothing spent", budget)
	}
	if budget.Leases != 1 || budget.Groups != 1 {
		t.Fatalf("Budget = %+v, want one lease in one group", budget)
	}
	if stats := l.Stats(); stats.Admitted != 1 || stats.Groups != 1 || stats.Leases != 1 {
		t.Fatalf("Stats = %+v, want one admitted lease", stats)
	}
}

func TestAdmitRejectsDuplicateLeaseKey(t *testing.T) {
	l := impl.NewTopicSubscribeLease(leasePolicy())
	subscribe(t, l, "orders", "topic-a", "p0", 80, 60)
	if _, err := l.Admit("orders", "topic-a", "p0", 40, 60); !errors.Is(err, impl.ErrLeaseExists) {
		t.Fatalf("second lease on the same partition = %v, want ErrLeaseExists", err)
	}
	if _, err := l.Admit("orders", "topic-a", "p1", 40, 0); !errors.Is(err, impl.ErrHeartbeatRange) {
		t.Fatalf("deadline at tick zero = %v, want ErrHeartbeatRange", err)
	}
	if _, err := l.Admit("orders", "topic-a", "p1", 40, 601); !errors.Is(err, impl.ErrHeartbeatRange) {
		t.Fatalf("deadline past the policy window = %v, want ErrHeartbeatRange", err)
	}
	if _, err := l.Admit("orders", "topic-a", "p1", 0, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero lease weight = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.Admit("orders", "topic-a", "", 40, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty partition = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.Admit("orders", "", "p1", 40, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty topic = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.Admit("", "topic-a", "p1", 40, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty consumer group = %v, want ErrInvalidArgument", err)
	}
	if group, ok := l.GroupInfo("", "topic-a"); ok || group.Leases != 0 {
		t.Fatalf("GroupInfo after rejected admissions = %+v/%v, want no group", group, ok)
	}
	if stats := l.Stats(); stats.Rejected != 7 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want seven rejections and one admission", stats)
	}
	if group, ok := l.GroupInfo("orders", "topic-a"); !ok || group.Leases != 1 || group.Weight != 80 {
		t.Fatalf("GroupInfo = %+v/%v, want the surviving lease only", group, ok)
	}
}

func TestAdmitBatchHonoursGroupCeiling(t *testing.T) {
	policy := leasePolicy()
	policy.MaxGroups = 4
	policy.MaxLeases = 8
	policy.MaxPerGroup = 3
	l := impl.NewTopicSubscribeLease(policy)
	batch, err := l.AdmitBatch("orders", "topic-c", 3, 50, 120)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if len(batch) != 3 {
		t.Fatalf("AdmitBatch returned %d leases, want 3", len(batch))
	}
	partitions := make(map[string]bool)
	for i, lease := range batch {
		if lease.GroupID != "orders" || lease.TopicID != "topic-c" || lease.Weight != 50 || lease.Settled {
			t.Fatalf("AdmitBatch lease %d = %+v, want a live topic-c lease", i, lease)
		}
		if lease.Partition == "" || partitions[lease.Partition] {
			t.Fatalf("AdmitBatch lease %d partition = %q, want a distinct non-empty partition", i, lease.Partition)
		}
		partitions[lease.Partition] = true
	}
	if _, err := l.AdmitBatch("orders", "topic-c", 1, 50, 120); !errors.Is(err, impl.ErrGroupCap) {
		t.Fatalf("batch over the per-group ceiling = %v, want ErrGroupCap", err)
	}
	if _, err := l.AdmitBatch("orders", "topic-c", 0, 50, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty batch = %v, want ErrInvalidArgument", err)
	}
	if group, ok := l.GroupInfo("orders", "topic-c"); !ok || group.Leases != 3 || group.Weight != 150 {
		t.Fatalf("GroupInfo = %+v/%v, want three leases worth one hundred fifty", group, ok)
	}
}

// Settlement scenarios: partial consumption accumulates, replay and overdraft
// leave the shared budget alone.
func TestSettleChargesLeaseBudget(t *testing.T) {
	l := impl.NewTopicSubscribeLease(leasePolicy())
	lease := subscribe(t, l, "orders", "topic-a", "p0", 100, 90)
	first := settleLease(t, l, lease.LeaseID, 40)
	if first.Consumed != 40 || first.Remaining != 60 || first.Lease.Settled {
		t.Fatalf("Settle = %+v, want forty consumed and sixty left", first)
	}
	if first.Compared < 0 || first.Compared > 64 {
		t.Fatalf("Settle compared %d leases, want 0..64", first.Compared)
	}
	if budget := l.Budget(); budget.Used != 40 || budget.Held != 60 || budget.Remaining != 900 {
		t.Fatalf("Budget = %+v, want forty used and sixty still held", budget)
	}
	second := settleLease(t, l, lease.LeaseID, 60)
	if second.Remaining != 0 || !second.Lease.Settled {
		t.Fatalf("second Settle = %+v, want the lease settled", second)
	}
	if budget := l.Budget(); budget.Used != 100 || budget.Held != 0 || budget.Remaining != 900 {
		t.Fatalf("Budget = %+v, want one hundred used and nothing held", budget)
	}
	if stats := l.Stats(); stats.Settled != 1 || stats.Compares <= 0 {
		t.Fatalf("Stats = %+v, want one settled lease and non-zero comparisons", stats)
	}
}

func TestSettleRejectsOverdraftAndReplay(t *testing.T) {
	l := impl.NewTopicSubscribeLease(leasePolicy())
	lease := subscribe(t, l, "orders", "topic-a", "p0", 50, 60)
	if _, err := l.Settle(lease.LeaseID, 70); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the lease weight = %v, want ErrOverdraft", err)
	}
	if _, err := l.Settle("ghost#1", 10); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("settlement of an unknown lease = %v, want ErrLeaseMissing", err)
	}
	if _, err := l.Settle(lease.LeaseID, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero settlement = %v, want ErrInvalidArgument", err)
	}
	settleLease(t, l, lease.LeaseID, 50)
	if _, err := l.Settle(lease.LeaseID, 10); !errors.Is(err, impl.ErrLeaseSettled) {
		t.Fatalf("replayed settlement = %v, want ErrLeaseSettled", err)
	}
	if budget := l.Budget(); budget.Used != 50 || budget.Held != 0 || budget.Remaining != 950 {
		t.Fatalf("Budget = %+v, want fifty used after rejected retries", budget)
	}
}

// Expiry and rotation scenarios: deadlines return unused weight, and a new
// generation invalidates every old lease.
func TestExpireReturnsUnusedLeaseWeight(t *testing.T) {
	l := impl.NewTopicSubscribeLease(leasePolicy())
	short := subscribe(t, l, "short", "topic-a", "p0", 30, 40)
	long := subscribe(t, l, "long", "topic-b", "p0", 70, 90)
	settleLease(t, l, short.LeaseID, 10)
	view := l.Expire(60)
	if view.Now != 60 || view.Leases != 1 || view.Groups != 1 || view.Released != 20 {
		t.Fatalf("Expire = %+v, want one lease and twenty weight released", view)
	}
	if _, ok := l.SubscriptionInfo(short.LeaseID); ok {
		t.Fatalf("SubscriptionInfo(%q) still reports the expired lease", short.LeaseID)
	}
	if _, ok := l.SubscriptionInfo(long.LeaseID); !ok {
		t.Fatalf("SubscriptionInfo(%q) lost a lease inside its deadline", long.LeaseID)
	}
	if budget := l.Budget(); budget.Used != 10 || budget.Held != 70 || budget.Remaining != 920 || budget.Leases != 1 {
		t.Fatalf("Budget = %+v, want ten used and seventy still held", budget)
	}
	if stats := l.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired lease", stats)
	}
}

func TestRotateDropsPreviousGenerationLeases(t *testing.T) {
	l := impl.NewTopicSubscribeLease(leasePolicy())
	lease := subscribe(t, l, "orders", "topic-a", "p0", 80, 120)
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
	if budget := l.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Held != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want a clean generation two budget", budget)
	}
	fresh := subscribe(t, l, "orders", "topic-a", "p0", 50, 90)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
}

func TestRenewAndReleaseSubscription(t *testing.T) {
	l := impl.NewTopicSubscribeLease(leasePolicy())
	lease := subscribe(t, l, "orders", "topic-a", "p0", 45, 60)
	renewed, err := l.RenewSubscription(lease.LeaseID, 120)
	if err != nil {
		t.Fatalf("RenewSubscription: %v", err)
	}
	if renewed.Deadline != 120 || renewed.LeaseID != lease.LeaseID {
		t.Fatalf("RenewSubscription = %+v, want the deadline moved to 120", renewed)
	}
	if _, err := l.RenewSubscription(lease.LeaseID, 601); !errors.Is(err, impl.ErrHeartbeatRange) {
		t.Fatalf("renewal past the policy window = %v, want ErrHeartbeatRange", err)
	}
	if _, err := l.RenewSubscription("ghost#1", 120); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("renewal of an unknown lease = %v, want ErrLeaseMissing", err)
	}
	released, err := l.ReleaseSubscription(lease.LeaseID)
	if err != nil {
		t.Fatalf("ReleaseSubscription: %v", err)
	}
	if released.LeaseID != lease.LeaseID || released.Weight != 45 {
		t.Fatalf("ReleaseSubscription = %+v, want the released lease", released)
	}
	if _, ok := l.SubscriptionInfo(lease.LeaseID); ok {
		t.Fatalf("SubscriptionInfo(%q) still reports the released lease", lease.LeaseID)
	}
	if budget := l.Budget(); budget.Used != 0 || budget.Held != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want the release to return all weight", budget)
	}
	if _, err := l.ReleaseSubscription(lease.LeaseID); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("released lease repeated = %v, want ErrLeaseMissing", err)
	}
}

// Recovery scenarios: a snapshot resumes on another instance and a malformed
// payload leaves the previous account untouched.
func TestSnapshotRestoreKeepsLeaseAccount(t *testing.T) {
	policy := leasePolicy()
	policy.MaxPerGroup = 2
	l := impl.NewTopicSubscribeLease(policy)
	first := subscribe(t, l, "orders", "topic-a", "p0", 100, 90)
	second := subscribe(t, l, "billing", "topic-b", "p0", 60, 120)
	settleLease(t, l, first.LeaseID, 40)
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewTopicSubscribeLease(impl.LeasePolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if budget := target.Budget(); budget.Limit != 1000 || budget.Used != 40 || budget.Held != 120 || budget.Remaining != 840 {
		t.Fatalf("Budget after restore = %+v, want forty used and one hundred twenty held", budget)
	}
	if lease, ok := target.SubscriptionInfo(first.LeaseID); !ok || lease.Consumed != 40 || lease.Settled {
		t.Fatalf("SubscriptionInfo after restore = %+v/%v, want forty consumed and still live", lease, ok)
	}
	if _, err := target.Settle(second.LeaseID, 60); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Held != 60 || budget.Remaining != 840 {
		t.Fatalf("Budget after restoring settlement = %+v, want one hundred used", budget)
	}
}

func TestRestoreRejectsMalformedPayloadAtomically(t *testing.T) {
	l := impl.NewTopicSubscribeLease(leasePolicy())
	lease := subscribe(t, l, "orders", "topic-a", "p0", 100, 90)
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewTopicSubscribeLease(leasePolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-lease-table"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 0 || budget.Held != 100 || budget.Leases != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous account", i, budget)
		}
		if restored, ok := target.SubscriptionInfo(lease.LeaseID); !ok || restored.Settled {
			t.Fatalf("SubscriptionInfo after rejected payload %d = %+v/%v, want the live lease", i, restored, ok)
		}
	}
}
