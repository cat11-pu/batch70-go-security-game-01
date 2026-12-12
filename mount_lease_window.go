package task

// Admit takes one mount lease for a namespace on the current generation. The
// mount point, priority and lease term stay inside the policy range, and a
// namespace key may hold only one unsettled lease per generation.
func (m *MountLease) Admit(namespaceID, mountPoint string, priority, reserved, expiresAt int) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// AdmitBatch takes several mount leases for one namespace as a single
// admission. The whole batch is accepted or rejected without a partial
// reservation.
func (m *MountLease) AdmitBatch(namespaceID, mountPoint string, count, priority, reserved, expiresAt int) ([]LeaseView, error) {
	return nil, errNotImplemented
}

// Renew pushes the expiry of one live lease forward by one heartbeat and
// records the renewal count. A renewal never shortens the remaining term.
func (m *MountLease) Renew(leaseID string, expiresAt int) (RenewView, error) {
	return RenewView{}, errNotImplemented
}

// Release unmounts one live lease early and returns its unused reservation to
// the shared mount budget.
func (m *MountLease) Release(leaseID string) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// Expire unmounts every lease whose term has ended at the given instant and
// returns its unused reservation to the shared budget.
func (m *MountLease) Expire(now int) (ExpireView, error) {
	return ExpireView{}, errNotImplemented
}

// Mounts returns every live mount lease of one namespace in identifier order.
func (m *MountLease) Mounts(namespaceID string) []LeaseView {
	return nil
}

// ListNamespaces returns every live namespace key in identifier order.
func (m *MountLease) ListNamespaces() []NamespaceView {
	return nil
}

// ListLeases returns every live mount lease in identifier order.
func (m *MountLease) ListLeases() []LeaseView {
	return nil
}

// Usage reports the budget consumption of one namespace key.
func (m *MountLease) Usage(namespaceID string) (UsageView, error) {
	return UsageView{}, errNotImplemented
}

// Pending reports how many live leases are not yet fully settled.
func (m *MountLease) Pending() int {
	return 0
}
