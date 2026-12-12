package task

// Admit holds one restart lease for an instance key on the current generation.
// The live connection count is reserved from the shared drain budget and the
// instance keeps at most MaxPerInstance live leases.
func (l *RestartLease) Admit(instanceID string, connections, deadline int) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// AdmitBatch holds several restart leases for one instance as a single
// admission. The whole batch is accepted or rejected without a partial
// reservation.
func (l *RestartLease) AdmitBatch(instanceID string, count, connections, deadline int) ([]LeaseView, error) {
	return nil, errNotImplemented
}

// Settle accounts for connections that closed on one lease and returns the
// same amount to the shared drain budget. A lease whose remaining connections
// reach zero is drained.
func (l *RestartLease) Settle(leaseID string, drained int) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// Expire invalidates every lease whose drain deadline is at or before the
// given point, returns the remaining reservation to the current generation and
// records the instances that still had live connections.
func (l *RestartLease) Expire(now int) ExpireView {
	return ExpireView{}
}

// Rotate starts a new generation, drops every lease of the old generation and
// clears the shared drain budget.
func (l *RestartLease) Rotate(now int) RotateView {
	return RotateView{}
}

// LeaseInfo returns the public view of one restart lease.
func (l *RestartLease) LeaseInfo(leaseID string) (LeaseView, bool) {
	return LeaseView{}, false
}

// InstanceInfo returns the public view of one restart instance key.
func (l *RestartLease) InstanceInfo(instanceID string) (InstanceView, bool) {
	return InstanceView{}, false
}

// ListInstances returns every live instance key in identifier order.
func (l *RestartLease) ListInstances() []InstanceView {
	return nil
}

// Usage reports the drain consumption of one restart instance.
func (l *RestartLease) Usage(instanceID string) (UsageView, error) {
	return UsageView{}, errNotImplemented
}

// Pending reports how many live leases are not yet fully drained.
func (l *RestartLease) Pending() int {
	return 0
}
