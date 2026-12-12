// Package task provides a spectator replay gate. Spectator frames are admitted
// into the live delay window of their stream, aligned to the nearest keyframe
// when they fall behind and settled into the aligned cursor until the stream
// freezes, expires or rotates.
package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the spectator replay gate.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrStreamCap       = errors.New("spectator stream capacity exhausted")
	ErrStreamMissing   = errors.New("spectator stream not found")
	ErrStreamFrozen    = errors.New("spectator stream is frozen")
	ErrTicketCap       = errors.New("frame ticket capacity exhausted")
	ErrTicketExists    = errors.New("frame ticket already issued")
	ErrTicketMissing   = errors.New("frame ticket not found")
	ErrTicketSettled   = errors.New("frame ticket already settled")
	ErrTicketExpired   = errors.New("frame ticket already expired")
	ErrFrameBehind     = errors.New("frame is behind the live delay window")
	ErrFrameAhead      = errors.New("frame is ahead of the live delay window")
	ErrNoKeyframe      = errors.New("no keyframe is available for alignment")
	ErrGenerationStale = errors.New("generation is not newer than the current one")
	ErrBadState        = errors.New("malformed spectator replay state")
)

// ReplayPolicy bounds one spectator replay gate.
type ReplayPolicy struct {
	WindowFrames  int
	MaxStreams    int
	MaxTickets    int
	CompareBudget int
}

// StreamView is the externally visible state of one spectator stream.
type StreamView struct {
	StreamID   string
	Live       int
	Aligned    int
	Generation uint64
	Pending    int
	Keyframes  int
	Jumped     int64
	Frozen     bool
}

// FrameTicket is the admission record of one spectator frame.
type FrameTicket struct {
	TicketID   string
	StreamID   string
	Seq        int
	Keyframe   bool
	Aligned    int
	Generation uint64
	Settled    bool
	Expired    bool
}

// FrameReceipt reports one settled frame ticket.
type FrameReceipt struct {
	TicketID   string
	StreamID   string
	Seq        int
	Aligned    int
	Lag        int
	Generation uint64
	Settled    int
}

// ReplayReport reports one stream-wide sweep or one settled stream.
type ReplayReport struct {
	Generation uint64
	Streams    int
	Settled    int
	Expired    int
	Jumped     int
	Compared   int
}

// ReplayStats counts the activity of one replay gate.
type ReplayStats struct {
	Streams  int
	Tickets  int
	Admitted int64
	Settled  int64
	Expired  int64
	Jumped   int64
	Rotated  int64
	Frozen   int64
	Thawed   int64
	Rejected int64
	Compares int64
}

// streamEntry keeps one spectator stream and the frames still pending on it.
type streamEntry struct {
	view      StreamView
	pending   map[string]struct{}
	keyframes []int
}

// ticketEntry keeps one frame ticket and its settlement state.
type ticketEntry struct {
	view FrameTicket
}

// stateEnvelope carries the serialized form of one replay gate. It stays
// unexported because the payload is opaque to callers.
type stateEnvelope struct {
	Policy     ReplayPolicy
	Streams    []StreamView
	Tickets    []FrameTicket
	Generation uint64
	Stats      ReplayStats
}

// SpectatorReplayGate admits spectator frames into per-stream live delay
// windows and settles them against the aligned cursor of the generation they
// were admitted under.
type SpectatorReplayGate struct {
	mu         sync.Mutex
	policy     ReplayPolicy
	streams    map[string]*streamEntry
	tickets    map[string]*ticketEntry
	generation uint64
	stats      ReplayStats
}

// NewSpectatorReplayGate builds an empty replay gate with the supplied policy.
func NewSpectatorReplayGate(policy ReplayPolicy) *SpectatorReplayGate {
	return &SpectatorReplayGate{
		policy:     policy,
		streams:    make(map[string]*streamEntry),
		tickets:    make(map[string]*ticketEntry),
		generation: 1,
	}
}

// ApplyPolicy replaces the bounds of the gate. A rejected replacement leaves
// the previous bounds in force.
func (g *SpectatorReplayGate) ApplyPolicy(policy ReplayPolicy) error {
	return errNotImplemented
}

// Policy returns the bounds the gate currently runs with.
func (g *SpectatorReplayGate) Policy() ReplayPolicy {
	return ReplayPolicy{}
}
