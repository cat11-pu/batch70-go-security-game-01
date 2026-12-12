package task

// Admit lends the requested units against one connection key and issues a
// lease ticket on the current generation. The key must stay inside its lease
// ceiling and the units are reserved from the shared pool budget before the
// lease becomes visible.
func (p *ConnPoolLease) Admit(connID string, units, deadline int) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// Settle closes one issued lease, returns its whole reservation to the shared
// budget and records how many of those units were actually used.
func (p *ConnPoolLease) Settle(ticketID string, used int) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// ReleaseTicket returns one issued lease to the pool without recording a
// settlement.
func (p *ConnPoolLease) ReleaseTicket(ticketID string) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// Renew moves the deadline of one live lease forward inside the policy window.
func (p *ConnPoolLease) Renew(ticketID string, deadline int) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// Expire reclaims every lease whose deadline is at or before the given tick
// and returns its units to the shared budget.
func (p *ConnPoolLease) Expire(now int) ExpireView {
	return ExpireView{}
}

// Rotate advances the pool to a newer generation, drops every lease of the old
// generation and clears the shared budget.
func (p *ConnPoolLease) Rotate(generation uint64) (RotateView, error) {
	return RotateView{}, errNotImplemented
}

// ConnInfo returns the public view of one connection key.
func (p *ConnPoolLease) ConnInfo(connID string) (ConnView, bool) {
	return ConnView{}, false
}

// ListConns returns every connection key in identifier order.
func (p *ConnPoolLease) ListConns() []ConnView {
	return nil
}

// TicketInfo returns the public view of one connection lease.
func (p *ConnPoolLease) TicketInfo(ticketID string) (LeaseView, bool) {
	return LeaseView{}, false
}

// TicketsFor returns the issued leases of one connection key in identifier
// order.
func (p *ConnPoolLease) TicketsFor(connID string) ([]LeaseView, error) {
	return nil, errNotImplemented
}
