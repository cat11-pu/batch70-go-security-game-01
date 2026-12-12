package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch70-go-infra-queue-visibility-lease"
)

func visibilityPolicy() impl.VisibilityPolicy {
	return impl.VisibilityPolicy{
		MaxQueues:     8,
		MaxInflight:   16,
		MaxBatch:      4,
		MaxVisibility: 600,
		MaxCompares:   12,
	}
}

func takeMessage(t *testing.T, q *impl.QueueVisibilityLease, queueID, messageID, owner string, visibility int) impl.LeaseView {
	t.Helper()
	lease, err := q.Admit(queueID, messageID, owner, visibility)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%q,%d): %v", queueID, messageID, owner, visibility, err)
	}
	return lease
}

// Delivery scenarios cover policy replacement, single-message admission,
// batch delivery, renewal, freezing and per-queue listings.
func TestApplyPolicyReplacesAndRejectsBounds(t *testing.T) {
	q := impl.NewQueueVisibilityLease(visibilityPolicy())
	next := impl.VisibilityPolicy{
		MaxQueues:     16,
		MaxInflight:   32,
		MaxBatch:      8,
		MaxVisibility: 1200,
		MaxCompares:   24,
	}
	if err := q.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := q.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
	cases := []impl.VisibilityPolicy{
		{MaxQueues: 0, MaxInflight: 32, MaxBatch: 8, MaxVisibility: 1200, MaxCompares: 24},
		{MaxQueues: 16, MaxInflight: 0, MaxBatch: 8, MaxVisibility: 1200, MaxCompares: 24},
		{MaxQueues: 16, MaxInflight: 32, MaxBatch: 0, MaxVisibility: 1200, MaxCompares: 24},
		{MaxQueues: 16, MaxInflight: 32, MaxBatch: 8, MaxVisibility: 0, MaxCompares: 24},
		{MaxQueues: 16, MaxInflight: 32, MaxBatch: 8, MaxVisibility: 1200, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := q.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := q.Policy(); got != next {
		t.Fatalf("Policy = %+v, want the accepted bounds after every rejection", got)
	}
}

func TestAdmitIssuesVisibilityLease(t *testing.T) {
	q := impl.NewQueueVisibilityLease(visibilityPolicy())
	lease := takeMessage(t, q, "orders", "msg-1", "worker-a", 30)
	if lease.LeaseID == "" || lease.QueueID != "orders" || lease.MessageID != "msg-1" || lease.Owner != "worker-a" {
		t.Fatalf("Admit = %+v, want a msg-1 lease held by worker-a", lease)
	}
	if lease.Deadline != 30 || lease.Attempts != 1 || lease.Generation != 1 || lease.Confirmed {
		t.Fatalf("Admit = %+v, want a fresh generation-one lease at attempt one", lease)
	}
	message, ok := q.MessageInfo("orders", "msg-1")
	if !ok || message.State != impl.MessageInflight || message.LeaseID != lease.LeaseID || message.Attempts != 1 {
		t.Fatalf("MessageInfo = %+v/%v, want the message in flight", message, ok)
	}
	queue, ok := q.QueueInfo("orders")
	if !ok || queue.Inflight != 1 || queue.Ready != 0 || queue.Generation != 1 {
		t.Fatalf("QueueInfo = %+v/%v, want one in-flight message", queue, ok)
	}
	if budget := q.Budget(); budget.Limit != 16 || budget.Used != 1 || budget.Remaining != 15 || budget.Leases != 1 || budget.Queues != 1 {
		t.Fatalf("Budget = %+v, want one unit of the in-flight budget used", budget)
	}
	if stats := q.Stats(); stats.Admitted != 1 || stats.Leases != 1 || stats.Messages != 1 {
		t.Fatalf("Stats = %+v, want one admitted lease", stats)
	}
}

func TestAdmitRejectsInflightMessageAndBadRanges(t *testing.T) {
	q := impl.NewQueueVisibilityLease(visibilityPolicy())
	takeMessage(t, q, "orders", "msg-1", "worker-a", 30)
	if _, err := q.Admit("orders", "msg-1", "worker-b", 30); !errors.Is(err, impl.ErrMessageInflight) {
		t.Fatalf("second delivery of the same message = %v, want ErrMessageInflight", err)
	}
	cases := []struct {
		queueID    string
		messageID  string
		owner      string
		visibility int
		want       error
	}{
		{"", "msg-2", "worker-b", 30, impl.ErrInvalidArgument},
		{"orders", "", "worker-b", 30, impl.ErrInvalidArgument},
		{"orders", "msg-2", "", 30, impl.ErrInvalidArgument},
		{"orders", "msg-2", "worker-b", 0, impl.ErrVisibilityRange},
		{"orders", "msg-2", "worker-b", 601, impl.ErrVisibilityRange},
	}
	for i, c := range cases {
		if _, err := q.Admit(c.queueID, c.messageID, c.owner, c.visibility); !errors.Is(err, c.want) {
			t.Fatalf("case %d: Admit(%q,%q,%q,%d) = %v, want %v", i, c.queueID, c.messageID, c.owner, c.visibility, err, c.want)
		}
	}
	second := takeMessage(t, q, "orders", "msg-2", "worker-b", 30)
	if _, err := q.Settle(second.LeaseID); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if _, err := q.Admit("orders", "msg-2", "worker-c", 30); !errors.Is(err, impl.ErrMessageConfirmed) {
		t.Fatalf("delivery of a confirmed message = %v, want ErrMessageConfirmed", err)
	}
	if message, ok := q.MessageInfo("orders", "msg-2"); !ok || message.State != impl.MessageConfirmed {
		t.Fatalf("MessageInfo = %+v/%v, want the confirmed message untouched", message, ok)
	}
	if stats := q.Stats(); stats.Admitted != 2 || stats.Rejected != 7 {
		t.Fatalf("Stats = %+v, want two admissions and seven rejections", stats)
	}
}

func TestAdmitBatchIsAllOrNothing(t *testing.T) {
	policy := visibilityPolicy()
	policy.MaxQueues = 4
	policy.MaxInflight = 8
	policy.MaxBatch = 4
	q := impl.NewQueueVisibilityLease(policy)
	batch, err := q.AdmitBatch("orders", []string{"msg-1", "msg-2", "msg-3"}, "worker-a", 40)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if len(batch) != 3 {
		t.Fatalf("AdmitBatch returned %d leases, want 3", len(batch))
	}
	for i, lease := range batch {
		if lease.LeaseID == "" || lease.QueueID != "orders" || lease.Owner != "worker-a" || lease.Attempts != 1 {
			t.Fatalf("batch lease %d = %+v, want a first delivery by worker-a", i, lease)
		}
	}
	if budget := q.Budget(); budget.Leases != 3 || budget.Used != 3 {
		t.Fatalf("Budget = %+v, want three in-flight units", budget)
	}
	if _, err := q.AdmitBatch("orders", []string{"msg-1", "msg-4"}, "worker-b", 40); !errors.Is(err, impl.ErrMessageInflight) {
		t.Fatalf("batch with an in-flight message = %v, want ErrMessageInflight", err)
	}
	if message, ok := q.MessageInfo("orders", "msg-4"); ok || message.State != "" {
		t.Fatalf("MessageInfo(msg-4) = %+v/%v, want the batch rejected as a whole", message, ok)
	}
	if _, err := q.AdmitBatch("orders", []string{"msg-5", "msg-6", "msg-7", "msg-8", "msg-9"}, "worker-b", 40); !errors.Is(err, impl.ErrBatchRange) {
		t.Fatalf("batch over the batch ceiling = %v, want ErrBatchRange", err)
	}
	if _, err := q.AdmitBatch("orders", nil, "worker-b", 40); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty batch = %v, want ErrInvalidArgument", err)
	}
	if _, err := q.AdmitBatch("orders", []string{"msg-5", "msg-5"}, "worker-b", 40); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("batch with a repeated message = %v, want ErrInvalidArgument", err)
	}
	if budget := q.Budget(); budget.Leases != 3 || budget.Used != 3 {
		t.Fatalf("Budget after rejected batches = %+v, want the first delivery only", budget)
	}
}

func TestRenewExtendsVisibilityDeadline(t *testing.T) {
	q := impl.NewQueueVisibilityLease(visibilityPolicy())
	lease := takeMessage(t, q, "orders", "msg-1", "worker-a", 30)
	renewed, err := q.Renew(lease.LeaseID, 90)
	if err != nil {
		t.Fatalf("Renew: %v", err)
	}
	if renewed.Deadline != 90 || renewed.LeaseID != lease.LeaseID || renewed.Owner != "worker-a" || renewed.Attempts != 1 {
		t.Fatalf("Renew = %+v, want the same lease at deadline 90", renewed)
	}
	if _, err := q.Renew(lease.LeaseID, 80); !errors.Is(err, impl.ErrVisibilityOrder) {
		t.Fatalf("renewal that does not move forward = %v, want ErrVisibilityOrder", err)
	}
	if _, err := q.Renew(lease.LeaseID, 601); !errors.Is(err, impl.ErrVisibilityRange) {
		t.Fatalf("renewal past the policy window = %v, want ErrVisibilityRange", err)
	}
	if _, err := q.Renew("ghost#1", 90); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("renewal of an unknown lease = %v, want ErrLeaseMissing", err)
	}
	current, ok := q.LeaseInfo(lease.LeaseID)
	if !ok || current.Deadline != 90 || current.Attempts != 1 {
		t.Fatalf("LeaseInfo = %+v/%v, want the renewed lease", current, ok)
	}
	if stats := q.Stats(); stats.Rejected != 3 {
		t.Fatalf("Stats = %+v, want three rejections", stats)
	}
}

func TestFreezeThawStopsDelivery(t *testing.T) {
	q := impl.NewQueueVisibilityLease(visibilityPolicy())
	lease := takeMessage(t, q, "orders", "msg-1", "worker-a", 60)
	frozen, err := q.FreezeState("consumer-drain")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "consumer-drain" || frozen.Generation != 1 || frozen.Leases != 1 {
		t.Fatalf("FreezeState = %+v, want the live lease kept under the frozen table", frozen)
	}
	if _, err := q.Admit("orders", "msg-2", "worker-b", 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("delivery on a frozen table = %v, want ErrFrozen", err)
	}
	if _, err := q.AdmitBatch("orders", []string{"msg-2", "msg-3"}, "worker-b", 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("batch delivery on a frozen table = %v, want ErrFrozen", err)
	}
	if _, err := q.Renew(lease.LeaseID, 120); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("renewal on a frozen table = %v, want ErrFrozen", err)
	}
	if _, err := q.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	confirmed, err := q.Settle(lease.LeaseID)
	if err != nil {
		t.Fatalf("confirmation during freeze: %v", err)
	}
	if confirmed.MessageID != "msg-1" || !confirmed.Released {
		t.Fatalf("Settle during freeze = %+v, want the earlier delivery confirmed", confirmed)
	}
	thawed, err := q.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" || thawed.Generation != 1 {
		t.Fatalf("ThawState = %+v, want a running table at generation one", thawed)
	}
	fresh := takeMessage(t, q, "orders", "msg-2", "worker-b", 60)
	if fresh.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want generation one", fresh)
	}
	if _, err := q.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := q.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 2 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and two admissions", stats)
	}
}

// Concurrency scenarios use distinct messages; the same message is exercised
// only by the sequential delivery tests.
func TestConcurrentDistinctMessagesLeaseIndependently(t *testing.T) {
	policy := visibilityPolicy()
	policy.MaxInflight = 8
	q := impl.NewQueueVisibilityLease(policy)
	const workers = 8
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = q.Admit("orders", fmt.Sprintf("msg-%02d", n), "worker-a", 60)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d: Admit: %v", i, err)
		}
	}
	queue, ok := q.QueueInfo("orders")
	if !ok || queue.Inflight != workers {
		t.Fatalf("QueueInfo = %+v/%v, want %d in-flight messages", queue, ok, workers)
	}
	if budget := q.Budget(); budget.Leases != workers || budget.Used != workers || budget.Remaining != 0 {
		t.Fatalf("Budget = %+v, want the in-flight budget filled", budget)
	}
	if stats := q.Stats(); stats.Admitted != int64(workers) {
		t.Fatalf("Stats = %+v, want every admission counted", stats)
	}
}

func TestQueueInfoCountsMessageStates(t *testing.T) {
	q := impl.NewQueueVisibilityLease(visibilityPolicy())
	first := takeMessage(t, q, "orders", "msg-1", "worker-a", 60)
	takeMessage(t, q, "orders", "msg-2", "worker-b", 60)
	if _, err := q.Settle(first.LeaseID); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	queue, ok := q.QueueInfo("orders")
	if !ok || queue.Ready != 0 || queue.Inflight != 1 || queue.Confirmed != 1 || queue.Generation != 1 {
		t.Fatalf("QueueInfo = %+v/%v, want one in-flight and one confirmed message", queue, ok)
	}
	messages := q.ListMessages("orders")
	if len(messages) != 2 || messages[0].MessageID != "msg-1" || messages[1].MessageID != "msg-2" {
		t.Fatalf("ListMessages = %+v, want both messages in identifier order", messages)
	}
	if messages[0].State != impl.MessageConfirmed || messages[1].State != impl.MessageInflight {
		t.Fatalf("ListMessages states = %q/%q, want confirmed then inflight", messages[0].State, messages[1].State)
	}
	confirmed, ok := q.MessageInfo("orders", "msg-1")
	if !ok || confirmed.State != impl.MessageConfirmed || confirmed.Attempts != 1 || confirmed.LeaseID != "" {
		t.Fatalf("MessageInfo = %+v/%v, want the confirmed message with one attempt", confirmed, ok)
	}
	if _, ok := q.MessageInfo("orders", "ghost"); ok {
		t.Fatalf("MessageInfo(ghost) reported an unknown message")
	}
}

func TestLeaseListingPerQueue(t *testing.T) {
	policy := visibilityPolicy()
	policy.MaxQueues = 8
	policy.MaxInflight = 8
	q := impl.NewQueueVisibilityLease(policy)
	first := takeMessage(t, q, "orders", "msg-1", "worker-a", 60)
	second := takeMessage(t, q, "orders", "msg-2", "worker-b", 90)
	takeMessage(t, q, "billing", "msg-1", "worker-c", 30)
	orders := q.ListLeases("orders")
	if len(orders) != 2 {
		t.Fatalf("ListLeases(orders) = %+v, want two leases", orders)
	}
	seen := map[string]bool{}
	for _, lease := range orders {
		seen[lease.MessageID] = true
		if lease.QueueID != "orders" || lease.Confirmed {
			t.Fatalf("ListLeases(orders) entry = %+v, want a live orders lease", lease)
		}
	}
	if !seen["msg-1"] || !seen["msg-2"] {
		t.Fatalf("ListLeases(orders) = %+v, want msg-1 and msg-2", orders)
	}
	if billing := q.ListLeases("billing"); len(billing) != 1 || billing[0].MessageID != "msg-1" {
		t.Fatalf("ListLeases(billing) = %+v, want the billing lease", billing)
	}
	if ghost := q.ListLeases("ghost"); len(ghost) != 0 {
		t.Fatalf("ListLeases(ghost) = %+v, want no leases", ghost)
	}
	current, ok := q.LeaseInfo(second.LeaseID)
	if !ok || current.Owner != "worker-b" || current.Deadline != 90 {
		t.Fatalf("LeaseInfo = %+v/%v, want the second orders lease", current, ok)
	}
	if _, ok := q.LeaseInfo(first.LeaseID); !ok {
		t.Fatalf("LeaseInfo(%q) lost the first lease", first.LeaseID)
	}
}
