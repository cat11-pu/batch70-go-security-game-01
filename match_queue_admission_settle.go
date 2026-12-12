package task

// Settle confirms the match behind one seat, removes the player from the queue
// and releases the reserved capacity. A settled, expired, released, or
// old-generation seat is rejected without touching the queue.
func (g *MatchQueueGate) Settle(seatID string, now int64) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// SettleSegment confirms every live seat of one segment in identifier order.
func (g *MatchQueueGate) SettleSegment(segmentID string, now int64) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// QueueInfo returns the queue of one match segment.
func (g *MatchQueueGate) QueueInfo(segmentID string) (QueueView, bool) {
	return QueueView{}, false
}

// ListQueues returns every live segment queue in identifier order.
func (g *MatchQueueGate) ListQueues() []QueueView {
	return nil
}

// SegmentInfo returns the public view of one match segment.
func (g *MatchQueueGate) SegmentInfo(segmentID string) (SegmentView, bool) {
	return SegmentView{}, false
}

// PlayerInfo returns the public view of one queued player.
func (g *MatchQueueGate) PlayerInfo(playerID string) (PlayerView, bool) {
	return PlayerView{}, false
}

// PendingSeats reports how many seat leases still wait for settlement.
func (g *MatchQueueGate) PendingSeats() int {
	return 0
}

// OldestExpiry reports the earliest live seat expiry, or zero when no seat is
// pending.
func (g *MatchQueueGate) OldestExpiry() int64 {
	return 0
}
