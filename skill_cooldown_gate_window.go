package task

// Admit issues one cast ticket for a skill key on the current generation. The
// skill must stay within the per-skill ceiling and the ticket cooldown is
// reserved from the shared budget before it becomes visible.
func (g *SkillCooldownGate) Admit(skillID string, priority, cost, deadline int) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// AdmitGroup issues several cast tickets for one skill as a single admission.
// The whole group is accepted or rejected without a partial reservation.
func (g *SkillCooldownGate) AdmitGroup(skillID string, count, priority, cost, deadline int) ([]TicketView, error) {
	return nil, errNotImplemented
}

// Settle consumes cooldown from one live ticket and charges the same amount to
// the shared budget. A partially settled ticket keeps its remaining cooldown.
func (g *SkillCooldownGate) Settle(ticketID string, amount int) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// Expire invalidates every ticket whose deadline is at or before the given
// frame.
func (g *SkillCooldownGate) Expire(now int) ExpireView {
	return ExpireView{}
}

// Rotate starts a new generation, drops every ticket of the old generation and
// clears the shared cooldown budget.
func (g *SkillCooldownGate) Rotate(now int) RotateView {
	return RotateView{}
}

// RenewTicket moves the deadline of a live ticket forward inside the policy
// window.
func (g *SkillCooldownGate) RenewTicket(ticketID string, deadline int) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// ReleaseTicket returns the unsettled cooldown of one live ticket to the
// shared budget.
func (g *SkillCooldownGate) ReleaseTicket(ticketID string) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// TicketInfo returns the public view of one cast ticket.
func (g *SkillCooldownGate) TicketInfo(ticketID string) (TicketView, bool) {
	return TicketView{}, false
}

// SkillInfo returns the public view of one skill key.
func (g *SkillCooldownGate) SkillInfo(skillID string) (SkillView, bool) {
	return SkillView{}, false
}

// ListSkills returns every live skill key in identifier order.
func (g *SkillCooldownGate) ListSkills() []SkillView {
	return nil
}
