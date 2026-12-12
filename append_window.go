package task

import (
	"errors"
	"fmt"
	"sort"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the append window.
var (
	ErrInvalidPolicy   = errors.New("invalid append window policy")
	ErrInvalidArgument = errors.New("invalid append window argument")
	ErrFrozen          = errors.New("append window is frozen")
	ErrNotFrozen       = errors.New("append window is not frozen")
	ErrStreamCap       = errors.New("append stream capacity exhausted")
	ErrWindowCap       = errors.New("append window capacity exhausted")
	ErrTicketCap       = errors.New("append ticket capacity exhausted")
	ErrTicketExists    = errors.New("append ticket already issued")
	ErrTicketMissing   = errors.New("append ticket not found")
	ErrTicketReleased  = errors.New("append ticket already released")
	ErrTicketExpired   = errors.New("append ticket already expired")
	ErrWindowMissing   = errors.New("append window not found")
	ErrWindowSealed    = errors.New("append window already closed")
	ErrWindowExpired   = errors.New("append window already expired")
	ErrWindowEmpty     = errors.New("append window holds no pending ticket")
	ErrWindowBytes     = errors.New("append window byte ceiling exceeded")
	ErrBufferExhausted = errors.New("append byte budget exhausted")
	ErrStaleGeneration = errors.New("append window belongs to an older generation")
	ErrBadSnapshot     = errors.New("malformed append window payload")
)

// Window states kept by the append window.
const (
	WindowOpen    = "open"
	WindowSealed  = "sealed"
	WindowExpired = "expired"
)

// Ticket states kept by the append window.
const (
	TicketPending  = "pending"
	TicketSealed   = "sealed"
	TicketReleased = "released"
	TicketExpired  = "expired"
)

// Segment state kept by the append window.
const SegmentSealed = "sealed"

// AppendPolicy bounds one append window. MaxStreams caps the tracked streams,
// MaxWindows the open batch windows, MaxTickets the pending tickets, MaxBytes
// the shared byte budget, MaxWindowBytes the bytes one window may gather and
// MaxSegmentBytes the length of one closed contiguous segment.
type AppendPolicy struct {
	MaxStreams      int
	MaxWindows      int
	MaxTickets      int
	MaxBytes        int
	MaxWindowBytes  int
	MaxSegmentBytes int
	WindowLife      int64
	MaxCompares     int
}

// AppendRequest is one append request submitted to a stream window.
type AppendRequest struct {
	TicketID string
	Bytes    int
}

// AppendWindowView is the externally visible state of one batch window.
type AppendWindowView struct {
	WindowID   string
	StreamID   string
	State      string
	Generation uint64
	Tickets    int
	Bytes      int
	NextOffset int
	OpenedAt   int64
	ExpiresAt  int64
	SegmentID  string
}

// AppendTicketView is the externally visible state of one append request.
type AppendTicketView struct {
	TicketID   string
	StreamID   string
	WindowID   string
	State      string
	Generation uint64
	Bytes      int
	Offset     int
	AdmittedAt int64
	ExpiresAt  int64
}

// SegmentView reports one closed contiguous segment.
type SegmentView struct {
	SegmentID  string
	StreamID   string
	WindowID   string
	State      string
	Generation uint64
	Offset     int
	Bytes      int
	Tickets    int
	Truncated  int
	SealedAt   int64
	Compared   int
}

// AppendExpireView reports the windows and tickets dropped by one expiry pass.
type AppendExpireView struct {
	At         int64
	Windows    int
	Tickets    int
	Released   int
	Generation uint64
}

// AppendRotateView reports the new generation after a rotation.
type AppendRotateView struct {
	At         int64
	Generation uint64
	Windows    int
	Tickets    int
	Released   int
}

// AppendFreezeView reports the frozen state of the append window.
type AppendFreezeView struct {
	Frozen     bool
	Reason     string
	Generation uint64
	Windows    int
	Tickets    int
}

// AppendBudgetView reports the shared byte budget of the current generation.
type AppendBudgetView struct {
	Generation uint64
	Limit      int
	Reserved   int
	Sealed     int
	Remaining  int
	Windows    int
	Tickets    int
}

// AppendStats counts the activity of one append window.
type AppendStats struct {
	Streams    int
	Windows    int
	Segments   int
	Tickets    int
	Admitted   int64
	Sealed     int64
	Expired    int64
	Released   int64
	Rotations  int64
	Freezes    int64
	Thaws      int64
	Rejections int64
	Truncated  int64
	Compared   int64
}

// appendWindowEntry keeps one batch window and its pending ticket order.
type appendWindowEntry struct {
	view    AppendWindowView
	tickets []string
}

// appendTicketEntry keeps one append request.
type appendTicketEntry struct {
	view AppendTicketView
}

// AppendWindow gathers append requests into per-stream batch windows, closes
// them into contiguous segments and shares one byte budget and one generation
// across the window table and the ticket table.
type AppendWindow struct {
	policy AppendPolicy

	mu           sync.Mutex
	seq          uint64
	generation   uint64
	frozen       bool
	frozenReason string
	windows      map[string]*appendWindowEntry
	open         map[string]string
	offsets      map[string]int
	tickets      map[string]*appendTicketEntry
	segments     map[string]*SegmentView
	reserved     int
	sealed       int
	stats        AppendStats
}

// NewAppendWindow builds an empty append window with the given policy.
func NewAppendWindow(policy AppendPolicy) *AppendWindow {
	return &AppendWindow{
		policy:   policy,
		seq:      1,
		windows:  make(map[string]*appendWindowEntry),
		open:     make(map[string]string),
		offsets:  make(map[string]int),
		tickets:  make(map[string]*appendTicketEntry),
		segments: make(map[string]*SegmentView),
	}
}

// ApplyPolicy replaces the bounds of the append window. A rejected replacement
// leaves the previous bounds in force.
func (w *AppendWindow) ApplyPolicy(policy AppendPolicy) error {
	return errNotImplemented
}

// Policy returns the bounds the append window currently uses.
func (w *AppendWindow) Policy() AppendPolicy {
	return AppendPolicy{}
}

// Admit places one append request into the open batch window of a stream and
// reserves its bytes from the shared budget. A stream without an open window
// gets a fresh window.
func (w *AppendWindow) Admit(streamID string, request AppendRequest, at int64) (AppendTicketView, error) {
	return AppendTicketView{}, errNotImplemented
}

// AdmitBatch places several append requests of one stream as a single
// admission. The whole batch is accepted or rejected without a partial
// reservation, and the requests keep their published order.
func (w *AppendWindow) AdmitBatch(streamID string, requests []AppendRequest, at int64) ([]AppendTicketView, error) {
	return nil, errNotImplemented
}

// Settle closes one open batch window, forms a contiguous segment at the stream
// offset and truncates the tail beyond the configured segment ceiling. The
// closed window cannot be settled again.
func (w *AppendWindow) Settle(windowID string, at int64) (SegmentView, error) {
	return SegmentView{}, errNotImplemented
}

// Expire drops every open window whose deadline elapsed at the given time and
// returns its reserved bytes to the shared budget.
func (w *AppendWindow) Expire(at int64) AppendExpireView {
	return AppendExpireView{}
}

// Rotate starts a new generation, drops every window, ticket and segment of the
// old generation and clears the shared byte budget.
func (w *AppendWindow) Rotate(at int64) AppendRotateView {
	return AppendRotateView{}
}

// FreezeState stops append admission, settlement and release. A frozen window
// keeps every pending ticket and the reserved budget untouched.
func (w *AppendWindow) FreezeState(reason string) (AppendFreezeView, error) {
	return AppendFreezeView{}, errNotImplemented
}

// ThawState resumes a frozen append window from the state captured at freeze
// time.
func (w *AppendWindow) ThawState(reason string) (AppendFreezeView, error) {
	return AppendFreezeView{}, errNotImplemented
}

// ReleaseTicket removes one pending ticket from its window before the window
// closes and returns its bytes to the shared budget.
func (w *AppendWindow) ReleaseTicket(ticketID string, at int64) (AppendTicketView, error) {
	return AppendTicketView{}, errNotImplemented
}

// WindowInfo returns the open batch window bound to one stream.
func (w *AppendWindow) WindowInfo(streamID string) (AppendWindowView, bool) {
	return AppendWindowView{}, false
}

// TicketInfo returns the public view of one append ticket.
func (w *AppendWindow) TicketInfo(ticketID string) (AppendTicketView, bool) {
	return AppendTicketView{}, false
}

// WindowTickets lists the tickets of one batch window in admission order.
func (w *AppendWindow) WindowTickets(windowID string) []string {
	return nil
}

// SegmentInfo returns the public view of one closed contiguous segment.
func (w *AppendWindow) SegmentInfo(segmentID string) (SegmentView, bool) {
	return SegmentView{}, false
}

// ListWindows returns every open batch window in stream order.
func (w *AppendWindow) ListWindows() []AppendWindowView {
	return nil
}

// ListSegments returns every closed segment in identifier order.
func (w *AppendWindow) ListSegments() []SegmentView {
	return nil
}

// Generation returns the current generation of the append window.
func (w *AppendWindow) Generation() uint64 {
	return 0
}

// Frozen reports whether the append window currently refuses append work.
func (w *AppendWindow) Frozen() bool {
	return false
}

// Stats reports the counters of the append window.
func (w *AppendWindow) Stats() AppendStats {
	return AppendStats{}
}

// Budget reports the shared byte budget of the current generation.
func (w *AppendWindow) Budget() AppendBudgetView {
	return AppendBudgetView{}
}

// PendingBytes reports the bytes reserved by tickets that still wait for their
// window to close.
func (w *AppendWindow) PendingBytes() int {
	return 0
}

// PendingTickets reports how many tickets still wait for their window to close.
func (w *AppendWindow) PendingTickets() int {
	return 0
}

// Snapshot exports windows, tickets, segments, generation, frozen state and
// budget as an opaque byte string. The encoding is not part of the API
// contract.
func (w *AppendWindow) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole append window with an opaque snapshot after
// validating the complete payload. A malformed payload leaves the window
// untouched.
func (w *AppendWindow) Restore(data []byte) error {
	return errNotImplemented
}

// appendWindowSnapshotVersion is the only snapshot layout the window accepts.
const appendWindowSnapshotVersion = 1

// appendWindowSnapshot is the unexported on-disk layout of one append window.
// It is never exposed through the public API.
type appendWindowSnapshot struct {
	Version    uint64
	Generation uint64
	Frozen     bool
	Reason     string
	Reserved   int
	Sealed     int
	Offsets    map[string]int
	Windows    []AppendWindowView
	Tickets    []AppendTicketView
	Segments   []SegmentView
	Stats      AppendStats
}

// encodeAppendSnapshot serializes an append window snapshot into opaque bytes.
func encodeAppendSnapshot(snap appendWindowSnapshot) ([]byte, error) {
	return nil, errNotImplemented
}

// decodeAppendSnapshot validates and decodes one opaque append window
// snapshot.
func decodeAppendSnapshot(data []byte) (appendWindowSnapshot, error) {
	return appendWindowSnapshot{}, errNotImplemented
}

// validAppendPolicy reports whether every policy bound is usable.
func validAppendPolicy(policy AppendPolicy) bool {
	return policy.MaxStreams > 0 &&
		policy.MaxWindows > 0 &&
		policy.MaxTickets > 0 &&
		policy.MaxBytes > 0 &&
		policy.MaxWindowBytes > 0 &&
		policy.MaxSegmentBytes > 0 &&
		policy.WindowLife > 0 &&
		policy.MaxCompares > 0
}

// streamIDs lists the streams with an open window in identifier order.
func (w *AppendWindow) streamIDs() []string {
	ids := make([]string, 0, len(w.open))
	for id := range w.open {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// windowLabel builds the identifier of the next batch window of one stream.
func (w *AppendWindow) windowLabel(streamID string) string {
	return fmt.Sprintf("%s#w%d", streamID, w.seq)
}
