package task

// settleLedger keeps the settlement side of the lease window: one entry per
// settled ticket plus the units released back to the shared budget.
type settleLedger struct {
	entries map[string]SettleView
	used    int64
}

// newSettleLedger builds an empty settlement side.
func newSettleLedger() *settleLedger {
	return &settleLedger{entries: make(map[string]SettleView)}
}

// reconcile checks one ticket against its session lease and returns the
// settlement that would release the ticket units.
func (l *settleLedger) reconcile(ticket TicketView, session SessionView) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// release returns the units of one settlement to the shared budget.
func (l *settleLedger) release(view SettleView) (int64, error) {
	return 0, errNotImplemented
}

// compareCount reports how many ticket entries one reconciliation of the
// session lease inspects.
func (l *settleLedger) compareCount(sessionID string) (int, error) {
	return 0, errNotImplemented
}
