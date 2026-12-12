package task

// Redeem settles one admission ticket. A ticket is settled at most once and
// each settlement takes exactly one unit from the lease budget.
func (w *CertLeaseWindow) Redeem(ticketID string) (Settlement, error) {
	return Settlement{}, errNotImplemented
}

// Settle resolves one rotation window by promoting the candidate fingerprint to
// the next generation and withdrawing the previous primary fingerprint.
func (w *CertLeaseWindow) Settle(windowID string) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// Expire ends one active rotation window without promoting its candidate.
func (w *CertLeaseWindow) Expire(windowID string) (WindowView, error) {
	return WindowView{}, errNotImplemented
}

// ExpireLease ends one lease at its term, voiding its tickets and windows.
func (w *CertLeaseWindow) ExpireLease(leaseID string) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// Revoke ends one lease immediately and blocks every admission and redemption
// under it.
func (w *CertLeaseWindow) Revoke(leaseID string) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// TicketOf returns the public view of one admission ticket.
func (w *CertLeaseWindow) TicketOf(ticketID string) (TicketView, bool) {
	return TicketView{}, false
}

// TicketsOf lists the admission tickets of one lease in issue order.
func (w *CertLeaseWindow) TicketsOf(leaseID string) []TicketView {
	return nil
}

// FreezeState returns an opaque snapshot of the lease window. Only identifiers,
// counters, policy and statistics are part of the snapshot contract.
func (w *CertLeaseWindow) FreezeState() ([]byte, error) {
	return nil, errNotImplemented
}

// ThawState restores a snapshot produced by FreezeState. A malformed snapshot
// is rejected without changing the current lease window.
func (w *CertLeaseWindow) ThawState(data []byte) error {
	return errNotImplemented
}
