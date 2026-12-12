package task

// Admit establishes one session lease for a peer on a secure channel and
// issues the key ticket that belongs to it. A repeated channel-peer pair is
// refused. The lease identifier is channelID+"#"+peer and the key identifier
// is the lease identifier with a "key" suffix.
func (c *SecureChannelLease) Admit(channelID, peer string, heartbeats, ttl int) (ChannelLeaseView, error) {
	return ChannelLeaseView{}, errNotImplemented
}

// AdmitBatch establishes several peer leases on one channel as a single
// admission. The whole batch is accepted or refused without a partial lease or
// key.
func (c *SecureChannelLease) AdmitBatch(channelID string, peers []string, heartbeats, ttl int) ([]ChannelLeaseView, error) {
	return nil, errNotImplemented
}

// Settle records one heartbeat on a live lease, charges the shared session
// budget and moves the deadline forward. A partially used lease keeps its
// remaining heartbeats.
func (c *SecureChannelLease) Settle(leaseID string, amount, deadline int) (ChannelSettleView, error) {
	return ChannelSettleView{}, errNotImplemented
}

// SettleChannel records the same heartbeat on every live lease of one channel
// in lease identifier order. The whole batch is accepted or refused without a
// partial charge.
func (c *SecureChannelLease) SettleChannel(channelID string, amount, deadline int) ([]ChannelSettleView, error) {
	return nil, errNotImplemented
}

// Expire tears down every lease whose deadline is at or before the given
// point, voids its key ticket, returns the unused heartbeats to the shared
// budget and drops the channels that become empty.
func (c *SecureChannelLease) Expire(now int) (ChannelExpireView, error) {
	return ChannelExpireView{}, errNotImplemented
}

// Rotate starts a new generation, tears down every live lease and key of the
// old generation and clears the shared session budget.
func (c *SecureChannelLease) Rotate(now int) (ChannelRotateView, error) {
	return ChannelRotateView{}, errNotImplemented
}

// LeaseInfo returns the public view of one session lease.
func (c *SecureChannelLease) LeaseInfo(leaseID string) (ChannelLeaseView, bool) {
	return ChannelLeaseView{}, false
}

// ChannelInfo returns the public view of one secure channel.
func (c *SecureChannelLease) ChannelInfo(channelID string) (ChannelView, bool) {
	return ChannelView{}, false
}

// KeyInfo returns the public view of one session key ticket.
func (c *SecureChannelLease) KeyInfo(keyID string) (ChannelKeyView, bool) {
	return ChannelKeyView{}, false
}

// ListLeases returns every live lease of one channel in identifier order.
func (c *SecureChannelLease) ListLeases(channelID string) []ChannelLeaseView {
	return nil
}

// ListChannels returns every live secure channel in identifier order.
func (c *SecureChannelLease) ListChannels() []ChannelView {
	return nil
}

// ListKeys returns every live key ticket of one lease in identifier order.
func (c *SecureChannelLease) ListKeys(leaseID string) []ChannelKeyView {
	return nil
}

// Usage reports the budget consumption of one secure channel.
func (c *SecureChannelLease) Usage(channelID string) (ChannelUsageView, error) {
	return ChannelUsageView{}, errNotImplemented
}

// Pending reports how many live leases still have unused heartbeats.
func (c *SecureChannelLease) Pending() int {
	return 0
}

// WindowInfo reports the aggregate state of the lease table.
func (c *SecureChannelLease) WindowInfo() SecureChannelWindowView {
	return SecureChannelWindowView{}
}

// LeaseCount reports how many live leases one channel carries.
func (c *SecureChannelLease) LeaseCount(channelID string) (int, error) {
	return 0, errNotImplemented
}

// HeartbeatCount reports how many heartbeats one lease has consumed.
func (c *SecureChannelLease) HeartbeatCount(leaseID string) (int, error) {
	return 0, errNotImplemented
}
