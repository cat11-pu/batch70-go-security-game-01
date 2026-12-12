package task

// Admit opens a catchup ticket for one replica key on the current generation
// and reserves its lag from the shared catchup budget. The replica must stay
// inside the per-replica ceiling and the lag must fit the policy window.
func (w *ReplicaCatchupWindow) Admit(replicaID string, from, to, batches, deadline int) (CatchupTicket, error) {
	return CatchupTicket{}, errNotImplemented
}

// AdmitBatch opens several catchup tickets for one replica as a single
// admission. The whole batch is accepted or rejected without a partial
// reservation.
func (w *ReplicaCatchupWindow) AdmitBatch(replicaID string, count, from, to, batches, deadline int) ([]CatchupTicket, error) {
	return nil, errNotImplemented
}

// Advance moves the pulled position of one live ticket forward inside its
// ticket window and charges the same distance to the shared catchup budget.
func (w *ReplicaCatchupWindow) Advance(ticketID string, position int) (AdvanceView, error) {
	return AdvanceView{}, errNotImplemented
}

// Settle closes one caught-up ticket, releases the unused reserve and turns the
// replica readable.
func (w *ReplicaCatchupWindow) Settle(ticketID string) (SettleReceipt, error) {
	return SettleReceipt{}, errNotImplemented
}

// Expire releases every ticket whose deadline is at or before the given
// position and returns the reserve each ticket still holds.
func (w *ReplicaCatchupWindow) Expire(now int) ExpireView {
	return ExpireView{}
}

// Rotate starts a new generation, drops every ticket of the old generation and
// clears the shared catchup budget.
func (w *ReplicaCatchupWindow) Rotate(now int) RotateView {
	return RotateView{}
}

// TicketInfo returns the public view of one catchup ticket.
func (w *ReplicaCatchupWindow) TicketInfo(ticketID string) (CatchupTicket, bool) {
	return CatchupTicket{}, false
}

// WindowInfo returns the public view of one replica window.
func (w *ReplicaCatchupWindow) WindowInfo(replicaID string) (WindowView, bool) {
	return WindowView{}, false
}

// ListWindows returns every live replica window ordered by replica identifier.
func (w *ReplicaCatchupWindow) ListWindows() []WindowView {
	return nil
}

// Pending returns the unsettled tickets of one replica ordered by ticket
// identifier.
func (w *ReplicaCatchupWindow) Pending(replicaID string) ([]CatchupTicket, error) {
	return nil, errNotImplemented
}

// CaughtUp reports whether a replica has reached its target position.
func (w *ReplicaCatchupWindow) CaughtUp(replicaID string) (bool, bool) {
	return false, false
}

// RemainingLag returns how far one replica still is from its target.
func (w *ReplicaCatchupWindow) RemainingLag(replicaID string) (int, bool) {
	return 0, false
}

// CompareBudget reports the ticket records compared by the latest advance and
// the configured ceiling.
func (w *ReplicaCatchupWindow) CompareBudget() (int64, int64) {
	return 0, 0
}
