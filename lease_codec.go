package task

// Snapshot exports leases, approvals, generation, frozen state and budget as
// an opaque byte string. The encoding is not part of the API contract.
func (l *ImpersonationLease) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole lease set with an opaque snapshot after
// validating the complete payload. A malformed payload leaves the lease set
// untouched.
func (l *ImpersonationLease) Restore(data []byte) error {
	return errNotImplemented
}

// LeaseInfo returns the public view of one delegation lease.
func (l *ImpersonationLease) LeaseInfo(leaseID string) (LeaseView, bool) {
	return LeaseView{}, false
}

// ApprovalInfo returns the public view of one approval ticket.
func (l *ImpersonationLease) ApprovalInfo(approvalID string) (ApprovalView, bool) {
	return ApprovalView{}, false
}

// ListLeases returns every live delegation lease in identifier order.
func (l *ImpersonationLease) ListLeases() []LeaseView {
	return nil
}

// ListApprovals returns every live approval ticket of one lease in identifier
// order.
func (l *ImpersonationLease) ListApprovals(leaseID string) []ApprovalView {
	return nil
}

// Usage reports the budget consumption of one delegation lease.
func (l *ImpersonationLease) Usage(leaseID string) (UsageView, error) {
	return UsageView{}, errNotImplemented
}

// Pending reports how many live approval tickets are not yet fully settled.
func (l *ImpersonationLease) Pending() int {
	return 0
}

// DelegationInfo reports the aggregate state of the current generation.
func (l *ImpersonationLease) DelegationInfo() DelegationView {
	return DelegationView{}
}
