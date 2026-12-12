package task

// Settle closes one issued bandwidth lease and returns its whole share to the
// shared budget.
func (b *BandwidthLease) Settle(ticketID string) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// Release returns one issued bandwidth lease to the budget without recording a
// settlement.
func (b *BandwidthLease) Release(ticketID string) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}
