package task

// Admit captures one frame into the ring window of its stream. The frame gets
// the next sequence number of the stream and its bytes are reserved from the
// shared byte budget before the frame becomes visible.
func (w *CaptureReplayWindow) Admit(streamID string, bytes, pts int) (CaptureTicket, error) {
	return CaptureTicket{}, errNotImplemented
}

// AdmitBurst captures several frames of one stream as a single admission. The
// whole burst is accepted or rejected without a partial reservation.
func (w *CaptureReplayWindow) AdmitBurst(streamID string, count, bytes, pts int) ([]CaptureTicket, error) {
	return nil, errNotImplemented
}

// Settle replays the most recent frames of one ticket's stream, ending at the
// ticket frame, and marks the ticket as replayed.
func (w *CaptureReplayWindow) Settle(ticketID string, frames int) (ReplayReceipt, error) {
	return ReplayReceipt{}, errNotImplemented
}

// Expire drops every frame whose timestamp is at or before the supplied frame
// and releases its bytes back to the shared budget.
func (w *CaptureReplayWindow) Expire(now int) (WindowReport, error) {
	return WindowReport{}, errNotImplemented
}

// Rotate starts a new generation, drops every stream frame of the previous
// generation and clears the shared byte budget.
func (w *CaptureReplayWindow) Rotate(now int) (WindowReport, error) {
	return WindowReport{}, errNotImplemented
}

// Latest returns the newest frame of one stream.
func (w *CaptureReplayWindow) Latest(streamID string) (FrameView, bool) {
	return FrameView{}, false
}

// Segment returns up to count recent frames of one stream in ascending
// sequence order.
func (w *CaptureReplayWindow) Segment(streamID string, count int) ([]FrameView, error) {
	return nil, errNotImplemented
}
