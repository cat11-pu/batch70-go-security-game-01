package task

// Admit queues one player in a match segment and reserves a seat with a short
// lease. A player already holding a seat in the same segment is rejected, and
// the segment watermark and the shared queue capacity both bound the entry.
func (g *MatchQueueGate) Admit(req QueueRequest, now int64) (SeatView, error) {
	return SeatView{}, errNotImplemented
}

// AdmitGroup queues several seats for one player as a single entry. The whole
// group is accepted or rejected without a partial reservation.
func (g *MatchQueueGate) AdmitGroup(req QueueRequest, count int, now int64) ([]SeatView, error) {
	return nil, errNotImplemented
}

// Renew extends one active seat lease by one policy TTL without touching the
// segment watermark or the queue capacity.
func (g *MatchQueueGate) Renew(seatID string, now int64) (SeatView, error) {
	return SeatView{}, errNotImplemented
}

// Release removes one player from the queue without recording a settlement.
func (g *MatchQueueGate) Release(seatID string) (SeatView, error) {
	return SeatView{}, errNotImplemented
}

// Expire closes every seat whose expiry is at or before the given clock
// reading and requeues its player in the same segment.
func (g *MatchQueueGate) Expire(now int64) ExpireView {
	return ExpireView{}
}

// Rotate starts a new generation, drops every seat of the old generation and
// clears the queue capacity.
func (g *MatchQueueGate) Rotate(now int64) RotateView {
	return RotateView{}
}

// SeatInfo returns the public view of one queue seat.
func (g *MatchQueueGate) SeatInfo(seatID string) (SeatView, bool) {
	return SeatView{}, false
}

// ListSeats returns every live seat of one segment in identifier order.
func (g *MatchQueueGate) ListSeats(segmentID string) []SeatView {
	return nil
}
