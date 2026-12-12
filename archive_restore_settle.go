package task

// Admit opens a restore ticket for one archive key on the current generation
// and reserves its parts from the shared restore budget. The archive must stay
// inside the per-task ceiling and the parts must fit the policy window.
func (g *ArchiveRestoreGate) Admit(archiveID string, parts, deadline int) (RestoreTicket, error) {
	return RestoreTicket{}, errNotImplemented
}

// AdmitBatch opens several restore tickets for one archive as a single
// admission. The whole batch is accepted or rejected without a partial
// reservation.
func (g *ArchiveRestoreGate) AdmitBatch(archiveID string, count, parts, deadline int) ([]RestoreTicket, error) {
	return nil, errNotImplemented
}

// Pull moves one batch of parts into a live ticket and charges the same parts
// to the shared restore budget.
func (g *ArchiveRestoreGate) Pull(ticketID string, parts int) (PullView, error) {
	return PullView{}, errNotImplemented
}

// Settle closes one fully pulled ticket, releases the unused reserve and marks
// the archive readable.
func (g *ArchiveRestoreGate) Settle(ticketID string) (SettleReceipt, error) {
	return SettleReceipt{}, errNotImplemented
}

// Cancel withdraws one live ticket and returns its unused reserve to the shared
// restore budget.
func (g *ArchiveRestoreGate) Cancel(ticketID string) (RestoreTicket, error) {
	return RestoreTicket{}, errNotImplemented
}

// Expire cancels every ticket whose deadline is at or before the given
// position and returns the unused reserve of each ticket.
func (g *ArchiveRestoreGate) Expire(now int) ExpireView {
	return ExpireView{}
}

// Rotate starts a new generation, drops every ticket of the old generation and
// clears the shared restore budget.
func (g *ArchiveRestoreGate) Rotate(now int) RotateView {
	return RotateView{}
}

// TicketInfo returns the public view of one restore ticket.
func (g *ArchiveRestoreGate) TicketInfo(ticketID string) (RestoreTicket, bool) {
	return RestoreTicket{}, false
}

// TaskInfo returns the public view of one archive task.
func (g *ArchiveRestoreGate) TaskInfo(archiveID string) (TaskView, bool) {
	return TaskView{}, false
}

// ListTasks returns every live archive task ordered by archive identifier.
func (g *ArchiveRestoreGate) ListTasks() []TaskView {
	return nil
}

// Pending returns the live tickets of one archive ordered by ticket identifier.
func (g *ArchiveRestoreGate) Pending(archiveID string) ([]RestoreTicket, error) {
	return nil, errNotImplemented
}

// RemainingParts returns how many parts one archive task still has to pull.
func (g *ArchiveRestoreGate) RemainingParts(archiveID string) (int, bool) {
	return 0, false
}

// FrozenTasks returns the identifiers of the frozen archive tasks ordered by
// archive identifier.
func (g *ArchiveRestoreGate) FrozenTasks() []string {
	return nil
}

// CompareBudget reports the ticket records compared by the latest pull and the
// configured ceiling.
func (g *ArchiveRestoreGate) CompareBudget() (int64, int64) {
	return 0, 0
}
