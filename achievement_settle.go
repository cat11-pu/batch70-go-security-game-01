package task

// TicketInfo returns the public view of one progress ticket.
func (w *AchievementUnlockWindow) TicketInfo(ticketID string) (ProgressTicket, bool) {
	return ProgressTicket{}, false
}

// TicketsFor returns every progress ticket of one achievement ordered by ticket
// identifier.
func (w *AchievementUnlockWindow) TicketsFor(achievementID string) ([]ProgressTicket, error) {
	return nil, errNotImplemented
}

// Pending returns the unsettled progress tickets of one achievement ordered by
// ticket identifier.
func (w *AchievementUnlockWindow) Pending(achievementID string) ([]ProgressTicket, error) {
	return nil, errNotImplemented
}

// PendingCount returns how many progress tickets of one achievement are still
// unsettled.
func (w *AchievementUnlockWindow) PendingCount(achievementID string) (int, bool) {
	return 0, false
}

// EventCount returns how many progress tickets one achievement window already
// admitted.
func (w *AchievementUnlockWindow) EventCount(achievementID string) (int, bool) {
	return 0, false
}

// CompareBudget reports the event records compared by the latest unlock check
// and the configured ceiling.
func (w *AchievementUnlockWindow) CompareBudget() (int64, int64) {
	return 0, 0
}
