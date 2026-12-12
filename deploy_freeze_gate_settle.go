package task

// Settle consumes undelivered cost from one live ticket and charges the same
// amount to the shared release budget. A partially settled ticket keeps its
// remaining cost.
func (g *DeployFreezeGate) Settle(deployID string, units int) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// SettleBatch settles every live ticket of one service for the same amount, in
// ascending change window, and returns the settlements. The whole batch is
// accepted or rejected without a partial charge.
func (g *DeployFreezeGate) SettleBatch(serviceID string, perDeploy int) ([]SettleView, error) {
	return nil, errNotImplemented
}

// Verify reconciles the service table, the ticket table and the used budget.
// It reports ErrUnbalanced when the three do not agree.
func (g *DeployFreezeGate) Verify() error {
	return errNotImplemented
}

// ServiceInfo returns the public view of one service.
func (g *DeployFreezeGate) ServiceInfo(serviceID string) (ServiceView, bool) {
	return ServiceView{}, false
}

// ListServices returns every live service in identifier order.
func (g *DeployFreezeGate) ListServices() []ServiceView {
	return nil
}

// DeployInfo returns the public view of one release ticket.
func (g *DeployFreezeGate) DeployInfo(deployID string) (DeployView, bool) {
	return DeployView{}, false
}

// ListDeploys returns every live ticket of one service in change window order.
func (g *DeployFreezeGate) ListDeploys(serviceID string) []DeployView {
	return nil
}
