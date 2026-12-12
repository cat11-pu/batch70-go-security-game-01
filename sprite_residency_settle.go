package task

// Settle makes the pages of one live residency ticket resident and charges
// their bytes to the shared VRAM budget.
func (w *SpriteResidencyWindow) Settle(ticketID string) (ResidencyReceipt, error) {
	return ResidencyReceipt{}, errNotImplemented
}

// Release cancels one live residency ticket and drops the pages it reserved.
func (w *SpriteResidencyWindow) Release(ticketID string) (ResidencyTicket, error) {
	return ResidencyTicket{}, errNotImplemented
}

// PageInfo returns the public view of one residency ticket.
func (w *SpriteResidencyWindow) PageInfo(ticketID string) (ResidencyTicket, bool) {
	return ResidencyTicket{}, false
}

// PagesFor returns every residency ticket of one atlas in identifier order.
func (w *SpriteResidencyWindow) PagesFor(atlasID string) ([]ResidencyTicket, error) {
	return nil, errNotImplemented
}

// PendingPages returns the unsettled residency tickets of one atlas in
// identifier order.
func (w *SpriteResidencyWindow) PendingPages(atlasID string) ([]ResidencyTicket, error) {
	return nil, errNotImplemented
}

// SettledPages returns the settled residency tickets of one atlas in identifier
// order.
func (w *SpriteResidencyWindow) SettledPages(atlasID string) ([]ResidencyTicket, error) {
	return nil, errNotImplemented
}

// ResidentBytes returns how many bytes one atlas currently holds in VRAM.
func (w *SpriteResidencyWindow) ResidentBytes(atlasID string) (int, bool) {
	return 0, false
}
