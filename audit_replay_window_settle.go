package task

// Settle consumes payload from one live replay ticket and charges the same
// amount to the shared replay budget. A partially settled ticket keeps its
// remaining payload.
func (w *AuditReplayWindow) Settle(ticketID string, amount int) (ReplaySettleView, error) {
	return ReplaySettleView{}, errNotImplemented
}

// SettleStream settles every live ticket of one audit stream for the same
// amount in ascending sequence order. The whole batch is accepted or refused
// without a partial charge.
func (w *AuditReplayWindow) SettleStream(streamID string, amount int) ([]ReplaySettleView, error) {
	return nil, errNotImplemented
}

// Usage reports the replay budget consumption of one audit stream.
func (w *AuditReplayWindow) Usage(streamID string) (ReplayUsageView, error) {
	return ReplayUsageView{}, errNotImplemented
}

// WindowInfo reports the aggregate state of the current replay window.
func (w *AuditReplayWindow) WindowInfo() ReplayWindowView {
	return ReplayWindowView{}
}
