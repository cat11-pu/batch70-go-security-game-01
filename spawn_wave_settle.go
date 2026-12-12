package task

// Admit admits one monster batch into the window of its wave and reserves the
// batch against the wave target count.
func (w *SpawnWaveWindow) Admit(waveID, monsterKey string, count int) (SpawnTicket, error) {
	return SpawnTicket{}, errNotImplemented
}

// Settle moves the reserved count of one ticket into the live monster count of
// its wave.
func (w *SpawnWaveWindow) Settle(ticketID string) (SpawnReceipt, error) {
	return SpawnReceipt{}, errNotImplemented
}

// SettleWave settles every pending ticket of one wave and closes the wave with
// the unfilled target left as the wave remainder.
func (w *SpawnWaveWindow) SettleWave(waveID string) (WaveReport, error) {
	return WaveReport{}, errNotImplemented
}

// Advance moves one wave forward by the supplied ticks and expires the tickets
// that fell out of the slice window.
func (w *SpawnWaveWindow) Advance(waveID string, ticks int) (WaveWindowView, error) {
	return WaveWindowView{}, errNotImplemented
}

// CloseWave stops one wave from accepting spawns and settles the leftover
// target as the wave remainder.
func (w *SpawnWaveWindow) CloseWave(waveID string) (WaveReport, error) {
	return WaveReport{}, errNotImplemented
}

// Expire drops the pending tickets that reached their deadline at the supplied
// tick and closes the waves whose slice window has elapsed.
func (w *SpawnWaveWindow) Expire(now uint64) (WaveReport, error) {
	return WaveReport{}, errNotImplemented
}

// Rotate advances the window to a newer generation and flushes the waves and
// tickets of the previous one.
func (w *SpawnWaveWindow) Rotate(generation uint64) (WaveReport, error) {
	return WaveReport{}, errNotImplemented
}

// FreezeState stops one wave from admitting, settling or advancing until it is
// thawed.
func (w *SpawnWaveWindow) FreezeState(waveID string) (WaveWindowView, error) {
	return WaveWindowView{}, errNotImplemented
}

// ThawState lets a frozen wave resume from the slice it paused on.
func (w *SpawnWaveWindow) ThawState(waveID string) (WaveWindowView, error) {
	return WaveWindowView{}, errNotImplemented
}
