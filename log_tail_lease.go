package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the log tail lease service.
var (
	ErrInvalidPolicy   = errors.New("invalid tail policy")
	ErrInvalidArgument = errors.New("invalid tail argument")
	ErrFileCap         = errors.New("log file capacity exhausted")
	ErrFileMissing     = errors.New("log file not tracked")
	ErrLeaseCap        = errors.New("tail lease capacity exhausted")
	ErrLeaseExists     = errors.New("tail lease already held")
	ErrLeaseMissing    = errors.New("tail lease not found")
	ErrLeaseReleased   = errors.New("tail lease already released")
	ErrLeaseSettled    = errors.New("tail lease already settled")
	ErrSpanRange       = errors.New("read span outside the policy range")
	ErrCursorRange     = errors.New("read cursor outside the policy range")
	ErrExpiryRange     = errors.New("lease expiry outside the policy window")
	ErrBudgetExhausted = errors.New("shared read budget exhausted")
	ErrOverdraft       = errors.New("settlement exceeds the reserved span")
	ErrStaleGeneration = errors.New("tail lease belongs to an older generation")
	ErrFrozen          = errors.New("log tail service is frozen")
	ErrNotFrozen       = errors.New("log tail service is not frozen")
	ErrBadSnapshot     = errors.New("malformed log tail snapshot")
)

// TailPolicy bounds one log tail lease service. MaxCompares is the number of
// same-file lease records one settlement may inspect.
type TailPolicy struct {
	MaxFiles         int
	MaxLeases        int
	MaxLeasesPerFile int
	ReadBudget       int
	MaxSpan          int
	MaxCursor        int
	MaxExpiry        int
	MaxCompares      int
}

// FileView is the externally visible state of one tailed log file.
type FileView struct {
	FileID     string
	Leases     int
	Settled    int
	Cursor     int
	Generation uint64
}

// LeaseView is the externally visible state of one tail lease.
type LeaseView struct {
	LeaseID    string
	FileID     string
	Span       int
	Consumed   int
	Cursor     int
	ExpiresAt  int
	Generation uint64
	Settled    bool
	Released   bool
}

// SettleView reports one settlement against a tail lease.
type SettleView struct {
	Lease     LeaseView
	Consumed  int
	Remaining int
	Compared  int
}

// ExpireView reports the leases and handles released by one expiry pass.
type ExpireView struct {
	Now        int
	Leases     int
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

// FreezeView reports the frozen state of the service.
type FreezeView struct {
	Frozen     bool
	Reason     string
	Generation uint64
	Leases     int
}

// BudgetView reports the shared read budget of the current generation.
type BudgetView struct {
	Generation uint64
	Limit      int
	Used       int
	Remaining  int
	Files      int
	Leases     int
}

// UsageView reports the read activity of one tailed log file.
type UsageView struct {
	FileID     string
	Leases     int
	Reserved   int
	Settled    int
	Cursor     int
	Remaining  int
	Generation uint64
}

// TailView reports the aggregate state of the current generation.
type TailView struct {
	Generation uint64
	Files      int
	Leases     int
	Handles    int
	Settled    int
	Frozen     bool
}

// TailStats counts the activity of one log tail lease service.
type TailStats struct {
	Files    int
	Leases   int
	Admitted int64
	Settled  int64
	Expired  int64
	Renewed  int64
	Released int64
	Rotated  int64
	Frozen   int64
	Thawed   int64
	Rejected int64
	Compares int64
}

// fileEntry keeps one log file and the leases currently held against it.
type fileEntry struct {
	view   FileView
	leases map[string]bool
}

// leaseEntry keeps one tail lease and its reading progress.
type leaseEntry struct {
	view LeaseView
}

// LogTailLease hands out tail leases per log file and settles read progress
// against one shared read budget.
type LogTailLease struct {
	policy TailPolicy

	mu         sync.Mutex
	generation uint64
	frozen     bool
	files      map[string]*fileEntry
	leases     map[string]*leaseEntry
	used       int
	stats      TailStats
}

// NewLogTailLease builds an empty service with the given policy.
func NewLogTailLease(policy TailPolicy) *LogTailLease {
	return &LogTailLease{
		policy: policy,
		files:  make(map[string]*fileEntry),
		leases: make(map[string]*leaseEntry),
	}
}

// ApplyPolicy replaces the bounds of the service. A rejected replacement
// leaves the previous bounds in force.
func (s *LogTailLease) ApplyPolicy(policy TailPolicy) error {
	return errNotImplemented
}

// Policy returns the bounds the service was built with.
func (s *LogTailLease) Policy() TailPolicy {
	return TailPolicy{}
}

// FreezeState stops admission, settlement, renewal, release and rotation. A
// frozen service keeps every lease, its cursor and the used read budget
// untouched.
func (s *LogTailLease) FreezeState(reason string) (FreezeView, error) {
	return FreezeView{}, errNotImplemented
}

// ThawState resumes a frozen service from the state captured at freeze time.
func (s *LogTailLease) ThawState(reason string) (FreezeView, error) {
	return FreezeView{}, errNotImplemented
}

// Generation returns the current generation of the service.
func (s *LogTailLease) Generation() uint64 {
	return 0
}

// Frozen reports whether the service currently accepts changes.
func (s *LogTailLease) Frozen() bool {
	return false
}

// Stats reports the counters of the service.
func (s *LogTailLease) Stats() TailStats {
	return TailStats{}
}

// Budget reports the shared read budget of the current generation.
func (s *LogTailLease) Budget() BudgetView {
	return BudgetView{}
}

// Snapshot exports files, leases, generation, frozen state and budget as an
// opaque byte string. The encoding is not part of the API contract.
func (s *LogTailLease) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole service with an opaque snapshot after validating
// the complete payload. A malformed payload leaves the service untouched.
func (s *LogTailLease) Restore(data []byte) error {
	return errNotImplemented
}
