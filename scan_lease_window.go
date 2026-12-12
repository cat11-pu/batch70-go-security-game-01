package task

// Admit takes one target lease for a scan task on the current generation. One
// task may hold only one lease per target and the target stays inside its lease
// ceiling before the lease becomes visible.
func (l *ScanLease) Admit(targetID, taskID string, depth, findings, deadline int) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// AdmitBatch takes several target leases for one target as a single admission.
// The whole batch is accepted or rejected without a partial reservation.
func (l *ScanLease) AdmitBatch(targetID string, taskIDs []string, depth, findings, deadline int) ([]LeaseView, error) {
	return nil, errNotImplemented
}

// Renew moves the deadline of a live target lease forward inside the policy
// window.
func (l *ScanLease) Renew(leaseID string, deadline int) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// Release returns a target to the public pool, refunds the unsettled findings
// and drops the lease.
func (l *ScanLease) Release(leaseID string) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// Expire releases every lease whose deadline is at or before the given point
// and drops targets that become empty.
func (l *ScanLease) Expire(now int) ExpireView {
	return ExpireView{}
}

// Rotate starts a new generation, drops every target and lease of the old
// generation and clears the shared probe budget.
func (l *ScanLease) Rotate(now int) RotateView {
	return RotateView{}
}
