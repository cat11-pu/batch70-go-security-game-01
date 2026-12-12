package task

// Settle finalizes the pickup behind one active lease and charges the agreed
// units to the shared budget. A settled, expired, released, or old-generation
// lease is rejected without touching the pool.
func (l *LootPickupLease) Settle(leaseID string, now int64) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// SettlePicker finalizes every active lease of one picker in identifier order.
func (l *LootPickupLease) SettlePicker(pickerID string, now int64) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// Release hands one active lease back to the public pool without recording a
// settlement.
func (l *LootPickupLease) Release(leaseID string) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// Pool reports the public pool of the current generation.
func (l *LootPickupLease) Pool() PoolView {
	return PoolView{}
}

// ListPool returns the loot instances currently available in the public pool
// in identifier order.
func (l *LootPickupLease) ListPool() []string {
	return nil
}

// PickerInfo returns the public view of one picker.
func (l *LootPickupLease) PickerInfo(pickerID string) (PickerView, bool) {
	return PickerView{}, false
}
