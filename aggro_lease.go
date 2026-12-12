package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the aggro target lease.
var (
	ErrInvalidLeasePolicy = errors.New("invalid aggro lease policy")
	ErrInvalidArgument    = errors.New("invalid aggro lease argument")
	ErrMobCap             = errors.New("aggro mob capacity exhausted")
	ErrMobExists          = errors.New("aggro lease already admitted")
	ErrMobMissing         = errors.New("aggro lease not admitted")
	ErrMobExpired         = errors.New("aggro lease already expired")
	ErrMobFrozen          = errors.New("aggro lease is frozen")
	ErrTargetMismatch     = errors.New("aggro lease belongs to another target")
	ErrTicketCap          = errors.New("aggro ticket capacity exhausted")
	ErrTicketExists       = errors.New("aggro ticket already issued")
	ErrTicketMissing      = errors.New("aggro ticket not issued")
	ErrTicketSettled      = errors.New("aggro ticket already settled")
	ErrTicketVoided       = errors.New("aggro ticket already voided")
	ErrHateBudget         = errors.New("aggro hate budget exhausted")
	ErrDeadlineRange      = errors.New("aggro expiry outside the policy range")
	ErrFrozen             = errors.New("aggro lease window is frozen")
	ErrNotFrozen          = errors.New("aggro lease window is not frozen")
	ErrBadSnapshot        = errors.New("malformed aggro lease snapshot")
)

// Lease states kept by the aggro target lease.
const (
	MobActive  = "active"
	MobFrozen  = "frozen"
	MobExpired = "expired"
)

// Ticket states kept by the aggro target lease.
const (
	TicketIssued  = "issued"
	TicketSettled = "settled"
	TicketVoided  = "voided"
)

// LeasePolicy bounds one aggro target lease window. MaxCompare is the number
// of ticket entries one renewal reconciliation may inspect.
type LeasePolicy struct {
	MaxMobs          int
	MaxTicketsPerMob int
	LeaseTTL         int64
	MaxHate          int64
	MaxCompare       int
}

// MobView is the externally visible state of one mob and its target lease.
type MobView struct {
	MobID       string
	TargetID    string
	State       string
	Generation  uint64
	ExpiresAt   int64
	Remaining   int64
	Tickets     int
	Renewals    int
	SettledHate int64
}

// TicketView is the externally visible state of one hate ticket.
type TicketView struct {
	TicketID   string
	MobID      string
	TargetID   string
	Generation uint64
	Hate       int64
	State      string
	IssuedAt   int64
	SettledAt  int64
}

// SettleView is the outcome of one lease settlement.
type SettleView struct {
	MobID      string
	TargetID   string
	Generation uint64
	Hate       int64
	Released   bool
	Remaining  int64
	At         int64
}

// UsageView reports the hate held by one mob lease.
type UsageView struct {
	MobID      string
	TargetID   string
	State      string
	Generation uint64
	Hate       int64
	Tickets    int
	Remaining  int64
}

// BudgetView reports the shared hate budget of the lease window.
type BudgetView struct {
	Capacity   int64
	Used       int64
	Remaining  int64
	Generation uint64
	Tickets    int
}

// LeaseStats counts the activity of one aggro lease window.
type LeaseStats struct {
	Mobs        int
	Active      int
	Frozen      int
	Expired     int
	Tickets     int
	Issued      int
	Settled     int
	Voided      int
	Renewals    int
	Rejects     int
	Thawed      int
	Compared    int
	SettledHate int64
}

// mobEntry keeps one mob, its current target lease and its live tickets.
type mobEntry struct {
	view    MobView
	expired bool
	tickets map[string]bool
}

// ticketEntry keeps one hate ticket of a mob lease.
type ticketEntry struct {
	view TicketView
}

// AggroLease gives every mob at most one target lease, renews it on hate
// tickets and settles it against one shared hate budget.
type AggroLease struct {
	policy LeasePolicy

	mu          sync.Mutex
	generation  uint64
	frozen      bool
	mobs        map[string]*mobEntry
	tickets     map[string]*ticketEntry
	settlements map[string]SettleView
	used        int64
	stats       LeaseStats
}

// NewAggroLease builds an empty lease window with the given policy.
func NewAggroLease(policy LeasePolicy) *AggroLease {
	return &AggroLease{
		policy:      policy,
		mobs:        make(map[string]*mobEntry),
		tickets:     make(map[string]*ticketEntry),
		settlements: make(map[string]SettleView),
	}
}

// ApplyPolicy replaces the bounds of the lease window without discarding
// admitted mobs.
func (w *AggroLease) ApplyPolicy(policy LeasePolicy) error {
	return errNotImplemented
}

// Policy returns the bounds the lease window currently uses.
func (w *AggroLease) Policy() LeasePolicy {
	return LeasePolicy{}
}

// Admit grants the aggro lease of one mob to a single target. A mob keeps one
// target lease per generation and the initial hate is charged to the shared
// budget.
func (w *AggroLease) Admit(mobID, targetID string, hate, at int64) (MobView, error) {
	return MobView{}, errNotImplemented
}

// Renew extends the lease of one mob for its current target after a hit and
// charges the additional hate to the shared budget.
func (w *AggroLease) Renew(mobID, targetID string, hate, at int64) (MobView, error) {
	return MobView{}, errNotImplemented
}

// Transfer moves one active lease to a new target. The generation and the
// hate already held by the lease stay unchanged.
func (w *AggroLease) Transfer(mobID, targetID string, at int64) (MobView, error) {
	return MobView{}, errNotImplemented
}

// Settle releases one lease at or after its expiry, returns the remaining hate
// to the shared budget and clears the current target.
func (w *AggroLease) Settle(mobID string, at int64) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// IssueTicket issues one hate ticket against an active lease and charges its
// hate to the shared budget.
func (w *AggroLease) IssueTicket(mobID, ticketID string, hate, at int64) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// VoidTicket voids one issued hate ticket and returns its hate to the lease
// and the shared budget without recording a settlement.
func (w *AggroLease) VoidTicket(ticketID string, at int64) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// Expire reclaims every lease whose expiry is at or before the given instant
// and returns the reclaimed mob identifiers.
func (w *AggroLease) Expire(at int64) ([]string, error) {
	return nil, errNotImplemented
}

// Rotate advances the lease generation and drops every lease and ticket of the
// old generation.
func (w *AggroLease) Rotate(generation uint64) error {
	return errNotImplemented
}

// FreezeState locks the current target of one mob lease while keeping its
// generation, remaining hate and tickets intact.
func (w *AggroLease) FreezeState(mobID string) (MobView, error) {
	return MobView{}, errNotImplemented
}

// ThawState returns one frozen mob lease to active without changing its
// current target, generation or remaining hate.
func (w *AggroLease) ThawState(mobID string) (MobView, error) {
	return MobView{}, errNotImplemented
}

// Mob reports the public view of one mob lease.
func (w *AggroLease) Mob(mobID string) (MobView, bool) {
	return MobView{}, false
}

// Mobs lists every admitted mob lease in identifier order.
func (w *AggroLease) Mobs() []string {
	return nil
}

// Ticket reports the public view of one hate ticket.
func (w *AggroLease) Ticket(ticketID string) (TicketView, bool) {
	return TicketView{}, false
}

// Tickets lists the tickets charged to one mob lease in identifier order.
func (w *AggroLease) Tickets(mobID string) []string {
	return nil
}

// Settlement reports one recorded settlement of a mob lease.
func (w *AggroLease) Settlement(mobID string) (SettleView, bool) {
	return SettleView{}, false
}

// Settlements lists every recorded settlement in mob order.
func (w *AggroLease) Settlements() []string {
	return nil
}

// Generation returns the current lease generation.
func (w *AggroLease) Generation() uint64 {
	return 0
}

// Stats reports the counters of the lease window.
func (w *AggroLease) Stats() LeaseStats {
	return LeaseStats{}
}

// Budget reports the shared hate budget of the lease window.
func (w *AggroLease) Budget() BudgetView {
	return BudgetView{}
}

// Usage reports the hate held by one mob lease.
func (w *AggroLease) Usage(mobID string) (UsageView, error) {
	return UsageView{}, errNotImplemented
}

// Snapshot exports mobs, tickets, settlements, the shared budget and the
// counters as an opaque byte string.
func (w *AggroLease) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole lease window with a snapshot after validating all
// of it. A malformed payload leaves the window untouched.
func (w *AggroLease) Restore(data []byte) error {
	return errNotImplemented
}

// validLeasePolicy reports whether the policy is usable.
func validLeasePolicy(policy LeasePolicy) bool {
	return policy.MaxMobs > 0 &&
		policy.MaxTicketsPerMob > 0 &&
		policy.LeaseTTL > 0 &&
		policy.MaxHate > 0 &&
		policy.MaxCompare > 0
}
