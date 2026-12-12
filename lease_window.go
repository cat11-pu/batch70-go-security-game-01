package task

// Admit issues one shared read ticket for a block. Readers of the same block
// share the lease while a queued writer keeps new readers out.
func (l *BlockReadLease) Admit(blockID, holderID string, deadline int) (LeaseTicket, error) {
	return LeaseTicket{}, errNotImplemented
}

// AdmitBatch issues several read tickets for one block as a single admission.
// The whole batch is accepted or rejected without a partial slot reservation.
func (l *BlockReadLease) AdmitBatch(blockID string, holderIDs []string, deadline int) ([]LeaseTicket, error) {
	return nil, errNotImplemented
}

// Settle completes one read, returns its slot and grants the oldest queued
// writer when the last reader leaves the block.
func (l *BlockReadLease) Settle(ticketID string, now int) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// Expire drops every read ticket whose deadline is at or before the given
// frame and closes write holds that ran out of time.
func (l *BlockReadLease) Expire(now int) ExpireView {
	return ExpireView{}
}

// Rotate starts a new generation, drops every block and ticket of the old
// generation and clears the shared read budget. A frozen table refuses to
// rotate.
func (l *BlockReadLease) Rotate(now int) (RotateView, error) {
	return RotateView{}, errNotImplemented
}

// RenewLease moves the deadline of a live read ticket inside the policy
// window.
func (l *BlockReadLease) RenewLease(ticketID string, deadline int) (LeaseTicket, error) {
	return LeaseTicket{}, errNotImplemented
}

// ReleaseLease abandons one live read ticket and returns its slot without
// recording a completed read.
func (l *BlockReadLease) ReleaseLease(ticketID string) (LeaseTicket, error) {
	return LeaseTicket{}, errNotImplemented
}

// AwaitWrite queues one writer behind the readers of a block, or opens a
// write hold immediately when the block has no readers.
func (l *BlockReadLease) AwaitWrite(blockID string, deadline int) (BlockView, error) {
	return BlockView{}, errNotImplemented
}

// CloseWrite ends the current write hold and hands the block to the next
// queued writer when one is waiting.
func (l *BlockReadLease) CloseWrite(blockID string, now int) (BlockView, error) {
	return BlockView{}, errNotImplemented
}

// TicketInfo returns the public view of one read ticket.
func (l *BlockReadLease) TicketInfo(ticketID string) (LeaseTicket, bool) {
	return LeaseTicket{}, false
}

// TicketsFor returns every ticket of one block, live and settled, in ticket
// order.
func (l *BlockReadLease) TicketsFor(blockID string) ([]LeaseTicket, error) {
	return nil, errNotImplemented
}
