package task

// Admit places one correction ticket into the sync window of its playback
// position. A window that already holds an unsettled ticket in the same
// generation rejects the request without touching its offset.
func (g *VideoSyncGate) Admit(windowID string, position, drift int) (SyncTicket, error) {
	return SyncTicket{}, errNotImplemented
}

// Settle applies part of the ticket drift to the window offset. The settle is
// rejected when the offset would pass the policy ceiling, and the remaining
// drift stays on the ticket.
func (g *VideoSyncGate) Settle(ticketID string, amount int) (SyncSettle, error) {
	return SyncSettle{}, errNotImplemented
}

// Expire drops every window whose playback position fell behind the given
// one and returns the drift still held by its tickets.
func (g *VideoSyncGate) Expire(position int) ExpireReport {
	return ExpireReport{}
}

// Rotate starts a new generation and drops every window and ticket of the old
// one.
func (g *VideoSyncGate) Rotate(position int) RotateReport {
	return RotateReport{}
}

// Rearrange folds the window offset into the frame order, clears the offset
// and drops the tickets that were admitted against the old frame order.
func (g *VideoSyncGate) Rearrange(windowID string) (RearrangeReport, error) {
	return RearrangeReport{}, errNotImplemented
}

// WindowInfo returns the public view of one sync window.
func (g *VideoSyncGate) WindowInfo(windowID string) (SyncWindowView, bool) {
	return SyncWindowView{}, false
}

// TicketInfo returns the public view of one correction ticket.
func (g *VideoSyncGate) TicketInfo(ticketID string) (SyncTicket, bool) {
	return SyncTicket{}, false
}

// ListWindows returns every sync window ordered by playback position and then
// by window identifier.
func (g *VideoSyncGate) ListWindows() []SyncWindowView {
	return nil
}

// Pending returns the unsettled correction tickets of one window ordered by
// ticket identifier.
func (g *VideoSyncGate) Pending(windowID string) ([]SyncTicket, error) {
	return nil, errNotImplemented
}

// TicketCount returns the number of live correction tickets.
func (g *VideoSyncGate) TicketCount() int {
	return 0
}
