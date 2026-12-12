package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the health probe window.
var (
	ErrInvalidPolicy   = errors.New("invalid probe policy")
	ErrInvalidArgument = errors.New("invalid probe argument")
	ErrTargetCap       = errors.New("probe target capacity exhausted")
	ErrTargetMissing   = errors.New("probe target not found")
	ErrTicketCap       = errors.New("judgement ticket capacity exhausted")
	ErrTicketExists    = errors.New("judgement ticket already open")
	ErrTicketMissing   = errors.New("judgement ticket not found")
	ErrTicketSettled   = errors.New("judgement ticket already settled")
	ErrBudgetExhausted = errors.New("probe budget exhausted")
	ErrOverdraft       = errors.New("settlement exceeds the judgement window")
	ErrStaleGeneration = errors.New("judgement ticket belongs to an older generation")
	ErrStreakRange     = errors.New("judgement window outside the policy range")
	ErrHoldRange       = errors.New("probe deadline outside the policy window")
	ErrFrozen          = errors.New("health probe window is frozen")
	ErrNotFrozen       = errors.New("health probe window is not frozen")
	ErrBadSnapshot     = errors.New("malformed health probe snapshot")
)

// ProbePolicy bounds one health probe window. MaxStreak is the longest
// judgement window in probes, MaxHold the furthest probe deadline and
// MaxCompares the number of target records one settlement may inspect.
type ProbePolicy struct {
	MaxTargets   int
	MaxTickets   int
	MaxPerTarget int
	ProbeBudget  int
	MaxStreak    int
	MaxHold      int
	MaxCompares  int
}

// TargetView is the externally visible state of one probe target.
type TargetView struct {
	TargetID   string
	Healthy    bool
	Streak     int
	Tickets    int
	Settled    int
	Generation uint64
}

// TicketView is the externally visible state of one judgement ticket.
type TicketView struct {
	TicketID   string
	TargetID   string
	Required   int
	Observed   int
	Failed     int
	Deadline   int
	Generation uint64
	Healthy    bool
	Settled    bool
}

// SettleView reports one settlement against a judgement ticket.
type SettleView struct {
	Ticket    TicketView
	Passed    int
	Failed    int
	Streak    int
	Remaining int
	Compared  int
}

// ExpireView reports the tickets and targets released by one expiry pass.
type ExpireView struct {
	Now        int
	Tickets    int
	Targets    int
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

// FreezeView reports the frozen state of the window.
type FreezeView struct {
	Frozen     bool
	Reason     string
	Generation uint64
	Tickets    int
}

// BudgetView reports the shared probe budget of the current generation.
type BudgetView struct {
	Generation uint64
	Limit      int
	Used       int
	Remaining  int
	Targets    int
	Tickets    int
}

// UsageView reports the probe consumption of one target.
type UsageView struct {
	TargetID   string
	Streak     int
	Tickets    int
	Observed   int
	Required   int
	Generation uint64
}

// WindowView reports the aggregate state of the current judgement window.
type WindowView struct {
	Generation uint64
	Targets    int
	Tickets    int
	Healthy    int
	Unhealthy  int
	Frozen     bool
}

// ProbeStats counts the activity of one health probe window.
type ProbeStats struct {
	Targets  int
	Tickets  int
	Admitted int64
	Settled  int64
	Expired  int64
	Rotated  int64
	Frozen   int64
	Thawed   int64
	Promoted int64
	Rejected int64
	Compared int64
}

// targetEntry keeps one probe target and its live judgement tickets.
type targetEntry struct {
	view    TargetView
	tickets map[string]bool
}

// ticketEntry keeps one judgement ticket and its probe progress.
type ticketEntry struct {
	view TicketView
}

// HealthProbeWindow opens one judgement window per target and settles the
// consecutive probe results against one shared probe budget.
type HealthProbeWindow struct {
	policy ProbePolicy

	mu         sync.Mutex
	generation uint64
	frozen     bool
	targets    map[string]*targetEntry
	tickets    map[string]*ticketEntry
	used       int
	stats      ProbeStats
}

// NewHealthProbeWindow builds an empty window with the given policy.
func NewHealthProbeWindow(policy ProbePolicy) *HealthProbeWindow {
	return &HealthProbeWindow{
		policy:  policy,
		targets: make(map[string]*targetEntry),
		tickets: make(map[string]*ticketEntry),
	}
}

// ApplyPolicy replaces the bounds of the window. A rejected replacement leaves
// the previous bounds in force.
func (w *HealthProbeWindow) ApplyPolicy(policy ProbePolicy) error {
	return errNotImplemented
}

// Policy returns the bounds the window was built with.
func (w *HealthProbeWindow) Policy() ProbePolicy {
	return ProbePolicy{}
}

// FreezeState stops admission, settlement and rotation. A frozen window keeps
// every ticket, the current verdict and the used probe budget untouched.
func (w *HealthProbeWindow) FreezeState(reason string) (FreezeView, error) {
	return FreezeView{}, errNotImplemented
}

// ThawState resumes a frozen window from the state captured at freeze time.
func (w *HealthProbeWindow) ThawState(reason string) (FreezeView, error) {
	return FreezeView{}, errNotImplemented
}

// Generation returns the current generation of the window.
func (w *HealthProbeWindow) Generation() uint64 {
	return 0
}

// Frozen reports whether the window currently accepts changes.
func (w *HealthProbeWindow) Frozen() bool {
	return false
}

// Stats reports the counters of the window.
func (w *HealthProbeWindow) Stats() ProbeStats {
	return ProbeStats{}
}

// Budget reports the shared probe budget of the current generation.
func (w *HealthProbeWindow) Budget() BudgetView {
	return BudgetView{}
}

// Snapshot exports targets, tickets, generation, frozen state and budget as an
// opaque byte string. The encoding is not part of the API contract.
func (w *HealthProbeWindow) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole window with an opaque snapshot after validating
// the complete payload. A malformed payload leaves the window untouched.
func (w *HealthProbeWindow) Restore(data []byte) error {
	return errNotImplemented
}
