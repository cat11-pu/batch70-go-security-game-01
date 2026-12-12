package task

// AdmitDeck starts one deck window for the given round. Only one window per
// deck exists in a generation, and the round must stay inside the policy
// range.
func (g *CardDrawGate) AdmitDeck(deckID string, round int) (DeckView, error) {
	return DeckView{}, errNotImplemented
}

// Admit admits one draw ticket into a live deck window and assigns the next
// sequence number of that window. A duplicate ticket identifier is rejected
// without touching the deck or the shared draw budget.
func (g *CardDrawGate) Admit(deckID, ticketID string, cost, deadline int) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// CloseWindow shuts one deck window for the rest of the generation. A closed
// window keeps its drawn tickets and refuses further admission and drawing.
func (g *CardDrawGate) CloseWindow(deckID string, now int) (DeckView, error) {
	return DeckView{}, errNotImplemented
}

// RenewTicket moves the deadline of a live ticket forward inside the policy
// window.
func (g *CardDrawGate) RenewTicket(ticketID string, deadline int) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// DeckInfo returns the public view of one deck window.
func (g *CardDrawGate) DeckInfo(deckID string) (DeckView, bool) {
	return DeckView{}, false
}

// ListDecks returns every live deck window in identifier order.
func (g *CardDrawGate) ListDecks() []DeckView {
	return nil
}
