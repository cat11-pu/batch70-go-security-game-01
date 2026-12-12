package task

// Admit admits one layer into the compose window of its scene with a stacking
// order and reserves its bytes from the shared budget.
func (w *OverlayComposeWindow) Admit(sceneID, layerID string, order, bytes int, deadline uint64) (LayerTicket, error) {
	return LayerTicket{}, errNotImplemented
}

// AdmitStack admits several consecutive layer orders of one scene as a single
// admission. The whole stack is accepted or rejected without a partial
// reservation.
func (w *OverlayComposeWindow) AdmitStack(sceneID string, count, order, bytes int, deadline uint64) ([]LayerTicket, error) {
	return nil, errNotImplemented
}

// Settle composites one layer into the scene frame at its stacking order and
// advances the frame number once.
func (w *OverlayComposeWindow) Settle(ticketID string) (ComposeReceipt, error) {
	return ComposeReceipt{}, errNotImplemented
}

// Expire drops every pending layer whose deadline is at or before the supplied
// frame and releases its bytes back to the shared budget.
func (w *OverlayComposeWindow) Expire(now uint64) (ComposeReport, error) {
	return ComposeReport{}, errNotImplemented
}

// Rotate starts a new generation, drops every scene layer of the previous
// generation and clears the shared byte budget.
func (w *OverlayComposeWindow) Rotate(now uint64) (ComposeReport, error) {
	return ComposeReport{}, errNotImplemented
}

// Frame returns the last composited frame of one scene.
func (w *OverlayComposeWindow) Frame(sceneID string) (ComposeFrame, bool) {
	return ComposeFrame{}, false
}

// Layers returns the composited layers of one scene in ascending order.
func (w *OverlayComposeWindow) Layers(sceneID string) ([]LayerView, error) {
	return nil, errNotImplemented
}

// Compact folds closed scenes with no live layers out of the registry and
// reports how many it dropped.
func (w *OverlayComposeWindow) Compact(now uint64) (ComposeReport, error) {
	return ComposeReport{}, errNotImplemented
}
