package task

import (
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-security-file-lock-lease"
)

// Concurrency scenarios use distinct file paths and distinct lock leases; the
// same path is exercised only by the sequential admission tests.
func TestConcurrentDistinctPathsLockIndependently(t *testing.T) {
	policy := lockPolicy()
	policy.MaxFiles = 8
	policy.MaxLocks = 8
	policy.MaxPerHolder = 1
	l := impl.NewFileLockLease(policy)
	const workers = 8
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = l.Admit(fmt.Sprintf("/srv/data/part-%02d.bin", n), fmt.Sprintf("worker-%02d", n), 2, 10, 60)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d: Admit: %v", i, err)
		}
	}
	if locks := l.ListLocks(); len(locks) != workers {
		t.Fatalf("ListLocks = %+v, want %d leases", locks, workers)
	}
	if budget := l.Budget(); budget.Locks != workers || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want %d live locks and no settlement", budget, workers)
	}
}

func TestConcurrentDistinctHoldersSettleOnce(t *testing.T) {
	policy := lockPolicy()
	policy.MaxFiles = 8
	policy.MaxLocks = 8
	policy.MaxPerHolder = 1
	l := impl.NewFileLockLease(policy)
	locks := make([]impl.LockView, 8)
	for i := 0; i < len(locks); i++ {
		locks[i] = lockFile(t, l, fmt.Sprintf("/srv/data/settle-%02d.bin", i), fmt.Sprintf("worker-%02d", i), 2, 10, 90)
	}
	var wg sync.WaitGroup
	errs := make([]error, len(locks))
	for i, lock := range locks {
		wg.Add(1)
		go func(n int, lockID string) {
			defer wg.Done()
			_, errs[n] = l.Settle(lockID, 10)
		}(i, lock.LockID)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("settler %d: Settle: %v", i, err)
		}
	}
	if budget := l.Budget(); budget.Used != 80 || budget.Remaining != 920 {
		t.Fatalf("Budget = %+v, want eighty used", budget)
	}
	if stats := l.Stats(); stats.Settled != 8 {
		t.Fatalf("Stats = %+v, want eight settled leases", stats)
	}
}

// Wide scale: admission and settlement must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideFileLockMeetsCompareBudget(t *testing.T) {
	const maxCompare = 12
	for _, total := range []int{30000, 60000} {
		policy := impl.LockPolicy{
			MaxFiles:     total,
			MaxLocks:     total,
			MaxPerHolder: 1,
			LockBudget:   total * 4,
			MaxMode:      10,
			MaxHold:      1 << 30,
			MaxCompares:  maxCompare,
		}
		l := impl.NewFileLockLease(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		lockIDs := make([]string, 0, total)
		for i := 0; i < total; i++ {
			path := fmt.Sprintf("/srv/data/file-%07d.bin", i)
			holder := fmt.Sprintf("worker-%07d", i)
			lock, err := l.Admit(path, holder, i%10, 2, 1000)
			if err != nil {
				t.Fatalf("%d locks: Admit(%q): %v", total, path, err)
			}
			lockIDs = append(lockIDs, lock.LockID)
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 80<<20 {
			t.Fatalf("%d locks use %d bytes, want at most 80 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			start := time.Now()
			view, err := l.Settle(lockIDs[i%total], 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d locks: Settle(%q): %v", total, lockIDs[i%total], err)
			}
			if view.Compared <= 0 || view.Compared > maxCompare {
				t.Fatalf("%d locks: Settle compared %d records, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 260*time.Microsecond {
			t.Fatalf("%d locks p99 settle = %v, want at most 260us", total, p99)
		}
		if stats := l.Stats(); stats.Locks != total || stats.Admitted != int64(total) {
			t.Fatalf("%d locks: Stats = %+v, want every lock counted", total, stats)
		}
	}
}
