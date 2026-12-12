package task

// Admit issues one approval ticket for a delegated operation on the current
// generation. The lease must stay within the per-lease ceiling and the
// approved duration is reserved from the shared budget before it becomes
// visible.
func (l *ImpersonationLease) Admit(operatorID, targetID string, level, units, ttl int) (ApprovalView, error) {
	return ApprovalView{}, errNotImplemented
}

// AdmitChain issues several approval tickets for one delegation lease as a
// single admission. The whole chain is accepted or rejected without a partial
// reservation.
func (l *ImpersonationLease) AdmitChain(operatorID, targetID string, count, level, units, ttl int) ([]ApprovalView, error) {
	return nil, errNotImplemented
}

// Settle consumes approved duration from one live ticket and charges the same
// amount to the shared budget. A partially settled ticket keeps its remaining
// duration.
func (l *ImpersonationLease) Settle(approvalID string, units int) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// SettleChain settles every live approval of one lease for the same amount in
// approval identifier order and returns the settlements. The whole chain is
// accepted or rejected without a partial charge.
func (l *ImpersonationLease) SettleChain(leaseID string, perApproval int) ([]SettleView, error) {
	return nil, errNotImplemented
}

// Expire invalidates every approval whose expiry is at or before the given
// point and returns its unused duration to the shared budget.
func (l *ImpersonationLease) Expire(now int) (ExpireView, error) {
	return ExpireView{}, errNotImplemented
}

// Rotate starts a new generation, drops every approval and lease of the old
// generation and clears the shared delegation budget.
func (l *ImpersonationLease) Rotate(now int) (RotateView, error) {
	return RotateView{}, errNotImplemented
}

// Renew moves the expiry of one live approval ticket forward inside the policy
// window.
func (l *ImpersonationLease) Renew(approvalID string, ttl int) (ApprovalView, error) {
	return ApprovalView{}, errNotImplemented
}

// Release returns the unsettled duration of one live approval ticket to the
// shared budget.
func (l *ImpersonationLease) Release(approvalID string) (ApprovalView, error) {
	return ApprovalView{}, errNotImplemented
}

// Raise moves the level of one live approval ticket inside the policy range
// without changing its duration, expiry or settled amount.
func (l *ImpersonationLease) Raise(approvalID string, level int) (ApprovalView, error) {
	return ApprovalView{}, errNotImplemented
}

// Revoke drops one delegation lease together with every approval ticket issued
// under it and returns their unsettled duration to the shared budget.
func (l *ImpersonationLease) Revoke(leaseID, reason string) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}
