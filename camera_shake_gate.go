package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the camera shake gate.
var (
	ErrInvalidPolicy   = errors.New("invalid shake policy")
	ErrInvalidArgument = errors.New("invalid shake argument")
	ErrSourceCap       = errors.New("shake source capacity exhausted")
	ErrSourceExists    = errors.New("shake source already admitted")
	ErrSourceMissing   = errors.New("shake source not found")
	ErrTicketCap       = errors.New("shake ticket capacity exhausted")
	ErrTicketExists    = errors.New("shake ticket already issued")
	ErrTicketMissing   = errors.New("shake ticket not found")
	ErrTicketSettled   = errors.New("shake ticket already settled")
	ErrBudgetExhausted = errors.New("shake strength budget exhausted")
	ErrOverdraft       = errors.New("settlement exceeds the ticket strength")
	ErrStaleGeneration = errors.New("shake ticket belongs to an older generation")
	ErrPriorityRange   = errors.New("shake priority outside the policy range")
	ErrDeadlineRange   = errors.New("shake deadline outside the policy window")
	ErrFrozen          = errors.New("shake gate is frozen")
	ErrNotFrozen       = errors.New("shake gate is not frozen")
	ErrBadSnapshot     = errors.New("malformed shake gate snapshot")
)

// ShakePolicy bounds one camera shake gate.
type ShakePolicy struct {
	MaxSources     int
	MaxTickets     int
	MaxPerSource   int
	StrengthBudget int
	MaxPriority    int
	MaxDeadline    int
	MaxCompares    int
}

// SourceView is the externally visible state of one shake source.
type SourceView struct {
	SourceID   string
	Priority   int
	Gain       int
	Tickets    int
	Settled    int
	Generation uint64
}

// TicketView is the externally visible state of one shake ticket.
type TicketView struct {
	TicketID   string
	SourceID   string
	Strength   int
	Consumed   int
	Deadline   int
	Generation uint64
	Settled    bool
}

// SettleView reports one settlement against a ticket or a whole source.
type SettleView struct {
	Ticket    TicketView
	Consumed  int
	Remaining int
	Compared  int
}

// ExpireView reports the tickets and sources released by one expiry pass.
type ExpireView struct {
	Now        int
	Tickets    int
	Sources    int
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

// FreezeView reports the frozen state of the gate.
type FreezeView struct {
	Frozen     bool
	Reason     string
	Generation uint64
	Tickets    int
}

// SampleView is the aggregated shake output of one frame.
type SampleView struct {
	Frame      int
	Amplitude  int
	Sources    int
	Tickets    int
	Generation uint64
	Compared   int
}

// BudgetView reports the shared strength budget of the current generation.
type BudgetView struct {
	Generation uint64
	Limit      int
	Used       int
	Remaining  int
	Sources    int
	Tickets    int
}

// ShakeStats counts the activity of one gate.
type ShakeStats struct {
	Sources   int
	Tickets   int
	Admitted  int64
	Settled   int64
	Expired   int64
	Rotations int64
	Frozen    int64
	Thawed    int64
	Rejected  int64
	Compares  int64
}

// sourceEntry keeps one shake source and its live tickets.
type sourceEntry struct {
	view    SourceView
	tickets map[string]bool
}

// ticketEntry keeps one shake ticket and its remaining strength.
type ticketEntry struct {
	view TicketView
}

// CameraShakeGate admits shake sources and settles their strength against one
// shared budget.
type CameraShakeGate struct {
	policy ShakePolicy

	mu         sync.Mutex
	generation uint64
	frozen     bool
	sources    map[string]*sourceEntry
	tickets    map[string]*ticketEntry
	used       int
	stats      ShakeStats
}

// NewCameraShakeGate builds an empty gate with the given policy.
func NewCameraShakeGate(policy ShakePolicy) *CameraShakeGate {
	return &CameraShakeGate{
		policy:  policy,
		sources: make(map[string]*sourceEntry),
		tickets: make(map[string]*ticketEntry),
	}
}

// ApplyPolicy replaces the bounds of the gate. A rejected replacement leaves
// the previous bounds in force.
func (g *CameraShakeGate) ApplyPolicy(policy ShakePolicy) error {
	return errNotImplemented
}

// Policy returns the bounds the gate was built with.
func (g *CameraShakeGate) Policy() ShakePolicy {
	return ShakePolicy{}
}

// FreezeState stops admission, settlement and rotation. A frozen gate keeps
// every ticket and the used budget untouched.
func (g *CameraShakeGate) FreezeState(reason string) (FreezeView, error) {
	return FreezeView{}, errNotImplemented
}

// ThawState resumes a frozen gate from the state captured at freeze time.
func (g *CameraShakeGate) ThawState(reason string) (FreezeView, error) {
	return FreezeView{}, errNotImplemented
}

// TicketInfo returns the public view of one ticket.
func (g *CameraShakeGate) TicketInfo(ticketID string) (TicketView, bool) {
	return TicketView{}, false
}

// ListTickets returns every ticket of one source in issue order.
func (g *CameraShakeGate) ListTickets(sourceID string) []TicketView {
	return nil
}

// LiveTickets returns every unsettled ticket in issue order.
func (g *CameraShakeGate) LiveTickets() []TicketView {
	return nil
}
