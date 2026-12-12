// Package task provides a multicast join lease. Join requests reserve seats in
// one group, members renew with heartbeats, overdue leases leave the group, and
// a frozen group accepts no joins or leaves.
package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the multicast join lease.
var (
	ErrInvalidPolicy   = errors.New("invalid multicast lease policy")
	ErrInvalidArgument = errors.New("invalid multicast lease argument")
	ErrGroupCap        = errors.New("multicast group capacity exhausted")
	ErrGroupMissing    = errors.New("multicast group not found")
	ErrGroupFrozen     = errors.New("multicast group is frozen")
	ErrGroupFull       = errors.New("multicast group seats exhausted")
	ErrMemberExists    = errors.New("member already joined the group")
	ErrLeaseCap        = errors.New("join lease capacity exhausted")
	ErrLeaseMissing    = errors.New("join lease not found")
	ErrLeaseSettled    = errors.New("join lease already settled")
	ErrLeaseReleased   = errors.New("join lease already released")
	ErrLeaseExpired    = errors.New("join lease already expired")
	ErrSeatsExceeded   = errors.New("seats exceed the per-lease ceiling")
	ErrBudgetExhausted = errors.New("multicast seat budget exhausted")
	ErrStaleGeneration = errors.New("join lease belongs to an older generation")
	ErrGenerationOrder = errors.New("generation must advance")
	ErrDeadlineRange   = errors.New("join lease deadline outside the policy window")
	ErrFrozen          = errors.New("multicast group is already frozen")
	ErrNotFrozen       = errors.New("multicast group is not frozen")
	ErrBadSnapshot     = errors.New("malformed multicast lease snapshot")
)

// Join states kept by the multicast lease.
const (
	JoinJoined   = "joined"
	JoinSettled  = "settled"
	JoinReleased = "released"
	JoinExpired  = "expired"
)

// GroupPolicy bounds one multicast join lease.
type GroupPolicy struct {
	MaxGroups         int
	MaxTickets        int
	MaxPerGroup       int
	MaxSeatsPerGroup  int
	MaxSeatsPerTicket int
	MaxBudget         int
	MaxDeadline       int
	MaxCompare        int
}

// GroupView is the externally visible state of one multicast group.
type GroupView struct {
	GroupID    string
	Generation uint64
	Members    int
	Seats      int
	Capacity   int
	Frozen     bool
}

// JoinView is the externally visible state of one join lease.
type JoinView struct {
	TicketID   string
	GroupID    string
	MemberID   string
	Seats      int
	Deadline   int
	Generation uint64
	State      string
}

// MemberView is the externally visible membership of one joined member.
type MemberView struct {
	MemberID   string
	GroupID    string
	TicketID   string
	Seats      int
	Deadline   int
	Generation uint64
}

// SettleView reports one settled join lease.
type SettleView struct {
	TicketID   string
	GroupID    string
	MemberID   string
	Seats      int
	Remaining  int
	Generation uint64
}

// ExpireView reports the join leases that left by expiry.
type ExpireView struct {
	Now        int
	Tickets    int
	Groups     int
	Released   int
	Generation uint64
}

// RotateView reports the new generation after a rotation.
type RotateView struct {
	Generation uint64
	Tickets    int
	Groups     int
	Released   int
}

// UsageView reports the seat usage of one multicast group.
type UsageView struct {
	GroupID    string
	Members    int
	Seats      int
	Capacity   int
	Generation uint64
	Frozen     bool
}

// BudgetView reports the shared seat budget of the current generation.
type BudgetView struct {
	Capacity   int
	Used       int
	Remaining  int
	Generation uint64
	Tickets    int
}

// LeaseStats counts the activity of one multicast join lease.
type LeaseStats struct {
	Groups    int
	Tickets   int
	Joined    int64
	Renewed   int64
	Settled   int64
	Released  int64
	Expired   int64
	Rotations int64
	Frozen    int64
	Thawed    int64
	Rejected  int64
	Compares  int64
}

// groupEntry keeps one multicast group and its live join leases.
type groupEntry struct {
	view    GroupView
	members map[string]string
	tickets map[string]struct{}
}

// joinEntry keeps one join lease and its reserved seats.
type joinEntry struct {
	view JoinView
}

// MulticastJoinLease admits members into multicast groups and reconciles every
// join lease against one shared seat budget and one generation.
type MulticastJoinLease struct {
	policy GroupPolicy

	mu         sync.Mutex
	generation uint64
	groups     map[string]*groupEntry
	tickets    map[string]*joinEntry
	used       int
	compares   int
	stats      LeaseStats
}

// NewMulticastJoinLease builds an empty multicast join lease with the given
// policy.
func NewMulticastJoinLease(policy GroupPolicy) *MulticastJoinLease {
	return &MulticastJoinLease{
		policy:  policy,
		groups:  make(map[string]*groupEntry),
		tickets: make(map[string]*joinEntry),
	}
}

// ApplyPolicy replaces the bounds of the lease. A rejected replacement leaves
// the previous bounds in force.
func (m *MulticastJoinLease) ApplyPolicy(policy GroupPolicy) error {
	return errNotImplemented
}

// Policy returns the bounds the lease currently runs with.
func (m *MulticastJoinLease) Policy() GroupPolicy {
	return GroupPolicy{}
}

// FreezeState stops one group from admitting, renewing, settling or releasing
// joins while keeping its members and seats.
func (m *MulticastJoinLease) FreezeState(groupID string) (GroupView, error) {
	return GroupView{}, errNotImplemented
}

// ThawState lets a frozen group resume from the membership it held at freeze
// time.
func (m *MulticastJoinLease) ThawState(groupID string) (GroupView, error) {
	return GroupView{}, errNotImplemented
}

// Generation returns the generation the lease currently admits under.
func (m *MulticastJoinLease) Generation() uint64 {
	return 0
}

// Stats reports the counters of the lease.
func (m *MulticastJoinLease) Stats() LeaseStats {
	return LeaseStats{}
}

// Budget reports the shared seat budget of the current generation.
func (m *MulticastJoinLease) Budget() BudgetView {
	return BudgetView{}
}

// CompareBudget reports the group records compared by the latest join or
// settlement and the configured ceiling.
func (m *MulticastJoinLease) CompareBudget() (int, int) {
	return 0, 0
}

// Snapshot serializes groups, join leases, the shared budget and the counters
// into an opaque byte string.
func (m *MulticastJoinLease) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole lease with an opaque snapshot after validating all
// of it. A malformed payload leaves the lease untouched.
func (m *MulticastJoinLease) Restore(data []byte) error {
	return errNotImplemented
}

// GroupCount returns the number of multicast groups known to the lease.
func (m *MulticastJoinLease) GroupCount() int {
	return 0
}

// TicketCount returns the number of live join leases.
func (m *MulticastJoinLease) TicketCount() int {
	return 0
}

// validGroupPolicy reports whether the policy is usable.
func validGroupPolicy(policy GroupPolicy) bool {
	return policy.MaxGroups > 0 &&
		policy.MaxTickets > 0 &&
		policy.MaxPerGroup > 0 &&
		policy.MaxSeatsPerGroup > 0 &&
		policy.MaxSeatsPerTicket > 0 &&
		policy.MaxBudget > 0 &&
		policy.MaxDeadline > 0 &&
		policy.MaxCompare > 0
}
