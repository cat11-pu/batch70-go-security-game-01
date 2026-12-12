package task

import (
	"errors"
	"sort"
	"testing"

	impl "gsb/batch70-go-security-file-lock-lease"
)

func lockPolicy() impl.LockPolicy {
	return impl.LockPolicy{
		MaxFiles:     8,
		MaxLocks:     16,
		MaxPerHolder: 2,
		LockBudget:   1000,
		MaxMode:      10,
		MaxHold:      600,
		MaxCompares:  64,
	}
}

func lockFile(t *testing.T, l *impl.FileLockLease, path, holder string, mode, cost, hold int) impl.LockView {
	t.Helper()
	lock, err := l.Admit(path, holder, mode, cost, hold)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d,%d): %v", path, holder, mode, cost, hold, err)
	}
	return lock
}

// Policy scenarios replace the bounds of a lock lease set and keep the
// previous bounds when a replacement is rejected.
func TestLockPolicySwapAndRejectionKeepOldBounds(t *testing.T) {
	l := impl.NewFileLockLease(lockPolicy())
	next := impl.LockPolicy{
		MaxFiles:     12,
		MaxLocks:     24,
		MaxPerHolder: 4,
		LockBudget:   1500,
		MaxMode:      12,
		MaxHold:      900,
		MaxCompares:  96,
	}
	if err := l.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := l.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
	rejected := []impl.LockPolicy{
		{MaxFiles: 0, MaxLocks: 24, MaxPerHolder: 4, LockBudget: 1500, MaxMode: 12, MaxHold: 900, MaxCompares: 96},
		{MaxFiles: 12, MaxLocks: 0, MaxPerHolder: 4, LockBudget: 1500, MaxMode: 12, MaxHold: 900, MaxCompares: 96},
		{MaxFiles: 12, MaxLocks: 24, MaxPerHolder: 0, LockBudget: 1500, MaxMode: 12, MaxHold: 900, MaxCompares: 96},
		{MaxFiles: 12, MaxLocks: 24, MaxPerHolder: 4, LockBudget: 0, MaxMode: 12, MaxHold: 900, MaxCompares: 96},
		{MaxFiles: 12, MaxLocks: 24, MaxPerHolder: 4, LockBudget: 1500, MaxMode: 12, MaxHold: 900, MaxCompares: 0},
	}
	for i, policy := range rejected {
		if err := l.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := l.Policy(); got != next {
		t.Fatalf("Policy = %+v, want the accepted bounds after every rejection", got)
	}
}

// Admission scenarios take one exclusive lock lease for a path and reserve its
// quota from the shared budget.
func TestAdmitTakesExclusiveFileLease(t *testing.T) {
	l := impl.NewFileLockLease(lockPolicy())
	lock := lockFile(t, l, "/srv/data/report.csv", "worker-1", 3, 120, 90)
	if lock.LockID == "" || lock.Path != "/srv/data/report.csv" || lock.Holder != "worker-1" || lock.Mode != 3 {
		t.Fatalf("Admit = %+v, want an exclusive report.csv lease for worker-1", lock)
	}
	if lock.Cost != 120 || lock.Consumed != 0 || lock.Deadline != 90 || lock.Generation != 1 || lock.Settled {
		t.Fatalf("Admit = %+v, want a fresh generation-one lease at cost 120", lock)
	}
	if budget := l.Budget(); budget.Limit != 1000 || budget.Used != 0 || budget.Remaining != 1000 || budget.Files != 1 || budget.Locks != 1 {
		t.Fatalf("Budget = %+v, want the untouched lock budget", budget)
	}
	holder, ok := l.HolderInfo("worker-1")
	if !ok || holder.Locks != 1 || holder.Reserved != 120 || holder.Settled != 0 {
		t.Fatalf("HolderInfo = %+v/%v, want one reserved lock", holder, ok)
	}
	if stats := l.Stats(); stats.Admitted != 1 || stats.Files != 1 || stats.Locks != 1 {
		t.Fatalf("Stats = %+v, want one admitted lock", stats)
	}
}

func TestAdmitRejectsSecondLockAndBadRanges(t *testing.T) {
	l := impl.NewFileLockLease(lockPolicy())
	lockFile(t, l, "/srv/data/ledger.bin", "worker-a", 3, 80, 60)
	if _, err := l.Admit("/srv/data/ledger.bin", "worker-b", 2, 40, 60); !errors.Is(err, impl.ErrLockExists) {
		t.Fatalf("second lock on the same path = %v, want ErrLockExists", err)
	}
	if _, err := l.Admit("/srv/data/other.bin", "worker-b", 99, 40, 60); !errors.Is(err, impl.ErrModeRange) {
		t.Fatalf("mode over the policy range = %v, want ErrModeRange", err)
	}
	if _, err := l.Admit("/srv/data/other.bin", "worker-b", 2, 0, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero cost = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.Admit("/srv/data/other.bin", "worker-b", 2, 40, 0); !errors.Is(err, impl.ErrHoldRange) {
		t.Fatalf("deadline at point zero = %v, want ErrHoldRange", err)
	}
	if _, err := l.Admit("/srv/data/other.bin", "worker-b", 2, 40, 601); !errors.Is(err, impl.ErrHoldRange) {
		t.Fatalf("deadline past the policy window = %v, want ErrHoldRange", err)
	}
	if _, err := l.Admit("", "worker-b", 2, 40, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty path = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.Admit("/srv/data/other.bin", "", 2, 40, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty holder = %v, want ErrInvalidArgument", err)
	}
	if lock, ok := l.LockInfo("/srv/data/other.bin"); ok || lock.Cost != 0 {
		t.Fatalf("LockInfo after rejected admissions = %+v/%v, want no lock", lock, ok)
	}
	if stats := l.Stats(); stats.Rejected != 7 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want seven rejections and one admission", stats)
	}
}

// Settlement scenarios consume held quota and charge the shared budget;
// replays and overdrafts leave the budget alone.
func TestSettleChargesSharedLockBudget(t *testing.T) {
	l := impl.NewFileLockLease(lockPolicy())
	lock := lockFile(t, l, "/srv/data/a.bin", "worker-2", 2, 100, 90)
	first, err := l.Settle(lock.LockID, 40)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Consumed != 40 || first.Remaining != 60 || first.Lock.Settled {
		t.Fatalf("Settle = %+v, want forty consumed and sixty left", first)
	}
	if first.Compared < 0 || first.Compared > 64 {
		t.Fatalf("Settle compared %d records, want 0..64", first.Compared)
	}
	if budget := l.Budget(); budget.Used != 40 || budget.Remaining != 960 {
		t.Fatalf("Budget = %+v, want forty used", budget)
	}
	second, err := l.Settle(lock.LockID, 60)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || !second.Lock.Settled {
		t.Fatalf("second Settle = %+v, want the lease settled", second)
	}
	if budget := l.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget = %+v, want one hundred used", budget)
	}
	if l.Pending() != 0 {
		t.Fatalf("Pending() = %d, want no unsettled lease", l.Pending())
	}
	if stats := l.Stats(); stats.Settled != 1 || stats.Compared <= 0 {
		t.Fatalf("Stats = %+v, want one settled lease and comparisons counted", stats)
	}
}

func TestSettleRejectsOverdraftReplayAndDrainedBudget(t *testing.T) {
	l := impl.NewFileLockLease(lockPolicy())
	lock := lockFile(t, l, "/srv/data/b.bin", "worker-3", 2, 50, 60)
	if _, err := l.Settle(lock.LockID, 70); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the held quota = %v, want ErrOverdraft", err)
	}
	if _, err := l.Settle("ghost#1", 10); !errors.Is(err, impl.ErrLockMissing) {
		t.Fatalf("settlement of an unknown lease = %v, want ErrLockMissing", err)
	}
	if _, err := l.Settle(lock.LockID, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero settlement = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.Settle(lock.LockID, 50); err != nil {
		t.Fatalf("full settlement: %v", err)
	}
	if _, err := l.Settle(lock.LockID, 10); !errors.Is(err, impl.ErrLockSettled) {
		t.Fatalf("replayed settlement = %v, want ErrLockSettled", err)
	}
	if budget := l.Budget(); budget.Used != 50 || budget.Remaining != 950 {
		t.Fatalf("Budget = %+v, want fifty used after rejected retries", budget)
	}

	tight := lockPolicy()
	tight.LockBudget = 30
	tightSet := impl.NewFileLockLease(tight)
	tightLock := lockFile(t, tightSet, "/srv/data/c.bin", "worker-4", 2, 50, 60)
	if _, err := tightSet.Settle(tightLock.LockID, 40); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("settlement over the shared budget = %v, want ErrBudgetExhausted", err)
	}
	if budget := tightSet.Budget(); budget.Used != 0 || budget.Remaining != 30 {
		t.Fatalf("Budget after an over-budget settlement = %+v, want it untouched", budget)
	}
	if _, err := tightSet.Settle(tightLock.LockID, 30); err != nil {
		t.Fatalf("settlement fitting the budget: %v", err)
	}
	if _, err := tightSet.Settle(tightLock.LockID, 20); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("settlement past the drained budget = %v, want ErrBudgetExhausted", err)
	}
	if budget := tightSet.Budget(); budget.Used != 30 || budget.Remaining != 0 {
		t.Fatalf("Budget = %+v, want thirty used", budget)
	}
}

// Renewal and heartbeat scenarios move the deadline of a held lease.
func TestRenewMovesHoldDeadline(t *testing.T) {
	l := impl.NewFileLockLease(lockPolicy())
	lock := lockFile(t, l, "/srv/data/d.bin", "worker-5", 2, 45, 60)
	renewed, err := l.Renew(lock.LockID, 120)
	if err != nil {
		t.Fatalf("Renew: %v", err)
	}
	if renewed.Deadline != 120 || renewed.LockID != lock.LockID || renewed.Cost != 45 {
		t.Fatalf("Renew = %+v, want the deadline moved to 120", renewed)
	}
	if _, err := l.Renew(lock.LockID, 601); !errors.Is(err, impl.ErrHoldRange) {
		t.Fatalf("renewal past the policy window = %v, want ErrHoldRange", err)
	}
	if _, err := l.Renew("ghost#1", 120); !errors.Is(err, impl.ErrLockMissing) {
		t.Fatalf("renewal of an unknown lease = %v, want ErrLockMissing", err)
	}
	if stats := l.Stats(); stats.Renewed != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats = %+v, want one renewal and two rejections", stats)
	}
}

func TestHeartbeatExtendsLiveLease(t *testing.T) {
	l := impl.NewFileLockLease(lockPolicy())
	lock := lockFile(t, l, "/srv/data/e.bin", "worker-6", 2, 60, 90)
	beaten, err := l.Heartbeat(lock.LockID, 30)
	if err != nil {
		t.Fatalf("Heartbeat: %v", err)
	}
	if beaten.Deadline != 120 || beaten.LockID != lock.LockID || beaten.Consumed != 0 {
		t.Fatalf("Heartbeat = %+v, want the deadline moved to 120", beaten)
	}
	if _, err := l.Heartbeat(lock.LockID, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero heartbeat = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.Heartbeat("ghost#1", 30); !errors.Is(err, impl.ErrLockMissing) {
		t.Fatalf("heartbeat of an unknown lease = %v, want ErrLockMissing", err)
	}
	if _, err := l.Heartbeat(lock.LockID, 600); !errors.Is(err, impl.ErrHoldRange) {
		t.Fatalf("heartbeat past the policy window = %v, want ErrHoldRange", err)
	}
	if stats := l.Stats(); stats.Renewed != 1 || stats.Rejected != 3 {
		t.Fatalf("Stats = %+v, want one heartbeat and three rejections", stats)
	}
}

func TestReleaseReturnsLockQuota(t *testing.T) {
	l := impl.NewFileLockLease(lockPolicy())
	lock := lockFile(t, l, "/srv/data/f.bin", "worker-7", 2, 45, 60)
	released, err := l.Release(lock.LockID)
	if err != nil {
		t.Fatalf("Release: %v", err)
	}
	if released.LockID != lock.LockID || released.Cost != 45 {
		t.Fatalf("Release = %+v, want the released lease", released)
	}
	if _, ok := l.LockInfo(lock.LockID); ok {
		t.Fatalf("LockInfo(%q) still reports the released lease", lock.LockID)
	}
	if budget := l.Budget(); budget.Used != 0 || budget.Remaining != 1000 || budget.Locks != 0 || budget.Files != 0 {
		t.Fatalf("Budget = %+v, want the release to return all quota", budget)
	}
	if _, err := l.Release(lock.LockID); !errors.Is(err, impl.ErrLockMissing) {
		t.Fatalf("released lease repeated = %v, want ErrLockMissing", err)
	}
	if stats := l.Stats(); stats.Released != 1 {
		t.Fatalf("Stats = %+v, want one released lease", stats)
	}
}

// Expiry and rotation scenarios drop leases at the deadline and on a new
// generation.
func TestExpireReleasesFileLocks(t *testing.T) {
	l := impl.NewFileLockLease(lockPolicy())
	short := lockFile(t, l, "/srv/data/short.bin", "worker-8", 1, 30, 40)
	lockFile(t, l, "/srv/data/long.bin", "worker-9", 1, 70, 90)
	view, err := l.Expire(60)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if view.Now != 60 || view.Locks != 1 || view.Files != 1 || view.Released != 30 || view.Generation != 1 {
		t.Fatalf("Expire = %+v, want one lease and thirty quota released", view)
	}
	if _, ok := l.LockInfo(short.LockID); ok {
		t.Fatalf("LockInfo(%q) still reports the expired lease", short.LockID)
	}
	locks := l.ListLocks()
	if len(locks) != 1 || locks[0].Path != "/srv/data/long.bin" {
		t.Fatalf("ListLocks = %+v, want the lease inside its deadline", locks)
	}
	if budget := l.Budget(); budget.Used != 0 || budget.Remaining != 1000 || budget.Locks != 1 {
		t.Fatalf("Budget = %+v, want the released quota back", budget)
	}
	if stats := l.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired lease", stats)
	}
}

func TestRotateRetiresOldGenerationLocks(t *testing.T) {
	l := impl.NewFileLockLease(lockPolicy())
	old := lockFile(t, l, "/srv/data/rot.bin", "worker-10", 4, 80, 120)
	view, err := l.Rotate(120)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if view.Generation != 2 || view.Released != 1 || view.Budget != 1000 {
		t.Fatalf("Rotate = %+v, want generation two and one released lease", view)
	}
	if l.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", l.Generation())
	}
	if _, err := l.Settle(old.LockID, 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-generation lease = %v, want ErrStaleGeneration", err)
	}
	if budget := l.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want a clean generation-two budget", budget)
	}
	fresh := lockFile(t, l, "/srv/data/rot.bin", "worker-10", 4, 50, 90)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
}

// Freeze scenarios stop new locks, renewal, settlement, expiry and rotation
// together.
func TestFreezeThawBlocksNewLocks(t *testing.T) {
	l := impl.NewFileLockLease(lockPolicy())
	lock := lockFile(t, l, "/srv/data/frz.bin", "worker-11", 5, 100, 90)
	frozen, err := l.FreezeState("filesystem-check")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "filesystem-check" || frozen.Generation != 1 || frozen.Locks != 1 {
		t.Fatalf("FreezeState = %+v, want the live lease kept under a frozen set", frozen)
	}
	if _, err := l.Admit("/srv/data/late.bin", "worker-12", 3, 40, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("new lock on a frozen set = %v, want ErrFrozen", err)
	}
	if _, err := l.Renew(lock.LockID, 120); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("renewal on a frozen set = %v, want ErrFrozen", err)
	}
	if _, err := l.Heartbeat(lock.LockID, 30); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("heartbeat on a frozen set = %v, want ErrFrozen", err)
	}
	if _, err := l.Settle(lock.LockID, 10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("settlement on a frozen set = %v, want ErrFrozen", err)
	}
	if _, err := l.Expire(60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("expiry on a frozen set = %v, want ErrFrozen", err)
	}
	if _, err := l.Rotate(60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("rotation on a frozen set = %v, want ErrFrozen", err)
	}
	if _, err := l.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	thawed, err := l.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" || thawed.Generation != 1 {
		t.Fatalf("ThawState = %+v, want a running set at generation one", thawed)
	}
	if _, err := l.Settle(lock.LockID, 10); err != nil {
		t.Fatalf("settlement after thaw: %v", err)
	}
	fresh := lockFile(t, l, "/srv/data/late.bin", "worker-12", 3, 40, 60)
	if fresh.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want generation one", fresh)
	}
	if _, err := l.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := l.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 2 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and two admissions", stats)
	}
}

// Recovery scenarios resume from an opaque snapshot and reject bad payloads
// without leaving half a lease set behind.
func TestSnapshotRestoreKeepsLockState(t *testing.T) {
	l := impl.NewFileLockLease(lockPolicy())
	first := lockFile(t, l, "/srv/data/snap-a.bin", "worker-13", 4, 100, 90)
	second := lockFile(t, l, "/srv/data/snap-b.bin", "worker-14", 2, 60, 120)
	if _, err := l.Settle(first.LockID, 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewFileLockLease(impl.LockPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if budget := target.Budget(); budget.Used != 40 || budget.Remaining != 960 || budget.Limit != 1000 {
		t.Fatalf("Budget after restore = %+v, want forty used", budget)
	}
	if lock, ok := target.LockInfo(first.LockID); !ok || lock.Consumed != 40 || lock.Settled {
		t.Fatalf("LockInfo after restore = %+v/%v, want forty consumed and still live", lock, ok)
	}
	if _, err := target.Settle(second.LockID, 60); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget after restoring the settlement = %+v, want one hundred used", budget)
	}
}

func TestRestoreRejectsBadPayloadAtomically(t *testing.T) {
	l := impl.NewFileLockLease(lockPolicy())
	lock := lockFile(t, l, "/srv/data/bad.bin", "worker-15", 4, 100, 90)
	data, err := l.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewFileLockLease(lockPolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	payloads := [][]byte{nil, {}, []byte("not-a-file-lock-lease"), []byte("{")}
	for i, payload := range payloads {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 0 || budget.Locks != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous set", i, budget)
		}
		if restored, ok := target.LockInfo(lock.LockID); !ok || restored.Settled {
			t.Fatalf("LockInfo after rejected payload %d = %+v/%v, want the live lease", i, restored, ok)
		}
	}
}

// Query scenarios expose live leases, per-path usage and pending counts.
func TestListsUsageAndPendingTrackLiveState(t *testing.T) {
	l := impl.NewFileLockLease(lockPolicy())
	first := lockFile(t, l, "/srv/data/list-a.bin", "worker-16", 3, 120, 90)
	lockFile(t, l, "/srv/data/list-b.bin", "worker-17", 2, 60, 120)
	if _, err := l.Settle(first.LockID, 10); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	locks := l.ListLocks()
	if len(locks) != 2 {
		t.Fatalf("ListLocks returned %d leases, want 2", len(locks))
	}
	ids := []string{locks[0].LockID, locks[1].LockID}
	if !sort.SliceIsSorted(ids, func(i, j int) bool { return ids[i] < ids[j] }) {
		t.Fatalf("ListLocks = %v, want identifier order", ids)
	}
	paths := []string{locks[0].Path, locks[1].Path}
	sort.Strings(paths)
	if paths[0] != "/srv/data/list-a.bin" || paths[1] != "/srv/data/list-b.bin" {
		t.Fatalf("ListLocks paths = %v, want both live paths", paths)
	}
	usage, err := l.Usage(first.Path)
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	if usage.Path != first.Path || usage.Locks != 1 || usage.Reserved != 120 || usage.Settled != 10 || usage.Remaining != 110 {
		t.Fatalf("Usage = %+v, want ten of one hundred twenty settled", usage)
	}
	holder, ok := l.HolderInfo(first.Holder)
	if !ok || holder.Locks != 1 || holder.Reserved != 120 || holder.Settled != 10 {
		t.Fatalf("HolderInfo = %+v/%v, want one partially settled lease", holder, ok)
	}
	if l.Pending() != 2 {
		t.Fatalf("Pending() = %d, want two live leases", l.Pending())
	}
	if budget := l.Budget(); budget.Files != 2 || budget.Locks != 2 || budget.Used != 10 || budget.Remaining != 990 {
		t.Fatalf("Budget = %+v, want two leases and ten quota used", budget)
	}
}

func TestReacquireAfterReleaseStartsFreshLease(t *testing.T) {
	l := impl.NewFileLockLease(lockPolicy())
	first := lockFile(t, l, "/srv/data/reuse.bin", "worker-18", 2, 50, 60)
	if _, err := l.Release(first.LockID); err != nil {
		t.Fatalf("Release: %v", err)
	}
	second := lockFile(t, l, "/srv/data/reuse.bin", "worker-19", 3, 70, 90)
	if second.LockID == "" || second.Path != "/srv/data/reuse.bin" || second.Holder != "worker-19" || second.Generation != 1 {
		t.Fatalf("Admit after release = %+v, want a fresh generation-one lease", second)
	}
	if second.Settled || second.Consumed != 0 || second.Cost != 70 {
		t.Fatalf("Admit after release = %+v, want an unsettled lease at cost 70", second)
	}
	if _, ok := l.LockInfo(first.LockID); ok {
		t.Fatalf("LockInfo(%q) still reports the released lease", first.LockID)
	}
	if budget := l.Budget(); budget.Files != 1 || budget.Locks != 1 || budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want one live lease and no used quota", budget)
	}
	if stats := l.Stats(); stats.Admitted != 2 || stats.Released != 1 || stats.Locks != 1 {
		t.Fatalf("Stats = %+v, want two admissions, one release and one live lease", stats)
	}
}
