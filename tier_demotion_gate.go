package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the tier demotion gate.
var (
	ErrInvalidPolicy   = errors.New("invalid demotion policy")
	ErrInvalidArgument = errors.New("invalid demotion argument")
	ErrFrozen          = errors.New("demotion gate is frozen")
	ErrNotFrozen       = errors.New("demotion gate is not frozen")
	ErrKeyCap          = errors.New("demotion key capacity exhausted")
	ErrKeyMissing      = errors.New("demotion key not found")
	ErrKeyCold         = errors.New("demotion key already lives in the cold tier")
	ErrKeyNotCold      = errors.New("demotion key does not live in the cold tier")
	ErrTicketCap       = errors.New("demotion ticket capacity exhausted")
	ErrTicketExists    = errors.New("demotion ticket already issued for the key")
	ErrTicketMissing   = errors.New("demotion ticket not found")
	ErrTicketSettled   = errors.New("demotion ticket already settled")
	ErrTicketExpired   = errors.New("demotion ticket already expired")
	ErrTicketReleased  = errors.New("demotion ticket already released")
	ErrHotCapacity     = errors.New("hot tier capacity exhausted")
	ErrColdWindow      = errors.New("key was accessed inside the cold window")
	ErrKeyAccessed     = errors.New("key was accessed while the demotion ticket was pending")
	ErrStaleGeneration = errors.New("demotion ticket belongs to an older generation")
	ErrBadSnapshot     = errors.New("malformed demotion gate snapshot")
)

// Key states kept by the demotion gate.
const (
	KeyHot      = "hot"
	KeyDemoting = "demoting"
	KeyCold     = "cold"
)

// Ticket states kept by the demotion gate.
const (
	TicketPending  = "pending"
	TicketSettled  = "settled"
	TicketRecalled = "recalled"
	TicketExpired  = "expired"
	TicketReleased = "released"
)

// DemotionPolicy bounds one demotion gate. MaxKeys caps the tracked keys,
// MaxTickets the outstanding demotion tickets, MaxPerKey the tickets one key
// may carry, HotCapacity the bytes the hot tier may hold, ColdWindow the idle
// interval a key needs before demotion and TicketLife the lifetime of one
// demotion ticket.
type DemotionPolicy struct {
	MaxKeys     int
	MaxTickets  int
	MaxPerKey   int
	HotCapacity int64
	ColdWindow  int64
	TicketLife  int64
	MaxCompares int
}

// KeyView is the externally visible state of one tracked key.
type KeyView struct {
	Key        string
	State      string
	Generation uint64
	HotBytes   int64
	ColdBytes  int64
	Pending    int
	LastAccess int64
	Tickets    int
	Demotions  int
}

// DemotionTicketView is the externally visible state of one demotion request.
type DemotionTicketView struct {
	TicketID   string
	Key        string
	State      string
	Generation uint64
	Bytes      int64
	AdmittedAt int64
	ExpiresAt  int64
	SettledAt  int64
}

// DemotionView reports one completed demotion.
type DemotionView struct {
	TicketID   string
	Key        string
	State      string
	ColdBytes  int64
	HotBytes   int64
	Remaining  int64
	Generation uint64
	At         int64
	Compared   int
}

// DemotionExpireView reports the tickets dropped by one expiry pass.
type DemotionExpireView struct {
	At         int64
	Tickets    int
	Keys       int
	Returned   int64
	Generation uint64
}

// DemotionRotateView reports the new generation after a rotation.
type DemotionRotateView struct {
	At         int64
	Generation uint64
	Tickets    int
	Keys       int
}

// DemotionFreezeView reports the frozen state of the demotion gate.
type DemotionFreezeView struct {
	Frozen       bool
	Reason       string
	Generation   uint64
	Tickets      int
	PendingBytes int64
}

// DemotionBudgetView reports the hot and cold byte accounting of the current
// generation.
type DemotionBudgetView struct {
	Generation uint64
	Capacity   int64
	HotBytes   int64
	ColdBytes  int64
	Reserved   int64
	Remaining  int64
	Keys       int
	Tickets    int
}

// DemotionStats counts the activity of one demotion gate.
type DemotionStats struct {
	Keys       int
	Hot        int
	Cold       int
	Tickets    int
	Touched    int64
	Admitted   int64
	Settled    int64
	Expired    int64
	Recalled   int64
	Released   int64
	Rotations  int64
	Freezes    int64
	Thaws      int64
	Rejections int64
	Compared   int64
}

// DemotionRequest is one demotion request submitted for a key.
type DemotionRequest struct {
	Key      string
	TicketID string
	Bytes    int64
}

// demotionKeyEntry keeps one tracked key and the tickets charged to it.
type demotionKeyEntry struct {
	view    KeyView
	tickets map[string]struct{}
}

// demotionTicketEntry keeps one demotion ticket.
type demotionTicketEntry struct {
	view DemotionTicketView
}

// TierDemotionGate couples a key access-interval window table with a demotion
// ticket table. Both sides share one hot tier capacity and one generation.
type TierDemotionGate struct {
	policy DemotionPolicy

	mu           sync.Mutex
	generation   uint64
	frozen       bool
	frozenReason string
	keys         map[string]*demotionKeyEntry
	tickets      map[string]*demotionTicketEntry
	hot          int64
	cold         int64
	reserved     int64
	stats        DemotionStats
}

// NewTierDemotionGate builds an empty demotion gate with the given policy.
func NewTierDemotionGate(policy DemotionPolicy) *TierDemotionGate {
	return &TierDemotionGate{
		policy:  policy,
		keys:    make(map[string]*demotionKeyEntry),
		tickets: make(map[string]*demotionTicketEntry),
	}
}

// ApplyPolicy replaces the bounds of the demotion gate. A rejected replacement
// leaves the previous bounds in force.
func (g *TierDemotionGate) ApplyPolicy(policy DemotionPolicy) error {
	return errNotImplemented
}

// Policy returns the bounds the demotion gate currently uses.
func (g *TierDemotionGate) Policy() DemotionPolicy {
	return DemotionPolicy{}
}

// Generation returns the current generation of the demotion gate.
func (g *TierDemotionGate) Generation() uint64 {
	return 0
}

// Frozen reports whether the demotion gate currently refuses demotion work.
func (g *TierDemotionGate) Frozen() bool {
	return false
}

// FreezeState stops admission, settlement and rotation. A frozen gate keeps
// every ticket and the reserved hot bytes untouched.
func (g *TierDemotionGate) FreezeState(reason string) (DemotionFreezeView, error) {
	return DemotionFreezeView{}, errNotImplemented
}

// ThawState resumes a frozen gate from the state captured at freeze time.
func (g *TierDemotionGate) ThawState(reason string) (DemotionFreezeView, error) {
	return DemotionFreezeView{}, errNotImplemented
}

// Stats reports the counters of the demotion gate.
func (g *TierDemotionGate) Stats() DemotionStats {
	return DemotionStats{}
}

// Budget reports the hot and cold byte accounting of the current generation.
func (g *TierDemotionGate) Budget() DemotionBudgetView {
	return DemotionBudgetView{}
}

// HotBytes reports the bytes currently held by the hot tier, including the
// reservations of pending demotion tickets.
func (g *TierDemotionGate) HotBytes() int64 {
	return 0
}

// ColdBytes reports the bytes currently held by the cold tier.
func (g *TierDemotionGate) ColdBytes() int64 {
	return 0
}

// PendingTickets reports how many demotion tickets still wait for settlement.
func (g *TierDemotionGate) PendingTickets() int {
	return 0
}

// Snapshot exports keys, tickets, generation, frozen state and byte accounting
// as an opaque byte string. The encoding is not part of the API contract.
func (g *TierDemotionGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole gate with an opaque snapshot after validating the
// complete payload. A malformed payload leaves the gate untouched.
func (g *TierDemotionGate) Restore(data []byte) error {
	return errNotImplemented
}

// validDemotionPolicy reports whether every policy bound is usable.
func validDemotionPolicy(policy DemotionPolicy) bool {
	return policy.MaxKeys > 0 &&
		policy.MaxTickets > 0 &&
		policy.MaxPerKey > 0 &&
		policy.HotCapacity > 0 &&
		policy.ColdWindow > 0 &&
		policy.TicketLife > 0 &&
		policy.MaxCompares > 0
}
