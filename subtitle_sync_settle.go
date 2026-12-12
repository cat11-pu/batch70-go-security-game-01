package task

// Settle marks one sync ticket as accepted by the playback clock. A ticket
// belongs to exactly one generation and settles once.
func (s *SubtitleSyncWindow) Settle(ticketID string) (SettleReceipt, error) {
	return SettleReceipt{}, errNotImplemented
}

// Expire drops every segment whose end is at or before the supplied tick and
// reports how many of them were re-anchored instead of dropped.
func (s *SubtitleSyncWindow) Expire(now int) (ExpireReport, error) {
	return ExpireReport{}, errNotImplemented
}

// Rotate starts a new generation, expires every segment and drops all tickets
// of the old generation.
func (s *SubtitleSyncWindow) Rotate(now int) (ExpireReport, error) {
	return ExpireReport{}, errNotImplemented
}

// TicketInfo returns the public view of one sync ticket.
func (s *SubtitleSyncWindow) TicketInfo(ticketID string) (SyncTicket, bool) {
	return SyncTicket{}, false
}

// Pending returns the pending tickets of one timeline window ordered by start
// tick.
func (s *SubtitleSyncWindow) Pending(windowID string) ([]SyncTicket, error) {
	return nil, errNotImplemented
}
