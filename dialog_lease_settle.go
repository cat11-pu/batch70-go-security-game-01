package task

// LeaseInfo returns the public view of one dialog lease.
func (w *NpcDialogLeaseWindow) LeaseInfo(leaseID string) (DialogLease, bool) {
	return DialogLease{}, false
}

// LeasesFor returns every lease held by one NPC in issue order.
func (w *NpcDialogLeaseWindow) LeasesFor(npcID string) ([]DialogLease, error) {
	return nil, errNotImplemented
}

// NpcInfo returns the public view of one NPC dialog slot.
func (w *NpcDialogLeaseWindow) NpcInfo(npcID string) (NpcView, bool) {
	return NpcView{}, false
}

// ListNpcs returns every NPC dialog slot ordered by NPC identifier.
func (w *NpcDialogLeaseWindow) ListNpcs() []NpcView {
	return nil
}

// Pending returns the active lease of one NPC, if any.
func (w *NpcDialogLeaseWindow) Pending(npcID string) ([]DialogLease, error) {
	return nil, errNotImplemented
}

// Round returns the dialog round of one lease.
func (w *NpcDialogLeaseWindow) Round(leaseID string) (uint64, error) {
	return 0, errNotImplemented
}

// Hung returns the dialog requests parked behind one frozen NPC in arrival
// order.
func (w *NpcDialogLeaseWindow) Hung(npcID string) ([]HungRequest, error) {
	return nil, errNotImplemented
}

// Budget reports the pending and compare counters of the latest renewal.
func (w *NpcDialogLeaseWindow) Budget() BudgetView {
	return BudgetView{}
}

// CompareCount returns the number of lease records compared so far.
func (w *NpcDialogLeaseWindow) CompareCount() int64 {
	return 0
}

// SettlementOf returns the recorded settlement of one dialog lease.
func (w *NpcDialogLeaseWindow) SettlementOf(leaseID string) (SettleReceipt, bool) {
	return SettleReceipt{}, false
}

// OldestLease returns the oldest lease held by one NPC.
func (w *NpcDialogLeaseWindow) OldestLease(npcID string) (DialogLease, bool) {
	return DialogLease{}, false
}
