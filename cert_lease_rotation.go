package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the certificate lease window.
var (
	ErrInvalidArgument      = errors.New("invalid argument")
	ErrLeaseExists          = errors.New("lease already issued")
	ErrLeaseUnknown         = errors.New("lease not found")
	ErrLeaseExpired         = errors.New("lease expired")
	ErrLeaseRevoked         = errors.New("lease revoked")
	ErrLeaseCap             = errors.New("lease capacity exhausted")
	ErrLeaseState           = errors.New("lease state does not allow the operation")
	ErrFingerprintMismatch  = errors.New("fingerprint does not match the lease")
	ErrFingerprintWithdrawn = errors.New("fingerprint already withdrawn")
	ErrWindowExists         = errors.New("a rotation window is already active for this lease")
	ErrWindowUnknown        = errors.New("rotation window not found")
	ErrWindowSettled        = errors.New("rotation window already settled")
	ErrWindowExpired        = errors.New("rotation window expired")
	ErrWindowCap            = errors.New("rotation window capacity exhausted")
	ErrOverlapInvalid       = errors.New("rotation overlap is out of bounds")
	ErrTicketUnknown        = errors.New("admission ticket not found")
	ErrTicketRedeemed       = errors.New("admission ticket already redeemed")
	ErrTicketVoid           = errors.New("admission ticket void")
	ErrBudgetExhausted      = errors.New("ticket budget exhausted")
	ErrBadState             = errors.New("malformed state")
)

// Lease, rotation window and admission ticket states.
const (
	LeaseActive   = "active"
	LeaseRotating = "rotating"
	LeaseExpired  = "expired"
	LeaseRevoked  = "revoked"

	WindowActive  = "active"
	WindowSettled = "settled"
	WindowExpired = "expired"

	TicketIssued   = "issued"
	TicketRedeemed = "redeemed"
	TicketVoid     = "void"
)

// LeasePolicy bounds one certificate lease window. MaxLeases is the number of
// live leases, MaxActiveWindows the number of simultaneous rotation windows,
// MaxOverlap the longest allowed candidate window, MaxComparePerAdmit the
// fingerprints one admission may inspect, and TicketBudget the admission
// tickets one lease may redeem.
type LeasePolicy struct {
	MaxLeases          int
	MaxActiveWindows   int
	MaxOverlap         int
	MaxComparePerAdmit int
	TicketBudget       int
}

// LeaseView is the externally visible state of one certificate lease.
type LeaseView struct {
	LeaseID    string
	Subject    string
	Generation int
	Primary    string
	Candidate  string
	State      string
	ExpiresAt  int
}

// WindowView is the externally visible state of one rotation window.
type WindowView struct {
	WindowID       string
	LeaseID        string
	Candidate      string
	FromGeneration int
	ToGeneration   int
	State          string
	Remaining      int
}

// TicketView is the externally visible state of one admission ticket.
type TicketView struct {
	TicketID    string
	LeaseID     string
	Fingerprint string
	Generation  int
	State       string
}

// Settlement is the outcome of redeeming one admission ticket.
type Settlement struct {
	TicketID        string
	LeaseID         string
	Fingerprint     string
	Generation      int
	Admitted        bool
	RemainingBudget int
}

// BudgetView reports the admission budget left on one lease.
type BudgetView struct {
	LeaseID   string
	Remaining int
}

// leaseEntry keeps one lease with its remaining admission budget.
type leaseEntry struct {
	view   LeaseView
	budget int
}

// CertLeaseWindow issues certificate leases, stages a candidate fingerprint in
// a rotation window, settles the window into the next generation and accounts
// one-shot admission tickets against the lease budget.
type CertLeaseWindow struct {
	policy  LeasePolicy
	mu      sync.Mutex
	seq     uint64
	leases  map[string]*leaseEntry
	windows map[string]*WindowView
	tickets map[string]*TicketView
	order   []string
}

// NewCertLeaseWindow builds an empty lease window with the given bounds.
func NewCertLeaseWindow(policy LeasePolicy) *CertLeaseWindow {
	return &CertLeaseWindow{
		policy:  policy,
		leases:  make(map[string]*leaseEntry),
		windows: make(map[string]*WindowView),
		tickets: make(map[string]*TicketView),
	}
}

// ApplyPolicy replaces the bounds of the lease window. Every bound must be
// positive; a rejected update leaves the previous bounds in place.
func (w *CertLeaseWindow) ApplyPolicy(policy LeasePolicy) error {
	return errNotImplemented
}

// Policy returns the bounds the lease window was built with.
func (w *CertLeaseWindow) Policy() LeasePolicy {
	return LeasePolicy{}
}

// IssueLease admits one subject certificate as generation one of a new lease.
func (w *CertLeaseWindow) IssueLease(subject, fingerprint string, ttl int) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// LeaseOf returns the public view of one lease.
func (w *CertLeaseWindow) LeaseOf(leaseID string) (LeaseView, bool) {
	return LeaseView{}, false
}

// Leases lists every live lease in issue order.
func (w *CertLeaseWindow) Leases() []LeaseView {
	return nil
}

// LeaseCount reports how many leases are live.
func (w *CertLeaseWindow) LeaseCount() int {
	return 0
}
