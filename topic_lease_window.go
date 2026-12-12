package task

// Admit issues one subscription lease for a consumer-group topic partition on
// the current generation. The partition key must not hold another live lease,
// and the lease weight is reserved from the shared budget before the lease
// becomes visible.
func (l *TopicSubscribeLease) Admit(groupID, topicID, partition string, weight, deadline int) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// AdmitBatch issues several subscription leases for one consumer-group topic as
// a single admission. The whole batch is accepted or rejected without a partial
// reservation.
func (l *TopicSubscribeLease) AdmitBatch(groupID, topicID string, count, weight, deadline int) ([]LeaseView, error) {
	return nil, errNotImplemented
}

// RenewSubscription moves the heartbeat deadline of a live lease forward inside
// the policy window.
func (l *TopicSubscribeLease) RenewSubscription(leaseID string, deadline int) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// ReleaseSubscription returns the unsettled weight of one live lease to the
// shared budget and drops the lease.
func (l *TopicSubscribeLease) ReleaseSubscription(leaseID string) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// SubscriptionInfo returns the public view of one subscription lease.
func (l *TopicSubscribeLease) SubscriptionInfo(leaseID string) (LeaseView, bool) {
	return LeaseView{}, false
}

// SubscriptionsFor returns every live lease of one consumer-group topic in
// lease identifier order.
func (l *TopicSubscribeLease) SubscriptionsFor(groupID, topicID string) ([]LeaseView, error) {
	return nil, errNotImplemented
}

// ListGroups returns every consumer-group topic in identifier order.
func (l *TopicSubscribeLease) ListGroups() []GroupView {
	return nil
}
