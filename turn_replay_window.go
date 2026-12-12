// Package task provides a per-stream turn replay window. Actions are admitted
// at their turn number, buffered while the turn stays inside the window and
// issued a replay ticket that keeps the slot and generation of the admission
// until it is settled, flushed or expired.
package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the turn replay window.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrWindowCap       = errors.New("replay window capacity exhausted")
	ErrWindowMissing   = errors.New("replay window not found")
	ErrWindowFrozen    = errors.New("replay window is frozen")
	ErrTicketMissing   = errors.New("replay ticket not found")
	ErrTicketSettled   = errors.New("replay ticket already settled")
	ErrTicketCap       = errors.New("pending replay ticket capacity exhausted")
	ErrTurnStale       = errors.New("turn number already admitted")
	ErrTurnSpan        = errors.New("turn number outside the replay span")
	ErrGenerationStale = errors.New("generation is not newer than the current one")
	ErrBadState        = errors.New("malformed replay window state")
)

// ReplayPolicy bounds one turn replay window.
type ReplayPolicy struct {
	WindowTurns   int
	MaxWindows    int
	MaxPending    int
	MaxTurnSpan   uint64
	CompareBudget int
}

// WindowView is the externally visible state of one replay window.
type WindowView struct {
	WindowID   string
	StreamID   string
	Cursor     uint64
	Generation uint64
	Pending    int
	Frozen     bool
}

// ReplayTicket is the admission record of one action at one turn number.
type ReplayTicket struct {
	TicketID   string
	WindowID   string
	StreamID   string
	Action     string
	Turn       uint64
	Slot       int
	Generation uint64
}

// SettleReceipt reports one settled replay ticket.
type SettleReceipt struct {
	TicketID   string
	WindowID   string
	Turn       uint64
	Slot       int
	Generation uint64
	Pending    int
}

// WindowReport reports one window-wide sweep.
type WindowReport struct {
	Generation uint64
	Windows    int
	Expired    int
	Flushed    int
	Pending    int
	Compares   int
}

// BudgetView reports the pending and compare counters of the latest admission.
type BudgetView struct {
	Pending      int
	PendingLimit int
	CompareUsed  int
	CompareLimit int
}

// ReplayStats counts the activity of one replay window.
type ReplayStats struct {
	Windows  int
	Pending  int
	Admitted int64
	Settled  int64
	Expired  int64
	Rotated  int64
	Frozen   int64
	Thawed   int64
	Rejected int64
	Compares int64
}

// windowEntry keeps one stream replay window and its pending ticket
// identifiers.
type windowEntry struct {
	view    WindowView
	tickets map[string]struct{}
}

// ticketEntry keeps one admitted replay ticket and its settlement state.
type ticketEntry struct {
	view    ReplayTicket
	settled bool
}

// stateEnvelope carries the serialized form of one replay window. It stays
// unexported because the payload is opaque to callers.
type stateEnvelope struct {
	Policy     ReplayPolicy
	Windows    []WindowView
	Tickets    []ReplayTicket
	Generation uint64
}

// TurnReplayWindow admits actions into per-stream turn windows, issues replay
// tickets and settles them against the generation they were admitted under.
type TurnReplayWindow struct {
	mu         sync.Mutex
	policy     ReplayPolicy
	windows    map[string]*windowEntry
	byStream   map[string]string
	tickets    map[string]*ticketEntry
	generation uint64
	stats      ReplayStats
}

// NewTurnReplayWindow builds an empty replay window with the supplied policy.
func NewTurnReplayWindow(policy ReplayPolicy) *TurnReplayWindow {
	return &TurnReplayWindow{
		policy:   policy,
		windows:  make(map[string]*windowEntry),
		byStream: make(map[string]string),
		tickets:  make(map[string]*ticketEntry),
	}
}

// ApplyPolicy replaces the bounds of the replay window. A rejected replacement
// leaves the previous bounds in force.
func (w *TurnReplayWindow) ApplyPolicy(policy ReplayPolicy) error {
	return errNotImplemented
}

// Policy returns the bounds the replay window currently runs with.
func (w *TurnReplayWindow) Policy() ReplayPolicy {
	return ReplayPolicy{}
}

// Admit admits one action at its turn number into the window of its stream and
// issues the matching replay ticket.
func (w *TurnReplayWindow) Admit(streamID, action string, turn uint64) (ReplayTicket, error) {
	return ReplayTicket{}, errNotImplemented
}

// Settle marks one admitted replay ticket as consumed by the replay loop.
func (w *TurnReplayWindow) Settle(ticketID string, turn uint64) (SettleReceipt, error) {
	return SettleReceipt{}, errNotImplemented
}

// Expire drops every pending ticket whose turn fell out of the configured
// window at the supplied cursor.
func (w *TurnReplayWindow) Expire(cursor uint64) (WindowReport, error) {
	return WindowReport{}, errNotImplemented
}

// Rotate advances the replay window to a newer generation and flushes the
// tickets of the previous one.
func (w *TurnReplayWindow) Rotate(generation uint64) (WindowReport, error) {
	return WindowReport{}, errNotImplemented
}

// FreezeState stops one stream window from admitting further actions.
func (w *TurnReplayWindow) FreezeState(windowID string) (WindowView, error) {
	return WindowView{}, errNotImplemented
}

// ThawState lets a frozen stream window admit actions again.
func (w *TurnReplayWindow) ThawState(windowID string) (WindowView, error) {
	return WindowView{}, errNotImplemented
}

// Replay returns the pending tickets of one stream at or after the supplied
// turn, ordered by turn number.
func (w *TurnReplayWindow) Replay(streamID string, from uint64) ([]ReplayTicket, error) {
	return nil, errNotImplemented
}

// Stats reports the counters of the replay window.
func (w *TurnReplayWindow) Stats() ReplayStats {
	return ReplayStats{}
}

// Generation returns the generation the replay window currently admits under.
func (w *TurnReplayWindow) Generation() uint64 {
	return 0
}

// CaptureState serializes the windows, tickets and counters into an opaque
// payload. The encoding is not part of the API contract.
func (w *TurnReplayWindow) CaptureState() ([]byte, error) {
	return nil, errNotImplemented
}

// RestoreState replaces the whole replay window with an opaque payload after
// validating it completely. A malformed payload leaves the window untouched.
func (w *TurnReplayWindow) RestoreState(payload []byte) error {
	return errNotImplemented
}

// WindowInfo returns the public view of one stream replay window.
func (w *TurnReplayWindow) WindowInfo(windowID string) (WindowView, bool) {
	return WindowView{}, false
}

// ListWindows returns every stream replay window ordered by window identifier.
func (w *TurnReplayWindow) ListWindows() []WindowView {
	return nil
}

// TicketInfo returns the public view of one replay ticket.
func (w *TurnReplayWindow) TicketInfo(ticketID string) (ReplayTicket, bool) {
	return ReplayTicket{}, false
}

// TicketsFor returns every ticket of one stream ordered by turn number.
func (w *TurnReplayWindow) TicketsFor(streamID string) ([]ReplayTicket, error) {
	return nil, errNotImplemented
}

// Pending returns the pending tickets of one window ordered by turn number.
func (w *TurnReplayWindow) Pending(windowID string) ([]ReplayTicket, error) {
	return nil, errNotImplemented
}

// Cursor returns the last contiguous turn admitted by one stream window.
func (w *TurnReplayWindow) Cursor(windowID string) (uint64, bool) {
	return 0, false
}

// Budget reports the pending and compare counters of the latest admission.
func (w *TurnReplayWindow) Budget() BudgetView {
	return BudgetView{}
}

// CompareCount returns the number of ticket records compared so far.
func (w *TurnReplayWindow) CompareCount() int64 {
	return 0
}
