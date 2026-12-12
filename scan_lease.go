package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the scan lease.
var (
	ErrInvalidPolicy   = errors.New("invalid lease policy")
	ErrInvalidArgument = errors.New("invalid scan argument")
	ErrTargetCap       = errors.New("target capacity exhausted")
	ErrTargetMissing   = errors.New("scan target not found")
	ErrLeaseCap        = errors.New("target lease capacity exhausted")
	ErrLeaseExists     = errors.New("target already leased by the task")
	ErrLeaseMissing    = errors.New("target lease not found")
	ErrLeaseSettled    = errors.New("target lease already settled")
	ErrBudgetExhausted = errors.New("probe budget exhausted")
	ErrOverdraft       = errors.New("settlement exceeds the lease findings")
	ErrStaleGeneration = errors.New("target lease belongs to an older generation")
	ErrDepthRange      = errors.New("scan depth outside the policy range")
	ErrFindingsRange   = errors.New("finding count outside the policy range")
	ErrTermRange       = errors.New("lease term outside the policy range")
	ErrFrozen          = errors.New("scan lease is frozen")
	ErrNotFrozen       = errors.New("scan lease is not frozen")
	ErrBadSnapshot     = errors.New("malformed scan lease snapshot")
)

// LeasePolicy bounds one scan lease table. MaxCompares is the number of lease
// records one settlement may inspect.
type LeasePolicy struct {
	MaxTargets   int
	MaxLeases    int
	MaxPerTarget int
	ProbeBudget  int
	MaxDepth     int
	MaxFindings  int
	MaxTerm      int
	MaxCompares  int
}

// TargetView is the externally visible state of one scan target.
type TargetView struct {
	TargetID   string
	Depth      int
	Leases     int
	Findings   int
	Covered    int
	Generation uint64
}

// LeaseView is the externally visible state of one target lease.
type LeaseView struct {
	LeaseID    string
	TargetID   string
	TaskID     string
	Depth      int
	Findings   int
	Consumed   int
	Deadline   int
	Generation uint64
	Released   bool
}

// SettleView reports one settlement against a target lease.
type SettleView struct {
	Lease     LeaseView
	Consumed  int
	Remaining int
	Compared  int
}

// ExpireView reports the leases and targets released by one expiry pass.
type ExpireView struct {
	Now        int
	Leases     int
	Targets    int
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

// FreezeView reports the frozen state of the lease table.
type FreezeView struct {
	Frozen     bool
	Reason     string
	Generation uint64
	Leases     int
}

// BudgetView reports the shared probe budget of the current generation.
type BudgetView struct {
	Generation uint64
	Limit      int
	Used       int
	Remaining  int
	Targets    int
	Leases     int
}

// UsageView reports the budget consumption of one scan target.
type UsageView struct {
	TargetID   string
	Leases     int
	Findings   int
	Settled    int
	Remaining  int
	Generation uint64
}

// ScanStats counts the activity of one scan lease table.
type ScanStats struct {
	Targets   int
	Leases    int
	Admitted  int64
	Renewed   int64
	Settled   int64
	Expired   int64
	Rotations int64
	Frozen    int64
	Thawed    int64
	Released  int64
	Rejected  int64
	Compares  int64
}

// targetEntry keeps one scan target and its live leases.
type targetEntry struct {
	view   TargetView
	leases map[string]bool
}

// leaseEntry keeps one target lease and its remaining findings.
type leaseEntry struct {
	view LeaseView
}

// ScanLease hands one target to one scan task at a time and settles the found
// findings against one shared probe budget.
type ScanLease struct {
	policy LeasePolicy

	mu         sync.Mutex
	generation uint64
	frozen     bool
	targets    map[string]*targetEntry
	leases     map[string]*leaseEntry
	used       int
	stats      ScanStats
}

// NewScanLease builds an empty lease table with the given policy.
func NewScanLease(policy LeasePolicy) *ScanLease {
	return &ScanLease{
		policy:  policy,
		targets: make(map[string]*targetEntry),
		leases:  make(map[string]*leaseEntry),
	}
}

// ApplyPolicy replaces the bounds of the lease table. A rejected replacement
// leaves the previous bounds in force.
func (l *ScanLease) ApplyPolicy(policy LeasePolicy) error {
	return errNotImplemented
}

// Policy returns the bounds the lease table was built with.
func (l *ScanLease) Policy() LeasePolicy {
	return LeasePolicy{}
}

// FreezeState stops admission, renewal, release and settlement. A frozen table
// keeps every target, lease and the used probe budget untouched.
func (l *ScanLease) FreezeState(reason string) (FreezeView, error) {
	return FreezeView{}, errNotImplemented
}

// ThawState resumes a frozen lease table from the state captured at freeze
// time.
func (l *ScanLease) ThawState(reason string) (FreezeView, error) {
	return FreezeView{}, errNotImplemented
}

// Generation returns the current generation of the lease table.
func (l *ScanLease) Generation() uint64 {
	return 0
}

// Frozen reports whether the lease table currently accepts changes.
func (l *ScanLease) Frozen() bool {
	return false
}

// Stats reports the counters of the lease table.
func (l *ScanLease) Stats() ScanStats {
	return ScanStats{}
}

// Budget reports the shared probe budget of the current generation.
func (l *ScanLease) Budget() BudgetView {
	return BudgetView{}
}

// Snapshot exports targets, leases, generation, frozen state and budget as an
// opaque byte string. The encoding is not part of the API contract.
func (l *ScanLease) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole lease table with an opaque snapshot after
// validating the complete payload. A malformed payload leaves the table
// untouched.
func (l *ScanLease) Restore(data []byte) error {
	return errNotImplemented
}
