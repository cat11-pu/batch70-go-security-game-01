package task

// Settle consumes undelivered notification cost from one live alert and
// charges the same amount to the shared notification budget. The first
// settlement marks the alert as notified so its recovery can be emitted later.
func (w *AlertDedupWindow) Settle(alertID string, units int) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// SettleBatch settles every live alert of one label group for the same amount,
// in descending severity, and returns the settlements. The whole batch is
// accepted or rejected without a partial charge.
func (w *AlertDedupWindow) SettleBatch(groupID string, perAlert int) ([]SettleView, error) {
	return nil, errNotImplemented
}

// Silence moves the silence deadline of one label group forward. Alerts from
// the same source are rejected until that point is reached.
func (w *AlertDedupWindow) Silence(groupID string, until int) (GroupView, error) {
	return GroupView{}, errNotImplemented
}

// Acknowledge marks one alert as handled. An acknowledged alert accepts no
// further settlement and emits no recovery notification.
func (w *AlertDedupWindow) Acknowledge(alertID string) (AlertView, error) {
	return AlertView{}, errNotImplemented
}

// GroupInfo returns the public view of one label group.
func (w *AlertDedupWindow) GroupInfo(groupID string) (GroupView, bool) {
	return GroupView{}, false
}

// ListGroups returns every live label group in identifier order.
func (w *AlertDedupWindow) ListGroups() []GroupView {
	return nil
}

// Pending reports how many live alerts are not yet fully settled.
func (w *AlertDedupWindow) Pending() int {
	return 0
}
