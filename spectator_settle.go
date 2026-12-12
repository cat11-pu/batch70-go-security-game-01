package task

// Admit admits one spectator frame into the live delay window of its stream and
// issues the matching frame ticket.
func (g *SpectatorReplayGate) Admit(streamID string, seq int, keyframe bool) (FrameTicket, error) {
	return FrameTicket{}, errNotImplemented
}

// Settle moves the aligned cursor of one stream to the settled frame and
// consumes its ticket.
func (g *SpectatorReplayGate) Settle(ticketID string) (FrameReceipt, error) {
	return FrameReceipt{}, errNotImplemented
}

// SettleStream settles every pending frame ticket of one stream in sequence
// order.
func (g *SpectatorReplayGate) SettleStream(streamID string) (ReplayReport, error) {
	return ReplayReport{}, errNotImplemented
}

// Advance aligns one stream to the target frame, catching up inside the window
// and jumping to the nearest keyframe behind it.
func (g *SpectatorReplayGate) Advance(streamID string, target int) (StreamView, error) {
	return StreamView{}, errNotImplemented
}

// Expire drops the pending frames that fell out of the live delay window at the
// supplied sequence number.
func (g *SpectatorReplayGate) Expire(now int) (ReplayReport, error) {
	return ReplayReport{}, errNotImplemented
}

// Rotate advances the gate to a newer generation and flushes the streams and
// tickets of the previous one.
func (g *SpectatorReplayGate) Rotate(generation uint64) (ReplayReport, error) {
	return ReplayReport{}, errNotImplemented
}

// FreezeState stops one spectator stream from advancing or settling its
// alignment.
func (g *SpectatorReplayGate) FreezeState(streamID string) (StreamView, error) {
	return StreamView{}, errNotImplemented
}

// ThawState lets a frozen spectator stream resume from the cursor it paused on.
func (g *SpectatorReplayGate) ThawState(streamID string) (StreamView, error) {
	return StreamView{}, errNotImplemented
}

// StreamInfo returns the public view of one spectator stream.
func (g *SpectatorReplayGate) StreamInfo(streamID string) (StreamView, bool) {
	return StreamView{}, false
}

// ListStreams returns every spectator stream ordered by stream identifier.
func (g *SpectatorReplayGate) ListStreams() []StreamView {
	return nil
}

// TicketInfo returns the public view of one frame ticket.
func (g *SpectatorReplayGate) TicketInfo(ticketID string) (FrameTicket, bool) {
	return FrameTicket{}, false
}

// TicketsFor returns every frame ticket of one stream ordered by ticket
// identifier.
func (g *SpectatorReplayGate) TicketsFor(streamID string) ([]FrameTicket, error) {
	return nil, errNotImplemented
}

// Pending returns the pending frame tickets of one stream ordered by ticket
// identifier.
func (g *SpectatorReplayGate) Pending(streamID string) ([]FrameTicket, error) {
	return nil, errNotImplemented
}

// Aligned returns the aligned cursor of one stream.
func (g *SpectatorReplayGate) Aligned(streamID string) (int, bool) {
	return 0, false
}

// LagFrames returns how many frames one stream is behind its live edge.
func (g *SpectatorReplayGate) LagFrames(streamID string) (int, bool) {
	return 0, false
}

// Compact folds frozen or idle streams out of the registry and reports how many
// it dropped.
func (g *SpectatorReplayGate) Compact(now int) (ReplayReport, error) {
	return ReplayReport{}, errNotImplemented
}

// CaptureState serializes the streams, tickets and counters into an opaque
// payload. The encoding is not part of the API contract.
func (g *SpectatorReplayGate) CaptureState() ([]byte, error) {
	return nil, errNotImplemented
}

// RestoreState replaces the whole gate with an opaque payload after validating
// it completely. A malformed payload leaves the gate untouched.
func (g *SpectatorReplayGate) RestoreState(payload []byte) error {
	return errNotImplemented
}

// Stats reports the counters of the replay gate.
func (g *SpectatorReplayGate) Stats() ReplayStats {
	return ReplayStats{}
}

// Generation returns the generation the gate currently admits under.
func (g *SpectatorReplayGate) Generation() uint64 {
	return 0
}

// CompareBudget reports the frame records compared by the latest settlement and
// the configured ceiling.
func (g *SpectatorReplayGate) CompareBudget() (int64, int64) {
	return 0, 0
}
