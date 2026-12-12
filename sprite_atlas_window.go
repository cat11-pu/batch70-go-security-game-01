package task

// Admit issues one residency ticket for an atlas on the current generation. The
// atlas must stay within the per-atlas ceiling and the page bytes are reserved
// from the shared VRAM budget before they become visible.
func (w *SpriteResidencyWindow) Admit(atlasID string, pages, bytes, deadline int) (ResidencyTicket, error) {
	return ResidencyTicket{}, errNotImplemented
}

// AdmitBatch issues several residency tickets for one atlas as a single
// admission. The whole batch is accepted or rejected without a partial
// reservation.
func (w *SpriteResidencyWindow) AdmitBatch(atlasID string, count, pages, bytes, deadline int) ([]ResidencyTicket, error) {
	return nil, errNotImplemented
}

// RenewWindow moves the visibility deadline of a live ticket forward inside the
// policy window and keeps its pages resident.
func (w *SpriteResidencyWindow) RenewWindow(ticketID string, deadline int) (ResidencyTicket, error) {
	return ResidencyTicket{}, errNotImplemented
}

// Expire unloads every residency ticket whose deadline is at or before the
// given frame and releases the pages it was holding.
func (w *SpriteResidencyWindow) Expire(now int) ResidencyReport {
	return ResidencyReport{}
}

// Rotate starts a new generation, drops every atlas and ticket of the old
// generation and clears the shared VRAM budget.
func (w *SpriteResidencyWindow) Rotate(now int) ResidencyReport {
	return ResidencyReport{}
}

// AtlasInfo returns the public view of one atlas.
func (w *SpriteResidencyWindow) AtlasInfo(atlasID string) (AtlasView, bool) {
	return AtlasView{}, false
}

// ListAtlases returns every known atlas in identifier order.
func (w *SpriteResidencyWindow) ListAtlases() []AtlasView {
	return nil
}
