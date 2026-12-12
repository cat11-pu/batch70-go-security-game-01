package task

// Admit pairs one nonce with a timestamp on the current generation. The pair
// must sit inside the sliding window and the nonce may appear only once per
// generation; the ticket cost is reserved from the shared budget before the
// ticket becomes visible.
func (w *NonceWindow) Admit(nonceID string, stamp, cost, deadline int) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// AdmitBatch pairs several nonce identifiers with one timestamp as a single
// admission. The whole batch is accepted or rejected without a partial
// reservation.
func (w *NonceWindow) AdmitBatch(nonceIDs []string, stamp, cost, deadline int) ([]TicketView, error) {
	return nil, errNotImplemented
}

// Settle consumes verification cost from one live ticket and charges the same
// amount to the shared window budget. A partially settled ticket keeps its
// remaining cost.
func (w *NonceWindow) Settle(ticketID string, amount int) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// Expire advances the watermark and drops every ticket whose deadline or
// timestamp has slid out of the window.
func (w *NonceWindow) Expire(now int) (ExpireView, error) {
	return ExpireView{}, errNotImplemented
}

// Rotate starts a new generation, drops every ticket of the old generation and
// clears the shared window budget.
func (w *NonceWindow) Rotate(now int) (RotateView, error) {
	return RotateView{}, errNotImplemented
}

// Renew moves the deadline of a live ticket forward inside the policy window.
func (w *NonceWindow) Renew(ticketID string, deadline int) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// Release returns the unsettled cost of one live ticket to the shared budget
// and drops the nonce when its last ticket is gone.
func (w *NonceWindow) Release(ticketID string) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// TicketInfo returns the public view of one verification ticket.
func (w *NonceWindow) TicketInfo(ticketID string) (TicketView, bool) {
	return TicketView{}, false
}

// NonceInfo returns the public view of one nonce key.
func (w *NonceWindow) NonceInfo(nonceID string) (NonceView, bool) {
	return NonceView{}, false
}

// ListNonces returns every live nonce key in identifier order.
func (w *NonceWindow) ListNonces() []NonceView {
	return nil
}

// Pending reports how many live tickets are not yet fully settled.
func (w *NonceWindow) Pending() int {
	return 0
}

// WindowInfo reports the aggregate state of the sliding window.
func (w *NonceWindow) WindowInfo() WindowView {
	return WindowView{}
}
