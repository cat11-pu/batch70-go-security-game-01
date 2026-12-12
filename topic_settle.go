package task

// Settle consumes weight from one live lease and charges the same amount to the
// shared lease budget. A partially settled lease keeps its remaining weight.
func (l *TopicSubscribeLease) Settle(leaseID string, amount int) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// Expire drops every lease whose heartbeat deadline elapsed at the given tick
// and returns its unsettled weight to the shared budget.
func (l *TopicSubscribeLease) Expire(now int) ExpireView {
	return ExpireView{}
}

// Rotate starts a new generation, drops every lease of the old generation and
// clears the shared lease budget.
func (l *TopicSubscribeLease) Rotate(now int) RotateView {
	return RotateView{}
}

// GroupInfo returns the public view of one consumer-group topic.
func (l *TopicSubscribeLease) GroupInfo(groupID, topicID string) (GroupView, bool) {
	return GroupView{}, false
}

// CompareBudget reports the lease records compared by the latest settlement and
// the configured ceiling.
func (l *TopicSubscribeLease) CompareBudget() (int64, int64) {
	return 0, 0
}
