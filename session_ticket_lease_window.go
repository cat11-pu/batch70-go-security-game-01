package task

// Admit grants one session lease for a login session ticket on the current
// generation. The request grant and ttl stay inside the policy range and one
// session carries at most its allowed number of live leases.
func (s *SessionTicketLease) Admit(sessionID string, requests, ttl int) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// Settle consumes request quota from one live lease and charges the same
// amount to the shared request budget. A partially consumed lease keeps its
// remaining grant.
func (s *SessionTicketLease) Settle(leaseID string, requests int) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// RenewLease records one active request on a live lease: it consumes the given
// request quota and moves the expiry forward inside the policy window.
func (s *SessionTicketLease) RenewLease(leaseID string, requests, ttl int) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// RevokeLease revokes one live lease and its session ticket, returning the
// unconsumed part of the request grant.
func (s *SessionTicketLease) RevokeLease(leaseID string) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// Expire revokes every lease whose expiry is at or before the given point,
// including its session ticket, and reports the unconsumed request quota.
func (s *SessionTicketLease) Expire(now int) ExpireView {
	return ExpireView{}
}

// Rotate starts a new generation, revokes every lease of the old generation
// with its session ticket and clears the shared request budget.
func (s *SessionTicketLease) Rotate(now int) RotateView {
	return RotateView{}
}

// LeaseInfo returns the public view of one session lease.
func (s *SessionTicketLease) LeaseInfo(leaseID string) (LeaseView, bool) {
	return LeaseView{}, false
}

// SessionInfo returns the public view of one session ticket.
func (s *SessionTicketLease) SessionInfo(sessionID string) (SessionView, bool) {
	return SessionView{}, false
}

// ListSessions returns every live session ticket in identifier order.
func (s *SessionTicketLease) ListSessions() []SessionView {
	return nil
}

// ListLeases returns every live lease of one session ticket in identifier
// order.
func (s *SessionTicketLease) ListLeases(sessionID string) []LeaseView {
	return nil
}
