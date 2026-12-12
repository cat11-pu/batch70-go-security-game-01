package task

// FrameInfo returns the public view of one captured frame.
func (w *CaptureReplayWindow) FrameInfo(streamID string, seq uint64) (FrameView, bool) {
	return FrameView{}, false
}

// FramesFor returns every frame of one stream in ascending sequence order.
func (w *CaptureReplayWindow) FramesFor(streamID string) ([]FrameView, error) {
	return nil, errNotImplemented
}

// TicketInfo returns the public view of one replay ticket.
func (w *CaptureReplayWindow) TicketInfo(ticketID string) (CaptureTicket, bool) {
	return CaptureTicket{}, false
}

// CompareBudget reports the frame records compared by the latest replay and
// the configured ceiling.
func (w *CaptureReplayWindow) CompareBudget() (int64, int64) {
	return 0, 0
}

// Snapshot serializes the streams, frames, tickets and counters into an opaque
// payload. The encoding is not part of the API contract.
func (w *CaptureReplayWindow) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole window with an opaque payload after validating it
// completely. A malformed payload leaves the window untouched.
func (w *CaptureReplayWindow) Restore(payload []byte) error {
	return errNotImplemented
}
