package task

// Admit issues one fill lease for a cache key on the current generation. The
// key may hold a single live lease, and the requested fill bytes stay within
// the policy range while the key itself is created on first admission.
func (f *CacheFillLease) Admit(keyID, owner string, bytes, deadline int) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// AdmitBatch issues leases for several cache keys as one admission. Every key
// is admitted or none is, so a single busy key leaves the table untouched.
func (f *CacheFillLease) AdmitBatch(keyIDs []string, owner string, bytes, deadline int) ([]LeaseView, error) {
	return nil, errNotImplemented
}

// RenewLease moves the deadline of a live lease forward inside the policy
// window without touching its reserved bytes.
func (f *CacheFillLease) RenewLease(leaseID string, deadline int) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// TransferLease hands a live lease to another filler. The reserved bytes,
// deadline and generation stay with the lease while the owner changes.
func (f *CacheFillLease) TransferLease(leaseID, owner string) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// ReleaseLease returns a live lease before it is settled, dropping its
// reservation without charging the shared fill budget.
func (f *CacheFillLease) ReleaseLease(leaseID string) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// LeaseInfo returns the public view of one fill lease.
func (f *CacheFillLease) LeaseInfo(leaseID string) (LeaseView, bool) {
	return LeaseView{}, false
}

// ListLeases returns every live lease in identifier order.
func (f *CacheFillLease) ListLeases() []LeaseView {
	return nil
}

// KeyInfo returns the public view of one cache key.
func (f *CacheFillLease) KeyInfo(keyID string) (CacheKeyView, bool) {
	return CacheKeyView{}, false
}

// ListKeys returns every live cache key in identifier order.
func (f *CacheFillLease) ListKeys() []string {
	return nil
}

// Outstanding reports how many live leases one cache key currently holds.
func (f *CacheFillLease) Outstanding(keyID string) (int, error) {
	return 0, errNotImplemented
}
