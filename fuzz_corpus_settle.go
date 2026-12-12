package task

// Settle consumes executed runs from one live lease and charges the same amount
// to the shared loan budget. A lease stays live until it is returned, even when
// every run has been executed.
func (p *FuzzCorpusLease) Settle(leaseID string, amount int) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// SettleBatch settles every live lease of one corpus key for the same amount,
// in descending priority, and returns the settlements. The whole batch is
// accepted or rejected without a partial charge.
func (p *FuzzCorpusLease) SettleBatch(corpusID string, perLease int) ([]SettleView, error) {
	return nil, errNotImplemented
}

// Expire returns every lease whose deadline is at or before the given point,
// releases its unexecuted runs and drops the corpus keys that become empty.
func (p *FuzzCorpusLease) Expire(now int) (ExpireView, error) {
	return ExpireView{}, errNotImplemented
}

// Rotate starts a new generation, returns every live lease and corpus key of
// the old window and clears the shared loan budget.
func (p *FuzzCorpusLease) Rotate(now int) (RotateView, error) {
	return RotateView{}, errNotImplemented
}

// ReturnLease closes one fully executed lease and drops it from its corpus key.
// A lease with unexecuted runs is refused.
func (p *FuzzCorpusLease) ReturnLease(leaseID string) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// ListLeases returns every live lease of one corpus key in identifier order.
func (p *FuzzCorpusLease) ListLeases(corpusID string) []LeaseView {
	return nil
}

// Pending reports how many live leases still have unexecuted runs.
func (p *FuzzCorpusLease) Pending() int {
	return 0
}

// WindowInfo reports the aggregate state of the current lease window.
func (p *FuzzCorpusLease) WindowInfo() WindowView {
	return WindowView{}
}
