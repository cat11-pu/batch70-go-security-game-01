package task

// Draw releases one live ticket in its deck window and charges the ticket cost
// to the shared draw budget. A drawn or voided ticket is refused.
func (g *CardDrawGate) Draw(ticketID string) (DrawView, error) {
	return DrawView{}, errNotImplemented
}

// DrawDeck releases every live ticket of one deck window in sequence order.
func (g *CardDrawGate) DrawDeck(deckID string) (DrawView, error) {
	return DrawView{}, errNotImplemented
}

// ReleaseTicket voids one live ticket and returns its cost to the shared draw
// budget without recording a draw.
func (g *CardDrawGate) ReleaseTicket(ticketID string) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// Expire voids every ticket whose deadline is at or before the given frame.
func (g *CardDrawGate) Expire(now int) ExpireView {
	return ExpireView{}
}

// Rotate starts a new generation, drops every deck window and ticket of the
// old generation and clears the shared draw budget.
func (g *CardDrawGate) Rotate(now int) RotateView {
	return RotateView{}
}

// Budget reports the shared draw budget of the current generation.
func (g *CardDrawGate) Budget() BudgetView {
	return BudgetView{}
}
