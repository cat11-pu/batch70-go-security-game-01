package task

// Admit admits one tick task into the budget window of its frame and reserves
// its estimated cost. Ordinary tasks must leave the configured critical
// reserve untouched.
func (w *TickBudgetWindow) Admit(frame int, taskID string, estimate int, critical bool) (TaskTicket, error) {
	return TaskTicket{}, errNotImplemented
}

// Settle charges the measured cost of one ticket to its frame and reports the
// budget left afterwards.
func (w *TickBudgetWindow) Settle(ticketID string, actual int) (SettleReceipt, error) {
	return SettleReceipt{}, errNotImplemented
}

// Expire drops the pending tickets that fell out of the configured window at
// the supplied frame and closes the frames left without live tickets.
func (w *TickBudgetWindow) Expire(now uint64) (FrameReport, error) {
	return FrameReport{}, errNotImplemented
}

// Rotate advances the window to a newer generation and flushes every frame and
// ticket of the previous one.
func (w *TickBudgetWindow) Rotate(generation uint64) (FrameReport, error) {
	return FrameReport{}, errNotImplemented
}

// Compact folds closed frame windows out of the registry and reports how many
// it dropped.
func (w *TickBudgetWindow) Compact(now uint64) (FrameReport, error) {
	return FrameReport{}, errNotImplemented
}

// TicketsFor returns every live ticket of one frame ordered by ticket
// identifier.
func (w *TickBudgetWindow) TicketsFor(frame int) ([]TaskTicket, error) {
	return nil, errNotImplemented
}

// Pending returns the unsettled and undropped tickets of one frame ordered by
// ticket identifier.
func (w *TickBudgetWindow) Pending(frame int) ([]TaskTicket, error) {
	return nil, errNotImplemented
}
