package task

// Admit opens one throttle ticket for a flow on the current generation. The
// first admission fixes the flow baseline, later admissions must repeat it,
// and the burst allowance is reserved before the ticket becomes visible.
func (g *RateAnomalyGate) Admit(flowID string, rate, burst, deadline int) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// AdmitBatch opens one throttle ticket for each flow identifier as a single
// admission. The whole batch is accepted or rejected without a partial
// reservation.
func (g *RateAnomalyGate) AdmitBatch(flowIDs []string, rate, burst, deadline int) ([]TicketView, error) {
	return nil, errNotImplemented
}

// AdjustBaseline moves the baseline rate of one live flow inside the policy
// range without changing its tickets, deadlines or settled burst.
func (g *RateAnomalyGate) AdjustBaseline(flowID string, rate int) (FlowView, error) {
	return FlowView{}, errNotImplemented
}

// Settle consumes burst from one live ticket and charges the same amount to
// the shared throttle budget. A settlement above the flow baseline marks the
// ticket as limited for that call.
func (g *RateAnomalyGate) Settle(ticketID string, amount int) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// SettleBatch settles every live ticket of one flow for the same amount in
// ticket identifier order. The whole batch is accepted or rejected without a
// partial charge.
func (g *RateAnomalyGate) SettleBatch(flowID string, amount int) ([]SettleView, error) {
	return nil, errNotImplemented
}

// Expire closes every ticket whose deadline is at or before the given point,
// releases its unused burst and drops the flows that become empty.
func (g *RateAnomalyGate) Expire(now int) (ExpireView, error) {
	return ExpireView{}, errNotImplemented
}

// Rotate starts a new generation, retires every live flow and ticket of the
// old generation and clears the shared throttle budget.
func (g *RateAnomalyGate) Rotate(now int) (RotateView, error) {
	return RotateView{}, errNotImplemented
}

// RenewTicket moves the deadline of a live ticket forward inside the policy
// window.
func (g *RateAnomalyGate) RenewTicket(ticketID string, deadline int) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// ReleaseTicket returns the unused burst of one live ticket to the shared
// budget and drops the flow when its last ticket is gone.
func (g *RateAnomalyGate) ReleaseTicket(ticketID string) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// TicketInfo returns the public view of one throttle ticket.
func (g *RateAnomalyGate) TicketInfo(ticketID string) (TicketView, bool) {
	return TicketView{}, false
}

// FlowInfo returns the public view of one traffic flow.
func (g *RateAnomalyGate) FlowInfo(flowID string) (FlowView, bool) {
	return FlowView{}, false
}

// ListFlows returns every live flow in identifier order.
func (g *RateAnomalyGate) ListFlows() []FlowView {
	return nil
}

// ListTickets returns every live ticket of one flow in identifier order.
func (g *RateAnomalyGate) ListTickets(flowID string) []TicketView {
	return nil
}

// Usage reports the burst consumption of one traffic flow.
func (g *RateAnomalyGate) Usage(flowID string) (UsageView, error) {
	return UsageView{}, errNotImplemented
}

// WindowInfo reports the aggregate state of the current baseline window.
func (g *RateAnomalyGate) WindowInfo() WindowView {
	return WindowView{}
}
