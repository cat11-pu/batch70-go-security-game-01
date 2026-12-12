package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the audit replay window.
var (
	ErrInvalidPolicy   = errors.New("invalid replay policy")
	ErrInvalidArgument = errors.New("invalid replay argument")
	ErrStreamCap       = errors.New("audit stream capacity exhausted")
	ErrTicketCap       = errors.New("replay ticket capacity exhausted")
	ErrTicketExists    = errors.New("replay ticket already issued")
	ErrTicketMissing   = errors.New("replay ticket not found")
	ErrTicketSettled   = errors.New("replay ticket already settled")
	ErrStreamMissing   = errors.New("audit stream not found")
	ErrBudgetExhausted = errors.New("shared replay budget exhausted")
	ErrOverdraft       = errors.New("settlement exceeds the ticket size")
	ErrStaleGeneration = errors.New("replay ticket belongs to an older generation")
	ErrSeqBelowWindow  = errors.New("event sequence is below the replay window")
	ErrSeqAboveWindow  = errors.New("event sequence is above the replay window")
	ErrSeqReplayed     = errors.New("event sequence already present in the window")
	ErrFrozen          = errors.New("audit replay window is frozen")
	ErrNotFrozen       = errors.New("audit replay window is not frozen")
	ErrBadSnapshot     = errors.New("malformed audit replay snapshot")
)

// AuditPolicy bounds one audit replay window. MaxCompares is the number of
// same-stream sequence segments one settlement may inspect.
type AuditPolicy struct {
	MaxStreams   int
	WindowWidth  int
	MaxTickets   int
	MaxPerStream int
	ReplayBudget int
	MaxBatch     int
	MaxCompares  int
}

// StreamView is the externally visible state of one audit stream.
type StreamView struct {
	StreamID   string
	StartSeq   int
	EndSeq     int
	Tickets    int
	Settled    int
	Generation uint64
}

// ReplayTicketView is the externally visible state of one replay ticket.
type ReplayTicketView struct {
	TicketID   string
	StreamID   string
	Seq        int
	Size       int
	Consumed   int
	Deadline   int
	Generation uint64
	Settled    bool
}

// ReplaySettleView reports one settlement against a replay ticket.
type ReplaySettleView struct {
	Ticket    ReplayTicketView
	Consumed  int
	Remaining int
	Compared  int
}

// ReplayExpireView reports the streams and tickets released by one expiry
// pass.
type ReplayExpireView struct {
	Now        int
	Streams    int
	Tickets    int
	Released   int
	Generation uint64
}

// ReplayRotateView reports the new generation after a rotation.
type ReplayRotateView struct {
	Now        int
	Generation uint64
	Released   int
	Budget     int
}

// ReplayFreezeView reports the frozen state of the window.
type ReplayFreezeView struct {
	Frozen     bool
	Reason     string
	Generation uint64
	Tickets    int
}

// ReplayBudgetView reports the shared replay budget of the current generation.
type ReplayBudgetView struct {
	Generation uint64
	Limit      int
	Used       int
	Remaining  int
	Streams    int
	Tickets    int
}

// ReplayUsageView reports the budget consumption of one audit stream.
type ReplayUsageView struct {
	StreamID   string
	Tickets    int
	Consumed   int
	Remaining  int
	Generation uint64
}

// ReplayWindowView reports the aggregate state of the replay window.
type ReplayWindowView struct {
	Generation uint64
	Streams    int
	Tickets    int
	Admitted   int
	Settled    int
	Frozen     bool
}

// ReplayStats counts the activity of one audit replay window.
type ReplayStats struct {
	Streams  int
	Tickets  int
	Admitted int64
	Settled  int64
	Expired  int64
	Rotated  int64
	Frozen   int64
	Thawed   int64
	Replayed int64
	Rejected int64
	Compares int64
}

// streamEntry keeps one audit stream and the sequences already replayed.
type streamEntry struct {
	view  StreamView
	seqs  map[int]string
	spans int
}

// ticketEntry keeps one replay ticket and its running settlement.
type ticketEntry struct {
	view ReplayTicketView
}

// AuditReplayWindow replays audit events through a per-stream sequence window
// and settles their payload against one shared replay budget.
type AuditReplayWindow struct {
	policy AuditPolicy

	mu         sync.Mutex
	generation uint64
	frozen     bool
	streams    map[string]*streamEntry
	tickets    map[string]*ticketEntry
	used       int
	stats      ReplayStats
}

// NewAuditReplayWindow builds an empty replay window with the given policy.
func NewAuditReplayWindow(policy AuditPolicy) *AuditReplayWindow {
	return &AuditReplayWindow{
		policy:  policy,
		streams: make(map[string]*streamEntry),
		tickets: make(map[string]*ticketEntry),
	}
}

// ApplyPolicy replaces the bounds of the window. A rejected replacement leaves
// the previous bounds in force.
func (w *AuditReplayWindow) ApplyPolicy(policy AuditPolicy) error {
	return errNotImplemented
}

// Policy returns the bounds the window was built with.
func (w *AuditReplayWindow) Policy() AuditPolicy {
	return AuditPolicy{}
}

// FreezeState stops replay, settlement and rotation. A frozen window keeps
// every stream window, ticket and used budget untouched.
func (w *AuditReplayWindow) FreezeState(reason string) (ReplayFreezeView, error) {
	return ReplayFreezeView{}, errNotImplemented
}

// ThawState resumes a frozen window from the state captured at freeze time.
func (w *AuditReplayWindow) ThawState(reason string) (ReplayFreezeView, error) {
	return ReplayFreezeView{}, errNotImplemented
}

// Generation returns the current generation of the window.
func (w *AuditReplayWindow) Generation() uint64 {
	return 0
}

// Frozen reports whether the window currently accepts replay.
func (w *AuditReplayWindow) Frozen() bool {
	return false
}

// Stats reports the counters of the window.
func (w *AuditReplayWindow) Stats() ReplayStats {
	return ReplayStats{}
}

// Budget reports the shared replay budget of the current generation.
func (w *AuditReplayWindow) Budget() ReplayBudgetView {
	return ReplayBudgetView{}
}

// Snapshot exports streams, tickets, generation, frozen state and budget as an
// opaque byte string. The encoding is not part of the API contract.
func (w *AuditReplayWindow) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole window with an opaque snapshot after validating
// the complete payload. A malformed payload leaves the window untouched.
func (w *AuditReplayWindow) Restore(data []byte) error {
	return errNotImplemented
}
