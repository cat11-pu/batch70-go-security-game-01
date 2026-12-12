package task

// Snapshot exports services, tickets, generation, frozen state and budget as an
// opaque byte string. The encoding is not part of the API contract.
func (g *DeployFreezeGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole gate with an opaque snapshot after validating the
// complete payload. A malformed payload leaves the gate untouched.
func (g *DeployFreezeGate) Restore(data []byte) error {
	return errNotImplemented
}

// Usage reports the budget consumption of one service.
func (g *DeployFreezeGate) Usage(serviceID string) (UsageView, error) {
	return UsageView{}, errNotImplemented
}

// Pending reports how many live tickets are not yet fully settled.
func (g *DeployFreezeGate) Pending() int {
	return 0
}

// WindowInfo reports the aggregate state of the current gate.
func (g *DeployFreezeGate) WindowInfo() WindowView {
	return WindowView{}
}
