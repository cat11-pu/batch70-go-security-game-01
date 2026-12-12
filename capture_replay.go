// Package task provides a per-stream capture replay window. Captured frames
// enter a bounded ring window, replay tickets read the most recent frames of
// their stream and the shared byte budget is charged once per captured frame.
package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the capture replay window.
var (
	ErrInvalidPolicy   = errors.New("invalid capture policy")
	ErrInvalidArgument = errors.New("invalid capture argument")
	ErrStreamCap       = errors.New("capture stream capacity exhausted")
	ErrStreamMissing   = errors.New("capture stream not found")
	ErrStreamFrozen    = errors.New("capture stream is frozen")
	ErrNotFrozen       = errors.New("capture stream is not frozen")
	ErrFrameCap        = errors.New("capture frame capacity exhausted")
	ErrFrameBudget     = errors.New("capture byte budget exhausted")
	ErrFrameMissing    = errors.New("capture frame not found")
	ErrTicketCap       = errors.New("replay ticket capacity exhausted")
	ErrTicketMissing   = errors.New("replay ticket not found")
	ErrTicketReplayed  = errors.New("replay ticket already replayed")
	ErrStaleGeneration = errors.New("replay ticket belongs to an older generation")
	ErrPTSCeiling      = errors.New("frame timestamp outside the capture window")
	ErrRingRange       = errors.New("ring window range is outside the captured frames")
	ErrBadSnapshot     = errors.New("malformed capture replay snapshot")
)

// CapturePolicy bounds one capture replay window.
type CapturePolicy struct {
	MaxStreams  int
	MaxFrames   int
	RingFrames  int
	FrameBudget int
	MaxPTS      int
	MaxCompares int
}

// StreamView is the externally visible state of one capture stream.
type StreamView struct {
	StreamID   string
	Frames     int
	Bytes      int
	Generation uint64
	Frozen     bool
	OldestSeq  uint64
	NewestSeq  uint64
	Dropped    int64
}

// FrameView is one captured frame inside a ring window.
type FrameView struct {
	StreamID   string
	Seq        uint64
	Bytes      int
	PTS        int
	Generation uint64
}

// CaptureTicket is the admission record of one captured frame.
type CaptureTicket struct {
	TicketID   string
	StreamID   string
	Seq        uint64
	Bytes      int
	PTS        int
	Generation uint64
	Replayed   bool
}

// ReplayReceipt reports one replay settlement against a capture ticket.
type ReplayReceipt struct {
	TicketID   string
	StreamID   string
	Seq        uint64
	Frames     int
	Bytes      int
	Compared   int
	Generation uint64
}

// WindowReport reports one window-wide sweep.
type WindowReport struct {
	Now        int
	Streams    int
	Frames     int
	Dropped    int
	Released   int
	Compared   int
	Generation uint64
}

// FreezeView reports the frozen state of one capture stream.
type FreezeView struct {
	StreamID   string
	Frozen     bool
	Reason     string
	Generation uint64
	Frames     int
}

// BudgetView reports the shared capture byte budget of the current generation.
type BudgetView struct {
	Generation uint64
	Limit      int
	Used       int
	Remaining  int
	Streams    int
	Frames     int
}

// CaptureStats counts the activity of one capture replay window.
type CaptureStats struct {
	Streams   int
	Frames    int
	Admitted  int64
	Settled   int64
	Expired   int64
	Rotations int64
	Frozen    int64
	Thawed    int64
	Rejected  int64
	Compares  int64
}

// streamEntry keeps one capture stream and its ring of frames.
type streamEntry struct {
	view    StreamView
	ring    []FrameView
	frozen  bool
	reason  string
	nextSeq uint64
}

// ticketEntry keeps one replay ticket and the frame it belongs to.
type ticketEntry struct {
	view FrameView
	done bool
}

// stateEnvelope carries the serialized form of one capture replay window. It
// stays unexported because the payload is opaque to callers.
type stateEnvelope struct {
	Policy     CapturePolicy
	Streams    []StreamView
	Frames     []FrameView
	Tickets    []CaptureTicket
	Generation uint64
}

// CaptureReplayWindow admits captured frames into per-stream ring windows and
// settles replay tickets against the generation they were admitted under.
type CaptureReplayWindow struct {
	mu         sync.Mutex
	policy     CapturePolicy
	streams    map[string]*streamEntry
	tickets    map[string]*ticketEntry
	generation uint64
	used       int
	stats      CaptureStats
}

// NewCaptureReplayWindow builds an empty capture replay window with the
// supplied policy.
func NewCaptureReplayWindow(policy CapturePolicy) *CaptureReplayWindow {
	return &CaptureReplayWindow{
		policy:  policy,
		streams: make(map[string]*streamEntry),
		tickets: make(map[string]*ticketEntry),
	}
}

// ApplyPolicy replaces the bounds of the window. A rejected replacement leaves
// the previous bounds in force.
func (w *CaptureReplayWindow) ApplyPolicy(policy CapturePolicy) error {
	return errNotImplemented
}

// Policy returns the bounds the window currently runs with.
func (w *CaptureReplayWindow) Policy() CapturePolicy {
	return CapturePolicy{}
}

// StreamInfo returns the public view of one capture stream.
func (w *CaptureReplayWindow) StreamInfo(streamID string) (StreamView, bool) {
	return StreamView{}, false
}

// ListStreams returns every capture stream ordered by identifier.
func (w *CaptureReplayWindow) ListStreams() []StreamView {
	return nil
}

// FreezeState stops one capture stream from admitting frames while keeping its
// last frame in the ring window.
func (w *CaptureReplayWindow) FreezeState(streamID, reason string) (FreezeView, error) {
	return FreezeView{}, errNotImplemented
}

// ThawState lets a frozen capture stream admit frames again.
func (w *CaptureReplayWindow) ThawState(streamID, reason string) (FreezeView, error) {
	return FreezeView{}, errNotImplemented
}

// Generation returns the generation the window currently admits under.
func (w *CaptureReplayWindow) Generation() uint64 {
	return 0
}

// Frozen reports whether one capture stream currently accepts frames.
func (w *CaptureReplayWindow) Frozen(streamID string) bool {
	return false
}

// Stats reports the counters of the window.
func (w *CaptureReplayWindow) Stats() CaptureStats {
	return CaptureStats{}
}

// Budget reports the shared capture byte budget of the current generation.
func (w *CaptureReplayWindow) Budget() BudgetView {
	return BudgetView{}
}
