// Package task provides a spawn wave window. A wave window keeps a target
// monster count per spawn point, admits spawn tickets against that target and
// settles them into the live count until the window closes, expires or rotates.
package task

import (
	"errors"
	"sync"
)

// errNotImplemented marks every operation whose behaviour still has to be
// supplied.
var errNotImplemented = errors.New("not implemented")

// Errors reported by the spawn wave window.
var (
	ErrInvalidArgument = errors.New("invalid argument")
	ErrWaveCap         = errors.New("spawn wave capacity exhausted")
	ErrWaveMissing     = errors.New("spawn wave not found")
	ErrWaveFrozen      = errors.New("spawn wave is frozen")
	ErrWaveClosed      = errors.New("spawn wave is closed")
	ErrTicketCap       = errors.New("spawn ticket capacity exhausted")
	ErrTicketExists    = errors.New("spawn ticket already issued")
	ErrTicketMissing   = errors.New("spawn ticket not found")
	ErrTicketSettled   = errors.New("spawn ticket already settled")
	ErrTicketExpired   = errors.New("spawn ticket already expired")
	ErrTargetExceeded  = errors.New("spawn target count exceeded")
	ErrGenerationStale = errors.New("generation is not newer than the current one")
	ErrBadState        = errors.New("malformed spawn wave state")
)

// WavePolicy bounds one spawn wave window.
type WavePolicy struct {
	SliceTicks    int
	MaxWaves      int
	MaxTickets    int
	TargetCount   int
	CompareBudget int
}

// WaveWindowView is the externally visible state of one spawn wave window.
type WaveWindowView struct {
	WaveID     string
	Slice      int
	Generation uint64
	Target     int
	Spawned    int
	Pending    int
	Closed     bool
	Frozen     bool
}

// SpawnTicket is the admission record of one spawn batch.
type SpawnTicket struct {
	TicketID   string
	WaveID     string
	MonsterKey string
	Count      int
	Slice      int
	Deadline   int
	Generation uint64
	Settled    bool
	Expired    bool
}

// SpawnReceipt reports one settled spawn ticket.
type SpawnReceipt struct {
	TicketID   string
	WaveID     string
	MonsterKey string
	Count      int
	Spawned    int
	Remaining  int
	Generation uint64
	Settled    int
}

// WaveReport reports one wave-wide sweep or one closed wave.
type WaveReport struct {
	Generation uint64
	Waves      int
	Closed     int
	Expired    int
	Settled    int
	Remainder  int
	Compares   int
}

// WaveStats counts the activity of one spawn wave window.
type WaveStats struct {
	Waves     int
	Tickets   int
	Admitted  int64
	Settled   int64
	Expired   int64
	Closed    int64
	Rotated   int64
	Frozen    int64
	Thawed    int64
	Rejected  int64
	Spawned   int64
	Remainder int64
	Compares  int64
}

// waveEntry keeps one spawn wave and the tickets still pending on it.
type waveEntry struct {
	view      WaveWindowView
	pending   map[string]struct{}
	remainder int
}

// ticketEntry keeps one spawn ticket and its settlement state.
type ticketEntry struct {
	view SpawnTicket
}

// stateEnvelope carries the serialized form of one wave window. It stays
// unexported because the payload is opaque to callers.
type stateEnvelope struct {
	Policy     WavePolicy
	Waves      []WaveWindowView
	Tickets    []SpawnTicket
	Generation uint64
	Stats      WaveStats
}

// SpawnWaveWindow admits monster batches into per-wave spawn windows and
// settles them against the target count of the generation they were admitted
// under.
type SpawnWaveWindow struct {
	mu         sync.Mutex
	policy     WavePolicy
	waves      map[string]*waveEntry
	tickets    map[string]*ticketEntry
	generation uint64
	stats      WaveStats
}

// NewSpawnWaveWindow builds an empty wave window with the supplied policy.
func NewSpawnWaveWindow(policy WavePolicy) *SpawnWaveWindow {
	return &SpawnWaveWindow{
		policy:     policy,
		waves:      make(map[string]*waveEntry),
		tickets:    make(map[string]*ticketEntry),
		generation: 1,
	}
}

// ApplyPolicy replaces the bounds of the wave window. A rejected replacement
// leaves the previous bounds in force.
func (w *SpawnWaveWindow) ApplyPolicy(policy WavePolicy) error {
	return errNotImplemented
}

// Policy returns the bounds the wave window currently runs with.
func (w *SpawnWaveWindow) Policy() WavePolicy {
	return WavePolicy{}
}
