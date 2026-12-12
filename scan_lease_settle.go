package task

// Settle consumes findings from one live target lease and charges the same
// amount to the shared probe budget. A partially settled lease keeps its
// remaining findings.
func (l *ScanLease) Settle(leaseID string, amount int) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// TargetInfo returns the public view of one scan target.
func (l *ScanLease) TargetInfo(targetID string) (TargetView, bool) {
	return TargetView{}, false
}

// ListTargets returns every live scan target in identifier order.
func (l *ScanLease) ListTargets() []TargetView {
	return nil
}

// LeaseInfo returns the public view of one target lease.
func (l *ScanLease) LeaseInfo(leaseID string) (LeaseView, bool) {
	return LeaseView{}, false
}

// ListLeases returns every live lease of one target in identifier order.
func (l *ScanLease) ListLeases(targetID string) []LeaseView {
	return nil
}

// Pending reports how many live leases are not yet fully settled.
func (l *ScanLease) Pending() int {
	return 0
}

// Usage reports the budget consumption of one scan target.
func (l *ScanLease) Usage(targetID string) (UsageView, error) {
	return UsageView{}, errNotImplemented
}
