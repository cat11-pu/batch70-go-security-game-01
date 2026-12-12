package task

// Admit issues one visibility lease for a queue message on the current
// generation. The message must be ready, the queue and lease ceilings must
// hold, and the message is charged to the shared in-flight budget before the
// lease becomes visible.
func (q *QueueVisibilityLease) Admit(queueID, messageID, owner string, visibility int) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// AdmitBatch issues visibility leases for several messages of one queue as a
// single delivery. Every message is leased or none is, so one busy message
// leaves the queue untouched.
func (q *QueueVisibilityLease) AdmitBatch(queueID string, messageIDs []string, owner string, visibility int) ([]LeaseView, error) {
	return nil, errNotImplemented
}

// Renew moves the visibility deadline of a live lease forward inside the
// policy window without changing its message, owner or attempt count.
func (q *QueueVisibilityLease) Renew(leaseID string, visibility int) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// LeaseInfo returns the public view of one visibility lease.
func (q *QueueVisibilityLease) LeaseInfo(leaseID string) (LeaseView, bool) {
	return LeaseView{}, false
}

// ListLeases returns every live lease of one queue in identifier order.
func (q *QueueVisibilityLease) ListLeases(queueID string) []LeaseView {
	return nil
}

// QueueInfo returns the message counts of one queue.
func (q *QueueVisibilityLease) QueueInfo(queueID string) (QueueView, bool) {
	return QueueView{}, false
}
