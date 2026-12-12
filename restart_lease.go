package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the restart lease.
var (
	ErrInvalidPolicy   = errors.New("invalid restart policy")
	ErrInvalidArgument = errors.New("invalid restart argument")
	ErrInstanceCap     = errors.New("restart instance capacity exhausted")
	ErrInstanceMissing = errors.New("restart instance not found")
	ErrLeaseCap        = errors.New("restart lease capacity exhausted")
	ErrLeaseExists     = errors.New("restart lease already held")
	ErrLeaseMissing    = errors.New("restart lease not found")
	ErrLeaseSettled    = errors.New("restart lease already drained")
	ErrBudgetExhausted = errors.New("drain budget exhausted")
	ErrOverdraft       = errors.New("settlement exceeds the remaining connections")
	ErrStaleGeneration = errors.New("restart lease belongs to an older generation")
	ErrConnectionRange = errors.New("connection count outside the policy range")
	ErrDrainRange      = errors.New("drain deadline outside the policy window")
	ErrFrozen          = errors.New("restart lease is frozen")
	ErrNotFrozen       = errors.New("restart lease is not frozen")
	ErrBadSnapshot     = errors.New("malformed restart lease snapshot")
)

// RestartPolicy bounds one restart lease. MaxConnections is the largest live
// connection count one lease may reserve, MaxDrain the longest drain window
// and MaxCompares the number of instance records one admission or settlement
// may inspect.
type RestartPolicy struct {
	MaxInstances   int
	MaxLeases      int
	MaxPerInstance int
	DrainBudget    int
	MaxConnections int
	MaxDrain       int
	MaxCompares    int
}

// InstanceView is the externally visible state of one restart instance key.
type InstanceView struct {
	InstanceID  string
	Connections int
	Leases      int
	Settled     int
	Generation  uint64
}

// LeaseView is the externally visible state of one restart lease.
type LeaseView struct {
	LeaseID     string
	InstanceID  string
	Connections int
	Drained     int
	Deadline    int
	Generation  uint64
	Settled     bool
}

// SettleView reports one settlement against a restart lease.
type SettleView struct {
	Lease     LeaseView
	Drained   int
	Remaining int
	Compared  int
}

// ExpireView reports the leases and instances released by one expiry pass.
// Forced counts the instances that still had live connections at their drain
// deadline.
type ExpireView struct {
	Now        int
	Leases     int
	Instances  int
	Released   int
	Forced     int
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

// BudgetView reports the shared drain budget of the current generation.
type BudgetView struct {
	Generation uint64
	Limit      int
	Used       int
	Remaining  int
	Instances  int
	Leases     int
}

// UsageView reports the drain consumption of one restart instance.
type UsageView struct {
	InstanceID  string
	Leases      int
	Connections int
	Drained     int
	Remaining   int
	Generation  uint64
}

// LeaseStats counts the activity of one restart lease.
type LeaseStats struct {
	Instances int
	Leases    int
	Admitted  int64
	Settled   int64
	Expired   int64
	Rotated   int64
	Frozen    int64
	Thawed    int64
	Rejected  int64
	Compared  int64
}

// instanceEntry keeps one restart instance and its live leases.
type instanceEntry struct {
	view   InstanceView
	leases map[string]bool
}

// leaseEntry keeps one restart lease and its drained connections.
type leaseEntry struct {
	view LeaseView
}

// RestartLease holds at most one restart request per instance key until its
// live connections drain, settling every closed connection against one shared
// budget.
type RestartLease struct {
	policy RestartPolicy

	mu         sync.Mutex
	generation uint64
	frozen     bool
	instances  map[string]*instanceEntry
	leases     map[string]*leaseEntry
	used       int
	stats      LeaseStats
}

// NewRestartLease builds an empty lease table with the given policy.
func NewRestartLease(policy RestartPolicy) *RestartLease {
	return &RestartLease{
		policy:    policy,
		instances: make(map[string]*instanceEntry),
		leases:    make(map[string]*leaseEntry),
	}
}

// ApplyPolicy replaces the bounds of the lease table. A rejected replacement
// leaves the previous bounds in force.
func (l *RestartLease) ApplyPolicy(policy RestartPolicy) error {
	return errNotImplemented
}

// Policy returns the bounds the lease table was built with.
func (l *RestartLease) Policy() RestartPolicy {
	return RestartPolicy{}
}

// FreezeState stops admission, settlement and rotation. A frozen lease keeps
// every lease, its remaining connections and the used drain budget untouched.
func (l *RestartLease) FreezeState(reason string) (FreezeView, error) {
	return FreezeView{}, errNotImplemented
}

// ThawState resumes a frozen lease from the state captured at freeze time.
func (l *RestartLease) ThawState(reason string) (FreezeView, error) {
	return FreezeView{}, errNotImplemented
}

// Generation returns the current generation of the lease table.
func (l *RestartLease) Generation() uint64 {
	return 0
}

// Frozen reports whether the lease table currently accepts changes.
func (l *RestartLease) Frozen() bool {
	return false
}

// Stats reports the counters of the lease table.
func (l *RestartLease) Stats() LeaseStats {
	return LeaseStats{}
}

// Budget reports the shared drain budget of the current generation.
func (l *RestartLease) Budget() BudgetView {
	return BudgetView{}
}

// Snapshot exports instances, leases, generation, frozen state and budget as
// an opaque byte string. The encoding is not part of the API contract.
func (l *RestartLease) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole lease table with an opaque snapshot after
// validating the complete payload. A malformed payload leaves the table
// untouched.
func (l *RestartLease) Restore(data []byte) error {
	return errNotImplemented
}
