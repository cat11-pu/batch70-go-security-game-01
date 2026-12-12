package task

// Admit issues one submit ticket for a player on a leaderboard in the current
// cycle. The player must stay within the per-player ceiling and the ticket
// score is reserved from the shared budget before it becomes visible.
func (g *LeaderboardSubmitGate) Admit(boardID, playerID string, score, deadline int) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// AdmitBatch issues submit tickets for several players of one leaderboard as a
// single admission. The whole batch is accepted or rejected without a partial
// reservation.
func (g *LeaderboardSubmitGate) AdmitBatch(boardID string, players []string, score, deadline int) ([]TicketView, error) {
	return nil, errNotImplemented
}

// ExtendDeadline moves the deadline of a live submit ticket forward inside the
// policy window.
func (g *LeaderboardSubmitGate) ExtendDeadline(ticketID string, deadline int) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// ReleaseTicket returns the unsettled score of one live ticket to the shared
// submit budget.
func (g *LeaderboardSubmitGate) ReleaseTicket(ticketID string) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// BoardInfo returns the public view of one leaderboard.
func (g *LeaderboardSubmitGate) BoardInfo(boardID string) (BoardView, bool) {
	return BoardView{}, false
}

// ListBoards returns every open leaderboard in identifier order.
func (g *LeaderboardSubmitGate) ListBoards() []BoardView {
	return nil
}

// TicketInfo returns the public view of one submit ticket.
func (g *LeaderboardSubmitGate) TicketInfo(ticketID string) (TicketView, bool) {
	return TicketView{}, false
}
