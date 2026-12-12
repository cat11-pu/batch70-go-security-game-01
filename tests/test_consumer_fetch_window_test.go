package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-infra-consumer-fetch-window"
)

func fetchPolicy() impl.FetchPolicy {
	return impl.FetchPolicy{
		MaxPartitions:   8,
		MaxFetches:      16,
		MaxPerPartition: 32,
		WindowBatches:   1000,
		MaxDeadline:     600,
		MaxCompares:     64,
	}
}

func pull(t *testing.T, w *impl.ConsumerFetchWindow, group, topic, partition string, batches, deadline int) impl.FetchView {
	t.Helper()
	view, err := w.Admit(group, topic, partition, batches, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%q,%d,%d): %v", group, topic, partition, batches, deadline, err)
	}
	return view
}

func acknowledge(t *testing.T, w *impl.ConsumerFetchWindow, fetchID string, acked int) impl.SettleView {
	t.Helper()
	view, err := w.Settle(fetchID, acked)
	if err != nil {
		t.Fatalf("Settle(%q,%d): %v", fetchID, acked, err)
	}
	return view
}

// Admission scenarios: policy replacement, request issuance, range rejection
// and grouped partition ceilings.
func TestApplyPolicyReplacesFetchWindowBounds(t *testing.T) {
	w := impl.NewConsumerFetchWindow(fetchPolicy())
	next := impl.FetchPolicy{
		MaxPartitions:   12,
		MaxFetches:      24,
		MaxPerPartition: 48,
		WindowBatches:   1500,
		MaxDeadline:     900,
		MaxCompares:     96,
	}
	if err := w.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := w.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
}

func TestApplyPolicyRejectsInvalidFetchPolicy(t *testing.T) {
	w := impl.NewConsumerFetchWindow(fetchPolicy())
	cases := []impl.FetchPolicy{
		{MaxPartitions: 0, MaxFetches: 16, MaxPerPartition: 32, WindowBatches: 1000, MaxDeadline: 600, MaxCompares: 64},
		{MaxPartitions: 8, MaxFetches: 0, MaxPerPartition: 32, WindowBatches: 1000, MaxDeadline: 600, MaxCompares: 64},
		{MaxPartitions: 8, MaxFetches: 16, MaxPerPartition: 0, WindowBatches: 1000, MaxDeadline: 600, MaxCompares: 64},
		{MaxPartitions: 8, MaxFetches: 16, MaxPerPartition: 32, WindowBatches: 0, MaxDeadline: 600, MaxCompares: 64},
		{MaxPartitions: 8, MaxFetches: 16, MaxPerPartition: 32, WindowBatches: 1000, MaxDeadline: 0, MaxCompares: 64},
		{MaxPartitions: 8, MaxFetches: 16, MaxPerPartition: 32, WindowBatches: 1000, MaxDeadline: 600, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := w.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := w.Policy(); got != fetchPolicy() {
		t.Fatalf("Policy = %+v, want the original bounds after every rejection", got)
	}
}

func TestAdmitOpensFetchRequest(t *testing.T) {
	w := impl.NewConsumerFetchWindow(fetchPolicy())
	fetch := pull(t, w, "orders", "topic-a", "p0", 120, 90)
	if fetch.FetchID == "" || fetch.GroupID != "orders" || fetch.TopicID != "topic-a" || fetch.Partition != "p0" {
		t.Fatalf("Admit = %+v, want a request bound to orders/topic-a/p0", fetch)
	}
	if fetch.Batches != 120 || fetch.Acked != 0 || fetch.Deadline != 90 || fetch.Generation != 1 || fetch.Settled {
		t.Fatalf("Admit = %+v, want a fresh request at generation one", fetch)
	}
	partition, ok := w.PartitionInfo("orders", "topic-a", "p0")
	if !ok || partition.Fetches != 1 || partition.Batches != 120 || partition.Acked != 0 {
		t.Fatalf("PartitionInfo = %+v/%v, want one request holding one hundred twenty batches", partition, ok)
	}
	budget := w.Budget()
	if budget.Limit != 1000 || budget.Reserved != 120 || budget.Acked != 0 || budget.Remaining != 880 {
		t.Fatalf("Budget = %+v, want one hundred twenty reserved and nothing acknowledged", budget)
	}
	if budget.Fetches != 1 || budget.Partitions != 1 {
		t.Fatalf("Budget = %+v, want one request in one partition", budget)
	}
	if stats := w.Stats(); stats.Admitted != 1 || stats.Fetches != 1 || stats.Partitions != 1 {
		t.Fatalf("Stats = %+v, want one admitted request", stats)
	}
}

func TestAdmitRejectsBadRangesAndPartitionWindow(t *testing.T) {
	w := impl.NewConsumerFetchWindow(fetchPolicy())
	pull(t, w, "orders", "topic-a", "p0", 10, 60)
	if _, err := w.Admit("orders", "topic-a", "p1", 0, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero batches = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("orders", "topic-a", "p1", 33, 60); !errors.Is(err, impl.ErrPartitionWindow) {
		t.Fatalf("batches over the partition ceiling = %v, want ErrPartitionWindow", err)
	}
	if _, err := w.Admit("orders", "topic-a", "p1", 10, 0); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("deadline at tick zero = %v, want ErrDeadlineRange", err)
	}
	if _, err := w.Admit("orders", "topic-a", "p1", 10, 601); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("deadline past the policy window = %v, want ErrDeadlineRange", err)
	}
	if _, err := w.Admit("orders", "topic-a", "", 10, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty partition = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("orders", "", "p1", 10, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty topic = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("", "topic-a", "p1", 10, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty consumer group = %v, want ErrInvalidArgument", err)
	}
	if stats := w.Stats(); stats.Rejected != 7 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want seven rejections and one admission", stats)
	}
	if partition, ok := w.PartitionInfo("orders", "topic-a", "p1"); ok || partition.Batches != 0 {
		t.Fatalf("PartitionInfo after rejected admissions = %+v/%v, want no partition", partition, ok)
	}

	cumulative := impl.NewConsumerFetchWindow(fetchPolicy())
	pull(t, cumulative, "orders", "topic-a", "p0", 20, 60)
	if _, err := cumulative.Admit("orders", "topic-a", "p0", 13, 60); !errors.Is(err, impl.ErrPartitionWindow) {
		t.Fatalf("request past the accumulated partition batches = %v, want ErrPartitionWindow", err)
	}

	tight := fetchPolicy()
	tight.WindowBatches = 40
	tight.MaxPerPartition = 32
	shared := impl.NewConsumerFetchWindow(tight)
	pull(t, shared, "orders", "topic-a", "p0", 30, 60)
	if _, err := shared.Admit("orders", "topic-a", "p1", 30, 60); !errors.Is(err, impl.ErrWindowExhausted) {
		t.Fatalf("request past the shared in-flight window = %v, want ErrWindowExhausted", err)
	}
	if budget := shared.Budget(); budget.Reserved != 30 || budget.Fetches != 1 {
		t.Fatalf("Budget = %+v, want the rejected request to leave no reservation", budget)
	}
}

func TestAdmitBatchHonoursPartitionCeiling(t *testing.T) {
	policy := fetchPolicy()
	policy.MaxPartitions = 4
	policy.MaxFetches = 8
	policy.MaxPerPartition = 40
	policy.WindowBatches = 100
	w := impl.NewConsumerFetchWindow(policy)
	batch, err := w.AdmitBatch("orders", "topic-b", 3, 10, 120)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if len(batch) != 3 {
		t.Fatalf("AdmitBatch returned %d requests, want 3", len(batch))
	}
	partitions := make(map[string]bool)
	for i, fetch := range batch {
		if fetch.GroupID != "orders" || fetch.TopicID != "topic-b" || fetch.Batches != 10 || fetch.Settled {
			t.Fatalf("AdmitBatch request %d = %+v, want a live topic-b request", i, fetch)
		}
		if fetch.Partition == "" || partitions[fetch.Partition] {
			t.Fatalf("AdmitBatch request %d partition = %q, want a distinct non-empty partition", i, fetch.Partition)
		}
		partitions[fetch.Partition] = true
	}
	if _, err := w.AdmitBatch("orders", "topic-b", 2, 10, 120); !errors.Is(err, impl.ErrPartitionCap) {
		t.Fatalf("batch over the partition ceiling = %v, want ErrPartitionCap", err)
	}
	if _, err := w.AdmitBatch("orders", "topic-b", 0, 10, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty batch = %v, want ErrInvalidArgument", err)
	}
	if parts := w.ListPartitions(); len(parts) != 3 {
		t.Fatalf("ListPartitions = %+v, want three partitions", parts)
	}
	if budget := w.Budget(); budget.Reserved != 30 || budget.Fetches != 3 {
		t.Fatalf("Budget = %+v, want thirty batches in three requests", budget)
	}
}

// Acknowledgement scenarios: partial acks release the window, replay and
// overdraft leave the reservation alone.
func TestSettleReleasesInFlightBatches(t *testing.T) {
	w := impl.NewConsumerFetchWindow(fetchPolicy())
	fetch := pull(t, w, "orders", "topic-a", "p0", 100, 90)
	first := acknowledge(t, w, fetch.FetchID, 40)
	if first.Acked != 40 || first.Remaining != 60 || first.Fetch.Settled {
		t.Fatalf("Settle = %+v, want forty acknowledged and sixty left", first)
	}
	if first.Compared < 0 || first.Compared > 64 {
		t.Fatalf("Settle compared %d requests, want 0..64", first.Compared)
	}
	if budget := w.Budget(); budget.Reserved != 60 || budget.Acked != 40 || budget.Remaining != 940 {
		t.Fatalf("Budget = %+v, want forty released and sixty still in flight", budget)
	}
	second := acknowledge(t, w, fetch.FetchID, 60)
	if second.Remaining != 0 || !second.Fetch.Settled {
		t.Fatalf("second Settle = %+v, want the request acknowledged", second)
	}
	if budget := w.Budget(); budget.Reserved != 0 || budget.Acked != 100 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want nothing in flight and one hundred acknowledged", budget)
	}
	if stats := w.Stats(); stats.Settled != 1 || stats.Compares <= 0 {
		t.Fatalf("Stats = %+v, want one settled request and non-zero comparisons", stats)
	}
}

func TestSettleRejectsOverdraftAndReplay(t *testing.T) {
	w := impl.NewConsumerFetchWindow(fetchPolicy())
	fetch := pull(t, w, "orders", "topic-a", "p0", 50, 60)
	if _, err := w.Settle(fetch.FetchID, 70); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("acknowledgement over the fetched batches = %v, want ErrOverdraft", err)
	}
	if _, err := w.Settle("ghost#1", 10); !errors.Is(err, impl.ErrFetchMissing) {
		t.Fatalf("acknowledgement of an unknown request = %v, want ErrFetchMissing", err)
	}
	if _, err := w.Settle(fetch.FetchID, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero acknowledgement = %v, want ErrInvalidArgument", err)
	}
	acknowledge(t, w, fetch.FetchID, 50)
	if _, err := w.Settle(fetch.FetchID, 10); !errors.Is(err, impl.ErrFetchSettled) {
		t.Fatalf("replayed acknowledgement = %v, want ErrFetchSettled", err)
	}
	if budget := w.Budget(); budget.Reserved != 0 || budget.Acked != 50 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want fifty acknowledged after rejected retries", budget)
	}
}

// Expiry and rotation scenarios: deadlines release unacknowledged batches, and
// a new generation invalidates every old request.
func TestExpireReturnsUnackedBatches(t *testing.T) {
	w := impl.NewConsumerFetchWindow(fetchPolicy())
	short := pull(t, w, "short", "topic-a", "p0", 30, 40)
	long := pull(t, w, "long", "topic-b", "p0", 70, 90)
	acknowledge(t, w, short.FetchID, 10)
	view := w.Expire(60)
	if view.Now != 60 || view.Fetches != 1 || view.Partitions != 1 || view.Released != 20 {
		t.Fatalf("Expire = %+v, want one request and twenty batches released", view)
	}
	if _, ok := w.FetchInfo(short.FetchID); ok {
		t.Fatalf("FetchInfo(%q) still reports the expired request", short.FetchID)
	}
	if _, ok := w.FetchInfo(long.FetchID); !ok {
		t.Fatalf("FetchInfo(%q) lost a request inside its deadline", long.FetchID)
	}
	if budget := w.Budget(); budget.Reserved != 70 || budget.Acked != 10 || budget.Remaining != 930 || budget.Fetches != 1 {
		t.Fatalf("Budget = %+v, want seventy in flight and ten acknowledged", budget)
	}
	if stats := w.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired request", stats)
	}
}

func TestRotateDropsPreviousGenerationFetches(t *testing.T) {
	w := impl.NewConsumerFetchWindow(fetchPolicy())
	fetch := pull(t, w, "orders", "topic-a", "p0", 80, 120)
	view := w.Rotate(120)
	if view.Generation != 2 || view.Released != 1 || view.Window != 1000 {
		t.Fatalf("Rotate = %+v, want generation two and one released request", view)
	}
	if w.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", w.Generation())
	}
	if _, err := w.Settle(fetch.FetchID, 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("acknowledgement of an old-generation request = %v, want ErrStaleGeneration", err)
	}
	if budget := w.Budget(); budget.Generation != 2 || budget.Reserved != 0 || budget.Acked != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want a clean generation two window", budget)
	}
	fresh := pull(t, w, "orders", "topic-a", "p0", 50, 90)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
}

// Freeze and request window scenarios: a frozen window stops pulls but still
// drains acknowledgements, and extension or cancellation moves the request
// window without leaking batches.
func TestFreezeStopsFetchAdmission(t *testing.T) {
	w := impl.NewConsumerFetchWindow(fetchPolicy())
	fetch := pull(t, w, "orders", "topic-a", "p0", 40, 60)
	frozen, err := w.FreezeState("broker-pause")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "broker-pause" || frozen.Generation != 1 || frozen.Fetches != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen window holding one request", frozen)
	}
	if _, err := w.Admit("orders", "topic-a", "p1", 10, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.ExtendFetch(fetch.FetchID, 120); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("extension on a frozen window = %v, want ErrFrozen", err)
	}
	acknowledge(t, w, fetch.FetchID, 40)
	if _, err := w.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	thawed, err := w.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" {
		t.Fatalf("ThawState = %+v, want a running window", thawed)
	}
	fresh := pull(t, w, "orders", "topic-a", "p1", 10, 60)
	if fresh.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want generation one", fresh)
	}
	if _, err := w.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := w.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 2 || stats.Settled != 1 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw, two admissions and one settlement", stats)
	}
}

func TestExtendAndCancelFetch(t *testing.T) {
	w := impl.NewConsumerFetchWindow(fetchPolicy())
	fetch := pull(t, w, "orders", "topic-a", "p0", 45, 60)
	extended, err := w.ExtendFetch(fetch.FetchID, 120)
	if err != nil {
		t.Fatalf("ExtendFetch: %v", err)
	}
	if extended.Deadline != 120 || extended.FetchID != fetch.FetchID {
		t.Fatalf("ExtendFetch = %+v, want the deadline moved to 120", extended)
	}
	if _, err := w.ExtendFetch(fetch.FetchID, 601); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("extension past the policy window = %v, want ErrDeadlineRange", err)
	}
	if _, err := w.ExtendFetch("ghost#1", 120); !errors.Is(err, impl.ErrFetchMissing) {
		t.Fatalf("extension of an unknown request = %v, want ErrFetchMissing", err)
	}
	cancelled, err := w.CancelFetch(fetch.FetchID)
	if err != nil {
		t.Fatalf("CancelFetch: %v", err)
	}
	if cancelled.FetchID != fetch.FetchID || cancelled.Batches != 45 {
		t.Fatalf("CancelFetch = %+v, want the cancelled request", cancelled)
	}
	if _, ok := w.FetchInfo(fetch.FetchID); ok {
		t.Fatalf("FetchInfo(%q) still reports the cancelled request", fetch.FetchID)
	}
	if budget := w.Budget(); budget.Reserved != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want the cancellation to return all batches", budget)
	}
	if _, err := w.CancelFetch(fetch.FetchID); !errors.Is(err, impl.ErrFetchMissing) {
		t.Fatalf("cancelled request repeated = %v, want ErrFetchMissing", err)
	}
	settled := pull(t, w, "orders", "topic-a", "p1", 10, 60)
	acknowledge(t, w, settled.FetchID, 10)
	if _, err := w.CancelFetch(settled.FetchID); !errors.Is(err, impl.ErrFetchSettled) {
		t.Fatalf("cancellation of a settled request = %v, want ErrFetchSettled", err)
	}
}

// Recovery scenarios: a snapshot resumes on another instance and a malformed
// payload leaves the previous window untouched.
func TestSnapshotRestoreKeepsFetchWindow(t *testing.T) {
	policy := fetchPolicy()
	policy.MaxPerPartition = 40
	w := impl.NewConsumerFetchWindow(policy)
	first := pull(t, w, "orders", "topic-a", "p0", 100, 90)
	second := pull(t, w, "billing", "topic-b", "p0", 60, 120)
	acknowledge(t, w, first.FetchID, 40)
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewConsumerFetchWindow(impl.FetchPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if budget := target.Budget(); budget.Limit != 1000 || budget.Reserved != 120 || budget.Acked != 40 || budget.Remaining != 880 {
		t.Fatalf("Budget after restore = %+v, want one hundred twenty in flight and forty acknowledged", budget)
	}
	if fetch, ok := target.FetchInfo(first.FetchID); !ok || fetch.Acked != 40 || fetch.Settled {
		t.Fatalf("FetchInfo after restore = %+v/%v, want forty acknowledged and still live", fetch, ok)
	}
	if _, err := target.Settle(second.FetchID, 60); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Reserved != 60 || budget.Acked != 100 || budget.Remaining != 940 {
		t.Fatalf("Budget after restoring acknowledgement = %+v, want sixty still in flight", budget)
	}
}

func TestRestoreRejectsMalformedPayloadAtomically(t *testing.T) {
	w := impl.NewConsumerFetchWindow(fetchPolicy())
	fetch := pull(t, w, "orders", "topic-a", "p0", 100, 90)
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewConsumerFetchWindow(fetchPolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-fetch-window"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Reserved != 100 || budget.Fetches != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous window", i, budget)
		}
		if restored, ok := target.FetchInfo(fetch.FetchID); !ok || restored.Settled {
			t.Fatalf("FetchInfo after rejected payload %d = %+v/%v, want the live request", i, restored, ok)
		}
	}
}

// Concurrency scenarios use different partition keys and different requests;
// the same key is exercised only by sequential admission tests.
func TestConcurrentDistinctPartitionsAdmitAndSettle(t *testing.T) {
	policy := fetchPolicy()
	policy.MaxPartitions = 8
	policy.MaxFetches = 8
	policy.MaxPerPartition = 64
	w := impl.NewConsumerFetchWindow(policy)
	const workers = 8
	views := make([]impl.FetchView, workers)
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			views[n], errs[n] = w.Admit("orders", "topic-a", fmt.Sprintf("p-%02d", n), 10, 60)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if budget := w.Budget(); budget.Reserved != 80 || budget.Fetches != workers {
		t.Fatalf("Budget before settlement = %+v, want eighty batches in eight requests", budget)
	}
	for i := range views {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = w.Settle(views[n].FetchID, 10)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("settler %d: Settle: %v", i, err)
		}
	}
	if budget := w.Budget(); budget.Reserved != 0 || budget.Acked != 80 || budget.Remaining != 1000 {
		t.Fatalf("Budget after settlement = %+v, want eighty acknowledged", budget)
	}
	if stats := w.Stats(); stats.Settled != 8 {
		t.Fatalf("Stats = %+v, want eight settled requests", stats)
	}
}

// Wide scale: pull and acknowledgement must stay inside the comparison,
// latency and memory budgets at both target sizes.
func TestWideFetchWindowMeetsLatencyBudget(t *testing.T) {
	const maxCompare = 16
	for _, total := range []int{30000, 60000} {
		policy := impl.FetchPolicy{
			MaxPartitions:   total,
			MaxFetches:      total,
			MaxPerPartition: 4,
			WindowBatches:   total * 4,
			MaxDeadline:     1 << 30,
			MaxCompares:     maxCompare,
		}
		w := impl.NewConsumerFetchWindow(policy)
		ids := make([]string, total)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			fetch := pull(t, w, fmt.Sprintf("group-%07d", i), "topic-wide", "p0", 2, 1000)
			ids[i] = fetch.FetchID
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 40<<20 {
			t.Fatalf("%d requests use %d bytes, want at most 40 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			start := time.Now()
			view, err := w.Settle(ids[i], 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d requests: Settle(%q): %v", total, ids[i], err)
			}
			if view.Compared <= 0 || view.Compared > maxCompare {
				t.Fatalf("%d requests: Settle compared %d requests, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 250*time.Microsecond {
			t.Fatalf("%d requests p99 settle = %v, want at most 250us", total, p99)
		}
		if stats := w.Stats(); stats.Fetches != total || stats.Admitted != int64(total) {
			t.Fatalf("%d requests: Stats = %+v, want every request counted", total, stats)
		}
	}
}
