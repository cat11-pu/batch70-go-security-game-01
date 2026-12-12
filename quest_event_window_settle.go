package task

// Admit admits one event into a quest window and assigns the next sequence
// number of that window. A duplicate event identifier is rejected without
// touching the window or the shared budget.
func (w *QuestEventWindow) Admit(questID, eventID string, weight, deadline int) (EventView, error) {
	return EventView{}, errNotImplemented
}

// Settle aggregates every live event of one quest window whose sequence is at
// most the given sequence and charges the aggregated weight to the shared
// budget. The window sequence only moves forward.
func (w *QuestEventWindow) Settle(questID string, uptoSeq int) (AggregateView, error) {
	return AggregateView{}, errNotImplemented
}

// Expire releases every event whose deadline is at or before the given frame.
func (w *QuestEventWindow) Expire(now int) ExpireView {
	return ExpireView{}
}

// Rotate starts a new generation, drops every quest window and event of the old
// generation and clears the shared budget.
func (w *QuestEventWindow) Rotate(now int) RotateView {
	return RotateView{}
}

// RenewEvent moves the deadline of a live event forward inside the policy
// window.
func (w *QuestEventWindow) RenewEvent(questID, eventID string, deadline int) (EventView, error) {
	return EventView{}, errNotImplemented
}

// ReleaseEvent returns the weight of one unaggregated event to the shared
// budget.
func (w *QuestEventWindow) ReleaseEvent(questID, eventID string) (EventView, error) {
	return EventView{}, errNotImplemented
}

// SetQuestWeight replaces the weight multiplier of one quest window.
func (w *QuestEventWindow) SetQuestWeight(questID string, weight int) (QuestView, error) {
	return QuestView{}, errNotImplemented
}

// Sample returns the aggregated progress of one quest window at the given
// frame.
func (w *QuestEventWindow) Sample(questID string, now int) (SampleView, error) {
	return SampleView{}, errNotImplemented
}

// QuestInfo returns the public view of one quest window.
func (w *QuestEventWindow) QuestInfo(questID string) (QuestView, bool) {
	return QuestView{}, false
}

// ListQuests returns every live quest window in identifier order.
func (w *QuestEventWindow) ListQuests() []QuestView {
	return nil
}

// Budget reports the shared aggregate budget of the current generation.
func (w *QuestEventWindow) Budget() BudgetView {
	return BudgetView{}
}

// Generation returns the current generation of the window.
func (w *QuestEventWindow) Generation() uint64 {
	return 0
}

// Frozen reports whether the window currently accepts changes.
func (w *QuestEventWindow) Frozen() bool {
	return false
}

// Stats reports the counters of the window.
func (w *QuestEventWindow) Stats() WindowStats {
	return WindowStats{}
}
