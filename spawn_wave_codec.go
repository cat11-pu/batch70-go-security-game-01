package task

// WaveInfo returns the public view of one spawn wave window.
func (w *SpawnWaveWindow) WaveInfo(waveID string) (WaveWindowView, bool) {
	return WaveWindowView{}, false
}

// ListWaves returns every spawn wave window ordered by wave identifier.
func (w *SpawnWaveWindow) ListWaves() []WaveWindowView {
	return nil
}

// TicketInfo returns the public view of one spawn ticket.
func (w *SpawnWaveWindow) TicketInfo(ticketID string) (SpawnTicket, bool) {
	return SpawnTicket{}, false
}

// TicketsFor returns every ticket of one wave ordered by ticket identifier.
func (w *SpawnWaveWindow) TicketsFor(waveID string) ([]SpawnTicket, error) {
	return nil, errNotImplemented
}

// Pending returns the pending tickets of one wave ordered by ticket identifier.
func (w *SpawnWaveWindow) Pending(waveID string) ([]SpawnTicket, error) {
	return nil, errNotImplemented
}

// RemainingTarget returns how many more monsters one wave can settle before it
// reaches its target count.
func (w *SpawnWaveWindow) RemainingTarget(waveID string) (int, bool) {
	return 0, false
}

// Compact folds closed and empty waves out of the registry and reports how many
// it dropped.
func (w *SpawnWaveWindow) Compact(now uint64) (WaveReport, error) {
	return WaveReport{}, errNotImplemented
}

// CaptureState serializes the waves, tickets and counters into an opaque
// payload. The encoding is not part of the API contract.
func (w *SpawnWaveWindow) CaptureState() ([]byte, error) {
	return nil, errNotImplemented
}

// RestoreState replaces the whole wave window with an opaque payload after
// validating it completely. A malformed payload leaves the window untouched.
func (w *SpawnWaveWindow) RestoreState(payload []byte) error {
	return errNotImplemented
}

// Stats reports the counters of the wave window.
func (w *SpawnWaveWindow) Stats() WaveStats {
	return WaveStats{}
}

// CompareBudget reports the ticket records compared by the latest settlement
// and the configured ceiling.
func (w *SpawnWaveWindow) CompareBudget() (int64, int64) {
	return 0, 0
}
