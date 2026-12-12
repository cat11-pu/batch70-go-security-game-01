package task

// Admit reserves one connection lease for the request key and issues a fresh
// settlement ticket. A ready gate admits at most one active lease per
// connection key and never exceeds the per-peer, lease, or ticket ceilings.
func (g *ConnectionAdmissionGate) Admit(req AdmitRequest, now int64) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// Expire reclaims every lease and ticket whose expiry elapsed at the given
// time and reports how many leases were dropped.
func (g *ConnectionAdmissionGate) Expire(now int64) (int, error) {
	return 0, errNotImplemented
}

// Rotate closes every lease and ticket of the current generation and starts a
// new generation for subsequent admissions.
func (g *ConnectionAdmissionGate) Rotate(now int64) (uint64, error) {
	return 0, errNotImplemented
}

// FreezeState stops new admissions while leaving pending tickets settleable.
func (g *ConnectionAdmissionGate) FreezeState(now int64) error {
	return errNotImplemented
}

// ThawState resumes admissions after a freeze.
func (g *ConnectionAdmissionGate) ThawState(now int64) error {
	return errNotImplemented
}

// LeaseOf returns the lease held for one connection key.
func (g *ConnectionAdmissionGate) LeaseOf(connKey string) (LeaseView, bool) {
	return LeaseView{}, false
}

// TicketOf returns one admission ticket by identifier.
func (g *ConnectionAdmissionGate) TicketOf(ticketID string) (TicketView, bool) {
	return TicketView{}, false
}

// LeaseCount reports how many lease records the gate tracks.
func (g *ConnectionAdmissionGate) LeaseCount() int {
	return 0
}

// ActiveLeases reports how many leases currently hold a connection.
func (g *ConnectionAdmissionGate) ActiveLeases() int {
	return 0
}

// TicketCount reports how many ticket records the gate tracks.
func (g *ConnectionAdmissionGate) TicketCount() int {
	return 0
}

// PendingTickets reports how many tickets still wait for settlement.
func (g *ConnectionAdmissionGate) PendingTickets() int {
	return 0
}

// PeerCount reports how many peers hold at least one active lease.
func (g *ConnectionAdmissionGate) PeerCount() int {
	return 0
}

// PeerLeases reports how many active leases one peer holds.
func (g *ConnectionAdmissionGate) PeerLeases(peer string) int {
	return 0
}

// LeaseIDs lists the connection keys with a lease record in stable order.
func (g *ConnectionAdmissionGate) LeaseIDs() []string {
	return nil
}

// OldestExpiry reports the earliest lease expiry the gate tracks, or zero
// when no lease is live.
func (g *ConnectionAdmissionGate) OldestExpiry() int64 {
	return 0
}
