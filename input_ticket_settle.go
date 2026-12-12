package task

// TicketInfo returns the public view of one input ticket.
func (b *InputBufferWindow) TicketInfo(ticketID string) (InputTicket, bool) {
	return InputTicket{}, false
}

// TicketsFor returns every ticket of one device ordered by sequence.
func (b *InputBufferWindow) TicketsFor(deviceID string) ([]InputTicket, error) {
	return nil, errNotImplemented
}

// RevokeTicket withdraws one pending ticket before it is settled.
func (b *InputBufferWindow) RevokeTicket(ticketID string) (InputTicket, error) {
	return InputTicket{}, errNotImplemented
}

// Budget reports the frame and compare counters of the latest admission.
func (b *InputBufferWindow) Budget() BudgetView {
	return BudgetView{}
}

// CompareCount returns the number of ticket records compared so far.
func (b *InputBufferWindow) CompareCount() int64 {
	return 0
}
