// Package task provides an archive restore gate. A restore request enters the
// window of its archive, pulls parts in batches, turns readable once every part
// is back, and is charged to one shared restore budget.
package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the archive restore gate.
var (
	ErrInvalidPolicy    = errors.New("invalid restore policy")
	ErrInvalidArgument  = errors.New("invalid restore argument")
	ErrTaskCap          = errors.New("restore task capacity exhausted")
	ErrTaskMissing      = errors.New("restore task not found")
	ErrTicketCap        = errors.New("restore ticket capacity exhausted")
	ErrTicketExists     = errors.New("restore ticket already issued")
	ErrTicketMissing    = errors.New("restore ticket not found")
	ErrTicketSettled    = errors.New("restore ticket already settled")
	ErrTicketCancelled  = errors.New("restore ticket already cancelled")
	ErrPartsRange       = errors.New("restore parts outside the policy window")
	ErrDeadlineRange    = errors.New("restore deadline outside the policy window")
	ErrIncomplete       = errors.New("restore has not pulled every part")
	ErrReserveExhausted = errors.New("restore budget exhausted")
	ErrOverdraft        = errors.New("pull exceeds the remaining parts")
	ErrStaleGeneration  = errors.New("restore ticket belongs to an older generation")
	ErrFrozen           = errors.New("restore task is frozen")
	ErrNotFrozen        = errors.New("restore task is not frozen")
	ErrBadSnapshot      = errors.New("malformed restore snapshot")
)

// RestorePolicy bounds one archive restore gate. MaxTasks caps the live restore
// tasks, MaxTickets the ticket records, MaxPerTask the tickets one archive may
// hold, MaxParts the parts one ticket may carry, MaxBytes the bytes one ticket
// may move, RestoreBudget the shared reserve and MaxCompares the records one
// pull may inspect.
type RestorePolicy struct {
	MaxTasks      int
	MaxTickets    int
	MaxPerTask    int
	MaxParts      int
	MaxBytes      int
	RestoreBudget int
	MaxCompares   int
}

// TaskView is the externally visible state of one archive restore task.
type TaskView struct {
	ArchiveID  string
	Parts      int
	Pulled     int
	Bytes      int
	Generation uint64
	Tickets    int
	Frozen     bool
	Cancelled  bool
}

// RestoreTicket is the admission record of one restore request.
type RestoreTicket struct {
	TicketID   string
	ArchiveID  string
	Parts      int
	Pulled     int
	Deadline   int
	Generation uint64
	Settled    bool
	Cancelled  bool
}

// PullView reports one batch pulled from a restore ticket.
type PullView struct {
	TicketID   string
	ArchiveID  string
	Pulled     int
	Remaining  int
	Bytes      int
	Compared   int
	Generation uint64
}

// SettleReceipt reports one settled restore ticket and the reserve it released.
type SettleReceipt struct {
	TicketID   string
	ArchiveID  string
	Pulled     int
	Released   int
	Readable   bool
	Compared   int
	Generation uint64
}

// ExpireView reports the tasks and tickets cancelled by one expiry pass.
type ExpireView struct {
	Now        int
	Tasks      int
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

// FreezeView reports the frozen state of one restore task.
type FreezeView struct {
	ArchiveID  string
	Frozen     bool
	Generation uint64
	Tickets    int
}

// BudgetView reports the shared restore budget of the current generation.
type BudgetView struct {
	Generation uint64
	Limit      int
	Reserved   int
	Used       int
	Remaining  int
	Tasks      int
	Tickets    int
}

// GateStats counts the activity of one restore gate.
type GateStats struct {
	Tasks     int
	Tickets   int
	Admitted  int64
	Pulled    int64
	Settled   int64
	Cancelled int64
	Expired   int64
	Rotated   int64
	Frozen    int64
	Thawed    int64
	Rejected  int64
	Compares  int64
}

// taskEntry keeps one archive task and its live restore tickets.
type taskEntry struct {
	view    TaskView
	tickets map[string]bool
}

// restoreEntry keeps one restore ticket behind its public view.
type restoreEntry struct {
	view RestoreTicket
}

// stateEnvelope carries the serialized form of one restore gate. It stays
// unexported because the payload is opaque to callers.
type stateEnvelope struct {
	Version    uint64
	Policy     RestorePolicy
	Tasks      []TaskView
	Tickets    []RestoreTicket
	Generation uint64
	Reserved   int
	Stats      GateStats
}

// ArchiveRestoreGate admits archive restore requests into per-archive windows
// and settles their parts against the generation they entered under.
type ArchiveRestoreGate struct {
	policy RestorePolicy

	mu         sync.Mutex
	generation uint64
	tasks      map[string]*taskEntry
	tickets    map[string]*restoreEntry
	reserved   int
	stats      GateStats
}

// NewArchiveRestoreGate builds an empty restore gate with the supplied policy.
func NewArchiveRestoreGate(policy RestorePolicy) *ArchiveRestoreGate {
	return &ArchiveRestoreGate{
		policy:  policy,
		tasks:   make(map[string]*taskEntry),
		tickets: make(map[string]*restoreEntry),
	}
}

// ApplyPolicy replaces the bounds of the gate. A rejected replacement leaves
// the previous bounds in force.
func (g *ArchiveRestoreGate) ApplyPolicy(policy RestorePolicy) error {
	return errNotImplemented
}

// Policy returns the bounds the gate currently runs with.
func (g *ArchiveRestoreGate) Policy() RestorePolicy {
	return RestorePolicy{}
}

// FreezeState stops one archive task from admitting, pulling or settling while
// keeping its parts and reserve.
func (g *ArchiveRestoreGate) FreezeState(archiveID string) (FreezeView, error) {
	return FreezeView{}, errNotImplemented
}

// ThawState lets a frozen archive task continue from the parts it held at
// freeze time.
func (g *ArchiveRestoreGate) ThawState(archiveID string) (FreezeView, error) {
	return FreezeView{}, errNotImplemented
}

// Stats reports the counters of the restore gate.
func (g *ArchiveRestoreGate) Stats() GateStats {
	return GateStats{}
}

// Generation returns the generation the gate currently admits under.
func (g *ArchiveRestoreGate) Generation() uint64 {
	return 0
}

// Budget reports the shared restore budget of the current generation.
func (g *ArchiveRestoreGate) Budget() BudgetView {
	return BudgetView{}
}

// TaskCount returns the number of archive tasks known to the gate.
func (g *ArchiveRestoreGate) TaskCount() int {
	return 0
}

// TicketCount returns the number of live restore tickets.
func (g *ArchiveRestoreGate) TicketCount() int {
	return 0
}

// validRestorePolicy reports whether every policy bound is usable.
func validRestorePolicy(policy RestorePolicy) bool {
	return policy.MaxTasks > 0 && policy.MaxTickets > 0 &&
		policy.MaxPerTask > 0 && policy.MaxParts > 0 &&
		policy.MaxBytes > 0 && policy.RestoreBudget > 0 &&
		policy.MaxCompares > 0
}
