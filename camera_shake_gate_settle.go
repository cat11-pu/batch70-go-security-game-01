package task

// Settle consumes strength from one live ticket and charges the same amount to
// the shared budget. A partially settled ticket keeps its remaining strength.
func (g *CameraShakeGate) Settle(ticketID string, amount int) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// SettleSource settles every live ticket of one source in issue order.
func (g *CameraShakeGate) SettleSource(sourceID string) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// Expire releases every ticket whose deadline is at or before the given frame.
func (g *CameraShakeGate) Expire(now int) ExpireView {
	return ExpireView{}
}

// Rotate starts a new generation, drops every ticket of the old generation and
// clears the shared budget.
func (g *CameraShakeGate) Rotate(now int) RotateView {
	return RotateView{}
}

// Sample aggregates the strength of every live ticket at the given frame.
func (g *CameraShakeGate) Sample(now int) SampleView {
	return SampleView{}
}

// Budget reports the shared strength budget of the current generation.
func (g *CameraShakeGate) Budget() BudgetView {
	return BudgetView{}
}

// Generation returns the current generation of the gate.
func (g *CameraShakeGate) Generation() uint64 {
	return 0
}

// Frozen reports whether the gate currently accepts changes.
func (g *CameraShakeGate) Frozen() bool {
	return false
}

// Stats reports the counters of the gate.
func (g *CameraShakeGate) Stats() ShakeStats {
	return ShakeStats{}
}

// Snapshot exports sources, tickets, generation, frozen state and budget as an
// opaque byte string. The encoding is not part of the API contract.
func (g *CameraShakeGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole gate with an opaque snapshot after validating the
// complete payload. A malformed payload leaves the gate untouched.
func (g *CameraShakeGate) Restore(data []byte) error {
	return errNotImplemented
}
