package task

// Settle reads the given number of cues through one live replay ticket, moves
// the paragraph cursor and charges the same number of cues to the shared replay
// budget. Reading past the cue span is rejected.
func (g *CaptionReplayGate) Settle(ticketID string, cues int) (ReplayReceipt, error) {
	return ReplayReceipt{}, errNotImplemented
}

// Release cancels one live replay ticket and drops the part of its cue span
// that has not been read.
func (g *CaptionReplayGate) Release(ticketID string) (ReplayTicket, error) {
	return ReplayTicket{}, errNotImplemented
}

// ReplayInfo returns the public view of one replay ticket.
func (g *CaptionReplayGate) ReplayInfo(ticketID string) (ReplayTicket, bool) {
	return ReplayTicket{}, false
}

// PendingReplays returns the unsettled replay tickets of one paragraph in
// identifier order.
func (g *CaptionReplayGate) PendingReplays(paragraphID string) ([]ReplayTicket, error) {
	return nil, errNotImplemented
}

// SettledReplays returns the settled replay tickets of one paragraph in
// identifier order.
func (g *CaptionReplayGate) SettledReplays(paragraphID string) ([]ReplayTicket, error) {
	return nil, errNotImplemented
}

// CompareBudget reports the ticket records compared by the latest replay and
// the configured ceiling.
func (g *CaptionReplayGate) CompareBudget() (int64, int64) {
	return 0, 0
}
