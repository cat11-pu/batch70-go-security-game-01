package task

// Admit issues one progress ticket for a boss kill inside a dungeon run. The
// run must stay within the per-run ceiling and the ticket weight is reserved
// from the shared budget before the ticket becomes visible.
func (w *DungeonProgressWindow) Admit(runID, bossID string, weight, hold int) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// AdmitBatch issues several progress tickets for one run as a single
// admission. The whole batch is accepted or rejected without a partial
// reservation.
func (w *DungeonProgressWindow) AdmitBatch(runID string, count, weight, hold int) ([]TicketView, error) {
	return nil, errNotImplemented
}

// ExtendHold moves the deadline of a live progress ticket forward inside the
// policy window.
func (w *DungeonProgressWindow) ExtendHold(ticketID string, hold int) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// ReleaseTicket returns the unsettled weight of one live ticket to the shared
// progress budget.
func (w *DungeonProgressWindow) ReleaseTicket(ticketID string) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// RunInfo returns the public view of one dungeon run window.
func (w *DungeonProgressWindow) RunInfo(runID string) (RunView, bool) {
	return RunView{}, false
}

// ListRuns returns every live dungeon run in identifier order.
func (w *DungeonProgressWindow) ListRuns() []RunView {
	return nil
}

// ListTickets returns every live progress ticket of one run in identifier
// order.
func (w *DungeonProgressWindow) ListTickets(runID string) []TicketView {
	return nil
}

// TicketInfo returns the public view of one progress ticket.
func (w *DungeonProgressWindow) TicketInfo(ticketID string) (TicketView, bool) {
	return TicketView{}, false
}

// Occupancy reports how much of the shared progress budget is in use.
func (w *DungeonProgressWindow) Occupancy() int {
	return 0
}
