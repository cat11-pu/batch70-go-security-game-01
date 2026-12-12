package task

// Admit joins one member into a multicast group and reserves the requested
// seats on the current generation. A member already holding a live lease in
// the group is rejected without touching the membership.
func (m *MulticastJoinLease) Admit(groupID, memberID string, seats, deadline int) (JoinView, error) {
	return JoinView{}, errNotImplemented
}

// Expire removes every member whose lease deadline is at or before the given
// tick from its group and returns the seats to the shared budget.
func (m *MulticastJoinLease) Expire(now int) ExpireView {
	return ExpireView{}
}

// Rotate advances the lease to a newer generation, drops every join lease of
// the old generation and clears the shared seat budget.
func (m *MulticastJoinLease) Rotate(generation uint64) (RotateView, error) {
	return RotateView{}, errNotImplemented
}

// GroupInfo returns the public view of one multicast group.
func (m *MulticastJoinLease) GroupInfo(groupID string) (GroupView, bool) {
	return GroupView{}, false
}

// ListGroups returns every multicast group in identifier order.
func (m *MulticastJoinLease) ListGroups() []GroupView {
	return nil
}

// TicketInfo returns the public view of one join lease.
func (m *MulticastJoinLease) TicketInfo(ticketID string) (JoinView, bool) {
	return JoinView{}, false
}

// TicketsFor returns the live join leases of one group in identifier order.
func (m *MulticastJoinLease) TicketsFor(groupID string) ([]JoinView, error) {
	return nil, errNotImplemented
}

// Members returns the active membership of one group ordered by member
// identifier.
func (m *MulticastJoinLease) Members(groupID string) ([]MemberView, error) {
	return nil, errNotImplemented
}
