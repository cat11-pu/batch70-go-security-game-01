package task

// SettlementOf returns the recorded release of one path ticket.
func (g *PathRequestGate) SettlementOf(ticketID string) (SettleReceipt, bool) {
	return SettleReceipt{}, false
}

// Budget reports the ticket and compare counters of the latest admission.
func (g *PathRequestGate) Budget() BudgetView {
	return BudgetView{}
}

// Stats reports the counters of the path gate.
func (g *PathRequestGate) Stats() GateStats {
	return GateStats{}
}

// Generation returns the generation the path gate currently admits under.
func (g *PathRequestGate) Generation() uint64 {
	return 0
}

// CompareCount returns the number of seat records compared so far.
func (g *PathRequestGate) CompareCount() int64 {
	return 0
}

// Free reports how many compute seats one grid batch has left and whether the
// batch exists.
func (g *PathRequestGate) Free(batchID string) (int, bool) {
	return 0, false
}
