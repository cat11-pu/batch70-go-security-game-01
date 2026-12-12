package task

// Admit admits one entry event for a team into an instance lease and reserves
// its slots. An instance holds one team lease at a time.
func (w *InstanceEntryLease) Admit(instanceID, teamID string, slots int) (EntryTicket, error) {
	return EntryTicket{}, errNotImplemented
}

// Settle confirms one entry ticket and renews the lease of its instance from
// the supplied moment.
func (w *InstanceEntryLease) Settle(ticketID string, now int) (EntryReceipt, error) {
	return EntryReceipt{}, errNotImplemented
}

// Expire recycles the instances whose leases ended at or before the supplied
// moment and releases every slot they held.
func (w *InstanceEntryLease) Expire(now int) (LeaseReport, error) {
	return LeaseReport{}, errNotImplemented
}

// Rotate advances the lease to a newer generation and flushes every instance
// and ticket of the previous one.
func (w *InstanceEntryLease) Rotate(generation uint64) (LeaseReport, error) {
	return LeaseReport{}, errNotImplemented
}

// Compact folds recycled instance tombstones out of the registry and reports
// how many it dropped.
func (w *InstanceEntryLease) Compact(now int) (LeaseReport, error) {
	return LeaseReport{}, errNotImplemented
}
