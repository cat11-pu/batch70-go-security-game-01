package task

// Renew pushes the deadline of one live join lease forward inside the policy
// window and refreshes the member heartbeat.
func (m *MulticastJoinLease) Renew(ticketID string, deadline int) (JoinView, error) {
	return JoinView{}, errNotImplemented
}

// Settle ends one live join lease and returns its seats to the shared budget.
func (m *MulticastJoinLease) Settle(ticketID string) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// Release returns one live join lease to the budget without recording a
// settlement.
func (m *MulticastJoinLease) Release(ticketID string) (JoinView, error) {
	return JoinView{}, errNotImplemented
}

// Pending returns the live join leases of one group ordered by ticket
// identifier.
func (m *MulticastJoinLease) Pending(groupID string) ([]JoinView, error) {
	return nil, errNotImplemented
}

// Settled returns the settled join leases of one group ordered by ticket
// identifier.
func (m *MulticastJoinLease) Settled(groupID string) ([]JoinView, error) {
	return nil, errNotImplemented
}

// SeatUsage reports the seat usage of one multicast group.
func (m *MulticastJoinLease) SeatUsage(groupID string) (UsageView, error) {
	return UsageView{}, errNotImplemented
}
