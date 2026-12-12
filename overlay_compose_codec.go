package task

// TicketInfo returns the public view of one layer ticket.
func (w *OverlayComposeWindow) TicketInfo(ticketID string) (LayerTicket, bool) {
	return LayerTicket{}, false
}

// Pending returns the pending tickets of one scene ordered by layer
// identifier.
func (w *OverlayComposeWindow) Pending(sceneID string) ([]LayerTicket, error) {
	return nil, errNotImplemented
}

// LayerInfo returns the public view of one composited layer.
func (w *OverlayComposeWindow) LayerInfo(sceneID, layerID string) (LayerView, bool) {
	return LayerView{}, false
}

// FrameDigest returns the digest of the last composited frame of one scene.
func (w *OverlayComposeWindow) FrameDigest(sceneID string) (uint64, bool) {
	return 0, false
}

// CompareBudget reports the layer records compared by the latest settlement
// and the configured ceiling.
func (w *OverlayComposeWindow) CompareBudget() (int64, int64) {
	return 0, 0
}

// Snapshot serializes the scenes, layers, tickets and counters into an opaque
// payload. The encoding is not part of the API contract.
func (w *OverlayComposeWindow) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole window with an opaque payload after validating it
// completely. A malformed payload leaves the window untouched.
func (w *OverlayComposeWindow) Restore(payload []byte) error {
	return errNotImplemented
}
