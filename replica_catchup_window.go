// Package task provides a replica catchup window. A lagging replica enters the
// window at a log position, pulls batches until it reaches its target, and turns
// readable once the catchup settles against one shared catchup budget.
package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the replica catchup window.
var (
	ErrInvalidPolicy    = errors.New("invalid catchup policy")
	ErrInvalidArgument  = errors.New("invalid catchup argument")
	ErrReplicaCap       = errors.New("replica window capacity exhausted")
	ErrReplicaMissing   = errors.New("replica window not found")
	ErrTicketCap        = errors.New("catchup ticket capacity exhausted")
	ErrTicketExists     = errors.New("catchup ticket already issued")
	ErrTicketMissing    = errors.New("catchup ticket not found")
	ErrTicketSettled    = errors.New("catchup ticket already settled")
	ErrLagRange         = errors.New("catchup lag outside the policy window")
	ErrPositionRange    = errors.New("catchup position outside the ticket window")
	ErrNotCaughtUp      = errors.New("replica has not reached its target")
	ErrReserveExhausted = errors.New("catchup budget exhausted")
	ErrOverdraft        = errors.New("advance exceeds the remaining catchup")
	ErrStaleGeneration  = errors.New("catchup ticket belongs to an older generation")
	ErrFrozen           = errors.New("replica window is frozen")
	ErrNotFrozen        = errors.New("replica window is not frozen")
	ErrBadSnapshot      = errors.New("malformed catchup snapshot")
)

// CatchupPolicy bounds one replica catchup window. MaxReplicas caps the live
// replica windows, MaxWindows the open windows, MaxPerReplica the tickets one
// replica may hold, MaxLag the distance between an entry position and its
// target, BatchLimit the batches one ticket may carry, CatchupBudget the shared
// reserve and MaxCompares the records one advance may inspect.
type CatchupPolicy struct {
	MaxReplicas   int
	MaxWindows    int
	MaxPerReplica int
	MaxLag        int
	BatchLimit    int
	CatchupBudget int
	MaxCompares   int
}

// WindowView is the externally visible state of one replica window.
type WindowView struct {
	ReplicaID  string
	Position   int
	Target     int
	Generation uint64
	Tickets    int
	Batches    int
	CaughtUp   bool
	Frozen     bool
}

// CatchupTicket is the admission record of one catchup request.
type CatchupTicket struct {
	TicketID   string
	ReplicaID  string
	From       int
	To         int
	Batches    int
	Pulled     int
	Deadline   int
	Generation uint64
	Settled    bool
}

// AdvanceView reports one forward move of a catchup ticket.
type AdvanceView struct {
	TicketID   string
	ReplicaID  string
	Position   int
	Pulled     int
	Remaining  int
	Compared   int
	Generation uint64
}

// SettleReceipt reports one settled catchup ticket and the reserve it released.
type SettleReceipt struct {
	TicketID   string
	ReplicaID  string
	Position   int
	Released   int
	Readable   bool
	Compared   int
	Generation uint64
}

// ExpireView reports the windows and tickets released by one expiry pass.
type ExpireView struct {
	Now        int
	Windows    int
	Tickets    int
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

// FreezeView reports the frozen state of one replica window.
type FreezeView struct {
	ReplicaID  string
	Frozen     bool
	Generation uint64
	Tickets    int
}

// BudgetView reports the shared catchup budget of the current generation.
type BudgetView struct {
	Generation uint64
	Limit      int
	Reserved   int
	Used       int
	Remaining  int
	Windows    int
	Tickets    int
}

// WindowStats counts the activity of one catchup window.
type WindowStats struct {
	Replicas int
	Tickets  int
	Admitted int64
	Advanced int64
	Settled  int64
	Expired  int64
	Rotated  int64
	Frozen   int64
	Thawed   int64
	Rejected int64
	Compares int64
}

// windowEntry keeps one replica window and its live catchup tickets.
type windowEntry struct {
	view    WindowView
	tickets map[string]bool
}

// catchupEntry keeps one catchup ticket behind its public view.
type catchupEntry struct {
	view CatchupTicket
}

// stateEnvelope carries the serialized form of one catchup window. It stays
// unexported because the payload is opaque to callers.
type stateEnvelope struct {
	Version    uint64
	Policy     CatchupPolicy
	Windows    []WindowView
	Tickets    []CatchupTicket
	Generation uint64
	Reserved   int
	Stats      WindowStats
}

// ReplicaCatchupWindow admits lagging replicas into per-replica catchup
// windows and settles their positions against the generation they entered
// under.
type ReplicaCatchupWindow struct {
	policy CatchupPolicy

	mu         sync.Mutex
	generation uint64
	windows    map[string]*windowEntry
	tickets    map[string]*catchupEntry
	reserved   int
	stats      WindowStats
}

// NewReplicaCatchupWindow builds an empty catchup window with the supplied
// policy.
func NewReplicaCatchupWindow(policy CatchupPolicy) *ReplicaCatchupWindow {
	return &ReplicaCatchupWindow{
		policy:  policy,
		windows: make(map[string]*windowEntry),
		tickets: make(map[string]*catchupEntry),
	}
}

// ApplyPolicy replaces the bounds of the window. A rejected replacement leaves
// the previous bounds in force.
func (w *ReplicaCatchupWindow) ApplyPolicy(policy CatchupPolicy) error {
	return errNotImplemented
}

// Policy returns the bounds the window currently runs with.
func (w *ReplicaCatchupWindow) Policy() CatchupPolicy {
	return CatchupPolicy{}
}

// FreezeState stops one replica window from admitting, advancing or settling
// while keeping its position and reserve.
func (w *ReplicaCatchupWindow) FreezeState(replicaID string) (FreezeView, error) {
	return FreezeView{}, errNotImplemented
}

// ThawState lets a frozen replica window continue from the position it held at
// freeze time.
func (w *ReplicaCatchupWindow) ThawState(replicaID string) (FreezeView, error) {
	return FreezeView{}, errNotImplemented
}

// Stats reports the counters of the catchup window.
func (w *ReplicaCatchupWindow) Stats() WindowStats {
	return WindowStats{}
}

// Generation returns the generation the window currently admits under.
func (w *ReplicaCatchupWindow) Generation() uint64 {
	return 0
}

// Budget reports the shared catchup budget of the current generation.
func (w *ReplicaCatchupWindow) Budget() BudgetView {
	return BudgetView{}
}

// validCatchupPolicy reports whether every policy bound is usable.
func validCatchupPolicy(policy CatchupPolicy) bool {
	return policy.MaxReplicas > 0 && policy.MaxWindows > 0 &&
		policy.MaxPerReplica > 0 && policy.MaxLag > 0 &&
		policy.BatchLimit > 0 && policy.CatchupBudget > 0 &&
		policy.MaxCompares > 0
}
