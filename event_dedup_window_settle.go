package task

// Settle consumes undelivered weight from one live ticket and charges the same
// amount to the shared dedup budget. A partially settled ticket keeps its
// remaining weight.
func (w *EventDedupWindow) Settle(ticketID string, units int) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// SettleBatch settles every live ticket of one key for the same amount, in
// ascending sequence order, and returns the settlements. The whole batch is
// accepted or rejected without a partial charge.
func (w *EventDedupWindow) SettleBatch(keyID string, perTicket int) ([]SettleView, error) {
	return nil, errNotImplemented
}

// KeyInfo returns the public view of one event key.
func (w *EventDedupWindow) KeyInfo(keyID string) (KeyView, bool) {
	return KeyView{}, false
}

// ListKeys returns every live key in identifier order.
func (w *EventDedupWindow) ListKeys() []KeyView {
	return nil
}

// KeyEvents returns the event identifiers retained by one key, ordered by
// sequence.
func (w *EventDedupWindow) KeyEvents(keyID string) []string {
	return nil
}

// TicketInfo returns the public view of one delivery ticket.
func (w *EventDedupWindow) TicketInfo(ticketID string) (TicketView, bool) {
	return TicketView{}, false
}

// ListTickets returns every live ticket of one key in ascending sequence order.
func (w *EventDedupWindow) ListTickets(keyID string) []TicketView {
	return nil
}

// Usage reports the budget consumption of one event key.
func (w *EventDedupWindow) Usage(keyID string) (UsageView, error) {
	return UsageView{}, errNotImplemented
}

// Pending reports how many live tickets are not yet fully settled.
func (w *EventDedupWindow) Pending() int {
	return 0
}

// WindowInfo reports the aggregate state of the current window.
func (w *EventDedupWindow) WindowInfo() WindowView {
	return WindowView{}
}
