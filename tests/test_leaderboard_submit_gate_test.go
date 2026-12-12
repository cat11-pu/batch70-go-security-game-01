package task

import (
	"errors"
	"testing"

	impl "gsb/batch70-go-game-leaderboard-submit-gate"
)

func submitPolicy() impl.LeaderboardPolicy {
	return impl.LeaderboardPolicy{
		MaxBoards:    8,
		MaxTickets:   16,
		MaxPerPlayer: 1,
		SubmitBudget: 1000,
		MaxScore:     500,
		MaxWindow:    600,
		MaxCompares:  64,
	}
}

func submitScore(t *testing.T, g *impl.LeaderboardSubmitGate, boardID, playerID string, score, deadline int) impl.TicketView {
	t.Helper()
	ticket, err := g.Admit(boardID, playerID, score, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d): %v", boardID, playerID, score, deadline, err)
	}
	return ticket
}

// Admission scenarios: a submission reserves score from the shared budget, a
// second submission from the same player is rejected, and a batch respects the
// per-player ceiling.
func TestApplyPolicyReplacesSubmitBounds(t *testing.T) {
	g := impl.NewLeaderboardSubmitGate(submitPolicy())
	next := impl.LeaderboardPolicy{
		MaxBoards:    12,
		MaxTickets:   24,
		MaxPerPlayer: 2,
		SubmitBudget: 1500,
		MaxScore:     900,
		MaxWindow:    900,
		MaxCompares:  96,
	}
	if err := g.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := g.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	g := impl.NewLeaderboardSubmitGate(submitPolicy())
	cases := []impl.LeaderboardPolicy{
		{MaxBoards: 0, MaxTickets: 16, MaxPerPlayer: 1, SubmitBudget: 1000, MaxScore: 500, MaxWindow: 600, MaxCompares: 64},
		{MaxBoards: 8, MaxTickets: 0, MaxPerPlayer: 1, SubmitBudget: 1000, MaxScore: 500, MaxWindow: 600, MaxCompares: 64},
		{MaxBoards: 8, MaxTickets: 16, MaxPerPlayer: 0, SubmitBudget: 1000, MaxScore: 500, MaxWindow: 600, MaxCompares: 64},
		{MaxBoards: 8, MaxTickets: 16, MaxPerPlayer: 1, SubmitBudget: 0, MaxScore: 500, MaxWindow: 600, MaxCompares: 64},
		{MaxBoards: 8, MaxTickets: 16, MaxPerPlayer: 1, SubmitBudget: 1000, MaxScore: 500, MaxWindow: 600, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := g.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := g.Policy(); got != submitPolicy() {
		t.Fatalf("Policy = %+v, want the original bounds after every rejection", got)
	}
}

func TestAdmitIssuesSubmitTicket(t *testing.T) {
	g := impl.NewLeaderboardSubmitGate(submitPolicy())
	ticket := submitScore(t, g, "arena", "player-one", 120, 90)
	if ticket.TicketID == "" || ticket.BoardID != "arena" || ticket.PlayerID != "player-one" {
		t.Fatalf("Admit = %+v, want a ticket bound to the arena and its player", ticket)
	}
	if ticket.Score != 120 || ticket.Consumed != 0 || ticket.Deadline != 90 || ticket.Generation != 1 || ticket.Settled {
		t.Fatalf("Admit = %+v, want a fresh ticket in cycle one", ticket)
	}
	board, ok := g.BoardInfo("arena")
	if !ok || board.Players != 1 || board.Tickets != 1 || board.Submitted != 0 || board.Generation != 1 || board.Closed {
		t.Fatalf("BoardInfo = %+v/%v, want one player and no settlement", board, ok)
	}
	budget := g.Budget()
	if budget.Limit != 1000 || budget.Used != 0 || budget.Remaining != 1000 || budget.Boards != 1 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the untouched submit budget", budget)
	}
	if stats := g.Stats(); stats.Admitted != 1 || stats.Boards != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats = %+v, want one admitted ticket", stats)
	}
}

func TestAdmitRejectsDuplicatePlayerAndBadRanges(t *testing.T) {
	g := impl.NewLeaderboardSubmitGate(submitPolicy())
	submitScore(t, g, "arena", "player-one", 100, 60)
	if _, err := g.Admit("arena", "player-one", 40, 60); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("second ticket for the same player = %v, want ErrTicketCap", err)
	}
	if _, err := g.Admit("arena", "player-two", 0, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero score = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Admit("arena", "player-two", 501, 60); !errors.Is(err, impl.ErrScoreRange) {
		t.Fatalf("score over the policy range = %v, want ErrScoreRange", err)
	}
	if _, err := g.Admit("arena", "player-two", 40, 0); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("deadline at frame zero = %v, want ErrDeadlineRange", err)
	}
	if _, err := g.Admit("arena", "player-two", 40, 601); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("deadline over the policy window = %v, want ErrDeadlineRange", err)
	}
	if _, err := g.Admit("", "player-two", 40, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty board identifier = %v, want ErrInvalidArgument", err)
	}
	if board, ok := g.BoardInfo("arena"); !ok || board.Tickets != 1 || board.Players != 1 {
		t.Fatalf("BoardInfo after rejected submissions = %+v/%v, want the single live player", board, ok)
	}
	if stats := g.Stats(); stats.Rejected != 6 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want six rejections and one admission", stats)
	}
}

func TestAdmitBatchHonoursPerPlayerCeiling(t *testing.T) {
	policy := submitPolicy()
	policy.MaxBoards = 3
	policy.MaxTickets = 8
	policy.MaxPerPlayer = 1
	g := impl.NewLeaderboardSubmitGate(policy)
	batch, err := g.AdmitBatch("arena", []string{"player-one", "player-two", "player-three"}, 50, 120)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if len(batch) != 3 {
		t.Fatalf("AdmitBatch returned %d tickets, want 3", len(batch))
	}
	for i, ticket := range batch {
		if ticket.BoardID != "arena" || ticket.Score != 50 || ticket.Settled {
			t.Fatalf("AdmitBatch ticket %d = %+v, want a live arena ticket", i, ticket)
		}
	}
	if _, err := g.AdmitBatch("arena", []string{"player-four", "player-four"}, 50, 120); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("batch with a repeated player = %v, want ErrTicketCap", err)
	}
	if _, err := g.AdmitBatch("arena", nil, 50, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty batch = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.AdmitBatch("arena", []string{"player-five", "player-six"}, 50, 120); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("batch over the ticket ceiling = %v, want ErrTicketCap", err)
	}
	if board, ok := g.BoardInfo("arena"); !ok || board.Tickets != 3 || board.Players != 3 {
		t.Fatalf("BoardInfo = %+v/%v, want three live players", board, ok)
	}
}

// Settlement scenarios: partial settlement accumulates, replays and overdrafts
// leave the budget alone, and a board settles as a unit.
func TestSettleChargesSubmitBudget(t *testing.T) {
	g := impl.NewLeaderboardSubmitGate(submitPolicy())
	ticket := submitScore(t, g, "arena", "player-one", 100, 90)
	first, err := g.Settle(ticket.TicketID, 40)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Ticket.Consumed != 40 || first.Remaining != 60 || first.Ticket.Settled {
		t.Fatalf("Settle = %+v, want forty consumed and sixty left", first)
	}
	if first.Compared < 0 || first.Compared > 64 {
		t.Fatalf("Settle compared %d records, want 0..64", first.Compared)
	}
	if budget := g.Budget(); budget.Used != 40 || budget.Remaining != 960 {
		t.Fatalf("Budget = %+v, want forty used", budget)
	}
	second, err := g.Settle(ticket.TicketID, 60)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || !second.Ticket.Settled {
		t.Fatalf("second Settle = %+v, want the ticket settled", second)
	}
	if budget := g.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget = %+v, want one hundred used", budget)
	}
	if stats := g.Stats(); stats.Settled != 1 || stats.Compares <= 0 {
		t.Fatalf("Stats = %+v, want one settled ticket and non-zero comparisons", stats)
	}
	if board, ok := g.BoardInfo("arena"); !ok || board.Submitted != 100 || board.Settled != 1 {
		t.Fatalf("BoardInfo = %+v/%v, want one hundred submitted", board, ok)
	}
}

func TestSettleRejectsOverdraftAndReplay(t *testing.T) {
	g := impl.NewLeaderboardSubmitGate(submitPolicy())
	ticket := submitScore(t, g, "arena", "player-one", 50, 60)
	if _, err := g.Settle(ticket.TicketID, 70); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the ticket score = %v, want ErrOverdraft", err)
	}
	if _, err := g.Settle("ghost#1", 10); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("settlement of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if _, err := g.Settle(ticket.TicketID, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero settlement = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Settle(ticket.TicketID, 50); err != nil {
		t.Fatalf("full settlement: %v", err)
	}
	if _, err := g.Settle(ticket.TicketID, 10); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("replayed settlement = %v, want ErrTicketSettled", err)
	}
	if budget := g.Budget(); budget.Used != 50 || budget.Remaining != 950 {
		t.Fatalf("Budget = %+v, want fifty used after rejected retries", budget)
	}
}

// Window scenarios: a deadline is extended, a ticket is released, and the
// public views follow both changes.
func TestExtendDeadlineAndReleaseTicket(t *testing.T) {
	g := impl.NewLeaderboardSubmitGate(submitPolicy())
	ticket := submitScore(t, g, "arena", "player-one", 45, 60)
	extended, err := g.ExtendDeadline(ticket.TicketID, 120)
	if err != nil {
		t.Fatalf("ExtendDeadline: %v", err)
	}
	if extended.Deadline != 120 || extended.TicketID != ticket.TicketID {
		t.Fatalf("ExtendDeadline = %+v, want the deadline moved to 120", extended)
	}
	if _, err := g.ExtendDeadline(ticket.TicketID, 601); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("deadline past the policy window = %v, want ErrDeadlineRange", err)
	}
	if _, err := g.ExtendDeadline("ghost#1", 120); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("extension of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if info, ok := g.TicketInfo(ticket.TicketID); !ok || info.Consumed != 0 || info.Settled {
		t.Fatalf("TicketInfo = %+v/%v, want the live ticket", info, ok)
	}
	released, err := g.ReleaseTicket(ticket.TicketID)
	if err != nil {
		t.Fatalf("ReleaseTicket: %v", err)
	}
	if released.TicketID != ticket.TicketID || released.Score != 45 {
		t.Fatalf("ReleaseTicket = %+v, want the released ticket", released)
	}
	if _, ok := g.TicketInfo(ticket.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the released ticket", ticket.TicketID)
	}
	if budget := g.Budget(); budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want the release to return every point", budget)
	}
	if _, err := g.ReleaseTicket(ticket.TicketID); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("released ticket repeated = %v, want ErrTicketMissing", err)
	}
}

// Expiry scenarios: an overdue ticket returns its score and the board list
// keeps only boards with live tickets.
func TestExpireDropsOverdueTickets(t *testing.T) {
	g := impl.NewLeaderboardSubmitGate(submitPolicy())
	short := submitScore(t, g, "arena", "player-one", 30, 40)
	long := submitScore(t, g, "cup", "player-two", 70, 90)
	view := g.Expire(60)
	if view.Now != 60 || view.Tickets != 1 || view.Boards != 1 || view.Released != 30 {
		t.Fatalf("Expire = %+v, want one ticket and thirty score released", view)
	}
	if _, ok := g.TicketInfo(short.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the expired ticket", short.TicketID)
	}
	if _, ok := g.TicketInfo(long.TicketID); !ok {
		t.Fatalf("TicketInfo(%q) lost a ticket inside its deadline", long.TicketID)
	}
	if budget := g.Budget(); budget.Used != 0 || budget.Remaining != 1000 || budget.Tickets != 1 || budget.Boards != 1 {
		t.Fatalf("Budget = %+v, want the released score back", budget)
	}
	if boards := g.ListBoards(); len(boards) != 1 || boards[0].BoardID != "cup" {
		t.Fatalf("ListBoards = %+v, want the board with a live ticket", boards)
	}
	if stats := g.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired ticket", stats)
	}
}

func TestFreezeThawStopsSubmission(t *testing.T) {
	g := impl.NewLeaderboardSubmitGate(submitPolicy())
	ticket := submitScore(t, g, "arena", "player-one", 40, 90)
	frozen, err := g.FreezeState("season-rollover")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "season-rollover" || frozen.Generation != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen gate in cycle one", frozen)
	}
	if _, err := g.Admit("arena", "player-two", 40, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("submission on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.Settle(ticket.TicketID, 10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("settlement on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	thawed, err := g.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" {
		t.Fatalf("ThawState = %+v, want a running gate", thawed)
	}
	fresh := submitScore(t, g, "arena", "player-two", 40, 60)
	if fresh.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want cycle one", fresh)
	}
	if _, err := g.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := g.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 2 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and two admissions", stats)
	}
}

func TestCloseBoardRejectsFurtherSubmits(t *testing.T) {
	g := impl.NewLeaderboardSubmitGate(submitPolicy())
	ticket := submitScore(t, g, "arena", "player-one", 40, 90)
	closed, err := g.CloseBoard("arena", 60)
	if err != nil {
		t.Fatalf("CloseBoard: %v", err)
	}
	if !closed.Closed || closed.BoardID != "arena" || closed.Tickets != 1 {
		t.Fatalf("CloseBoard = %+v, want a closed board with one live ticket", closed)
	}
	if _, err := g.Admit("arena", "player-two", 20, 60); !errors.Is(err, impl.ErrBoardClosed) {
		t.Fatalf("submission on a closed board = %v, want ErrBoardClosed", err)
	}
	if _, err := g.Settle(ticket.TicketID, 10); !errors.Is(err, impl.ErrBoardClosed) {
		t.Fatalf("settlement on a closed board = %v, want ErrBoardClosed", err)
	}
	if _, err := g.CloseBoard("arena", 60); !errors.Is(err, impl.ErrBoardClosed) {
		t.Fatalf("second close = %v, want ErrBoardClosed", err)
	}
	if _, err := g.CloseBoard("cup", 60); !errors.Is(err, impl.ErrBoardMissing) {
		t.Fatalf("close of an unknown board = %v, want ErrBoardMissing", err)
	}
}
