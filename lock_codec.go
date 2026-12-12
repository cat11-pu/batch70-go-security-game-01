package task

// Snapshot exports files, locks, generation, frozen state and budget as an
// opaque byte string. The encoding is not part of the API contract.
func (l *FileLockLease) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole lease set with an opaque snapshot after
// validating the complete payload. A malformed payload leaves the lease set
// untouched.
func (l *FileLockLease) Restore(data []byte) error {
	return errNotImplemented
}

// LockInfo returns the public view of one lock lease.
func (l *FileLockLease) LockInfo(lockID string) (LockView, bool) {
	return LockView{}, false
}

// HolderInfo returns the public view of one process.
func (l *FileLockLease) HolderInfo(holder string) (HolderView, bool) {
	return HolderView{}, false
}

// ListLocks returns every live lock lease in identifier order.
func (l *FileLockLease) ListLocks() []LockView {
	return nil
}

// Usage reports the budget consumption of one file path.
func (l *FileLockLease) Usage(path string) (UsageView, error) {
	return UsageView{}, errNotImplemented
}

// Pending reports how many live lock leases are not yet fully settled.
func (l *FileLockLease) Pending() int {
	return 0
}
