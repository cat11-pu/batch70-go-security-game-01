package task

// Advance applies one boss-kill progress event to the live ticket of that
// boss and charges the same amount to the shared budget. A partially advanced
// ticket keeps its remaining weight.
func (w *DungeonProgressWindow) Advance(runID, bossID string, amount int) (AdvanceView, error) {
	return AdvanceView{}, errNotImplemented
}

// Settle consumes progress from one live ticket and charges the same amount to
// the shared budget.
func (w *DungeonProgressWindow) Settle(ticketID string, amount int) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// SettleRun advances every live ticket of one run to its full weight.
func (w *DungeonProgressWindow) SettleRun(runID string, now int) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// SettleAll advances every live ticket of every run at the given frame.
func (w *DungeonProgressWindow) SettleAll(now int) SettleView {
	return SettleView{}
}

// Expire resets every run whose progress window has reached its deadline and
// releases the unsettled progress of that run.
func (w *DungeonProgressWindow) Expire(now int) ExpireView {
	return ExpireView{}
}

// Rotate starts a new generation, drops every ticket of the old generation and
// clears the shared progress budget.
func (w *DungeonProgressWindow) Rotate(now int) RotateView {
	return RotateView{}
}

// CloseRun closes one dungeon run so that it stops accepting boss kills.
func (w *DungeonProgressWindow) CloseRun(runID string, now int) (RunView, error) {
	return RunView{}, errNotImplemented
}

// ResetRun resets the progress window of one run, releasing its tickets and
// returning the unsettled progress to the shared budget.
func (w *DungeonProgressWindow) ResetRun(runID string, now int) (RunView, error) {
	return RunView{}, errNotImplemented
}
