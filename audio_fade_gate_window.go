package task

// Admit issues one fade ticket for an audio bus on the current generation. The
// bus must stay within the per-bus ceiling and the envelope span is reserved
// from the shared budget before it becomes visible.
func (g *AudioFadeGate) Admit(busID string, from, to, samples, deadline int) (FadeTicket, error) {
	return FadeTicket{}, errNotImplemented
}

// AdmitGroup issues several fade tickets for one audio bus as a single
// admission. The whole group is accepted or rejected without a partial
// reservation.
func (g *AudioFadeGate) AdmitGroup(busID string, count, from, to, samples, deadline int) ([]FadeTicket, error) {
	return nil, errNotImplemented
}

// Advance moves the envelope of one live ticket by the given number of samples.
// Advancing past the end of the sampling window is rejected and leaves the
// current envelope in place.
func (g *AudioFadeGate) Advance(ticketID string, samples int) (FadeReceipt, error) {
	return FadeReceipt{}, errNotImplemented
}

// Settle pins one fully advanced ticket to its target envelope and charges the
// envelope span to the shared budget.
func (g *AudioFadeGate) Settle(ticketID string) (FadeReceipt, error) {
	return FadeReceipt{}, errNotImplemented
}

// Expire drops every fade ticket whose deadline is at or before the given
// frame and releases the envelope span it was holding.
func (g *AudioFadeGate) Expire(now int) FadeReport {
	return FadeReport{}
}

// Rotate starts a new generation, drops every bus and ticket of the old
// generation and clears the shared envelope budget.
func (g *AudioFadeGate) Rotate(now int) FadeReport {
	return FadeReport{}
}

// RenewTicket moves the deadline of a live ticket forward inside the policy
// window.
func (g *AudioFadeGate) RenewTicket(ticketID string, deadline int) (FadeTicket, error) {
	return FadeTicket{}, errNotImplemented
}

// ReleaseTicket cancels one live ticket and restores its bus to the starting
// envelope.
func (g *AudioFadeGate) ReleaseTicket(ticketID string) (FadeTicket, error) {
	return FadeTicket{}, errNotImplemented
}

// TicketInfo returns the public view of one fade ticket.
func (g *AudioFadeGate) TicketInfo(ticketID string) (FadeTicket, bool) {
	return FadeTicket{}, false
}

// BusInfo returns the public view of one audio bus.
func (g *AudioFadeGate) BusInfo(busID string) (BusView, bool) {
	return BusView{}, false
}

// ListBuses returns every known audio bus in identifier order.
func (g *AudioFadeGate) ListBuses() []BusView {
	return nil
}

// PendingTickets returns the unsettled fade tickets of one bus in identifier
// order.
func (g *AudioFadeGate) PendingTickets(busID string) ([]FadeTicket, error) {
	return nil, errNotImplemented
}
