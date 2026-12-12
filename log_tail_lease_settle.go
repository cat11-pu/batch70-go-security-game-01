package task

// Settle consumes read bytes from one live lease, advances its cursor and
// charges the same amount to the shared read budget. A partially read lease
// keeps its remaining span.
func (s *LogTailLease) Settle(leaseID string, bytes int) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// SettleBatch consumes the same amount from every live lease of one log file
// and returns the settlements. The whole batch is accepted or rejected without
// a partial charge.
func (s *LogTailLease) SettleBatch(fileID string, bytesPerLease int) ([]SettleView, error) {
	return nil, errNotImplemented
}

// Usage reports the read activity of one tailed log file.
func (s *LogTailLease) Usage(fileID string) (UsageView, error) {
	return UsageView{}, errNotImplemented
}

// Pending reports how many live leases still have unread span.
func (s *LogTailLease) Pending() int {
	return 0
}
