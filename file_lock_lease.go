package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the file lock lease.
var (
	ErrInvalidPolicy   = errors.New("invalid lock policy")
	ErrInvalidArgument = errors.New("invalid lock argument")
	ErrFileCap         = errors.New("file capacity exhausted")
	ErrFileMissing     = errors.New("file path not found")
	ErrLockCap         = errors.New("lock capacity exhausted")
	ErrLockExists      = errors.New("file already holds a lock lease")
	ErrLockMissing     = errors.New("lock lease not found")
	ErrLockSettled     = errors.New("lock lease already settled")
	ErrBudgetExhausted = errors.New("lock budget exhausted")
	ErrOverdraft       = errors.New("settlement exceeds the held lock quota")
	ErrStaleGeneration = errors.New("lock lease belongs to an older generation")
	ErrModeRange       = errors.New("lock mode outside the policy range")
	ErrHoldRange       = errors.New("lock deadline outside the policy window")
	ErrFrozen          = errors.New("file lock lease is frozen")
	ErrNotFrozen       = errors.New("file lock lease is not frozen")
	ErrBadSnapshot     = errors.New("malformed file lock snapshot")
)

// LockPolicy bounds one file lock lease set.
type LockPolicy struct {
	MaxFiles     int
	MaxLocks     int
	MaxPerHolder int
	LockBudget   int
	MaxMode      int
	MaxHold      int
	MaxCompares  int
}

// FileView is the externally visible state of one locked file path.
type FileView struct {
	Path       string
	LockID     string
	Holder     string
	Mode       int
	Cost       int
	Settled    int
	Generation uint64
}

// LockView is the externally visible state of one lock lease.
type LockView struct {
	LockID     string
	Path       string
	Holder     string
	Mode       int
	Cost       int
	Consumed   int
	Deadline   int
	Generation uint64
	Settled    bool
}

// SettleView reports one settlement against a lock lease.
type SettleView struct {
	Lock      LockView
	Consumed  int
	Remaining int
	Compared  int
}

// ExpireView reports the locks and files released by one expiry pass.
type ExpireView struct {
	Now        int
	Locks      int
	Files      int
	Released   int
	Generation uint64
}

// RotateView reports the new generation after a rotation.
type RotateView struct {
	Now        int
	Generation uint64
	Released   int
	Budget     int
}

// FreezeView reports the frozen state of the lease set.
type FreezeView struct {
	Frozen     bool
	Reason     string
	Generation uint64
	Locks      int
}

// BudgetView reports the shared lock budget of the current generation.
type BudgetView struct {
	Generation uint64
	Limit      int
	Used       int
	Remaining  int
	Files      int
	Locks      int
}

// UsageView reports the budget consumption of one file path.
type UsageView struct {
	Path       string
	Locks      int
	Reserved   int
	Settled    int
	Remaining  int
	Generation uint64
}

// HolderView reports the leases held by one process.
type HolderView struct {
	Holder     string
	Locks      int
	Reserved   int
	Settled    int
	Generation uint64
}

// LeaseStats counts the activity of one file lock lease set.
type LeaseStats struct {
	Files    int
	Locks    int
	Admitted int64
	Settled  int64
	Expired  int64
	Rotated  int64
	Frozen   int64
	Thawed   int64
	Renewed  int64
	Released int64
	Rejected int64
	Compared int64
}

// fileEntry keeps one locked file path and its live lock lease.
type fileEntry struct {
	view FileView
}

// lockEntry keeps one lock lease and its remaining held quota.
type lockEntry struct {
	view LockView
}

// FileLockLease grants one exclusive lock lease per file path and settles its
// held quota against one shared budget.
type FileLockLease struct {
	policy LockPolicy

	mu         sync.Mutex
	generation uint64
	frozen     bool
	files      map[string]*fileEntry
	locks      map[string]*lockEntry
	retired    map[string]LockView
	used       int
	stats      LeaseStats
}

// NewFileLockLease builds an empty lease set with the given policy.
func NewFileLockLease(policy LockPolicy) *FileLockLease {
	return &FileLockLease{
		policy:  policy,
		files:   make(map[string]*fileEntry),
		locks:   make(map[string]*lockEntry),
		retired: make(map[string]LockView),
	}
}

// ApplyPolicy replaces the bounds of the lease set. A rejected replacement
// leaves the previous bounds in force.
func (l *FileLockLease) ApplyPolicy(policy LockPolicy) error {
	return errNotImplemented
}

// Policy returns the bounds the lease set was built with.
func (l *FileLockLease) Policy() LockPolicy {
	return LockPolicy{}
}

// FreezeState stops new locks, renewal, settlement, expiry and rotation. A
// frozen lease set keeps every lock and the used budget untouched.
func (l *FileLockLease) FreezeState(reason string) (FreezeView, error) {
	return FreezeView{}, errNotImplemented
}

// ThawState resumes a frozen lease set from the state captured at freeze time.
func (l *FileLockLease) ThawState(reason string) (FreezeView, error) {
	return FreezeView{}, errNotImplemented
}

// Generation returns the current generation of the lease set.
func (l *FileLockLease) Generation() uint64 {
	return 0
}

// Frozen reports whether the lease set currently accepts changes.
func (l *FileLockLease) Frozen() bool {
	return false
}

// Stats reports the counters of the lease set.
func (l *FileLockLease) Stats() LeaseStats {
	return LeaseStats{}
}

// Budget reports the shared lock budget of the current generation.
func (l *FileLockLease) Budget() BudgetView {
	return BudgetView{}
}
