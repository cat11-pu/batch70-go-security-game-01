package task

// Admit places one process under quarantine on the current generation. The
// severity, quota and watch window stay inside the policy range, and a process
// key may hold only one unsettled ticket per generation.
func (g *QuarantineGate) Admit(processID, reason string, severity, allowance, watchUntil int) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// AdmitBatch places one process under quarantine several times as a single
// admission. The whole batch is accepted or rejected without a partial
// reservation.
func (g *QuarantineGate) AdmitBatch(processID, reason string, count, severity, allowance, watchUntil int) ([]TicketView, error) {
	return nil, errNotImplemented
}

// Observe extends the watch window of a live quarantine ticket after new
// behaviour evidence arrives. The new end stays inside the policy bound.
func (g *QuarantineGate) Observe(ticketID string, watchUntil int) (ObserveView, error) {
	return ObserveView{}, errNotImplemented
}

// Settle consumes quota from one live quarantine ticket and charges the same
// amount to the shared quarantine budget. A partially settled ticket keeps its
// remaining quota.
func (g *QuarantineGate) Settle(ticketID string, amount int) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// SettleBatch settles every live quarantine ticket of one process for the same
// amount in descending severity order. The whole batch is accepted or rejected
// without a partial charge.
func (g *QuarantineGate) SettleBatch(processID string, perTicket int) ([]SettleView, error) {
	return nil, errNotImplemented
}

// Expire lifts every quarantine whose watch window has ended at the given
// instant and returns its unused quota to the shared budget.
func (g *QuarantineGate) Expire(now int) (ExpireView, error) {
	return ExpireView{}, errNotImplemented
}

// Rotate starts a new generation, drops every quarantine ticket of the old
// generation and clears the shared quarantine budget.
func (g *QuarantineGate) Rotate(now int) (RotateView, error) {
	return RotateView{}, errNotImplemented
}

// Release lifts one live quarantine early and returns its unused quota to the
// shared budget.
func (g *QuarantineGate) Release(ticketID string) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// TicketInfo returns the public view of one quarantine ticket.
func (g *QuarantineGate) TicketInfo(ticketID string) (TicketView, bool) {
	return TicketView{}, false
}

// ProcessInfo returns the public view of one process key.
func (g *QuarantineGate) ProcessInfo(processID string) (ProcessView, bool) {
	return ProcessView{}, false
}

// ListProcesses returns every live process key in identifier order.
func (g *QuarantineGate) ListProcesses() []ProcessView {
	return nil
}

// Usage reports the budget consumption of one process key.
func (g *QuarantineGate) Usage(processID string) (UsageView, error) {
	return UsageView{}, errNotImplemented
}

// Pending reports how many live quarantine tickets are not yet fully settled.
func (g *QuarantineGate) Pending() int {
	return 0
}
