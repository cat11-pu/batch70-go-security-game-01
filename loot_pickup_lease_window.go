package task

// Admit grants an ownership lease on one loot instance to a picker at the
// given clock reading. A loot instance with a live lease cannot be granted to
// another picker, and the lease units are reserved from the pickup budget.
func (l *LootPickupLease) Admit(lootID, pickerID string, units int, now int64) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// Renew extends an active ownership lease by one policy TTL without resetting
// the lease units.
func (l *LootPickupLease) Renew(leaseID string, now int64) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// Expire returns every lease whose expiry is at or before the given clock
// reading to the public pool and clears its reserved units.
func (l *LootPickupLease) Expire(now int64) ExpireView {
	return ExpireView{}
}

// Rotate starts a new generation, drops every lease of the old generation and
// returns its loot to the public pool.
func (l *LootPickupLease) Rotate(now int64) RotateView {
	return RotateView{}
}

// LeaseInfo returns the public view of one ownership lease.
func (l *LootPickupLease) LeaseInfo(leaseID string) (LeaseView, bool) {
	return LeaseView{}, false
}

// LootInfo returns the public view of one loot instance.
func (l *LootPickupLease) LootInfo(lootID string) (LootView, bool) {
	return LootView{}, false
}

// ListLoot returns every loot instance in identifier order.
func (l *LootPickupLease) ListLoot() []LootView {
	return nil
}
