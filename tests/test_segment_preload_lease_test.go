package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-game-segment-preload-lease"
)

func leasePolicy() impl.LeasePolicy {
	return impl.LeasePolicy{
		MaxSegments:   8,
		MaxLeases:     32,
		MaxPerSegment: 2,
		Bandwidth:     4000,
		MaxBytes:      1000,
		MaxDeadline:   600,
		MaxCompares:   64,
	}
}

func admitLease(t *testing.T, l *impl.SegmentPreloadLease, segmentID string, bytes, deadline int) impl.LeaseView {
	t.Helper()
	lease, err := l.Admit(segmentID, bytes, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%d,%d): %v", segmentID, bytes, deadline, err)
	}
	return lease
}

// Admission scenarios: a lease reserves bandwidth on its segment, repeated or
// out-of-range requests are rejected, and a batch keeps its identifiers.
func TestApplyPolicyReplacesLeaseBounds(t *testing.T) {
	l := impl.NewSegmentPreloadLease(leasePolicy())
	next := impl.LeasePolicy{
		MaxSegments:   12,
		MaxLeases:     48,
		MaxPerSegment: 3,
		Bandwidth:     6000,
		MaxBytes:      1500,
		MaxDeadline:   900,
		MaxCompares:   96,
	}
	if err := l.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := l.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	l := impl.NewSegmentPreloadLease(leasePolicy())
	cases := []impl.LeasePolicy{
		{MaxSegments: 0, MaxLeases: 32, MaxPerSegment: 2, Bandwidth: 4000, MaxBytes: 1000, MaxDeadline: 600, MaxCompares: 64},
		{MaxSegments: 8, MaxLeases: 0, MaxPerSegment: 2, Bandwidth: 4000, MaxBytes: 1000, MaxDeadline: 600, MaxCompares: 64},
		{MaxSegments: 8, MaxLeases: 32, MaxPerSegment: 0, Bandwidth: 4000, MaxBytes: 1000, MaxDeadline: 600, MaxCompares: 64},
		{MaxSegments: 8, MaxLeases: 32, MaxPerSegment: 2, Bandwidth: 0, MaxBytes: 1000, MaxDeadline: 600, MaxCompares: 64},
		{MaxSegments: 8, MaxLeases: 32, MaxPerSegment: 2, Bandwidth: 4000, MaxBytes: 0, MaxDeadline: 600, MaxCompares: 64},
		{MaxSegments: 8, MaxLeases: 32, MaxPerSegment: 2, Bandwidth: 4000, MaxBytes: 1000, MaxDeadline: 600, MaxCompares: 0},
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

func TestAdmitReservesBandwidthLease(t *testing.T) {
	l := impl.NewSegmentPreloadLease(leasePolicy())
	lease := admitLease(t, l, "intro", 200, 60)
	if lease.LeaseID == "" || lease.SegmentID != "intro" || lease.Generation != 1 || lease.Settled {
		t.Fatalf("Admit = %+v, want a live lease at generation one", lease)
	}
	if lease.Bytes != 200 || lease.Loaded != 0 || lease.Deadline != 60 {
		t.Fatalf("Admit = %+v, want the requested bytes and deadline", lease)
	}
	segment, ok := l.SegmentInfo("intro")
	if !ok || segment.Leases != 1 || segment.Reserved != 200 || segment.Loaded != 0 || segment.Frozen {
		t.Fatalf("SegmentInfo = %+v/%v, want one reserved lease", segment, ok)
	}
	budget := l.Budget()
	if budget.Limit != 4000 || budget.Reserved != 200 || budget.Remaining != 3800 || budget.Leases != 1 {
		t.Fatalf("Budget = %+v, want two hundred bytes reserved", budget)
	}
	if stats := l.Stats(); stats.Admitted != 1 || stats.Segments != 1 {
		t.Fatalf("Stats = %+v, want one admitted lease", stats)
	}
}

func TestAdmitRejectsDuplicateSegmentAndBadRanges(t *testing.T) {
	l := impl.NewSegmentPreloadLease(leasePolicy())
	admitLease(t, l, "intro", 3000, 60)
	admitLease(t, l, "intro", 100, 60)
	if _, err := l.Admit("intro", 100, 60); !errors.Is(err, impl.ErrLeaseLimit) {
		t.Fatalf("third lease on one segment = %v, want ErrLeaseLimit", err)
	}
	if _, err := l.Admit("", 100, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty segment identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.Admit("intro", 0, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero lease bytes = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.Admit("intro", 1001, 60); !errors.Is(err, impl.ErrByteRange) {
		t.Fatalf("lease bytes over the policy range = %v, want ErrByteRange", err)
	}
	if _, err := l.Admit("intro", 100, 0); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("deadline at frame zero = %v, want ErrDeadlineRange", err)
	}
	if _, err := l.Admit("intro", 100, 601); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("deadline over the policy window = %v, want ErrDeadlineRange", err)
	}
	if _, err := l.Admit("other", 950, 60); !errors.Is(err, impl.ErrBandwidth) {
		t.Fatalf("lease over the remaining bandwidth = %v, want ErrBandwidth", err)
	}
	if segment, ok := l.SegmentInfo("other"); ok || segment.Leases != 0 {
		t.Fatalf("SegmentInfo(other) = %+v/%v, want no segment after the rejection", segment, ok)
	}
	if stats := l.Stats(); stats.Rejected != 7 || stats.Admitted != 2 {
		t.Fatalf("Stats = %+v, want seven rejections and two admissions", stats)
	}
}

func TestAdmitBatchHonoursSegmentCeiling(t *testing.T) {
	policy := leasePolicy()
	policy.MaxLeases = 16
	policy.MaxPerSegment = 3
	policy.Bandwidth = 2000
	l := impl.NewSegmentPreloadLease(policy)
	batch, err := l.AdmitBatch("chunked", 3, 50, 90)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if len(batch) != 3 {
		t.Fatalf("AdmitBatch returned %d leases, want 3", len(batch))
	}
	for i, lease := range batch {
		if lease.SegmentID != "chunked" || lease.Bytes != 50 || lease.Settled {
			t.Fatalf("batch lease %d = %+v, want a live chunked lease", i, lease)
		}
	}
	if _, err := l.AdmitBatch("chunked", 1, 50, 90); !errors.Is(err, impl.ErrLeaseLimit) {
		t.Fatalf("batch over the segment ceiling = %v, want ErrLeaseLimit", err)
	}
	if _, err := l.AdmitBatch("chunked", 0, 50, 90); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty batch = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.AdmitBatch("fresh", 3, 1000, 90); !errors.Is(err, impl.ErrBandwidth) {
		t.Fatalf("batch over the remaining bandwidth = %v, want ErrBandwidth", err)
	}
	if segment, ok := l.SegmentInfo("fresh"); ok {
		t.Fatalf("SegmentInfo(fresh) = %+v/%v, want no partial reservation", segment, ok)
	}
	if segment, ok := l.SegmentInfo("chunked"); !ok || segment.Reserved != 150 {
		t.Fatalf("SegmentInfo = %+v/%v, want three reserved leases", segment, ok)
	}
}

// Settlement scenarios: loads consume reserved bytes, a lease settles once,
// and old-generation leases stay rejected.
func TestSettleConsumesReservedBytes(t *testing.T) {
	l := impl.NewSegmentPreloadLease(leasePolicy())
	lease := admitLease(t, l, "intro", 300, 90)
	first, err := l.Settle(lease.LeaseID, 100)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Loaded != 100 || first.Remaining != 200 || first.Lease.Settled {
		t.Fatalf("Settle = %+v, want one hundred loaded and two hundred left", first)
	}
	if first.Compared <= 0 || first.Compared > 64 {
		t.Fatalf("Settle compared %d leases, want 1..64", first.Compared)
	}
	if budget := l.Budget(); budget.Reserved != 200 || budget.Remaining != 3800 {
		t.Fatalf("Budget = %+v, want one hundred bytes returned after the load", budget)
	}
	second, err := l.Settle(lease.LeaseID, 200)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || !second.Lease.Settled {
		t.Fatalf("second Settle = %+v, want the lease settled", second)
	}
	if budget := l.Budget(); budget.Reserved != 0 || budget.Remaining != 4000 {
		t.Fatalf("Budget = %+v, want the full reservation returned", budget)
	}
	if stats := l.Stats(); stats.Settled != 2 || stats.Compares <= 0 {
		t.Fatalf("Stats = %+v, want two settlements and non-zero comparisons", stats)
	}
}

func TestSettleRejectsReplayAndStaleLease(t *testing.T) {
	l := impl.NewSegmentPreloadLease(leasePolicy())
	lease := admitLease(t, l, "intro", 200, 90)
	if _, err := l.Settle("ghost#1", 10); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("settlement of an unknown lease = %v, want ErrLeaseMissing", err)
	}
	if _, err := l.Settle(lease.LeaseID, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero load = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.Settle(lease.LeaseID, 201); !errors.Is(err, impl.ErrOverload) {
		t.Fatalf("load over the reservation = %v, want ErrOverload", err)
	}
	if _, err := l.Settle(lease.LeaseID, 50); err != nil {
		t.Fatalf("partial load: %v", err)
	}
	if _, err := l.Settle(lease.LeaseID, 151); !errors.Is(err, impl.ErrOverload) {
		t.Fatalf("load over the remaining reservation = %v, want ErrOverload", err)
	}
	if _, err := l.Settle(lease.LeaseID, 150); err != nil {
		t.Fatalf("final load: %v", err)
	}
	if _, err := l.Settle(lease.LeaseID, 1); !errors.Is(err, impl.ErrLeaseSettled) {
		t.Fatalf("replayed settlement = %v, want ErrLeaseSettled", err)
	}
	if _, err := l.Rotate(120); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if _, err := l.Settle(lease.LeaseID, 1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-generation lease = %v, want ErrStaleGeneration", err)
	}
}

// Expiry and rotation scenarios: unused reservation returns to the budget and
// a rotation flushes the previous generation.
func TestExpireReleasesUnusedBytes(t *testing.T) {
	l := impl.NewSegmentPreloadLease(leasePolicy())
	short := admitLease(t, l, "short", 100, 40)
	admitLease(t, l, "long", 200, 90)
	if _, err := l.Settle(short.LeaseID, 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	view, err := l.Expire(60)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if view.Now != 60 || view.Released != 60 || view.Leases != 1 {
		t.Fatalf("Expire = %+v, want one lease and sixty unused bytes released", view)
	}
	if _, ok := l.LeaseInfo(short.LeaseID); ok {
		t.Fatalf("LeaseInfo still reports the expired lease")
	}
	if segment, ok := l.SegmentInfo("short"); ok {
		t.Fatalf("SegmentInfo(short) = %+v/%v, want the empty segment folded away", segment, ok)
	}
	if budget := l.Budget(); budget.Reserved != 200 || budget.Remaining != 3800 {
		t.Fatalf("Budget = %+v, want only the long lease reserved", budget)
	}
	if stats := l.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired lease", stats)
	}
}

func TestRotateDropsSegmentsAndLeases(t *testing.T) {
	l := impl.NewSegmentPreloadLease(leasePolicy())
	lease := admitLease(t, l, "intro", 200, 60)
	if _, err := l.Settle(lease.LeaseID, 50); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	view, err := l.Rotate(120)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if view.Generation != 2 || view.Released != 150 || view.Segments != 1 {
		t.Fatalf("Rotate = %+v, want generation two and one segment released", view)
	}
	if l.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", l.Generation())
	}
	if _, ok := l.SegmentInfo("intro"); ok {
		t.Fatalf("SegmentInfo still reports the previous generation segment")
	}
	if _, err := l.Settle(lease.LeaseID, 1); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-generation lease = %v, want ErrStaleGeneration", err)
	}
	if budget := l.Budget(); budget.Generation != 2 || budget.Reserved != 0 || budget.Remaining != 4000 {
		t.Fatalf("Budget = %+v, want a clean generation two budget", budget)
	}
	fresh := admitLease(t, l, "intro", 80, 60)
	if fresh.Generation != 2 || fresh.Settled {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
}

func TestFreezeThawPausesPreload(t *testing.T) {
	l := impl.NewSegmentPreloadLease(leasePolicy())
	lease := admitLease(t, l, "intro", 200, 60)
	frozen, err := l.FreezeState("intro", "bandwidth-saver")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "bandwidth-saver" || frozen.Leases != 1 || frozen.Generation != 1 {
		t.Fatalf("FreezeState = %+v, want one lease kept at generation one", frozen)
	}
	if !l.Frozen("intro") {
		t.Fatalf("Frozen(%q) = false, want true", "intro")
	}
	if _, err := l.Admit("intro", 100, 60); !errors.Is(err, impl.ErrSegmentFrozen) {
		t.Fatalf("lease on a frozen segment = %v, want ErrSegmentFrozen", err)
	}
	if _, err := l.Settle(lease.LeaseID, 50); !errors.Is(err, impl.ErrSegmentFrozen) {
		t.Fatalf("settlement on a frozen segment = %v, want ErrSegmentFrozen", err)
	}
	if _, err := l.FreezeState("intro", "again"); !errors.Is(err, impl.ErrSegmentFrozen) {
		t.Fatalf("second freeze = %v, want ErrSegmentFrozen", err)
	}
	thawed, err := l.ThawState("intro", "resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" {
		t.Fatalf("ThawState = %+v, want a running segment", thawed)
	}
	if _, err := l.Settle(lease.LeaseID, 100); err != nil {
		t.Fatalf("Settle after thaw: %v", err)
	}
	if _, err := l.ThawState("intro", "resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
}

// Recovery scenarios: a snapshot resumes on another instance and a malformed
// payload leaves the previous table untouched.
func TestSnapshotRestoreKeepsLeaseState(t *testing.T) {
	l := impl.NewSegmentPreloadLease(leasePolicy())
	first := admitLease(t, l, "intro", 120, 90)
	second := admitLease(t, l, "outro", 80, 90)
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
	target := impl.NewSegmentPreloadLease(impl.LeasePolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen("intro") {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen("intro"))
	}
	if budget := target.Budget(); budget.Reserved != 160 || budget.Remaining != 3840 || budget.Limit != 4000 {
		t.Fatalf("Budget after restore = %+v, want one hundred sixty bytes reserved", budget)
	}
	if lease, ok := target.LeaseInfo(first.LeaseID); !ok || lease.Loaded != 40 || lease.Settled {
		t.Fatalf("LeaseInfo after restore = %+v/%v, want forty loaded and still live", lease, ok)
	}
	if _, err := target.Settle(second.LeaseID, 80); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if lease, ok := target.LeaseInfo(second.LeaseID); !ok || !lease.Settled {
		t.Fatalf("LeaseInfo after restored settlement = %+v/%v, want the settled lease", lease, ok)
	}
}

func TestSnapshotRestoreRejectsBadPayload(t *testing.T) {
	l := impl.NewSegmentPreloadLease(leasePolicy())
	lease := admitLease(t, l, "intro", 120, 90)
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewSegmentPreloadLease(leasePolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-preload-table"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Reserved != 120 || budget.Segments != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous table", i, budget)
		}
		if restored, ok := target.LeaseInfo(lease.LeaseID); !ok || restored.Settled {
			t.Fatalf("LeaseInfo after rejected payload %d = %+v/%v, want the live lease", i, restored, ok)
		}
	}
}

// Query scenarios: pending leases, list views and the comparison budget follow
// the latest settlement.
func TestPendingAndSegmentQueries(t *testing.T) {
	l := impl.NewSegmentPreloadLease(leasePolicy())
	first := admitLease(t, l, "intro", 60, 90)
	second := admitLease(t, l, "intro", 40, 90)
	pending, err := l.Pending("intro")
	if err != nil {
		t.Fatalf("Pending: %v", err)
	}
	if len(pending) != 2 {
		t.Fatalf("Pending returned %d leases, want 2", len(pending))
	}
	if leases := l.ListLeases(); len(leases) != 2 {
		t.Fatalf("ListLeases returned %d leases, want 2", len(leases))
	}
	if segments := l.ListSegments(); len(segments) != 1 || segments[0].Reserved != 100 {
		t.Fatalf("ListSegments = %+v, want one segment with one hundred reserved", segments)
	}
	if _, err := l.Settle(first.LeaseID, 60); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if info, ok := l.LeaseInfo(second.LeaseID); !ok || info.Loaded != 0 || info.Settled {
		t.Fatalf("LeaseInfo = %+v/%v, want the pending lease", info, ok)
	}
	compared, ceiling := l.CompareBudget()
	if compared <= 0 || compared > 64 || ceiling != 64 {
		t.Fatalf("CompareBudget = %d/%d, want 1..64 over a ceiling of 64", compared, ceiling)
	}
}

// Concurrency scenarios use different segment keys and different leases; the
// same key is exercised only by sequential admission tests.
func TestConcurrentDistinctSegmentsAdmitIndependently(t *testing.T) {
	l := impl.NewSegmentPreloadLease(leasePolicy())
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = l.Admit(fmt.Sprintf("segment-%02d", n), 10, 60)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if segments := l.ListSegments(); len(segments) != writers {
		t.Fatalf("ListSegments = %+v, want %d segments", segments, writers)
	}
	if budget := l.Budget(); budget.Reserved != writers*10 || budget.Segments != writers {
		t.Fatalf("Budget = %+v, want %d bytes over %d segments", budget, writers*10, writers)
	}
}

// Wide scale: admission and settlement must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWidePreloadLeaseMeetsLatencyAndMemoryBudget(t *testing.T) {
	const maxCompare = 24
	const perSegment = 4
	for _, total := range []int{60000, 120000} {
		policy := impl.LeasePolicy{
			MaxSegments:   total / perSegment,
			MaxLeases:     total,
			MaxPerSegment: perSegment,
			Bandwidth:     total,
			MaxBytes:      perSegment,
			MaxDeadline:   1 << 30,
			MaxCompares:   maxCompare,
		}
		l := impl.NewSegmentPreloadLease(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			segmentID := fmt.Sprintf("segment-%07d", i/perSegment)
			if _, err := l.Admit(segmentID, 1, 1<<20); err != nil {
				t.Fatalf("%d leases: Admit(%q): %v", total, segmentID, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 48<<20 {
			t.Fatalf("%d leases use %d bytes, want at most 48 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			leaseID := fmt.Sprintf("segment-%07d#%d", i/perSegment, i%perSegment)
			start := time.Now()
			view, err := l.Settle(leaseID, 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d leases: Settle(%q): %v", total, leaseID, err)
			}
			if view.Compared <= 0 || view.Compared > maxCompare {
				t.Fatalf("%d leases: Settle compared %d rows, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 200*time.Microsecond {
			t.Fatalf("%d leases p99 settle = %v, want at most 200us", total, p99)
		}
		if stats := l.Stats(); stats.Leases != total || stats.Admitted != int64(total) {
			t.Fatalf("%d leases: Stats = %+v, want every lease counted", total, stats)
		}
	}
}
