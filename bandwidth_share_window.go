package task

// Admit lends a bandwidth share to one stream session and issues a lease on
// the current generation. The session must stay inside its per-stream ceiling
// and the share is reserved from the shared budget before the lease becomes
// visible.
func (b *BandwidthLease) Admit(streamID string, share, deadline int) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// Renew pushes the deadline of one live lease forward inside the policy window
// and refreshes the session heartbeat.
func (b *BandwidthLease) Renew(ticketID string, deadline int) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// Expire degrades every lease whose deadline is at or before the given tick to
// the policy floor and returns the difference to the shared budget.
func (b *BandwidthLease) Expire(now int) ExpireView {
	return ExpireView{}
}

// Rotate advances the lease to a newer generation, drops every lease of the
// old generation and clears the shared budget.
func (b *BandwidthLease) Rotate(generation uint64) (RotateView, error) {
	return RotateView{}, errNotImplemented
}

// StreamInfo returns the public view of one stream session.
func (b *BandwidthLease) StreamInfo(streamID string) (StreamView, bool) {
	return StreamView{}, false
}

// ListStreams returns every stream session in identifier order.
func (b *BandwidthLease) ListStreams() []StreamView {
	return nil
}

// TicketInfo returns the public view of one bandwidth lease.
func (b *BandwidthLease) TicketInfo(ticketID string) (LeaseView, bool) {
	return LeaseView{}, false
}

// TicketsFor returns the issued leases of one stream session in identifier
// order.
func (b *BandwidthLease) TicketsFor(streamID string) ([]LeaseView, error) {
	return nil, errNotImplemented
}

// Degraded reports whether one stream session currently sits at the policy
// floor.
func (b *BandwidthLease) Degraded(streamID string) (bool, bool) {
	return false, false
}
