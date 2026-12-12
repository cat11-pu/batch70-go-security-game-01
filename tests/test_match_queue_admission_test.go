package task

import (
	"errors"
	"testing"

	impl "gsb/batch70-go-game-match-queue-admission"
)

func queuePolicy() impl.QueuePolicy {
	return impl.QueuePolicy{
		MaxSegments:   8,
		MaxSeats:      16,
		MaxPerPlayer:  2,
		QueueCapacity: 1000,
		SeatTTL:       60,
		MaxWatermark:  500,
		MaxCompare:    48,
	}
}

func enqueuePlayer(t *testing.T, g *impl.MatchQueueGate, playerID, segmentID string, now int64) impl.SeatView {
	t.Helper()
	seat, err := g.Admit(impl.QueueRequest{PlayerID: playerID, SegmentID: segmentID}, now)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d): %v", playerID, segmentID, now, err)
	}
	return seat
}

// Admission scenarios: a seat lease is issued under the segment watermark, a
// repeated player is rejected, and grouped entry respects the player ceiling.
func TestApplyPolicyReplacesQueueBounds(t *testing.T) {
	g := impl.NewMatchQueueGate(queuePolicy())
	next := impl.QueuePolicy{
		MaxSegments:   12,
		MaxSeats:      24,
		MaxPerPlayer:  3,
		QueueCapacity: 1500,
		SeatTTL:       90,
		MaxWatermark:  600,
		MaxCompare:    64,
	}
	if err := g.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := g.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	g := impl.NewMatchQueueGate(queuePolicy())
	cases := []impl.QueuePolicy{
		{MaxSegments: 0, MaxSeats: 16, MaxPerPlayer: 2, QueueCapacity: 1000, SeatTTL: 60, MaxWatermark: 500, MaxCompare: 48},
		{MaxSegments: 8, MaxSeats: 0, MaxPerPlayer: 2, QueueCapacity: 1000, SeatTTL: 60, MaxWatermark: 500, MaxCompare: 48},
		{MaxSegments: 8, MaxSeats: 16, MaxPerPlayer: 0, QueueCapacity: 1000, SeatTTL: 60, MaxWatermark: 500, MaxCompare: 48},
		{MaxSegments: 8, MaxSeats: 16, MaxPerPlayer: 2, QueueCapacity: 0, SeatTTL: 60, MaxWatermark: 500, MaxCompare: 48},
		{MaxSegments: 8, MaxSeats: 16, MaxPerPlayer: 2, QueueCapacity: 1000, SeatTTL: 0, MaxWatermark: 500, MaxCompare: 48},
		{MaxSegments: 8, MaxSeats: 16, MaxPerPlayer: 2, QueueCapacity: 1000, SeatTTL: 60, MaxWatermark: 0, MaxCompare: 48},
	}
	for i, policy := range cases {
		if err := g.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := g.Policy(); got != queuePolicy() {
		t.Fatalf("Policy = %+v, want the original bounds after every rejection", got)
	}
}

func TestAdmitReservesSeatUnderSegmentWatermark(t *testing.T) {
	g := impl.NewMatchQueueGate(queuePolicy())
	seat := enqueuePlayer(t, g, "player-a", "ranked", 1000)
	if seat.SeatID == "" || seat.PlayerID != "player-a" || seat.SegmentID != "ranked" {
		t.Fatalf("Admit = %+v, want a seat bound to player-a in ranked", seat)
	}
	if seat.State != impl.SeatPending || seat.Generation != 1 || seat.ExpiresAt != 1060 || seat.Renewals != 0 {
		t.Fatalf("Admit = %+v, want a pending generation-1 seat expiring at 1060", seat)
	}
	segment, ok := g.SegmentInfo("ranked")
	if !ok || segment.Watermark != 500 || segment.Queued != 1 || segment.Seats != 1 || segment.Settled != 0 || segment.Generation != 1 {
		t.Fatalf("SegmentInfo = %+v/%v, want one queued player under the watermark", segment, ok)
	}
	if queue, ok := g.QueueInfo("ranked"); !ok || queue.Queued != 1 || queue.Seats != 1 || queue.Settled != 0 {
		t.Fatalf("QueueInfo = %+v/%v, want one waiting player", queue, ok)
	}
	if budget := g.Budget(); budget.Limit != 1000 || budget.Used != 1 || budget.Remaining != 999 || budget.Seats != 1 {
		t.Fatalf("Budget = %+v, want one reserved seat", budget)
	}
	if player, ok := g.PlayerInfo("player-a"); !ok || player.Seats != 1 || player.Settled != 0 {
		t.Fatalf("PlayerInfo = %+v/%v, want one seat", player, ok)
	}
	if pending := g.PendingSeats(); pending != 1 {
		t.Fatalf("PendingSeats = %d, want 1", pending)
	}
	if oldest := g.OldestExpiry(); oldest != 1060 {
		t.Fatalf("OldestExpiry = %d, want 1060", oldest)
	}
	if stats := g.Stats(); stats.Admitted != 1 || stats.Queued != 1 || stats.Seats != 1 {
		t.Fatalf("Stats = %+v, want one admitted seat", stats)
	}
}

func TestAdmitRejectsSecondRequestForSamePlayer(t *testing.T) {
	g := impl.NewMatchQueueGate(queuePolicy())
	enqueuePlayer(t, g, "player-a", "ranked", 1000)
	if _, err := g.Admit(impl.QueueRequest{PlayerID: "player-a", SegmentID: "ranked"}, 1010); !errors.Is(err, impl.ErrSeatExists) {
		t.Fatalf("second request for the same player = %v, want ErrSeatExists", err)
	}
	if _, err := g.Admit(impl.QueueRequest{PlayerID: "", SegmentID: "ranked"}, 1010); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty player identifier = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Admit(impl.QueueRequest{PlayerID: "player-b", SegmentID: ""}, 1010); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty segment identifier = %v, want ErrInvalidRequest", err)
	}
	if segment, ok := g.SegmentInfo("ranked"); !ok || segment.Queued != 1 || segment.Seats != 1 {
		t.Fatalf("SegmentInfo after rejected requests = %+v/%v, want the original seat", segment, ok)
	}
	if player, ok := g.PlayerInfo("player-b"); ok || player.Seats != 0 {
		t.Fatalf("PlayerInfo after rejected requests = %+v/%v, want no player-b", player, ok)
	}
	if stats := g.Stats(); stats.Rejected != 3 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want three rejections and one admission", stats)
	}
}

func TestAdmitRejectsSegmentOverWatermark(t *testing.T) {
	policy := queuePolicy()
	policy.MaxWatermark = 1
	g := impl.NewMatchQueueGate(policy)
	enqueuePlayer(t, g, "player-a", "duel", 1000)
	if _, err := g.Admit(impl.QueueRequest{PlayerID: "player-b", SegmentID: "duel"}, 1010); !errors.Is(err, impl.ErrWatermark) {
		t.Fatalf("entry over the segment watermark = %v, want ErrWatermark", err)
	}
	if queue, ok := g.QueueInfo("duel"); !ok || queue.Queued != 1 {
		t.Fatalf("QueueInfo = %+v/%v, want one queued player", queue, ok)
	}
	if stats := g.Stats(); stats.Rejected != 1 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want one rejection and one admission", stats)
	}
}

func TestAdmitGroupHonoursPerPlayerCeiling(t *testing.T) {
	policy := queuePolicy()
	policy.MaxPerPlayer = 3
	policy.MaxWatermark = 10
	g := impl.NewMatchQueueGate(policy)
	group, err := g.AdmitGroup(impl.QueueRequest{PlayerID: "party-a", SegmentID: "ranked"}, 3, 1000)
	if err != nil {
		t.Fatalf("AdmitGroup: %v", err)
	}
	if len(group) != 3 {
		t.Fatalf("AdmitGroup returned %d seats, want 3", len(group))
	}
	for i, seat := range group {
		if seat.PlayerID != "party-a" || seat.SegmentID != "ranked" || seat.State != impl.SeatPending {
			t.Fatalf("AdmitGroup seat %d = %+v, want a pending party seat", i, seat)
		}
	}
	if _, err := g.AdmitGroup(impl.QueueRequest{PlayerID: "party-a", SegmentID: "ranked"}, 1, 1000); !errors.Is(err, impl.ErrPlayerQuota) {
		t.Fatalf("group over the player ceiling = %v, want ErrPlayerQuota", err)
	}
	if _, err := g.AdmitGroup(impl.QueueRequest{PlayerID: "party-a", SegmentID: "ranked"}, 0, 1000); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty group = %v, want ErrInvalidRequest", err)
	}
	if player, ok := g.PlayerInfo("party-a"); !ok || player.Seats != 3 {
		t.Fatalf("PlayerInfo = %+v/%v, want three seats", player, ok)
	}
}

func TestRenewExtendsSeatInsidePolicyWindow(t *testing.T) {
	g := impl.NewMatchQueueGate(queuePolicy())
	seat := enqueuePlayer(t, g, "player-a", "ranked", 1000)
	renewed, err := g.Renew(seat.SeatID, 1100)
	if err != nil {
		t.Fatalf("Renew: %v", err)
	}
	if renewed.ExpiresAt != 1160 || renewed.Renewals != 1 || renewed.State != impl.SeatPending {
		t.Fatalf("Renew = %+v, want one renewal expiring at 1160", renewed)
	}
	if renewed.Generation != seat.Generation || renewed.PlayerID != seat.PlayerID || renewed.SegmentID != seat.SegmentID {
		t.Fatalf("Renew = %+v, want the seat identity preserved", renewed)
	}
	if _, err := g.Renew("ghost-seat", 1100); !errors.Is(err, impl.ErrSeatMissing) {
		t.Fatalf("renewal of an unknown seat = %v, want ErrSeatMissing", err)
	}
	if view := g.Expire(1200); view.Seats != 1 || view.Requeued != 1 {
		t.Fatalf("Expire(1200) = %+v, want the renewed seat requeued", view)
	}
	if _, err := g.Renew(seat.SeatID, 1300); !errors.Is(err, impl.ErrSeatExpired) {
		t.Fatalf("renewal of an expired seat = %v, want ErrSeatExpired", err)
	}
}

// Settlement scenarios: a confirmed match clears the queue slot, a segment
// settles as a unit, and release leaves without a settlement.
func TestSettleConfirmsMatchAndReleasesSeat(t *testing.T) {
	g := impl.NewMatchQueueGate(queuePolicy())
	seat := enqueuePlayer(t, g, "player-a", "ranked", 1000)
	view, err := g.Settle(seat.SeatID, 1030)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if view.Cleared != 1 || view.Remaining != 999 || view.Compared < 0 || view.Compared > 48 {
		t.Fatalf("Settle = %+v, want one cleared seat and 999 left", view)
	}
	if view.Seat.State != impl.SeatSettled || view.Seat.SeatID != seat.SeatID {
		t.Fatalf("Settle seat = %+v, want the settled seat", view.Seat)
	}
	if _, ok := g.SeatInfo(seat.SeatID); ok {
		t.Fatalf("SeatInfo(%q) still reports the settled seat", seat.SeatID)
	}
	if segment, ok := g.SegmentInfo("ranked"); !ok || segment.Queued != 0 || segment.Seats != 0 || segment.Settled != 1 {
		t.Fatalf("SegmentInfo = %+v/%v, want an empty settled segment", segment, ok)
	}
	if player, ok := g.PlayerInfo("player-a"); !ok || player.Seats != 0 || player.Settled != 1 {
		t.Fatalf("PlayerInfo = %+v/%v, want one settled seat", player, ok)
	}
	if budget := g.Budget(); budget.Used != 0 || budget.Remaining != 1000 || budget.Seats != 0 {
		t.Fatalf("Budget = %+v, want the capacity released", budget)
	}
	if pending := g.PendingSeats(); pending != 0 {
		t.Fatalf("PendingSeats = %d, want 0", pending)
	}
	if stats := g.Stats(); stats.Settled != 1 || stats.Compares <= 0 {
		t.Fatalf("Stats = %+v, want one settlement and non-zero comparisons", stats)
	}
}

func TestSettleRejectsReplayAndUnknownSeat(t *testing.T) {
	g := impl.NewMatchQueueGate(queuePolicy())
	seat := enqueuePlayer(t, g, "player-a", "ranked", 1000)
	if _, err := g.Settle(seat.SeatID, 1030); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if _, err := g.Settle(seat.SeatID, 1030); !errors.Is(err, impl.ErrSeatSettled) {
		t.Fatalf("replayed settlement = %v, want ErrSeatSettled", err)
	}
	if _, err := g.Settle("ghost-seat", 1030); !errors.Is(err, impl.ErrSeatMissing) {
		t.Fatalf("settlement of an unknown seat = %v, want ErrSeatMissing", err)
	}
	if budget := g.Budget(); budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want no capacity change after rejected retries", budget)
	}
	if stats := g.Stats(); stats.Settled != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats = %+v, want one settlement and two rejections", stats)
	}
}

func TestSettleSegmentClearsEverySeat(t *testing.T) {
	policy := queuePolicy()
	policy.MaxPerPlayer = 3
	g := impl.NewMatchQueueGate(policy)
	enqueuePlayer(t, g, "player-a", "ranked", 1000)
	enqueuePlayer(t, g, "player-b", "ranked", 1000)
	enqueuePlayer(t, g, "player-c", "ranked", 1000)
	view, err := g.SettleSegment("ranked", 1030)
	if err != nil {
		t.Fatalf("SettleSegment: %v", err)
	}
	if view.Cleared != 3 || view.Remaining != 997 {
		t.Fatalf("SettleSegment = %+v, want three cleared seats", view)
	}
	if queue, ok := g.QueueInfo("ranked"); !ok || queue.Queued != 0 || queue.Settled != 3 {
		t.Fatalf("QueueInfo = %+v/%v, want an empty settled queue", queue, ok)
	}
	if _, err := g.SettleSegment("ranked", 1030); !errors.Is(err, impl.ErrSeatSettled) {
		t.Fatalf("second SettleSegment = %v, want ErrSeatSettled", err)
	}
	if _, err := g.SettleSegment("ghost", 1030); !errors.Is(err, impl.ErrSegmentMissing) {
		t.Fatalf("SettleSegment on an unknown segment = %v, want ErrSegmentMissing", err)
	}
}

func TestReleaseLowersQueueWithoutSettlement(t *testing.T) {
	g := impl.NewMatchQueueGate(queuePolicy())
	seat := enqueuePlayer(t, g, "player-a", "ranked", 1000)
	released, err := g.Release(seat.SeatID)
	if err != nil {
		t.Fatalf("Release: %v", err)
	}
	if released.State != impl.SeatReleased || released.SeatID != seat.SeatID {
		t.Fatalf("Release = %+v, want the released seat", released)
	}
	if _, ok := g.SeatInfo(seat.SeatID); ok {
		t.Fatalf("SeatInfo(%q) still reports the released seat", seat.SeatID)
	}
	if segment, ok := g.SegmentInfo("ranked"); !ok || segment.Queued != 0 || segment.Seats != 0 || segment.Settled != 0 {
		t.Fatalf("SegmentInfo = %+v/%v, want the player removed without settlement", segment, ok)
	}
	if budget := g.Budget(); budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want the release to return the capacity", budget)
	}
	if _, err := g.Release(seat.SeatID); !errors.Is(err, impl.ErrSeatMissing) {
		t.Fatalf("released seat repeated = %v, want ErrSeatMissing", err)
	}
}
