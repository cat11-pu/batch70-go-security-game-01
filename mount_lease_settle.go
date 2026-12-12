package task

// Settle consumes reservation from one live lease and charges the same amount
// to the shared mount budget. A partially settled lease keeps its remaining
// reservation.
func (m *MountLease) Settle(leaseID string, amount int) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// SettleBatch settles every live lease of one namespace for the same amount in
// descending priority order. The whole batch is accepted or rejected without a
// partial charge.
func (m *MountLease) SettleBatch(namespaceID string, perLease int) ([]SettleView, error) {
	return nil, errNotImplemented
}

// Rotate starts a new generation, drops every lease of the old generation and
// clears the shared mount budget.
func (m *MountLease) Rotate(now int) (RotateView, error) {
	return RotateView{}, errNotImplemented
}

// Snapshot exports namespaces, leases, generation, frozen state and budget as
// an opaque byte string. The encoding is not part of the API contract.
func (m *MountLease) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole table with an opaque snapshot after validating
// the complete payload. A malformed payload leaves the table untouched.
func (m *MountLease) Restore(data []byte) error {
	return errNotImplemented
}
