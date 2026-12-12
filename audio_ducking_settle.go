package task

// Settle consumes gain from one live ducking ticket and keeps the rest of the
// envelope held until the window ends or the ticket is released.
func (d *AudioDuckingWindow) Settle(ticketID string, amount int) (SettleReceipt, error) {
	return SettleReceipt{}, errNotImplemented
}

// Expire restores the gain of every window whose end is at or before the
// supplied tick.
func (d *AudioDuckingWindow) Expire(now int) (DuckReport, error) {
	return DuckReport{}, errNotImplemented
}

// Rotate starts a new generation, restores every held gain and drops all
// tickets of the old generation.
func (d *AudioDuckingWindow) Rotate(now int) (DuckReport, error) {
	return DuckReport{}, errNotImplemented
}

// TicketInfo returns the public view of one ducking ticket.
func (d *AudioDuckingWindow) TicketInfo(ticketID string) (DuckTicket, bool) {
	return DuckTicket{}, false
}

// Pending returns the pending tickets of one window ordered by start tick.
func (d *AudioDuckingWindow) Pending(windowID string) ([]DuckTicket, error) {
	return nil, errNotImplemented
}

// OldestTrigger returns the trigger key of the earliest live ticket of one
// source.
func (d *AudioDuckingWindow) OldestTrigger(sourceID string) (string, bool) {
	return "", false
}

// CompareCount returns the number of ticket records compared so far.
func (d *AudioDuckingWindow) CompareCount() int64 {
	return 0
}
