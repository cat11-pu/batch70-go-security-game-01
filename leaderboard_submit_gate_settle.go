package task

// Settle consumes score from one live ticket and charges the same amount to
// the shared submit budget. A partially settled ticket keeps its remaining
// score.
func (g *LeaderboardSubmitGate) Settle(ticketID string, amount int) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// SettleBoard settles every live ticket of one leaderboard.
func (g *LeaderboardSubmitGate) SettleBoard(boardID string, now int) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// Expire invalidates every ticket whose deadline is at or before the given
// frame and returns its unsettled score to the shared budget.
func (g *LeaderboardSubmitGate) Expire(now int) ExpireView {
	return ExpireView{}
}

// Rotate starts a new submit cycle, drops every ticket of the old cycle and
// clears the shared submit budget.
func (g *LeaderboardSubmitGate) Rotate(now int) RotateView {
	return RotateView{}
}

// CloseBoard closes one leaderboard so that it stops accepting submissions and
// settlements.
func (g *LeaderboardSubmitGate) CloseBoard(boardID string, now int) (BoardView, error) {
	return BoardView{}, errNotImplemented
}
