package task

// Admit admits one placement ticket into a cell window and assigns the next
// sequence number of that cell. A duplicate ticket identifier is rejected
// without touching the cell or the shared footprint budget.
func (w *BuildPlaceWindow) Admit(cellID, ticketID string, footprint, hold int) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// AdmitBatch admits several tickets into one cell window as a single
// placement. The whole batch is accepted or rejected without a partial
// reservation.
func (w *BuildPlaceWindow) AdmitBatch(cellID string, count, footprint, hold int) ([]TicketView, error) {
	return nil, errNotImplemented
}

// Settle settles every live ticket of one cell window whose sequence is at
// most the given sequence and charges the occupied footprint to the shared
// budget. The cell sequence only moves forward.
func (w *BuildPlaceWindow) Settle(cellID string, uptoSeq int) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// SettleAll settles every live cell window at the given frame and reports the
// footprint charged across the grid.
func (w *BuildPlaceWindow) SettleAll(now int) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// Expire releases every ticket whose hold is at or before the given frame.
func (w *BuildPlaceWindow) Expire(now int) ExpireView {
	return ExpireView{}
}

// Rotate starts a new generation, drops every cell window and ticket of the
// old generation and clears the shared footprint budget.
func (w *BuildPlaceWindow) Rotate(now int) RotateView {
	return RotateView{}
}

// ExtendHold moves the hold of a live ticket forward inside the policy window.
func (w *BuildPlaceWindow) ExtendHold(cellID, ticketID string, hold int) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// ReleaseTicket returns the footprint of one unsettled ticket to the shared
// budget.
func (w *BuildPlaceWindow) ReleaseTicket(cellID, ticketID string) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// SetCellCapacity replaces the ticket ceiling of one cell window.
func (w *BuildPlaceWindow) SetCellCapacity(cellID string, capacity int) (CellView, error) {
	return CellView{}, errNotImplemented
}

// CloseCell shuts one cell window for the rest of the generation. A closed
// cell keeps its settled footprint and refuses further placement tickets.
func (w *BuildPlaceWindow) CloseCell(cellID string, now int) (CellView, error) {
	return CellView{}, errNotImplemented
}
