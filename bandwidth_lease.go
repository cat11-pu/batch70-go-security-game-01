// Package task provides a bandwidth lease. Stream sessions take a share of one
// shared bandwidth budget, renew it with heartbeats, degrade to a floor when
// the lease expires, and keep the held share while frozen.
package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the bandwidth lease.
var (
	ErrInvalidPolicy   = errors.New("invalid bandwidth lease policy")
	ErrInvalidArgument = errors.New("invalid bandwidth lease argument")
	ErrStreamCap       = errors.New("stream session capacity exhausted")
	ErrStreamMissing   = errors.New("stream session not found")
	ErrStreamFrozen    = errors.New("stream session is frozen")
	ErrLeaseCap        = errors.New("bandwidth lease capacity exhausted")
	ErrLeaseMissing    = errors.New("bandwidth lease not found")
	ErrLeaseSettled    = errors.New("bandwidth lease already settled")
	ErrLeaseReleased   = errors.New("bandwidth lease already released")
	ErrShareExceeded   = errors.New("share exceeds the policy ceiling")
	ErrBudgetExhausted = errors.New("bandwidth budget exhausted")
	ErrStaleGeneration = errors.New("bandwidth lease belongs to an older generation")
	ErrGenerationOrder = errors.New("generation must advance")
	ErrDeadlineRange   = errors.New("lease deadline outside the policy window")
	ErrFrozen          = errors.New("stream session is already frozen")
	ErrNotFrozen       = errors.New("stream session is not frozen")
	ErrBadSnapshot     = errors.New("malformed bandwidth lease snapshot")
)

// Lease states kept by the bandwidth lease.
const (
	LeaseIssued   = "issued"
	LeaseSettled  = "settled"
	LeaseReleased = "released"
	LeaseExpired  = "expired"
)

// SharePolicy bounds one bandwidth lease.
type SharePolicy struct {
	MaxStreams   int
	MaxTickets   int
	MaxPerStream int
	MaxShare     int
	MaxBudget    int
	MaxDeadline  int
	FloorShare   int
	MaxCompare   int
}

// StreamView is the externally visible state of one stream session.
type StreamView struct {
	StreamID   string
	Generation uint64
	Share      int
	Floor      int
	Tickets    int
	Deadline   int
	Frozen     bool
	Degraded   bool
}

// LeaseView is the externally visible state of one bandwidth lease.
type LeaseView struct {
	TicketID   string
	StreamID   string
	Share      int
	Deadline   int
	Generation uint64
	State      string
}

// SettleView reports one settled bandwidth lease.
type SettleView struct {
	TicketID   string
	StreamID   string
	Share      int
	Returned   int
	Remaining  int
	Generation uint64
}

// ExpireView reports the leases degraded by one expiry pass.
type ExpireView struct {
	Now        int
	Tickets    int
	Streams    int
	Degraded   int
	Released   int
	Generation uint64
}

// RotateView reports the new generation after a rotation.
type RotateView struct {
	Generation uint64
	Tickets    int
	Streams    int
	Released   int
}

// BudgetView reports the shared bandwidth budget of the current generation.
type BudgetView struct {
	Capacity   int
	Used       int
	Remaining  int
	Generation uint64
	Tickets    int
}

// LeaseStats counts the activity of one bandwidth lease.
type LeaseStats struct {
	Streams   int
	Tickets   int
	Admitted  int64
	Renewed   int64
	Settled   int64
	Released  int64
	Expired   int64
	Degraded  int64
	Rotations int64
	Frozen    int64
	Thawed    int64
	Rejected  int64
	Compares  int64
}

// streamEntry keeps one stream session and its live bandwidth leases.
type streamEntry struct {
	view    StreamView
	tickets map[string]struct{}
}

// leaseEntry keeps one bandwidth lease and its reserved share.
type leaseEntry struct {
	view LeaseView
}

// BandwidthLease lends shares of one bandwidth budget to stream sessions and
// settles every lease against the generation it was admitted under.
type BandwidthLease struct {
	policy SharePolicy

	mu         sync.Mutex
	generation uint64
	streams    map[string]*streamEntry
	tickets    map[string]*leaseEntry
	used       int
	compares   int
	stats      LeaseStats
}

// NewBandwidthLease builds an empty bandwidth lease with the given policy.
func NewBandwidthLease(policy SharePolicy) *BandwidthLease {
	return &BandwidthLease{
		policy:  policy,
		streams: make(map[string]*streamEntry),
		tickets: make(map[string]*leaseEntry),
	}
}

// ApplyPolicy replaces the bounds of the lease. A rejected replacement leaves
// the previous bounds in force.
func (b *BandwidthLease) ApplyPolicy(policy SharePolicy) error {
	return errNotImplemented
}

// Policy returns the bounds the lease currently runs with.
func (b *BandwidthLease) Policy() SharePolicy {
	return SharePolicy{}
}

// FreezeState holds the current share of one stream session and stops further
// admission, renewal, settlement and release on it.
func (b *BandwidthLease) FreezeState(streamID string) (StreamView, error) {
	return StreamView{}, errNotImplemented
}

// ThawState resumes a frozen stream session at the share it held at freeze
// time.
func (b *BandwidthLease) ThawState(streamID string) (StreamView, error) {
	return StreamView{}, errNotImplemented
}

// Generation returns the generation the lease currently admits under.
func (b *BandwidthLease) Generation() uint64 {
	return 0
}

// Stats reports the counters of the lease.
func (b *BandwidthLease) Stats() LeaseStats {
	return LeaseStats{}
}

// Budget reports the shared bandwidth budget of the current generation.
func (b *BandwidthLease) Budget() BudgetView {
	return BudgetView{}
}

// CompareBudget reports the lease records compared by the latest heartbeat or
// settlement and the configured ceiling.
func (b *BandwidthLease) CompareBudget() (int, int) {
	return 0, 0
}

// Snapshot serializes streams, leases, the shared budget and the counters into
// an opaque byte string.
func (b *BandwidthLease) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole lease with an opaque snapshot after validating all
// of it. A malformed payload leaves the lease untouched.
func (b *BandwidthLease) Restore(data []byte) error {
	return errNotImplemented
}

// StreamCount returns the number of stream sessions known to the lease.
func (b *BandwidthLease) StreamCount() int {
	return 0
}

// TicketCount returns the number of live bandwidth leases.
func (b *BandwidthLease) TicketCount() int {
	return 0
}

// validSharePolicy reports whether the policy is usable.
func validSharePolicy(policy SharePolicy) bool {
	return policy.MaxStreams > 0 &&
		policy.MaxTickets > 0 &&
		policy.MaxPerStream > 0 &&
		policy.MaxShare > 0 &&
		policy.MaxBudget > 0 &&
		policy.MaxDeadline > 0 &&
		policy.FloorShare > 0 &&
		policy.FloorShare <= policy.MaxShare &&
		policy.MaxCompare > 0
}
