package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-infra-log-tail-lease"
)

// Expiry, rotation and freeze scenarios: deadlines drop handles, a rotation
// invalidates the previous generation and a freeze holds the current cursor.
func TestExpireReleasesHandlesAtDeadline(t *testing.T) {
	s := impl.NewLogTailLease(tailPolicy())
	short := followFile(t, s, "short.log", "lease-short-1", 30, 40)
	long := followFile(t, s, "long.log", "lease-long-1", 70, 90)
	view := s.Expire(60)
	if view.Now != 60 || view.Leases != 1 || view.Files != 1 || view.Released != 30 || view.Generation != 1 {
		t.Fatalf("Expire = %+v, want one lease and thirty unread bytes released", view)
	}
	if _, ok := s.LeaseInfo(short.LeaseID); ok {
		t.Fatalf("LeaseInfo(%q) still reports the expired lease", short.LeaseID)
	}
	if _, ok := s.LeaseInfo(long.LeaseID); !ok {
		t.Fatalf("LeaseInfo(%q) lost a lease inside its expiry", long.LeaseID)
	}
	if s.Handles() != 1 {
		t.Fatalf("Handles() = %d, want only the long lease handle held", s.Handles())
	}
	if budget := s.Budget(); budget.Used != 0 || budget.Remaining != 1000 || budget.Files != 1 || budget.Leases != 1 {
		t.Fatalf("Budget = %+v, want one live lease and an untouched read budget", budget)
	}
	if files := s.ListFiles(); len(files) != 1 || files[0].FileID != "long.log" {
		t.Fatalf("ListFiles = %+v, want only the file with a live lease", files)
	}
	if stats := s.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired lease", stats)
	}
	again := s.Expire(60)
	if again.Leases != 0 || again.Files != 0 || again.Released != 0 {
		t.Fatalf("second Expire = %+v, want nothing left to release", again)
	}
}

func TestRotateDropsPreviousGenerationLeases(t *testing.T) {
	s := impl.NewLogTailLease(tailPolicy())
	lease := followFile(t, s, "archive.log", "lease-archive-1", 80, 120)
	view := s.Rotate(120)
	if view.Now != 120 || view.Generation != 2 || view.Released != 1 || view.Budget != 1000 {
		t.Fatalf("Rotate = %+v, want generation two and one dropped lease", view)
	}
	if s.Generation() != 2 || s.Frozen() {
		t.Fatalf("Generation/Frozen = %d/%v, want 2/false", s.Generation(), s.Frozen())
	}
	if _, err := s.Settle(lease.LeaseID, 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-generation lease = %v, want ErrStaleGeneration", err)
	}
	if budget := s.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1000 || budget.Leases != 0 {
		t.Fatalf("Budget = %+v, want a clean generation two budget", budget)
	}
	if s.Handles() != 0 {
		t.Fatalf("Handles() = %d, want every handle dropped by the rotation", s.Handles())
	}
	fresh := followFile(t, s, "archive.log", "lease-archive-2", 50, 90)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
	if stats := s.Stats(); stats.Rotated != 1 {
		t.Fatalf("Stats = %+v, want one rotation", stats)
	}
}

func TestFreezeThawStopsTailing(t *testing.T) {
	s := impl.NewLogTailLease(tailPolicy())
	lease := followFile(t, s, "api.log", "lease-api-1", 40, 90)
	frozen, err := s.FreezeState("flush-window")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "flush-window" || frozen.Generation != 1 || frozen.Leases != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen service holding one lease", frozen)
	}
	if _, err := s.Admit("worker.log", "lease-worker-1", 40, 90); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen service = %v, want ErrFrozen", err)
	}
	if _, err := s.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	if held, ok := s.LeaseInfo(lease.LeaseID); !ok || held.Consumed != 0 {
		t.Fatalf("LeaseInfo during freeze = %+v/%v, want the lease untouched", held, ok)
	}
	thawed, err := s.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" {
		t.Fatalf("ThawState = %+v, want a running service", thawed)
	}
	fresh := followFile(t, s, "worker.log", "lease-worker-1", 40, 90)
	if fresh.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want generation one", fresh)
	}
	if _, err := s.Settle(lease.LeaseID, 10); err != nil {
		t.Fatalf("Settle after thaw: %v", err)
	}
	if budget := s.Budget(); budget.Used != 10 {
		t.Fatalf("Budget = %+v, want the settlement after thaw charged", budget)
	}
	if _, err := s.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := s.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 2 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and two admissions", stats)
	}
}

// Recovery scenarios: an opaque snapshot resumes on another instance and a
// malformed payload leaves the running service untouched.
func TestSnapshotRestoreKeepsTailState(t *testing.T) {
	s := impl.NewLogTailLease(tailPolicy())
	first := followFile(t, s, "api.log", "lease-a", 100, 90)
	second := followFile(t, s, "worker.log", "lease-b", 60, 120)
	if _, err := s.Settle(first.LeaseID, 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewLogTailLease(impl.TailPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if budget := target.Budget(); budget.Used != 40 || budget.Remaining != 960 || budget.Limit != 1000 {
		t.Fatalf("Budget after restore = %+v, want forty bytes read", budget)
	}
	if restored, ok := target.LeaseInfo(first.LeaseID); !ok || restored.Consumed != 40 || restored.Cursor != 40 || restored.Settled {
		t.Fatalf("LeaseInfo after restore = %+v/%v, want forty read and still live", restored, ok)
	}
	if _, err := target.Settle(second.LeaseID, 60); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget after restoring a settlement = %+v, want one hundred read", budget)
	}
	if restored, ok := target.LeaseInfo(second.LeaseID); !ok || !restored.Settled {
		t.Fatalf("LeaseInfo for the fully read lease = %+v/%v, want it settled", restored, ok)
	}
	if files := target.ListFiles(); len(files) != 2 {
		t.Fatalf("ListFiles after restore = %+v, want both files", files)
	}
}

func TestSnapshotRestoreRejectsBadPayloadAtomically(t *testing.T) {
	s := impl.NewLogTailLease(tailPolicy())
	lease := followFile(t, s, "api.log", "lease-a", 100, 90)
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewLogTailLease(tailPolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-tail-lease"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 0 || budget.Leases != 1 || budget.Files != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous state", i, budget)
		}
		if held, ok := target.LeaseInfo(lease.LeaseID); !ok || held.Settled || held.Consumed != 0 {
			t.Fatalf("LeaseInfo after rejected payload %d = %+v/%v, want the live lease", i, held, ok)
		}
	}
}

// Concurrency scenarios use different files and different leases; the same
// file with the same lease identifier is exercised only by sequential
// admission tests.
func TestConcurrentDistinctFilesTailIndependently(t *testing.T) {
	s := impl.NewLogTailLease(tailPolicy())
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = s.Admit(fmt.Sprintf("svc-%02d.log", n), fmt.Sprintf("lease-%02d", n), 10, 60)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if files := s.ListFiles(); len(files) != writers {
		t.Fatalf("ListFiles = %+v, want %d files", files, writers)
	}
	if s.Handles() != writers {
		t.Fatalf("Handles() = %d, want %d held handles", s.Handles(), writers)
	}
	if budget := s.Budget(); budget.Leases != writers || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want %d live leases and no settlement", budget, writers)
	}
}

func TestConcurrentDistinctLeasesSettleOnce(t *testing.T) {
	policy := tailPolicy()
	policy.MaxFiles = 2
	policy.MaxLeases = 8
	policy.MaxLeasesPerFile = 8
	s := impl.NewLogTailLease(policy)
	ids := []string{"f-1", "f-2", "f-3", "f-4", "f-5", "f-6", "f-7", "f-8"}
	group, err := s.AdmitGroup("fanout.log", ids, 10, 90)
	if err != nil {
		t.Fatalf("AdmitGroup: %v", err)
	}
	var wg sync.WaitGroup
	errs := make([]error, len(group))
	for i, lease := range group {
		wg.Add(1)
		go func(n int, leaseID string) {
			defer wg.Done()
			_, errs[n] = s.Settle(leaseID, 10)
		}(i, lease.LeaseID)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("settler %d: Settle: %v", i, err)
		}
	}
	if budget := s.Budget(); budget.Used != 80 || budget.Remaining != 920 {
		t.Fatalf("Budget = %+v, want eighty bytes read", budget)
	}
	if stats := s.Stats(); stats.Settled != 8 {
		t.Fatalf("Stats = %+v, want eight settlements", stats)
	}
}

// Wide scale: admission and settlement must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideTailLeaseMeetsLatencyAndMemoryBudget(t *testing.T) {
	const maxCompare = 32
	for _, total := range []int{40000, 80000} {
		policy := impl.TailPolicy{
			MaxFiles:         total,
			MaxLeases:        total,
			MaxLeasesPerFile: 1,
			ReadBudget:       total * 4,
			MaxSpan:          8,
			MaxCursor:        1 << 30,
			MaxExpiry:        1 << 30,
			MaxCompares:      maxCompare,
		}
		s := impl.NewLogTailLease(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			fileID := fmt.Sprintf("svc-%07d.log", i)
			leaseID := fmt.Sprintf("lease-%07d-0", i)
			if _, err := s.Admit(fileID, leaseID, 2, 1000); err != nil {
				t.Fatalf("%d leases: Admit(%q): %v", total, leaseID, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 64<<20 {
			t.Fatalf("%d leases use %d bytes, want at most 64 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			leaseID := fmt.Sprintf("lease-%07d-0", i%total)
			start := time.Now()
			view, err := s.Settle(leaseID, 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d leases: Settle(%q): %v", total, leaseID, err)
			}
			if view.Compared < 1 || view.Compared > maxCompare {
				t.Fatalf("%d leases: Settle compared %d records, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 300*time.Microsecond {
			t.Fatalf("%d leases p99 settle = %v, want at most 300us", total, p99)
		}
		if stats := s.Stats(); stats.Leases != total || stats.Admitted != int64(total) {
			t.Fatalf("%d leases: Stats = %+v, want every lease counted", total, stats)
		}
	}
}
