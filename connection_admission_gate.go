package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the connection admission gate.
var (
	ErrInvalidPolicy   = errors.New("invalid gate policy")
	ErrInvalidRequest  = errors.New("invalid admission request")
	ErrGateFrozen      = errors.New("gate is frozen")
	ErrLeaseMissing    = errors.New("connection lease not found")
	ErrLeasePhase      = errors.New("connection lease is not in the expected phase")
	ErrTicketMissing   = errors.New("admission ticket not found")
	ErrTicketPhase     = errors.New("admission ticket is not in the expected phase")
	ErrTicketExpired   = errors.New("admission ticket has expired")
	ErrLeaseExpired    = errors.New("connection lease has expired")
	ErrPeerQuota       = errors.New("peer lease ceiling exhausted")
	ErrLeaseQuota      = errors.New("gate lease capacity exhausted")
	ErrTicketQuota     = errors.New("gate ticket capacity exhausted")
	ErrStaleGeneration = errors.New("gate generation is stale")
	ErrBadSnapshot     = errors.New("malformed gate snapshot")
)

// Lease phases kept by the gate.
const (
	LeaseActive  = "active"
	LeaseSettled = "settled"
	LeaseExpired = "expired"
)

// Ticket phases kept by the gate.
const (
	TicketPending = "pending"
	TicketSettled = "settled"
	TicketExpired = "expired"
)

// Gate states kept by the gate.
const (
	GateReady  = "ready"
	GateFrozen = "frozen"
)

// GatePolicy bounds one connection admission gate. MaxLeases caps the live
// leases, MaxPerPeer the leases one peer may hold, MaxTickets the ticket
// records kept for settlement, LeaseTTL the lifetime of one lease and
// TicketTTL the lifetime of one admission ticket.
type GatePolicy struct {
	MaxLeases  int
	MaxPerPeer int
	MaxTickets int
	LeaseTTL   int64
	TicketTTL  int64
}

// AdmitRequest asks the gate to admit one connection key on behalf of a peer.
type AdmitRequest struct {
	ConnKey string
	Peer    string
}

// LeaseView is the externally visible state of one connection lease.
type LeaseView struct {
	LeaseID    string
	ConnKey    string
	Peer       string
	Phase      string
	Generation uint64
	ExpiresAt  int64
	Tickets    int
}

// TicketView is the externally visible state of one admission ticket.
type TicketView struct {
	TicketID   string
	LeaseID    string
	ConnKey    string
	Peer       string
	Phase      string
	Generation uint64
	ExpiresAt  int64
}

// GateStats counts the activity of one connection admission gate.
type GateStats struct {
	Leases      int
	Active      int
	Tickets     int
	Pending     int
	Admits      int64
	Settles     int64
	Expirations int64
	Rotations   int64
	Freezes     int64
	Thaws       int64
	Rejections  int64
	Stale       int64
	Compared    int64
}

// ConnectionAdmissionGate admits connections against leases, hands every
// admission a settlement ticket and shares one policy and generation across
// the lease table and the ticket table.
type ConnectionAdmissionGate struct {
	policy     GatePolicy
	mu         sync.Mutex
	state      string
	seq        uint64
	generation uint64
	leases     map[string]*leaseEntry
	tickets    map[string]*ticketEntry
	peers      map[string]int
	stats      GateStats
}

// leaseEntry is one connection lease and the state kept behind its view.
type leaseEntry struct {
	view LeaseView
}

// ticketEntry is one admission ticket and the state kept behind its view.
type ticketEntry struct {
	view TicketView
}

// NewConnectionAdmissionGate builds an empty ready gate with the given policy.
func NewConnectionAdmissionGate(policy GatePolicy) *ConnectionAdmissionGate {
	return &ConnectionAdmissionGate{
		policy:     policy,
		state:      GateReady,
		seq:        1,
		generation: 1,
		leases:     make(map[string]*leaseEntry),
		tickets:    make(map[string]*ticketEntry),
		peers:      make(map[string]int),
	}
}

// ApplyPolicy replaces the policy of the gate after validating it.
func (g *ConnectionAdmissionGate) ApplyPolicy(policy GatePolicy) error {
	return errNotImplemented
}

// Policy returns the policy the gate is bound to.
func (g *ConnectionAdmissionGate) Policy() GatePolicy {
	return GatePolicy{}
}

// Generation reports the current admission generation.
func (g *ConnectionAdmissionGate) Generation() uint64 {
	return 0
}

// Frozen reports whether the gate currently refuses new admissions.
func (g *ConnectionAdmissionGate) Frozen() bool {
	return false
}

// validGatePolicy reports whether every policy bound is usable.
func validGatePolicy(policy GatePolicy) bool {
	return policy.MaxLeases > 0 && policy.MaxPerPeer > 0 &&
		policy.MaxTickets > 0 && policy.LeaseTTL > 0 && policy.TicketTTL > 0
}
