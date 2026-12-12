package task

// Admit forwards one RPC call on the current generation while its remaining
// deadline stays inside the policy window. One live call per caller route is
// allowed, and the call cost is reserved from the shared forwarding budget
// before the call becomes visible.
func (g *RpcDeadlineGate) Admit(callerID, route string, cost, deadline int) (CallView, error) {
	return CallView{}, errNotImplemented
}

// AdmitBatch forwards several caller routes as a single admission. The whole
// batch is accepted or rejected without a partial reservation.
func (g *RpcDeadlineGate) AdmitBatch(callerID string, routes []string, cost, deadline int) ([]CallView, error) {
	return nil, errNotImplemented
}

// Settle consumes cost from one live call and charges the same amount to the
// shared forwarding budget. A partially settled call keeps its remaining cost.
func (g *RpcDeadlineGate) Settle(callID string, amount int) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// Expire rejects every call whose deadline elapsed at the given tick and
// returns its unconsumed cost to the shared budget.
func (g *RpcDeadlineGate) Expire(now int) ExpireView {
	return ExpireView{}
}

// Rotate starts a new generation, drops every call of the old generation and
// clears the shared forwarding budget.
func (g *RpcDeadlineGate) Rotate(now int) RotateView {
	return RotateView{}
}

// RenewDeadline moves the deadline of a live call forward inside the policy
// window.
func (g *RpcDeadlineGate) RenewDeadline(callID string, deadline int) (CallView, error) {
	return CallView{}, errNotImplemented
}

// CancelCall drops one live call and returns its unconsumed cost to the shared
// forwarding budget.
func (g *RpcDeadlineGate) CancelCall(callID string) (CallView, error) {
	return CallView{}, errNotImplemented
}
