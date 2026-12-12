package task

// TicketInfo returns the public view of one path ticket.
func (g *PathRequestGate) TicketInfo(ticketID string) (PathTicket, bool) {
	return PathTicket{}, false
}

// TicketsFor returns every ticket of one grid batch in seat order.
func (g *PathRequestGate) TicketsFor(batchID string) ([]PathTicket, error) {
	return nil, errNotImplemented
}

// BatchInfo returns the public view of one grid batch.
func (g *PathRequestGate) BatchInfo(batchID string) (BatchView, bool) {
	return BatchView{}, false
}

// ListBatches returns every grid batch ordered by batch identifier.
func (g *PathRequestGate) ListBatches() []BatchView {
	return nil
}

// Queue returns the path requests parked behind one grid batch in arrival
// order.
func (g *PathRequestGate) Queue(batchID string) ([]QueuedRequest, error) {
	return nil, errNotImplemented
}

// QueueLen reports how many path requests are parked behind one grid batch.
func (g *PathRequestGate) QueueLen(batchID string) (int, error) {
	return 0, errNotImplemented
}

// SeatUsage reports the compute seats occupied in one grid batch.
func (g *PathRequestGate) SeatUsage(batchID string) (SeatUsageView, error) {
	return SeatUsageView{}, errNotImplemented
}

// OldestTicket returns the ticket that has held its seat longest in one grid
// batch.
func (g *PathRequestGate) OldestTicket(batchID string) (PathTicket, bool) {
	return PathTicket{}, false
}
