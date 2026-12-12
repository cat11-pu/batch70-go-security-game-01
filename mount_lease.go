package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the mount lease.
var (
	ErrInvalidPolicy    = errors.New("invalid mount lease policy")
	ErrInvalidArgument  = errors.New("invalid mount lease argument")
	ErrNamespaceCap     = errors.New("namespace capacity exhausted")
	ErrNamespaceMissing = errors.New("namespace not found")
	ErrLeaseCap         = errors.New("mount lease capacity exhausted")
	ErrLeaseExists      = errors.New("mount lease already held")
	ErrLeaseMissing     = errors.New("mount lease not found")
	ErrLeaseSettled     = errors.New("mount lease already settled")
	ErrBudgetExhausted  = errors.New("mount budget exhausted")
	ErrOverdraft        = errors.New("settlement exceeds the lease reservation")
	ErrStaleGeneration  = errors.New("mount lease belongs to an older generation")
	ErrPriorityRange    = errors.New("mount priority outside the policy range")
	ErrTermRange        = errors.New("lease term outside the policy bound")
	ErrFrozen           = errors.New("mount lease table is frozen")
	ErrNotFrozen        = errors.New("mount lease table is not frozen")
	ErrBadSnapshot      = errors.New("malformed mount lease snapshot")
)

// LeasePolicy bounds one mount lease table. MaxCompares is the number of lease
// records one settlement may inspect.
type LeasePolicy struct {
	MaxNamespaces         int
	MaxLeases             int
	MaxLeasesPerNamespace int
	MountBudget           int
	MaxPriority           int
	MaxTerm               int
	MaxCompares           int
}

// NamespaceView is the externally visible state of one namespace key.
type NamespaceView struct {
	NamespaceID string
	Leases      int
	Settled     int
	Reserved    int
	Generation  uint64
}

// LeaseView is the externally visible state of one mount lease.
type LeaseView struct {
	LeaseID     string
	NamespaceID string
	MountPoint  string
	Priority    int
	Reserved    int
	Consumed    int
	Renewals    int
	ExpiresAt   int
	Generation  uint64
	Settled     bool
}

// SettleView reports one settlement against a mount lease.
type SettleView struct {
	Lease     LeaseView
	Consumed  int
	Remaining int
	Compared  int
}

// ExpireView reports the leases and namespaces released by one expiry pass.
type ExpireView struct {
	Now        int
	Leases     int
	Namespaces int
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

// RenewView reports one heartbeat renewal of a mount lease.
type RenewView struct {
	LeaseID    string
	ExpiresAt  int
	Renewals   int
	Extended   bool
	Generation uint64
}

// BudgetView reports the shared mount budget of the current generation.
type BudgetView struct {
	Generation uint64
	Limit      int
	Used       int
	Remaining  int
	Namespaces int
	Leases     int
}

// UsageView reports the budget consumption of one namespace key.
type UsageView struct {
	NamespaceID string
	Leases      int
	Reserved    int
	Settled     int
	Remaining   int
	Generation  uint64
}

// WindowView reports the aggregate state of the current lease table.
type WindowView struct {
	Generation uint64
	Namespaces int
	Leases     int
	Granted    int
	Settled    int
	Frozen     bool
}

// LeaseStats counts the activity of one mount lease table.
type LeaseStats struct {
	Namespaces int
	Leases     int
	Admitted   int64
	Settled    int64
	Expired    int64
	Rotated    int64
	Frozen     int64
	Thawed     int64
	Renewed    int64
	Released   int64
	Rejected   int64
	Compared   int64
}

// namespaceEntry keeps one namespace key and its live mount leases.
type namespaceEntry struct {
	view   NamespaceView
	leases map[string]bool
}

// leaseEntry keeps one mount lease and its remaining reservation.
type leaseEntry struct {
	view LeaseView
}

// MountLease hands out namespace mount leases, renews them by heartbeat and
// charges their reservation to one shared mount budget.
type MountLease struct {
	policy LeasePolicy

	mu         sync.Mutex
	generation uint64
	frozen     bool
	namespaces map[string]*namespaceEntry
	leases     map[string]*leaseEntry
	used       int
	stats      LeaseStats
}

// NewMountLease builds an empty lease table with the given policy.
func NewMountLease(policy LeasePolicy) *MountLease {
	return &MountLease{
		policy:     policy,
		namespaces: make(map[string]*namespaceEntry),
		leases:     make(map[string]*leaseEntry),
	}
}

// ApplyPolicy replaces the bounds of the table. A rejected replacement leaves
// the previous bounds in force.
func (m *MountLease) ApplyPolicy(policy LeasePolicy) error {
	return errNotImplemented
}

// Policy returns the bounds the table was built with.
func (m *MountLease) Policy() LeasePolicy {
	return LeasePolicy{}
}

// FreezeState stops mount admission, renewal, settlement, expiry and rotation.
// A frozen table keeps every lease and the used mount budget untouched.
func (m *MountLease) FreezeState(reason string) (FreezeView, error) {
	return FreezeView{}, errNotImplemented
}

// ThawState resumes a frozen table from the state captured at freeze time.
func (m *MountLease) ThawState(reason string) (FreezeView, error) {
	return FreezeView{}, errNotImplemented
}

// Generation returns the current generation of the table.
func (m *MountLease) Generation() uint64 {
	return 0
}

// Frozen reports whether the table currently accepts changes.
func (m *MountLease) Frozen() bool {
	return false
}

// Stats reports the counters of the table.
func (m *MountLease) Stats() LeaseStats {
	return LeaseStats{}
}

// Budget reports the shared mount budget of the current generation.
func (m *MountLease) Budget() BudgetView {
	return BudgetView{}
}

// LeaseInfo returns the public view of one mount lease.
func (m *MountLease) LeaseInfo(leaseID string) (LeaseView, bool) {
	return LeaseView{}, false
}

// NamespaceInfo returns the public view of one namespace key.
func (m *MountLease) NamespaceInfo(namespaceID string) (NamespaceView, bool) {
	return NamespaceView{}, false
}

// WindowInfo reports the aggregate state of the current lease table.
func (m *MountLease) WindowInfo() WindowView {
	return WindowView{}
}
