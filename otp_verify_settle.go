package task

// Admit places one verification ticket into a time-step window on the current
// generation. The subject may appear only once per step, the code and cost stay
// inside the policy range, and a ticket identifier may be admitted only once in
// the window.
func (w *OtpVerifyWindow) Admit(ticketID, subjectID string, step, code, cost int) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// AdmitBatch places several verification tickets for one time step as a single
// batch. Every ticket is admitted or none is, so one repeated subject or one
// ceiling breach leaves the step untouched.
func (w *OtpVerifyWindow) AdmitBatch(step int, attempts []Attempt, cost int) ([]TicketView, error) {
	return nil, errNotImplemented
}

// Settle consumes verification cost from one live ticket and charges the same
// amount to the shared attempt budget. A partially settled ticket keeps its
// remaining cost.
func (w *OtpVerifyWindow) Settle(ticketID string, units int) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// SettleBatch settles every live ticket of one time step for the same amount in
// ticket identifier order. The whole batch is accepted or rejected without a
// partial charge.
func (w *OtpVerifyWindow) SettleBatch(step int, units int) ([]SettleView, error) {
	return nil, errNotImplemented
}

// Expire closes every time step at or before the given point, releases the
// unspent cost of its tickets and drops the steps that become empty.
func (w *OtpVerifyWindow) Expire(now int) (ExpireView, error) {
	return ExpireView{}, errNotImplemented
}

// Rotate starts a new window generation, releases every live ticket and time
// step of the old generation and clears the shared attempt budget.
func (w *OtpVerifyWindow) Rotate(now int) (RotateView, error) {
	return RotateView{}, errNotImplemented
}

// Usage reports the attempt consumption of one time step.
func (w *OtpVerifyWindow) Usage(step int) (UsageView, error) {
	return UsageView{}, errNotImplemented
}

// Pending reports how many live tickets are not yet fully settled.
func (w *OtpVerifyWindow) Pending() int {
	return 0
}
