package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the cache fill lease.
var (
	ErrInvalidPolicy   = errors.New("invalid fill policy")
	ErrInvalidArgument = errors.New("invalid fill argument")
	ErrKeyCap          = errors.New("cache key capacity exhausted")
	ErrLeaseCap        = errors.New("fill lease capacity exhausted")
	ErrKeyBusy         = errors.New("cache key already holds a fill lease")
	ErrKeyMissing      = errors.New("cache key not found")
	ErrLeaseMissing    = errors.New("fill lease not found")
	ErrLeaseSettled    = errors.New("fill lease already settled")
	ErrLeaseExpired    = errors.New("fill lease already expired")
	ErrFillRange       = errors.New("fill bytes outside the policy range")
	ErrDeadlineRange   = errors.New("fill deadline outside the policy window")
	ErrBudgetExhausted = errors.New("shared fill budget exhausted")
	ErrOverdraft       = errors.New("settlement exceeds the reserved fill bytes")
	ErrStaleGeneration = errors.New("fill lease belongs to an older generation")
	ErrFrozen          = errors.New("fill lease table is frozen")
	ErrNotFrozen       = errors.New("fill lease table is not frozen")
	ErrBadSnapshot     = errors.New("malformed cache fill snapshot")
)

// CacheFillPolicy bounds one cache fill lease table. MaxCompares is the number
// of lease records one settlement may inspect.
type CacheFillPolicy struct {
	MaxKeys         int
	MaxLeases       int
	MaxLeasesPerKey int
	FillBudget      int
	MaxFillBytes    int
	MaxDeadline     int
	MaxCompares     int
}

// CacheKeyView is the externally visible state of one cache key.
type CacheKeyView struct {
	KeyID      string
	Leases     int
	Reserved   int
	Settled    int
	Generation uint64
}

// LeaseView is the externally visible state of one fill lease.
type LeaseView struct {
	LeaseID    string
	KeyID      string
	Owner      string
	Bytes      int
	Filled     int
	Deadline   int
	Transfers  int
	Generation uint64
	Settled    bool
}

// ReceiptView reports one settlement chunk recorded against a fill lease.
type ReceiptView struct {
	ReceiptID  string
	LeaseID    string
	KeyID      string
	Owner      string
	Bytes      int
	Deadline   int
	Generation uint64
	At         int
}

// SettleView reports one settlement of a fill lease.
type SettleView struct {
	Receipt   ReceiptView
	Consumed  int
	Remaining int
	Compared  int
}

// ExpireView reports the leases and keys released by one expiry pass.
type ExpireView struct {
	Now        int
	Leases     int
	Keys       int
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

// BudgetView reports the shared fill budget of the current generation.
type BudgetView struct {
	Generation uint64
	Limit      int
	Used       int
	Remaining  int
	Leases     int
	Keys       int
}

// FillStats counts the activity of one cache fill lease table.
type FillStats struct {
	Keys      int
	Leases    int
	Admitted  int64
	Settled   int64
	Expired   int64
	Rotated   int64
	Frozen    int64
	Thawed    int64
	Released  int64
	Transfers int64
	Rejected  int64
	Compared  int64
}

// keyEntry keeps one cache key and the leases charged to it.
type keyEntry struct {
	view   CacheKeyView
	leases map[string]bool
}

// leaseEntry keeps one fill lease and its running fill bytes.
type leaseEntry struct {
	view    LeaseView
	receipt map[string]ReceiptView
}

// CacheFillLease issues at most one fill lease per cache key and settles the
// filled bytes against one shared budget.
type CacheFillLease struct {
	policy CacheFillPolicy

	mu         sync.Mutex
	generation uint64
	frozen     bool
	keys       map[string]*keyEntry
	leases     map[string]*leaseEntry
	retired    map[string]LeaseView
	used       int
	stats      FillStats
}

// NewCacheFillLease builds an empty lease table with the given policy.
func NewCacheFillLease(policy CacheFillPolicy) *CacheFillLease {
	return &CacheFillLease{
		policy:  policy,
		keys:    make(map[string]*keyEntry),
		leases:  make(map[string]*leaseEntry),
		retired: make(map[string]LeaseView),
	}
}

// ApplyPolicy replaces the bounds of the lease table. A rejected replacement
// leaves the previous bounds in force.
func (f *CacheFillLease) ApplyPolicy(policy CacheFillPolicy) error {
	return errNotImplemented
}

// Policy returns the bounds the lease table was built with.
func (f *CacheFillLease) Policy() CacheFillPolicy {
	return CacheFillPolicy{}
}

// FreezeState stops admission, settlement and rotation. A frozen table keeps
// every lease, its reserved bytes and the used budget untouched.
func (f *CacheFillLease) FreezeState(reason string) (FreezeView, error) {
	return FreezeView{}, errNotImplemented
}

// ThawState resumes a frozen table from the state captured at freeze time.
func (f *CacheFillLease) ThawState(reason string) (FreezeView, error) {
	return FreezeView{}, errNotImplemented
}

// Generation returns the current generation of the lease table.
func (f *CacheFillLease) Generation() uint64 {
	return 0
}

// Frozen reports whether the table currently accepts changes.
func (f *CacheFillLease) Frozen() bool {
	return false
}

// Stats reports the counters of the lease table.
func (f *CacheFillLease) Stats() FillStats {
	return FillStats{}
}

// Budget reports the shared fill budget of the current generation.
func (f *CacheFillLease) Budget() BudgetView {
	return BudgetView{}
}

// Snapshot exports keys, leases, receipts, generation, frozen state and budget
// as an opaque byte string. The encoding is not part of the API contract.
func (f *CacheFillLease) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole table with an opaque snapshot after validating the
// complete payload. A malformed payload leaves the table untouched.
func (f *CacheFillLease) Restore(data []byte) error {
	return errNotImplemented
}
