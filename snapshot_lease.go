package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the snapshot lease.
var (
	ErrInvalidPolicy   = errors.New("invalid snapshot lease policy")
	ErrInvalidArgument = errors.New("invalid snapshot lease argument")
	ErrFrozen          = errors.New("snapshot lease is frozen")
	ErrNotFrozen       = errors.New("snapshot lease is not frozen")
	ErrVolumeBusy      = errors.New("volume already carries a live snapshot lease")
	ErrVolumeCap       = errors.New("volume capacity exhausted")
	ErrTicketCap       = errors.New("snapshot ticket capacity exhausted")
	ErrTicketExists    = errors.New("snapshot ticket already issued")
	ErrTicketMissing   = errors.New("snapshot ticket not found")
	ErrTicketSettled   = errors.New("snapshot ticket already settled")
	ErrTicketAbandoned = errors.New("snapshot ticket already abandoned")
	ErrTicketExpired   = errors.New("snapshot ticket already expired")
	ErrStaleGeneration = errors.New("snapshot ticket belongs to an older generation")
	ErrBudgetExhausted = errors.New("snapshot volume budget exhausted")
	ErrProgressOrder   = errors.New("creation progress must advance")
	ErrProgressRange   = errors.New("creation progress outside the reservation")
	ErrIncomplete      = errors.New("snapshot creation is not finished")
	ErrBadSnapshot     = errors.New("malformed snapshot lease payload")
)

// Lease states kept by the volume side of the snapshot lease.
const (
	LeaseActive    = "active"
	LeaseCompleted = "completed"
	LeaseAbandoned = "abandoned"
	LeaseExpired   = "expired"
)

// Ticket states kept by the snapshot request side of the lease.
const (
	TicketReserved  = "reserved"
	TicketSettled   = "settled"
	TicketAbandoned = "abandoned"
	TicketExpired   = "expired"
)

// LeasePolicy bounds one snapshot lease. MaxVolumes caps the volumes that may
// carry a live lease, MaxTickets the outstanding snapshot tickets, MaxPerVolume
// the tickets one volume may carry, VolumeBudget the shared reservation budget
// and MaxProgress the creation progress one renewal may add.
type LeasePolicy struct {
	MaxVolumes   int
	MaxTickets   int
	MaxPerVolume int
	VolumeBudget int
	MaxProgress  int
	TicketLife   int64
	MaxCompares  int
}

// LeaseView is the externally visible state of one volume lease.
type LeaseView struct {
	VolumeID   string
	State      string
	Generation uint64
	Progress   int
	Reserved   int
	Tickets    int
	Renewals   int
	ExpiresAt  int64
}

// SnapshotTicketView is the externally visible state of one snapshot request.
type SnapshotTicketView struct {
	TicketID   string
	VolumeID   string
	State      string
	Generation uint64
	Reserved   int
	Progress   int
	IssuedAt   int64
	ExpiresAt  int64
	SettledAt  int64
}

// RenewView reports one creation progress renewal.
type RenewView struct {
	TicketID   string
	VolumeID   string
	Progress   int
	Advanced   int
	Remaining  int
	ExpiresAt  int64
	Generation uint64
	Compared   int
}

// SettleView reports one completed snapshot and the volume it released.
type SettleView struct {
	TicketID   string
	VolumeID   string
	Progress   int
	Charged    int
	Remaining  int
	Generation uint64
	At         int64
	Compared   int
}

// ExpireView reports the stale tickets and volumes released by one pass.
type ExpireView struct {
	At         int64
	Tickets    int
	Volumes    int
	Released   int
	Generation uint64
}

// RotateView reports the new generation after a rotation.
type RotateView struct {
	At         int64
	Generation uint64
	Tickets    int
	Volumes    int
	Released   int
	Budget     int
}

// FreezeView reports the frozen state of the lease.
type FreezeView struct {
	Frozen     bool
	Reason     string
	Generation uint64
	Tickets    int
}

// LeaseBudgetView reports the shared byte budget of the current generation.
type LeaseBudgetView struct {
	Generation uint64
	Limit      int
	Used       int
	Reserved   int
	Remaining  int
	Volumes    int
	Tickets    int
}

// LeaseStats counts the activity of one snapshot lease.
type LeaseStats struct {
	Volumes   int
	Tickets   int
	Admitted  int64
	Renewed   int64
	Settled   int64
	Expired   int64
	Abandoned int64
	Rotations int64
	Frozen    int64
	Thawed    int64
	Rejected  int64
	Compared  int64
}

// SnapshotRequest is one snapshot request submitted for a volume.
type SnapshotRequest struct {
	VolumeID string
	TicketID string
	Reserve  int
}

// volumeEntry keeps one volume and the tickets charged to its lease.
type volumeEntry struct {
	view    LeaseView
	tickets map[string]struct{}
}

// snapshotTicketEntry keeps one snapshot request and its reservation.
type snapshotTicketEntry struct {
	view SnapshotTicketView
}

// SnapshotLease couples a volume lease table with a snapshot ticket table.
// Both sides share one byte budget and one generation.
type SnapshotLease struct {
	policy LeasePolicy

	mu           sync.Mutex
	generation   uint64
	frozen       bool
	frozenReason string
	volumes      map[string]*volumeEntry
	tickets      map[string]*snapshotTicketEntry
	used         int
	reserved     int
	stats        LeaseStats
}

// NewSnapshotLease builds an empty lease with the given policy.
func NewSnapshotLease(policy LeasePolicy) *SnapshotLease {
	return &SnapshotLease{
		policy:  policy,
		volumes: make(map[string]*volumeEntry),
		tickets: make(map[string]*snapshotTicketEntry),
	}
}

// ApplyPolicy replaces the bounds of the lease. A rejected replacement leaves
// the previous bounds in force.
func (l *SnapshotLease) ApplyPolicy(policy LeasePolicy) error {
	return errNotImplemented
}

// Policy returns the bounds the lease currently uses.
func (l *SnapshotLease) Policy() LeasePolicy {
	return LeasePolicy{}
}

// Generation returns the current generation of the lease.
func (l *SnapshotLease) Generation() uint64 {
	return 0
}

// Frozen reports whether the lease currently refuses snapshot work.
func (l *SnapshotLease) Frozen() bool {
	return false
}

// FreezeState stops admission, renewal, settlement and rotation. A frozen lease
// keeps every ticket and the reserved budget untouched.
func (l *SnapshotLease) FreezeState(reason string) (FreezeView, error) {
	return FreezeView{}, errNotImplemented
}

// ThawState resumes a frozen lease from the state captured at freeze time.
func (l *SnapshotLease) ThawState(reason string) (FreezeView, error) {
	return FreezeView{}, errNotImplemented
}

// Stats reports the counters of the lease.
func (l *SnapshotLease) Stats() LeaseStats {
	return LeaseStats{}
}

// Budget reports the shared byte budget of the current generation.
func (l *SnapshotLease) Budget() LeaseBudgetView {
	return LeaseBudgetView{}
}

// Snapshot exports volumes, tickets, generation, frozen state and budget as an
// opaque byte string. The encoding is not part of the API contract.
func (l *SnapshotLease) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole lease with an opaque snapshot after validating the
// complete payload. A malformed payload leaves the lease untouched.
func (l *SnapshotLease) Restore(data []byte) error {
	return errNotImplemented
}

// validLeasePolicy reports whether every policy bound is usable.
func validLeasePolicy(policy LeasePolicy) bool {
	return policy.MaxVolumes > 0 &&
		policy.MaxTickets > 0 &&
		policy.MaxPerVolume > 0 &&
		policy.VolumeBudget > 0 &&
		policy.MaxProgress > 0 &&
		policy.TicketLife > 0 &&
		policy.MaxCompares > 0
}
