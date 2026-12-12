package task

// Admit accepts one verification request for a patch key on the current
// generation. The regression amount is reserved from the shared release budget
// before the request becomes visible.
func (w *PatchWindow) Admit(requestID, patchID string, severity, regression, deadline int) (RequestView, error) {
	return RequestView{}, errNotImplemented
}

// AdmitBatch accepts several verification requests for one patch as a single
// admission. The whole batch is accepted or rejected without a partial
// reservation.
func (w *PatchWindow) AdmitBatch(patchID string, requestIDs []string, severity, regression, deadline int) ([]RequestView, error) {
	return nil, errNotImplemented
}

// Reprioritize moves the severity of one live request inside the policy range
// without changing its regression amount, deadline or verified amount.
func (w *PatchWindow) Reprioritize(requestID string, severity int) (RequestView, error) {
	return RequestView{}, errNotImplemented
}

// Settle consumes verified regression from one live request and charges the
// same amount to the shared release budget. A request whose regression is fully
// verified joins the published set.
func (w *PatchWindow) Settle(requestID string, amount int) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// SettleBatch settles every live request of one patch for the same amount, in
// descending severity, and returns the settlements. The whole batch is accepted
// or rejected without a partial charge.
func (w *PatchWindow) SettleBatch(patchID string, perRequest int) ([]SettleView, error) {
	return nil, errNotImplemented
}

// Expire withdraws every request whose deadline is at or before the given
// point, releases its unused regression and drops the patches that become
// empty.
func (w *PatchWindow) Expire(now int) (ExpireView, error) {
	return ExpireView{}, errNotImplemented
}

// Rotate starts a new window generation, withdraws every live request and patch
// of the old window and clears the shared release budget.
func (w *PatchWindow) Rotate(now int) (RotateView, error) {
	return RotateView{}, errNotImplemented
}

// RenewRequest moves the deadline of a live unpublished request forward inside
// the policy window.
func (w *PatchWindow) RenewRequest(requestID string, deadline int) (RequestView, error) {
	return RequestView{}, errNotImplemented
}

// WithdrawRequest removes one live request from its patch and returns the
// unused regression to the shared budget.
func (w *PatchWindow) WithdrawRequest(requestID string) (RequestView, error) {
	return RequestView{}, errNotImplemented
}

// RequestInfo returns the public view of one verification request.
func (w *PatchWindow) RequestInfo(requestID string) (RequestView, bool) {
	return RequestView{}, false
}

// PatchInfo returns the public view of one patch key.
func (w *PatchWindow) PatchInfo(patchID string) (PatchView, bool) {
	return PatchView{}, false
}

// ListPatches returns every live patch key in identifier order.
func (w *PatchWindow) ListPatches() []PatchView {
	return nil
}

// Usage reports the budget consumption of one patch key.
func (w *PatchWindow) Usage(patchID string) (UsageView, error) {
	return UsageView{}, errNotImplemented
}

// Pending reports how many live requests are not yet published.
func (w *PatchWindow) Pending() int {
	return 0
}
