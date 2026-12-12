package task

// Admit opens one judgement window for a probe target on the current
// generation. The window length stays inside the policy range and the target
// keeps at most MaxPerTarget open tickets.
func (w *HealthProbeWindow) Admit(targetID string, required, deadline int) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// AdmitBatch opens several judgement windows for one target as a single
// admission. The whole batch is accepted or rejected without a partial
// reservation.
func (w *HealthProbeWindow) AdmitBatch(targetID string, count, required, deadline int) ([]TicketView, error) {
	return nil, errNotImplemented
}

// Settle records the probes judged by one ticket and charges the same amount
// to the shared probe budget. A failure inside the window settles the ticket
// as unhealthy and clears the consecutive streak; a window of successes
// promotes the target to healthy.
func (w *HealthProbeWindow) Settle(ticketID string, passed, failed int) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// Expire invalidates every ticket whose probe deadline is at or before the
// given point, returns the unjudged probes to the current generation and
// clears the streaks of the affected targets.
func (w *HealthProbeWindow) Expire(now int) ExpireView {
	return ExpireView{}
}

// Rotate starts a new generation, drops every ticket of the old generation and
// clears the shared probe budget.
func (w *HealthProbeWindow) Rotate(now int) RotateView {
	return RotateView{}
}

// RenewTicket moves the deadline of one live judgement ticket forward inside
// the policy window.
func (w *HealthProbeWindow) RenewTicket(ticketID string, deadline int) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// TicketInfo returns the public view of one judgement ticket.
func (w *HealthProbeWindow) TicketInfo(ticketID string) (TicketView, bool) {
	return TicketView{}, false
}

// TargetInfo returns the public view of one probe target.
func (w *HealthProbeWindow) TargetInfo(targetID string) (TargetView, bool) {
	return TargetView{}, false
}

// ListTargets returns every live target in identifier order.
func (w *HealthProbeWindow) ListTargets() []TargetView {
	return nil
}

// Streak reports the consecutive successful probes of one target.
func (w *HealthProbeWindow) Streak(targetID string) int {
	return 0
}

// Usage reports the probe consumption of one target.
func (w *HealthProbeWindow) Usage(targetID string) (UsageView, error) {
	return UsageView{}, errNotImplemented
}

// Pending reports how many live tickets are not yet settled.
func (w *HealthProbeWindow) Pending() int {
	return 0
}

// WindowInfo reports the aggregate state of the current judgement window.
func (w *HealthProbeWindow) WindowInfo() WindowView {
	return WindowView{}
}
