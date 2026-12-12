package task

// Admit issues one half-open handshake lease for a peer key on the current
// generation, reserving its cost from the shared budget before the lease
// becomes visible.
func (g *HandshakeAdmissionGate) Admit(peer string, reserved, deadline int) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// CompleteHandshake promotes one half-open lease and issues its completion
// ticket. A promoted lease cannot be promoted again.
func (g *HandshakeAdmissionGate) CompleteHandshake(leaseID string) (CompleteView, error) {
	return CompleteView{}, errNotImplemented
}

// RenewLease moves the deadline of a half-open lease forward inside the policy
// window.
func (g *HandshakeAdmissionGate) RenewLease(leaseID string, deadline int) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// ReleaseLease closes one half-open lease and returns its reserved cost to the
// shared budget.
func (g *HandshakeAdmissionGate) ReleaseLease(leaseID string) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// Expire clears every half-open lease whose deadline is at or before the given
// tick and returns its reserved cost to the shared budget.
func (g *HandshakeAdmissionGate) Expire(now int) ExpireView {
	return ExpireView{}
}

// LeaseInfo returns the public view of one handshake lease.
func (g *HandshakeAdmissionGate) LeaseInfo(leaseID string) (LeaseView, bool) {
	return LeaseView{}, false
}

// TicketInfo returns the public view of one completion ticket.
func (g *HandshakeAdmissionGate) TicketInfo(ticketID string) (TicketView, bool) {
	return TicketView{}, false
}

// PendingTickets returns the unsettled completion tickets of one lease in
// identifier order.
func (g *HandshakeAdmissionGate) PendingTickets(leaseID string) ([]TicketView, error) {
	return nil, errNotImplemented
}

// ListLeases returns every live lease in identifier order.
func (g *HandshakeAdmissionGate) ListLeases() []LeaseView {
	return nil
}

// HalfOpenLeases counts the leases that have not been promoted yet.
func (g *HandshakeAdmissionGate) HalfOpenLeases() int {
	return 0
}

// PromotedTickets counts the completion tickets issued on the current
// generation.
func (g *HandshakeAdmissionGate) PromotedTickets() int {
	return 0
}

// PeerCount counts the distinct peers holding a live lease.
func (g *HandshakeAdmissionGate) PeerCount() int {
	return 0
}

// OldestLeaseExpiry reports the earliest deadline among half-open leases, or
// zero when none is half-open.
func (g *HandshakeAdmissionGate) OldestLeaseExpiry() int {
	return 0
}
