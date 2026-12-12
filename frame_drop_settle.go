package task

// Admit admits one delivered frame into the queue of its window and issues the
// matching delivery ticket. When the queue already sits at its watermark, the
// oldest frame is settled and dropped to make room.
func (g *FrameDropGate) Admit(windowID, frameID string, keyframe bool, due int) (DeliveryTicket, error) {
	return DeliveryTicket{}, errNotImplemented
}

// AdmitBatch admits several frames of one queue as a single batch. The whole
// batch fits under the watermark or is rejected without a partial drop.
func (g *FrameDropGate) AdmitBatch(windowID string, frameIDs []string, keyframes, due int) ([]DeliveryTicket, error) {
	return nil, errNotImplemented
}

// Settle marks one delivery ticket as presented by the compositor and reports
// how many older frames had to be dropped to reach it.
func (g *FrameDropGate) Settle(ticketID string) (SettleReceipt, error) {
	return SettleReceipt{}, errNotImplemented
}

// Expire settles and drops every pending ticket whose due frame is at or
// before the supplied time.
func (g *FrameDropGate) Expire(now int) (DropReport, error) {
	return DropReport{}, errNotImplemented
}

// Rotate advances the gate to a newer generation, settling every pending
// ticket of the previous generation.
func (g *FrameDropGate) Rotate(now int) (DropReport, error) {
	return DropReport{}, errNotImplemented
}

// DropOldest settles and drops the oldest frame of one queue.
func (g *FrameDropGate) DropOldest(windowID string) (SettleReceipt, error) {
	return SettleReceipt{}, errNotImplemented
}

// SetWatermark changes the waterline of one queue inside the policy ceiling.
func (g *FrameDropGate) SetWatermark(windowID string, depth int) (QueueView, error) {
	return QueueView{}, errNotImplemented
}

// QueueInfo returns the public view of one presentation queue.
func (g *FrameDropGate) QueueInfo(windowID string) (QueueView, bool) {
	return QueueView{}, false
}

// ListQueues returns every presentation queue ordered by queue identifier.
func (g *FrameDropGate) ListQueues() []QueueView {
	return nil
}

// TicketInfo returns the public view of one delivery ticket.
func (g *FrameDropGate) TicketInfo(ticketID string) (DeliveryTicket, bool) {
	return DeliveryTicket{}, false
}

// Pending returns the pending tickets of one queue ordered by position.
func (g *FrameDropGate) Pending(windowID string) ([]DeliveryTicket, error) {
	return nil, errNotImplemented
}

// OldestFrame returns the frame identifier at the head of one queue.
func (g *FrameDropGate) OldestFrame(windowID string) (string, bool) {
	return "", false
}

// CompareCount returns the number of ticket records compared so far.
func (g *FrameDropGate) CompareCount() int64 {
	return 0
}
