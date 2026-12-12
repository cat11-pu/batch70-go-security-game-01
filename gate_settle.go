package task

// Settle closes one admission ticket and releases its connection lease. A
// ticket that was already settled, expired, or issued under another generation
// is rejected without touching the lease.
func (g *ConnectionAdmissionGate) Settle(ticketID string, now int64) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// SettledTickets reports how many tickets have been settled.
func (g *ConnectionAdmissionGate) SettledTickets() int {
	return 0
}

// ExpiredTickets reports how many tickets have expired.
func (g *ConnectionAdmissionGate) ExpiredTickets() int {
	return 0
}

// Stats returns a copy of the counters kept by the gate.
func (g *ConnectionAdmissionGate) Stats() GateStats {
	return GateStats{}
}

// Snapshot renders the gate state as an opaque payload. The serialized
// structure stays private; callers only carry the bytes between instances.
func (g *ConnectionAdmissionGate) Snapshot() []byte {
	return nil
}

// Restore replaces the state of the gate from an opaque payload produced by
// Snapshot, rejecting any malformed payload as a whole.
func (g *ConnectionAdmissionGate) Restore(data []byte) error {
	return errNotImplemented
}
