package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the codec switch gate.
var (
	ErrInvalidGatePolicy = errors.New("invalid codec gate policy")
	ErrInvalidArgument   = errors.New("invalid codec gate argument")
	ErrStreamCap         = errors.New("codec stream capacity exhausted")
	ErrStreamExists      = errors.New("codec stream already gated")
	ErrStreamMissing     = errors.New("codec stream not gated")
	ErrStreamFrozen      = errors.New("codec stream is frozen")
	ErrStreamExpired     = errors.New("codec stream already expired")
	ErrNotFrozen         = errors.New("codec stream is not frozen")
	ErrTicketCap         = errors.New("codec buffer ticket capacity exhausted")
	ErrTicketExists      = errors.New("codec buffer ticket already issued")
	ErrTicketMissing     = errors.New("codec buffer ticket not issued")
	ErrTicketSettled     = errors.New("codec buffer ticket already settled")
	ErrTicketVoided      = errors.New("codec buffer ticket already voided")
	ErrFrameBelowWindow  = errors.New("frame is below the keyframe window")
	ErrFrameReplayed     = errors.New("frame already switched in the window")
	ErrBufferPending     = errors.New("buffered frames still pending")
	ErrSwitchReplayed    = errors.New("switch request already admitted")
	ErrStaleGeneration   = errors.New("buffer ticket generation is no longer current")
	ErrGenerationOrder   = errors.New("generation must advance")
	ErrWindowOrder       = errors.New("keyframe window must advance")
	ErrBufferBudget      = errors.New("codec buffer budget exhausted")
	ErrCompareBudget     = errors.New("keyframe span budget exceeded")
	ErrCorruptSnapshot   = errors.New("malformed codec gate snapshot")
)

// Stream states kept by the codec switch gate.
const (
	StreamActive  = "active"
	StreamFrozen  = "frozen"
	StreamExpired = "expired"
)

// Ticket states kept by the buffer settlement side.
const (
	TicketIssued  = "issued"
	TicketSettled = "settled"
	TicketVoided  = "voided"
)

// ReasonCodecSwitched labels the only accepted switch disposition.
const ReasonCodecSwitched = "switched"

// CodecInitial is the codec a stream carries before its first admitted
// switch.
const CodecInitial = "source"

// GatePolicy bounds one codec switch gate. MaxCompareSpans is the number of
// keyframe window segments one switch decision may inspect.
type GatePolicy struct {
	MaxStreams      int
	KeyframeSpan    int
	MaxBuffered     int
	TicketTTL       int64
	MaxCompareSpans int
}

// StreamView is the externally visible state of one codec stream.
type StreamView struct {
	Stream        string
	State         string
	Generation    uint64
	Codec         string
	KeyframeStart int64
	KeyframeEnd   int64
	Buffered      int
	Tickets       int
	Rejects       int
}

// KeyframeView reports the adopted keyframe window of one stream.
type KeyframeView struct {
	Stream     string
	State      string
	Generation uint64
	Start      int64
	End        int64
	Occupied   int
	Tickets    int
}

// TicketView is the externally visible state of one buffered frame ticket.
type TicketView struct {
	TicketID   string
	Stream     string
	Generation uint64
	Frame      int64
	State      string
	IssuedAt   int64
	SettledAt  int64
}

// SwitchView is the outcome of one switch request. Compared is the number of
// keyframe window segments inspected and never exceeds the policy budget.
type SwitchView struct {
	Stream        string
	RequestID     string
	Frame         int64
	Generation    uint64
	Codec         string
	Target        string
	Admitted      bool
	Reason        string
	KeyframeStart int64
	KeyframeEnd   int64
	Compared      int
}

// SettleView is the outcome of one buffer ticket settlement.
type SettleView struct {
	TicketID   string
	Stream     string
	Frame      int64
	Generation uint64
	Released   bool
	At         int64
}

// UsageView reports the buffer consumption of one stream.
type UsageView struct {
	Stream        string
	State         string
	Generation    uint64
	Buffered      int
	Tickets       int
	KeyframeStart int64
	KeyframeEnd   int64
}

// BudgetView reports the shared buffer budget of the gate.
type BudgetView struct {
	Capacity   int64
	Used       int64
	Remaining  int64
	Generation uint64
	Tickets    int
}

// GateStats counts the activity of one codec switch gate. Compared is the peak
// number of keyframe segments inspected by a single switch decision.
type GateStats struct {
	Streams        int
	Active         int
	Frozen         int
	Expired        int
	Tickets        int
	Issued         int
	Admitted       int
	Replays        int
	BelowWindow    int
	BufferPending  int
	ExpiredTickets int
	Settled        int
	Voided         int
	Switches       int
	Rejects        int
	Thawed         int
	Compared       int
}

// CodecSwitchGate couples a per-stream keyframe window with a buffered frame
// settlement table. Both sides share one buffer budget and one gate
// generation.
type CodecSwitchGate struct {
	policy GatePolicy

	mu          sync.Mutex
	generation  uint64
	streams     map[string]*streamEntry
	tickets     map[string]*ticketEntry
	settlements map[string]SettleView
	used        int64
	stats       GateStats
}

// streamEntry keeps one codec stream, its keyframe window and its buffer
// tickets.
type streamEntry struct {
	view     StreamView
	window   *keyframeWindow
	tickets  map[string]bool
	requests map[string]bool
}

// ticketEntry keeps one buffered frame ticket of a stream.
type ticketEntry struct {
	view TicketView
}

// NewCodecSwitchGate builds an empty gate with the given policy.
func NewCodecSwitchGate(policy GatePolicy) *CodecSwitchGate {
	return &CodecSwitchGate{
		policy:      policy,
		streams:     make(map[string]*streamEntry),
		tickets:     make(map[string]*ticketEntry),
		settlements: make(map[string]SettleView),
	}
}

// ApplyPolicy replaces the bounds of the gate without discarding gated
// streams.
func (g *CodecSwitchGate) ApplyPolicy(policy GatePolicy) error {
	return errNotImplemented
}

// Policy returns the bounds the gate currently uses.
func (g *CodecSwitchGate) Policy() GatePolicy {
	return GatePolicy{}
}

// Admit admits one switch request at a keyframe inside the current window. The
// switch is released only after every buffered frame up to the keyframe has
// been settled.
func (g *CodecSwitchGate) Admit(stream, requestID, targetCodec string, frame, at int64) (SwitchView, error) {
	return SwitchView{}, errNotImplemented
}

// Settle releases one buffered frame ticket and returns its slot to the shared
// buffer budget.
func (g *CodecSwitchGate) Settle(ticketID string, at int64) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// Expire reclaims every buffered ticket whose TTL has passed and returns the
// reclaimed ticket identifiers.
func (g *CodecSwitchGate) Expire(at int64) ([]string, error) {
	return nil, errNotImplemented
}

// Rotate advances the gate generation and drops every stream and ticket of the
// old generation.
func (g *CodecSwitchGate) Rotate(generation uint64) error {
	return errNotImplemented
}

// FreezeState holds the current codec of one stream while keeping its
// generation, keyframe window and buffered tickets intact.
func (g *CodecSwitchGate) FreezeState(stream string) (StreamView, error) {
	return StreamView{}, errNotImplemented
}

// ThawState returns one frozen stream to active without changing its current
// codec, generation or keyframe window.
func (g *CodecSwitchGate) ThawState(stream string) (StreamView, error) {
	return StreamView{}, errNotImplemented
}

// IssueTicket issues one buffered frame ticket against an active stream and
// charges its slot to the shared buffer budget.
func (g *CodecSwitchGate) IssueTicket(stream, ticketID string, frame, at int64) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// VoidTicket voids one issued buffer ticket and returns its slot to the shared
// buffer budget without recording a settlement.
func (g *CodecSwitchGate) VoidTicket(ticketID, reason string, at int64) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// Slide advances the keyframe window of one stream to a later frame and
// discards the segments that fall out of the window.
func (g *CodecSwitchGate) Slide(stream string, to int64) (StreamView, error) {
	return StreamView{}, errNotImplemented
}

// Stream reports the public view of one codec stream.
func (g *CodecSwitchGate) Stream(stream string) (StreamView, bool) {
	return StreamView{}, false
}

// Streams lists every gated stream in identifier order.
func (g *CodecSwitchGate) Streams() []string {
	return nil
}

// Window reports the keyframe window of one codec stream.
func (g *CodecSwitchGate) Window(stream string) (KeyframeView, bool) {
	return KeyframeView{}, false
}

// Ticket reports the public view of one buffered frame ticket.
func (g *CodecSwitchGate) Ticket(ticketID string) (TicketView, bool) {
	return TicketView{}, false
}

// Tickets lists the buffer tickets charged to one stream in identifier order.
func (g *CodecSwitchGate) Tickets(stream string) []string {
	return nil
}

// Settlement reports one recorded settlement of a buffer ticket.
func (g *CodecSwitchGate) Settlement(ticketID string) (SettleView, bool) {
	return SettleView{}, false
}

// Settlements lists every recorded settlement in ticket order.
func (g *CodecSwitchGate) Settlements() []string {
	return nil
}

// Generation returns the current gate generation.
func (g *CodecSwitchGate) Generation() uint64 {
	return 0
}

// Stats reports the counters of the gate.
func (g *CodecSwitchGate) Stats() GateStats {
	return GateStats{}
}

// Budget reports the shared buffer budget of the gate.
func (g *CodecSwitchGate) Budget() BudgetView {
	return BudgetView{}
}

// Usage reports the buffer consumption of one stream.
func (g *CodecSwitchGate) Usage(stream string) (UsageView, error) {
	return UsageView{}, errNotImplemented
}

// OldestTicket reports the earliest live buffer ticket of one stream.
func (g *CodecSwitchGate) OldestTicket(stream string) (TicketView, bool) {
	return TicketView{}, false
}

// TicketCount reports the number of live buffer tickets of one stream.
func (g *CodecSwitchGate) TicketCount(stream string) (int, error) {
	return 0, errNotImplemented
}

// FrameAdmitted reports whether one keyframe inside the window already carries
// an admitted switch.
func (g *CodecSwitchGate) FrameAdmitted(stream string, frame int64) (bool, error) {
	return false, errNotImplemented
}

// Snapshot exports streams, tickets, settlements, the shared budget and the
// counters as an opaque byte string.
func (g *CodecSwitchGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole gate with a snapshot after validating all of it.
// A malformed payload leaves the gate untouched.
func (g *CodecSwitchGate) Restore(data []byte) error {
	return errNotImplemented
}

// validGatePolicy reports whether the policy is usable.
func validGatePolicy(policy GatePolicy) bool {
	return policy.MaxStreams > 0 &&
		policy.KeyframeSpan > 0 &&
		policy.MaxBuffered > 0 &&
		policy.TicketTTL > 0 &&
		policy.MaxCompareSpans > 0
}
