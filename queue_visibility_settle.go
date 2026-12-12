package task

// Settle confirms one visibility lease and pins its message as confirmed. The
// lease leaves the in-flight budget exactly once, and the confirmation reports
// how many same-queue lease records it inspected.
func (q *QueueVisibilityLease) Settle(leaseID string) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// Expire returns every message whose visibility deadline is at or before the
// given point to the ready state and counts it as redelivered.
func (q *QueueVisibilityLease) Expire(now int) ExpireView {
	return ExpireView{}
}

// Rotate starts a new generation, returns every in-flight message of the old
// generation to the ready state and clears the in-flight budget.
func (q *QueueVisibilityLease) Rotate(now int) RotateView {
	return RotateView{}
}

// MessageInfo returns the public view of one queue message.
func (q *QueueVisibilityLease) MessageInfo(queueID, messageID string) (MessageView, bool) {
	return MessageView{}, false
}

// ListMessages returns every message of one queue in identifier order.
func (q *QueueVisibilityLease) ListMessages(queueID string) []MessageView {
	return nil
}
