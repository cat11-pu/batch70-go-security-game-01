package task

// Admit issues one update ticket for a route key on the current generation. The
// update must stay inside the stable window and its suppression penalty is
// reserved from the shared budget before the route becomes visible.
func (g *RouteFlapGate) Admit(routeID, nextHop string, penalty, deadline int) (UpdateView, error) {
	return UpdateView{}, errNotImplemented
}

// Settle consumes suppression penalty from one live update ticket and charges
// the same amount to the shared flap budget.
func (g *RouteFlapGate) Settle(ticketID string, amount int) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// ExtendWindow moves the deadline of a live update ticket forward inside the
// policy window.
func (g *RouteFlapGate) ExtendWindow(ticketID string, deadline int) (UpdateView, error) {
	return UpdateView{}, errNotImplemented
}

// Expire releases every update ticket whose deadline is at or before the given
// tick and returns its unsettled penalty to the shared budget.
func (g *RouteFlapGate) Expire(now int) ExpireView {
	return ExpireView{}
}

// Rotate starts a new generation, drops every update ticket of the old
// generation and clears the shared flap budget.
func (g *RouteFlapGate) Rotate(now int) RotateView {
	return RotateView{}
}

// ReleaseUpdate returns the unsettled penalty of one live update ticket to the
// shared budget.
func (g *RouteFlapGate) ReleaseUpdate(ticketID string) (UpdateView, error) {
	return UpdateView{}, errNotImplemented
}

// PendingUpdates returns the unsettled update tickets of one route in
// identifier order.
func (g *RouteFlapGate) PendingUpdates(routeID string) ([]UpdateView, error) {
	return nil, errNotImplemented
}
