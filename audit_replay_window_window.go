package task

// Admit replays one audit event at a sequence inside the window of its stream
// and issues a replay ticket. A sequence below the window, above the window or
// already present in the window is refused. Ticket identifiers are formed as
// streamID+"#"+sequence.
func (w *AuditReplayWindow) Admit(streamID string, seq, size, deadline int) (ReplayTicketView, error) {
	return ReplayTicketView{}, errNotImplemented
}

// AdmitRange replays a contiguous range of audit events as one admission. The
// whole range is accepted or refused without a partial window reservation.
func (w *AuditReplayWindow) AdmitRange(streamID string, fromSeq, count, size, deadline int) ([]ReplayTicketView, error) {
	return nil, errNotImplemented
}

// Expire releases every replay ticket whose deadline is at or before the given
// point, returns its unconsumed payload to the shared budget and drops the
// streams that become empty.
func (w *AuditReplayWindow) Expire(now int) (ReplayExpireView, error) {
	return ReplayExpireView{}, errNotImplemented
}

// Rotate starts a new generation, drops every live stream and ticket of the
// old generation and clears the shared replay budget.
func (w *AuditReplayWindow) Rotate(now int) (ReplayRotateView, error) {
	return ReplayRotateView{}, errNotImplemented
}

// StreamInfo returns the public view of one audit stream.
func (w *AuditReplayWindow) StreamInfo(streamID string) (StreamView, bool) {
	return StreamView{}, false
}

// ListStreams returns every live audit stream in identifier order.
func (w *AuditReplayWindow) ListStreams() []StreamView {
	return nil
}

// TicketInfo returns the public view of one replay ticket.
func (w *AuditReplayWindow) TicketInfo(ticketID string) (ReplayTicketView, bool) {
	return ReplayTicketView{}, false
}
