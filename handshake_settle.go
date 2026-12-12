package task

// Settle consumes cost from one completion ticket and charges the same amount
// to the shared handshake budget.
func (g *HandshakeAdmissionGate) Settle(ticketID string, amount int) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// Rotate starts a new generation, drops every lease and ticket of the old
// generation and clears the shared handshake budget.
func (g *HandshakeAdmissionGate) Rotate(now int) RotateView {
	return RotateView{}
}

// ReleaseTicket returns the unsettled cost of one completion ticket to the
// shared budget.
func (g *HandshakeAdmissionGate) ReleaseTicket(ticketID string) (TicketView, error) {
	return TicketView{}, errNotImplemented
}
