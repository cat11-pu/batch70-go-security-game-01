package task

// Admit issues one hit ticket for a packet key under a rule on the current
// generation. A packet key may appear only once per rule in one generation, and
// the ticket hits stay inside the per-rule ceiling.
func (w *PacketFilterWindow) Admit(ruleID, packetKey string, priority, hits, deadline int) (HitView, error) {
	return HitView{}, errNotImplemented
}

// AdmitBatch issues several hit tickets for one rule as a single admission. The
// whole batch is accepted or rejected without a partial reservation.
func (w *PacketFilterWindow) AdmitBatch(ruleID string, packetKeys []string, priority, hits, deadline int) ([]HitView, error) {
	return nil, errNotImplemented
}

// Settle consumes matched hits from one live ticket and charges the same amount
// to the shared inspection budget. A partially settled ticket keeps its
// remaining hits.
func (w *PacketFilterWindow) Settle(ticketID string, amount int) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// Expire invalidates every ticket whose deadline is at or before the given
// point, releases the unsettled hits and drops rules that become empty.
func (w *PacketFilterWindow) Expire(now int) ExpireView {
	return ExpireView{}
}

// Rotate switches to the given rule set, starts a new generation, drops every
// ticket of the old rule set and clears the shared inspection budget.
func (w *PacketFilterWindow) Rotate(now int, ruleSet string) RotateView {
	return RotateView{}
}

// RenewTicket moves the deadline of a live ticket forward inside the policy
// window.
func (w *PacketFilterWindow) RenewTicket(ticketID string, deadline int) (HitView, error) {
	return HitView{}, errNotImplemented
}

// ReleaseTicket returns the unsettled hits of one live ticket to the shared
// inspection budget and drops the ticket.
func (w *PacketFilterWindow) ReleaseTicket(ticketID string) (HitView, error) {
	return HitView{}, errNotImplemented
}

// RuleInfo returns the public view of one filter rule.
func (w *PacketFilterWindow) RuleInfo(ruleID string) (RuleView, bool) {
	return RuleView{}, false
}

// ListRules returns every live filter rule in identifier order.
func (w *PacketFilterWindow) ListRules() []RuleView {
	return nil
}

// TicketInfo returns the public view of one hit ticket.
func (w *PacketFilterWindow) TicketInfo(ticketID string) (HitView, bool) {
	return HitView{}, false
}
