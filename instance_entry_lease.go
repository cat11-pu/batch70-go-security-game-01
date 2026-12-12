// Package task provides a per-instance dungeon entry lease. Teams occupy an
// instance with a lease, entry events reserve slots and renew the lease until
// the team disbands or the lease expires and the instance is recycled.
package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the instance entry lease.
var (
	ErrInvalidArgument  = errors.New("invalid argument")
	ErrInstanceCap      = errors.New("instance lease capacity exhausted")
	ErrTeamCap          = errors.New("team lease capacity exhausted")
	ErrInstanceMissing  = errors.New("dungeon instance not found")
	ErrInstanceFrozen   = errors.New("dungeon instance is frozen")
	ErrInstanceRecycled = errors.New("dungeon instance is recycled")
	ErrTeamConflict     = errors.New("instance is held by another team")
	ErrSlotLimit        = errors.New("instance slot capacity exhausted")
	ErrTicketMissing    = errors.New("entry ticket not found")
	ErrTicketSettled    = errors.New("entry ticket already settled")
	ErrGenerationStale  = errors.New("generation is not newer than the current one")
	ErrBadState         = errors.New("malformed instance lease state")
)

// EntryPolicy bounds one instance entry lease.
type EntryPolicy struct {
	MaxInstances  int
	MaxTeams      int
	MaxSlots      int
	LeaseTTL      int
	CompareBudget int
}

// InstanceLeaseView is the externally visible state of one instance lease.
type InstanceLeaseView struct {
	InstanceID string
	TeamID     string
	Generation uint64
	Expires    int
	Slots      int
	Entries    int
	Frozen     bool
	Recycled   bool
}

// EntryTicket is the admission record of one entry event.
type EntryTicket struct {
	TicketID   string
	InstanceID string
	TeamID     string
	Slots      int
	Seq        int
	Generation uint64
	Settled    bool
}

// EntryReceipt reports one settled entry ticket.
type EntryReceipt struct {
	TicketID   string
	InstanceID string
	TeamID     string
	Slots      int
	Expires    int
	Generation uint64
	Settled    int
}

// LeaseReport reports one lease-wide sweep.
type LeaseReport struct {
	Generation uint64
	Instances  int
	Recycled   int
	Expired    int
	Tickets    int
	Compares   int
}

// TeamView aggregates the active leases of one team.
type TeamView struct {
	TeamID    string
	Instances int
	Slots     int
	Entries   int
}

// LeaseStats counts the activity of one instance entry lease.
type LeaseStats struct {
	Instances int
	Tickets   int
	Admitted  int64
	Settled   int64
	Expired   int64
	Recycled  int64
	Rotated   int64
	Frozen    int64
	Thawed    int64
	Rejected  int64
	Compares  int64
}

// instanceEntry keeps one instance lease and the entry tickets of its team.
type instanceEntry struct {
	view         InstanceLeaseView
	tickets      []*EntryTicket
	byID         map[string]*EntryTicket
	settledCount int
}

// leaseSnapshot carries the serialized form of one instance lease. It stays
// unexported because the payload is opaque to callers.
type leaseSnapshot struct {
	Version    uint64
	Policy     EntryPolicy
	Instances  []InstanceLeaseView
	Tickets    []EntryTicket
	Generation uint64
	Stats      LeaseStats
}

// InstanceEntryLease admits entry events into per-instance team leases and
// renews their expiry against the generation they were admitted under.
type InstanceEntryLease struct {
	policy EntryPolicy

	mu         sync.Mutex
	generation uint64
	instances  map[string]*instanceEntry
	tickets    map[string]*EntryTicket
	stats      LeaseStats
	compares   int64
}

// NewInstanceEntryLease builds an empty entry lease with the supplied policy.
func NewInstanceEntryLease(policy EntryPolicy) *InstanceEntryLease {
	return &InstanceEntryLease{
		policy:    policy,
		instances: make(map[string]*instanceEntry),
		tickets:   make(map[string]*EntryTicket),
	}
}

// ApplyPolicy replaces the bounds of the lease. A rejected replacement leaves
// the previous bounds in force.
func (w *InstanceEntryLease) ApplyPolicy(policy EntryPolicy) error {
	return errNotImplemented
}

// Policy returns the bounds the lease currently runs with.
func (w *InstanceEntryLease) Policy() EntryPolicy {
	return w.policy
}

// FreezeState stops one instance lease from admitting new entry events while
// keeping the slots already occupied by its team.
func (w *InstanceEntryLease) FreezeState(instanceID string) (InstanceLeaseView, error) {
	return InstanceLeaseView{}, errNotImplemented
}

// ThawState lets a frozen instance lease admit entry events again.
func (w *InstanceEntryLease) ThawState(instanceID string) (InstanceLeaseView, error) {
	return InstanceLeaseView{}, errNotImplemented
}

// InstanceInfo returns the public view of one instance lease, including a
// recycled tombstone.
func (w *InstanceEntryLease) InstanceInfo(instanceID string) (InstanceLeaseView, bool) {
	return InstanceLeaseView{}, false
}

// ListInstances returns every active instance lease ordered by instance
// identifier.
func (w *InstanceEntryLease) ListInstances() []InstanceLeaseView {
	return nil
}

// TicketInfo returns the public view of one entry ticket.
func (w *InstanceEntryLease) TicketInfo(ticketID string) (EntryTicket, bool) {
	return EntryTicket{}, false
}

// TicketsFor returns every live ticket of one instance ordered by ticket
// identifier.
func (w *InstanceEntryLease) TicketsFor(instanceID string) ([]EntryTicket, error) {
	return nil, errNotImplemented
}

// Pending returns the unsettled tickets of one instance ordered by ticket
// identifier.
func (w *InstanceEntryLease) Pending(instanceID string) ([]EntryTicket, error) {
	return nil, errNotImplemented
}

// LeaseExpiry returns the lease expiry of one active instance.
func (w *InstanceEntryLease) LeaseExpiry(instanceID string) (int, bool) {
	return 0, false
}

// UsedSlots returns how many slots one active instance already holds.
func (w *InstanceEntryLease) UsedSlots(instanceID string) (int, bool) {
	return 0, false
}

// RemainingSlots returns how many slots one active instance can still admit.
func (w *InstanceEntryLease) RemainingSlots(instanceID string) (int, bool) {
	return 0, false
}

// EventCount returns the number of live entry tickets of one active instance.
func (w *InstanceEntryLease) EventCount(instanceID string) (int, bool) {
	return 0, false
}

// Teams aggregates the active leases of every team ordered by team identifier.
func (w *InstanceEntryLease) Teams() []TeamView {
	return nil
}

// Stats reports the counters of the lease.
func (w *InstanceEntryLease) Stats() LeaseStats {
	return LeaseStats{}
}

// Generation returns the generation the lease currently admits under.
func (w *InstanceEntryLease) Generation() uint64 {
	return 0
}

// CompareBudget reports the lease records compared by the latest entry check
// and the configured ceiling.
func (w *InstanceEntryLease) CompareBudget() (int64, int64) {
	return 0, 0
}
