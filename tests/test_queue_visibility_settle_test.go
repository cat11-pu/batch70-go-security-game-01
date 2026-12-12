package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-infra-queue-visibility-lease"
)

// Settlement scenarios confirm messages, release the budget, redeliver overdue
// messages and retire a whole generation.
func TestSettleConfirmsMessageAndReleasesBudget(t *testing.T) {
	q := impl.NewQueueVisibilityLease(visibilityPolicy())
	lease := takeMessage(t, q, "orders", "msg-1", "worker-a", 60)
	view, err := q.Settle(lease.LeaseID)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if view.LeaseID != lease.LeaseID || view.QueueID != "orders" || view.MessageID != "msg-1" || view.Owner != "worker-a" {
		t.Fatalf("Settle = %+v, want the confirmed msg-1 lease", view)
	}
	if !view.Released || view.Remaining != 15 {
		t.Fatalf("Settle = %+v, want the in-flight unit released", view)
	}
	if view.Compared < 1 || view.Compared > 12 {
		t.Fatalf("Settle compared %d records, want 1..12", view.Compared)
	}
	if budget := q.Budget(); budget.Used != 0 || budget.Remaining != 16 || budget.Leases != 0 {
		t.Fatalf("Budget = %+v, want the unit returned", budget)
	}
	if _, ok := q.LeaseInfo(lease.LeaseID); ok {
		t.Fatalf("LeaseInfo(%q) still reports the confirmed lease", lease.LeaseID)
	}
	message, ok := q.MessageInfo("orders", "msg-1")
	if !ok || message.State != impl.MessageConfirmed || message.LeaseID != "" || message.Attempts != 1 {
		t.Fatalf("MessageInfo = %+v/%v, want the message confirmed after one attempt", message, ok)
	}
	queue, ok := q.QueueInfo("orders")
	if !ok || queue.Confirmed != 1 || queue.Inflight != 0 || queue.Ready != 0 {
		t.Fatalf("QueueInfo = %+v/%v, want one confirmed message", queue, ok)
	}
	if stats := q.Stats(); stats.Settled != 1 || stats.Compared <= 0 {
		t.Fatalf("Stats = %+v, want one settlement and comparisons counted", stats)
	}
}

func TestSettleRejectsReplayAndUnknownLease(t *testing.T) {
	q := impl.NewQueueVisibilityLease(visibilityPolicy())
	lease := takeMessage(t, q, "orders", "msg-1", "worker-a", 60)
	if _, err := q.Settle(lease.LeaseID); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if _, err := q.Settle(lease.LeaseID); !errors.Is(err, impl.ErrLeaseSettled) {
		t.Fatalf("replayed confirmation = %v, want ErrLeaseSettled", err)
	}
	if _, err := q.Settle("ghost#1"); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("confirmation of an unknown lease = %v, want ErrLeaseMissing", err)
	}
	if budget := q.Budget(); budget.Used != 0 || budget.Remaining != 16 {
		t.Fatalf("Budget = %+v, want no extra release after rejected confirmations", budget)
	}
	if stats := q.Stats(); stats.Settled != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats = %+v, want one settlement and two rejections", stats)
	}
}

func TestExpireRedeliversOverdueMessage(t *testing.T) {
	q := impl.NewQueueVisibilityLease(visibilityPolicy())
	short := takeMessage(t, q, "orders", "msg-1", "worker-a", 30)
	long := takeMessage(t, q, "orders", "msg-2", "worker-b", 90)
	view := q.Expire(60)
	if view.Now != 60 || view.Leases != 1 || view.Queues != 1 || view.Redelivered != 1 || view.Generation != 1 {
		t.Fatalf("Expire = %+v, want one message redelivered", view)
	}
	message, ok := q.MessageInfo("orders", "msg-1")
	if !ok || message.State != impl.MessageReady || message.LeaseID != "" || message.Attempts != 1 {
		t.Fatalf("MessageInfo(msg-1) = %+v/%v, want the message ready after one attempt", message, ok)
	}
	if _, ok := q.LeaseInfo(short.LeaseID); ok {
		t.Fatalf("LeaseInfo(%q) still reports the expired lease", short.LeaseID)
	}
	if _, ok := q.LeaseInfo(long.LeaseID); !ok {
		t.Fatalf("LeaseInfo(%q) lost a lease inside its deadline", long.LeaseID)
	}
	if budget := q.Budget(); budget.Leases != 1 || budget.Used != 1 || budget.Remaining != 15 {
		t.Fatalf("Budget = %+v, want the expired unit released", budget)
	}
	again := takeMessage(t, q, "orders", "msg-1", "worker-c", 120)
	if again.Attempts != 2 || again.LeaseID == short.LeaseID {
		t.Fatalf("Admit after expiry = %+v, want a second attempt under a new lease", again)
	}
	if stats := q.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expiry pass to count", stats)
	}
}

func TestRotateInvalidatesOldGeneration(t *testing.T) {
	q := impl.NewQueueVisibilityLease(visibilityPolicy())
	lease := takeMessage(t, q, "orders", "msg-1", "worker-a", 120)
	view := q.Rotate(120)
	if view.Generation != 2 || view.Released != 1 || view.Budget != 16 || view.Now != 120 {
		t.Fatalf("Rotate = %+v, want generation two and one released lease", view)
	}
	if q.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", q.Generation())
	}
	if _, err := q.Settle(lease.LeaseID); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("confirmation of a retired lease = %v, want ErrStaleGeneration", err)
	}
	if _, ok := q.LeaseInfo(lease.LeaseID); ok {
		t.Fatalf("LeaseInfo(%q) still reports the retired lease", lease.LeaseID)
	}
	message, ok := q.MessageInfo("orders", "msg-1")
	if !ok || message.State != impl.MessageReady || message.Generation != 1 {
		t.Fatalf("MessageInfo = %+v/%v, want the message ready again", message, ok)
	}
	if budget := q.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 16 || budget.Leases != 0 {
		t.Fatalf("Budget = %+v, want a clean generation-two budget", budget)
	}
	fresh := takeMessage(t, q, "orders", "msg-1", "worker-b", 60)
	if fresh.Generation != 2 || fresh.Attempts != 2 {
		t.Fatalf("Admit after rotation = %+v, want a second attempt in generation two", fresh)
	}
	if stats := q.Stats(); stats.Rotated != 1 {
		t.Fatalf("Stats = %+v, want one rotation", stats)
	}
	if next := q.Rotate(300); next.Generation != 3 {
		t.Fatalf("second Rotate = %+v, want generation three", next)
	}
}

func TestMessageAttemptsGrowAcrossRedelivery(t *testing.T) {
	q := impl.NewQueueVisibilityLease(visibilityPolicy())
	takeMessage(t, q, "orders", "msg-1", "worker-a", 30)
	if view := q.Expire(40); view.Redelivered != 1 {
		t.Fatalf("first Expire = %+v, want the message redelivered", view)
	}
	second := takeMessage(t, q, "orders", "msg-1", "worker-b", 30)
	if second.Attempts != 2 || second.Owner != "worker-b" {
		t.Fatalf("second delivery = %+v, want attempt two by worker-b", second)
	}
	if view := q.Expire(90); view.Redelivered != 1 {
		t.Fatalf("second Expire = %+v, want the message redelivered again", view)
	}
	third := takeMessage(t, q, "orders", "msg-1", "worker-c", 30)
	if third.Attempts != 3 {
		t.Fatalf("third delivery = %+v, want attempt three", third)
	}
	if _, err := q.Settle(third.LeaseID); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	message, ok := q.MessageInfo("orders", "msg-1")
	if !ok || message.State != impl.MessageConfirmed || message.Attempts != 3 {
		t.Fatalf("MessageInfo = %+v/%v, want the message confirmed on attempt three", message, ok)
	}
	if stats := q.Stats(); stats.Expired != 2 || stats.Settled != 1 || stats.Admitted != 3 {
		t.Fatalf("Stats = %+v, want two expiries, three admissions and one settlement", stats)
	}
}

// Recovery scenarios resume a snapshot on another table and reject malformed
// payloads without a partial state.
func TestSnapshotRestoreKeepsVisibilityState(t *testing.T) {
	q := impl.NewQueueVisibilityLease(visibilityPolicy())
	first := takeMessage(t, q, "orders", "msg-1", "worker-a", 60)
	second := takeMessage(t, q, "billing", "msg-1", "worker-b", 90)
	if _, err := q.Settle(first.LeaseID); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := q.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewQueueVisibilityLease(impl.VisibilityPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if got := target.Policy(); got != q.Policy() {
		t.Fatalf("Policy after restore = %+v, want %+v", got, q.Policy())
	}
	if budget := target.Budget(); budget.Used != 1 || budget.Remaining != 15 || budget.Limit != 16 || budget.Leases != 1 {
		t.Fatalf("Budget after restore = %+v, want the billing unit still in flight", budget)
	}
	confirmed, ok := target.MessageInfo("orders", "msg-1")
	if !ok || confirmed.State != impl.MessageConfirmed || confirmed.Attempts != 1 {
		t.Fatalf("MessageInfo(orders,msg-1) after restore = %+v/%v, want the confirmed message", confirmed, ok)
	}
	inflight, ok := target.MessageInfo("billing", "msg-1")
	if !ok || inflight.State != impl.MessageInflight || inflight.LeaseID != second.LeaseID {
		t.Fatalf("MessageInfo(billing,msg-1) after restore = %+v/%v, want the live lease", inflight, ok)
	}
	restored, ok := target.LeaseInfo(second.LeaseID)
	if !ok || restored.Owner != "worker-b" || restored.Deadline != 90 {
		t.Fatalf("LeaseInfo after restore = %+v/%v, want the billing lease", restored, ok)
	}
	if _, err := target.Settle(second.LeaseID); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 0 || budget.Remaining != 16 {
		t.Fatalf("Budget after restoring the confirmation = %+v, want the unit returned", budget)
	}
}

func TestSnapshotRestoreRejectsBadPayloadAtomically(t *testing.T) {
	q := impl.NewQueueVisibilityLease(visibilityPolicy())
	first := takeMessage(t, q, "orders", "msg-1", "worker-a", 60)
	second := takeMessage(t, q, "billing", "msg-1", "worker-b", 90)
	if _, err := q.Settle(first.LeaseID); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := q.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewQueueVisibilityLease(visibilityPolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	payloads := [][]byte{nil, {}, []byte("not-a-queue-visibility-lease"), []byte("{")}
	for i, payload := range payloads {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 1 || budget.Leases != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous table", i, budget)
		}
		if message, ok := target.MessageInfo("orders", "msg-1"); !ok || message.State != impl.MessageConfirmed {
			t.Fatalf("MessageInfo after rejected payload %d = %+v/%v, want the confirmed message", i, message, ok)
		}
		if _, ok := target.LeaseInfo(second.LeaseID); !ok {
			t.Fatalf("LeaseInfo after rejected payload %d lost the live lease", i)
		}
	}
}

func TestConcurrentDistinctLeasesSettleOnce(t *testing.T) {
	policy := visibilityPolicy()
	policy.MaxInflight = 8
	q := impl.NewQueueVisibilityLease(policy)
	ids := make([]string, 8)
	for i := range ids {
		ids[i] = fmt.Sprintf("msg-%02d", i)
	}
	batch, err := q.AdmitBatch("orders", ids, "worker-a", 90)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	var wg sync.WaitGroup
	errs := make([]error, len(batch))
	for i, lease := range batch {
		wg.Add(1)
		go func(n int, leaseID string) {
			defer wg.Done()
			_, errs[n] = q.Settle(leaseID)
		}(i, lease.LeaseID)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("settler %d: Settle: %v", i, err)
		}
	}
	if budget := q.Budget(); budget.Used != 0 || budget.Remaining != 8 {
		t.Fatalf("Budget = %+v, want every unit returned", budget)
	}
	if stats := q.Stats(); stats.Settled != 8 {
		t.Fatalf("Stats = %+v, want eight settled leases", stats)
	}
	queue, ok := q.QueueInfo("orders")
	if !ok || queue.Confirmed != 8 || queue.Inflight != 0 {
		t.Fatalf("QueueInfo = %+v/%v, want every message confirmed", queue, ok)
	}
}

// Wide scale: delivery and confirmation must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideQueueVisibilityMeetsLatencyAndMemoryBudget(t *testing.T) {
	const maxCompare = 12
	for _, total := range []int{40000, 90000} {
		policy := impl.VisibilityPolicy{
			MaxQueues:     8,
			MaxInflight:   total,
			MaxBatch:      8,
			MaxVisibility: 1 << 30,
			MaxCompares:   maxCompare,
		}
		q := impl.NewQueueVisibilityLease(policy)
		leaseIDs := make([]string, 0, total)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			queueID := fmt.Sprintf("queue-%02d", i%8)
			messageID := fmt.Sprintf("msg-%07d", i)
			lease := takeMessage(t, q, queueID, messageID, "worker-a", 1000)
			leaseIDs = append(leaseIDs, lease.LeaseID)
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 48<<20 {
			t.Fatalf("%d messages use %d bytes, want at most 48 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			start := time.Now()
			view, err := q.Settle(leaseIDs[i%total])
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d messages: Settle(%q): %v", total, leaseIDs[i%total], err)
			}
			if view.Compared < 1 || view.Compared > maxCompare {
				t.Fatalf("%d messages: Settle compared %d records, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 460*time.Microsecond {
			t.Fatalf("%d messages p99 confirmation = %v, want at most 460us", total, p99)
		}
		if stats := q.Stats(); stats.Messages != total || stats.Admitted != int64(total) {
			t.Fatalf("%d messages: Stats = %+v, want every message counted", total, stats)
		}
	}
}
