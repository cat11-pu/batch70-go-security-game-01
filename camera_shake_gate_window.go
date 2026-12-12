package task

// Admit issues one ticket for a shake source on the current generation. The
// source must stay within the per-source ceiling and the ticket strength is
// reserved from the shared budget before it becomes visible.
func (g *CameraShakeGate) Admit(sourceID string, priority, strength, deadline int) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// AdmitGroup issues several tickets for one source as a single admission. The
// whole group is accepted or rejected without a partial reservation.
func (g *CameraShakeGate) AdmitGroup(sourceID string, count, priority, strength, deadline int) ([]TicketView, error) {
	return nil, errNotImplemented
}

// RenewTicket moves the deadline of a live ticket forward inside the policy
// window.
func (g *CameraShakeGate) RenewTicket(ticketID string, deadline int) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// ReleaseTicket returns the unsettled strength of one live ticket to the
// shared budget.
func (g *CameraShakeGate) ReleaseTicket(ticketID string) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// SetSourceGain adjusts the gain applied to one source on later samples.
func (g *CameraShakeGate) SetSourceGain(sourceID string, gain int) (SourceView, error) {
	return SourceView{}, errNotImplemented
}

// Drain releases every live ticket and source at the given frame while
// keeping the current generation.
func (g *CameraShakeGate) Drain(now int) (ExpireView, error) {
	return ExpireView{}, errNotImplemented
}

// SourceInfo returns the public view of one shake source.
func (g *CameraShakeGate) SourceInfo(sourceID string) (SourceView, bool) {
	return SourceView{}, false
}

// ListSources returns every live shake source in identifier order.
func (g *CameraShakeGate) ListSources() []SourceView {
	return nil
}
