package task

// Admit places one snapshot request on a volume lease at the current
// generation. The volume must stay within the per-volume ceiling, the request
// must fit the shared budget and the reservation is visible before the ticket
// is returned.
func (l *SnapshotLease) Admit(request SnapshotRequest, at int64) (SnapshotTicketView, error) {
	return SnapshotTicketView{}, errNotImplemented
}

// AdmitBatch places several snapshot requests as one admission. The whole batch
// is accepted or rejected without a partial reservation.
func (l *SnapshotLease) AdmitBatch(requests []SnapshotRequest, at int64) ([]SnapshotTicketView, error) {
	return nil, errNotImplemented
}

// RenewLease advances the creation progress of one live ticket and extends its
// deadline by one policy life. Progress may only move forward.
func (l *SnapshotLease) RenewLease(ticketID string, progress int, at int64) (RenewView, error) {
	return RenewView{}, errNotImplemented
}

// Settle completes one snapshot whose creation progress reached the reserved
// volume and releases the volume lease. A partially created ticket is refused.
func (l *SnapshotLease) Settle(ticketID string, at int64) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// Expire drops every live ticket whose deadline elapsed at the given time and
// returns its reservation to the shared budget.
func (l *SnapshotLease) Expire(at int64) ExpireView {
	return ExpireView{}
}

// Rotate starts a new generation, drops every ticket of the old generation and
// clears the shared byte budget.
func (l *SnapshotLease) Rotate(at int64) RotateView {
	return RotateView{}
}

// Abandon gives up one live ticket without completing the snapshot and returns
// its reservation to the shared budget.
func (l *SnapshotLease) Abandon(ticketID, reason string, at int64) (SnapshotTicketView, error) {
	return SnapshotTicketView{}, errNotImplemented
}

// LeaseInfo returns the public view of one volume lease.
func (l *SnapshotLease) LeaseInfo(volumeID string) (LeaseView, bool) {
	return LeaseView{}, false
}

// TicketInfo returns the public view of one snapshot ticket.
func (l *SnapshotLease) TicketInfo(ticketID string) (SnapshotTicketView, bool) {
	return SnapshotTicketView{}, false
}

// TicketsOf lists every snapshot ticket charged to one volume in identifier
// order.
func (l *SnapshotLease) TicketsOf(volumeID string) []string {
	return nil
}

// ListLeases returns every live volume lease in identifier order.
func (l *SnapshotLease) ListLeases() []LeaseView {
	return nil
}
