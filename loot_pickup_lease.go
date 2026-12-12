package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the loot pickup lease.
var (
	ErrInvalidPolicy   = errors.New("invalid loot lease policy")
	ErrInvalidArgument = errors.New("invalid loot lease argument")
	ErrLootCap         = errors.New("loot capacity exhausted")
	ErrLootMissing     = errors.New("loot instance not found")
	ErrLeaseCap        = errors.New("pickup lease capacity exhausted")
	ErrLeaseExists     = errors.New("loot already has an ownership lease")
	ErrLeaseMissing    = errors.New("pickup lease not found")
	ErrLeaseSettled    = errors.New("pickup lease already settled")
	ErrLeaseExpired    = errors.New("pickup lease already expired")
	ErrPickerCap       = errors.New("picker lease ceiling exhausted")
	ErrBudgetExhausted = errors.New("pickup budget exhausted")
	ErrOverdraft       = errors.New("settlement exceeds the lease units")
	ErrStaleGeneration = errors.New("pickup lease belongs to an older generation")
	ErrFrozen          = errors.New("loot pickup lease is frozen")
	ErrNotFrozen       = errors.New("loot pickup lease is not frozen")
	ErrBadSnapshot     = errors.New("malformed loot lease snapshot")
)

// Loot instance states kept by the lease table.
const (
	LootPooled  = "pooled"
	LootLeased  = "leased"
	LootSettled = "settled"
)

// Lease states kept by the ownership table.
const (
	LeaseActive   = "active"
	LeaseSettled  = "settled"
	LeaseExpired  = "expired"
	LeaseReleased = "released"
)

// LootPolicy bounds one loot pickup lease. LeaseTTL is the lifetime of one
// ownership lease in the same clock unit the caller passes to every method.
type LootPolicy struct {
	MaxLoot      int
	MaxLeases    int
	MaxPerPicker int
	PickupBudget int
	LeaseTTL     int64
	MaxCompare   int
}

// LootView is the externally visible state of one loot instance.
type LootView struct {
	LootID     string
	State      string
	Leases     int
	Settled    int
	Pooled     bool
	Generation uint64
}

// LeaseView is the externally visible state of one ownership lease.
type LeaseView struct {
	LeaseID    string
	LootID     string
	PickerID   string
	State      string
	Units      int
	Generation uint64
	ExpiresAt  int64
	Renewals   int
}

// PickerView is the externally visible state of one picker.
type PickerView struct {
	PickerID   string
	Leases     int
	Settled    int
	Units      int
	Generation uint64
}

// SettleView reports one settlement against a lease or a whole picker.
type SettleView struct {
	Lease     LeaseView
	Units     int
	Released  bool
	Remaining int
	Compared  int
}

// ExpireView reports the leases and loot returned by one expiry pass.
type ExpireView struct {
	Now        int64
	Leases     int
	Loot       int
	Released   int
	Generation uint64
}

// RotateView reports the new generation after a rotation.
type RotateView struct {
	Now        int64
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

// PoolView reports the public pool of the current generation.
type PoolView struct {
	Generation uint64
	Capacity   int
	Used       int
	Remaining  int
	Available  int
	Leases     int
}

// LeaseStats counts the activity of one loot pickup lease.
type LeaseStats struct {
	Loot      int
	Leases    int
	Available int
	Admitted  int64
	Settled   int64
	Expired   int64
	Released  int64
	Rotations int64
	Frozen    int64
	Thawed    int64
	Rejected  int64
	Compares  int64
}

// lootEntry keeps one loot instance and its live lease identifiers.
type lootEntry struct {
	view   LootView
	leases map[string]bool
}

// leaseEntry keeps one ownership lease and the units it holds.
type leaseEntry struct {
	view LeaseView
}

// pickerEntry keeps one picker and the leases charged to it.
type pickerEntry struct {
	view   PickerView
	leases map[string]bool
}

// LootPickupLease couples a loot lease table with a settlement table. Both
// sides share one pickup budget and one lease generation.
type LootPickupLease struct {
	policy LootPolicy

	mu         sync.Mutex
	generation uint64
	frozen     bool
	loot       map[string]*lootEntry
	leases     map[string]*leaseEntry
	pickers    map[string]*pickerEntry
	used       int
	stats      LeaseStats
}

// NewLootPickupLease builds an empty lease table with the given policy.
func NewLootPickupLease(policy LootPolicy) *LootPickupLease {
	return &LootPickupLease{
		policy:  policy,
		loot:    make(map[string]*lootEntry),
		leases:  make(map[string]*leaseEntry),
		pickers: make(map[string]*pickerEntry),
	}
}

// ApplyPolicy replaces the bounds of the lease table. A rejected replacement
// leaves the previous bounds in force.
func (l *LootPickupLease) ApplyPolicy(policy LootPolicy) error {
	return errNotImplemented
}

// Policy returns the bounds the lease table was built with.
func (l *LootPickupLease) Policy() LootPolicy {
	return LootPolicy{}
}

// FreezeState stops new leases, settlement and rotation. A frozen table keeps
// every lease and the used pickup budget untouched.
func (l *LootPickupLease) FreezeState(reason string) (FreezeView, error) {
	return FreezeView{}, errNotImplemented
}

// ThawState resumes a frozen table from the state captured at freeze time.
func (l *LootPickupLease) ThawState(reason string) (FreezeView, error) {
	return FreezeView{}, errNotImplemented
}

// Generation returns the current generation of the lease table.
func (l *LootPickupLease) Generation() uint64 {
	return 0
}

// Frozen reports whether the lease table currently accepts changes.
func (l *LootPickupLease) Frozen() bool {
	return false
}

// Stats reports the counters of the lease table.
func (l *LootPickupLease) Stats() LeaseStats {
	return LeaseStats{}
}

// Budget reports the shared pickup budget of the current generation.
func (l *LootPickupLease) Budget() PoolView {
	return PoolView{}
}

// Snapshot exports loot, leases, pickers, generation, frozen state and budget
// as an opaque byte string. The encoding is not part of the API contract.
func (l *LootPickupLease) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole table with an opaque snapshot after validating
// the complete payload. A malformed payload leaves the table untouched.
func (l *LootPickupLease) Restore(data []byte) error {
	return errNotImplemented
}
