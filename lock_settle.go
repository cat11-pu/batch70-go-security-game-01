package task

// Admit takes one exclusive lock lease for a file path on the current
// generation. The path must stay within the per-holder ceiling and the held
// quota is reserved from the shared budget before the lease becomes visible.
func (l *FileLockLease) Admit(path, holder string, mode, cost, hold int) (LockView, error) {
	return LockView{}, errNotImplemented
}

// Settle consumes held quota from one live lock lease and charges the same
// amount to the shared budget. A partially settled lease keeps its remaining
// quota.
func (l *FileLockLease) Settle(lockID string, units int) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// Expire releases every lock lease whose deadline is at or before the given
// point and returns its unused quota to the shared budget.
func (l *FileLockLease) Expire(now int) (ExpireView, error) {
	return ExpireView{}, errNotImplemented
}

// Rotate starts a new generation, drops every lock lease of the old generation
// and clears the shared lock budget.
func (l *FileLockLease) Rotate(now int) (RotateView, error) {
	return RotateView{}, errNotImplemented
}

// Renew moves the deadline of one live lock lease forward inside the policy
// window.
func (l *FileLockLease) Renew(lockID string, hold int) (LockView, error) {
	return LockView{}, errNotImplemented
}

// Heartbeat adds one interval to the deadline of a live lock lease inside the
// policy window.
func (l *FileLockLease) Heartbeat(lockID string, extend int) (LockView, error) {
	return LockView{}, errNotImplemented
}

// Release returns the unsettled quota of one live lock lease to the shared
// budget.
func (l *FileLockLease) Release(lockID string) (LockView, error) {
	return LockView{}, errNotImplemented
}
