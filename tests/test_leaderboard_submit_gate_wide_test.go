package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-game-leaderboard-submit-gate"
)

// Cycle scenarios: rotation drops old tickets and the next cycle starts with a
// clean submit budget.
func TestRotateStartsNextSubmitCycle(t *testing.T) {
	g := impl.NewLeaderboardSubmitGate(submitPolicy())
	ticket := submitScore(t, g, "arena", "player-one", 80, 120)
	view := g.Rotate(120)
	if view.Generation != 2 || view.Released != 1 || view.Budget != 1000 {
		t.Fatalf("Rotate = %+v, want cycle two and one released ticket", view)
	}
	if g.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", g.Generation())
	}
	if _, err := g.Settle(ticket.TicketID, 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-cycle ticket = %v, want ErrStaleGeneration", err)
	}
	if budget := g.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want a clean cycle two budget", budget)
	}
	fresh := submitScore(t, g, "arena", "player-one", 50, 90)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want cycle two", fresh)
	}
}

func TestSettleBoardSettlesPendingTickets(t *testing.T) {
	policy := submitPolicy()
	policy.MaxPerPlayer = 3
	policy.MaxTickets = 8
	g := impl.NewLeaderboardSubmitGate(policy)
	batch, err := g.AdmitBatch("arena", []string{"player-one", "player-two", "player-three"}, 40, 120)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	view, err := g.SettleBoard("arena", 120)
	if err != nil {
		t.Fatalf("SettleBoard: %v", err)
	}
	if view.Settled != 3 || view.Consumed != 120 || view.Remaining != 0 {
		t.Fatalf("SettleBoard = %+v, want every arena ticket settled", view)
	}
	if budget := g.Budget(); budget.Used != 120 || budget.Remaining != 880 {
		t.Fatalf("Budget = %+v, want one hundred twenty used", budget)
	}
	for i, candidate := range batch {
		info, ok := g.TicketInfo(candidate.TicketID)
		if !ok || !info.Settled || info.Consumed != 40 {
			t.Fatalf("TicketInfo %d = %+v/%v, want a settled ticket", i, info, ok)
		}
	}
	if stats := g.Stats(); stats.Settled != 3 {
		t.Fatalf("Stats = %+v, want three settled tickets", stats)
	}
}

// Recovery scenarios: a snapshot resumes on another instance and a malformed
// payload leaves the previous gate untouched.
func TestSnapshotRestoreKeepsLeaderboardState(t *testing.T) {
	policy := submitPolicy()
	policy.MaxPerPlayer = 2
	g := impl.NewLeaderboardSubmitGate(policy)
	first := submitScore(t, g, "arena", "player-one", 100, 90)
	second := submitScore(t, g, "cup", "player-two", 60, 120)
	if _, err := g.Settle(first.TicketID, 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewLeaderboardSubmitGate(impl.LeaderboardPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if budget := target.Budget(); budget.Used != 40 || budget.Remaining != 960 || budget.Limit != 1000 {
		t.Fatalf("Budget after restore = %+v, want forty used", budget)
	}
	if ticket, ok := target.TicketInfo(first.TicketID); !ok || ticket.Consumed != 40 || ticket.Settled {
		t.Fatalf("TicketInfo after restore = %+v/%v, want forty consumed and still live", ticket, ok)
	}
	if _, err := target.Settle(second.TicketID, 60); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget after restoring settlement = %+v, want one hundred used", budget)
	}
}

func TestSnapshotRestoreRejectsBadPayloadAtomically(t *testing.T) {
	g := impl.NewLeaderboardSubmitGate(submitPolicy())
	ticket := submitScore(t, g, "arena", "player-one", 100, 90)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewLeaderboardSubmitGate(submitPolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-submit-gate"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 0 || budget.Tickets != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous gate", i, budget)
		}
		if restored, ok := target.TicketInfo(ticket.TicketID); !ok || restored.Settled {
			t.Fatalf("TicketInfo after rejected payload %d = %+v/%v, want the live ticket", i, restored, ok)
		}
	}
}

// Concurrency scenarios use different players and different boards; the same
// player on the same board is exercised only by sequential tests.
func TestConcurrentDistinctPlayersSubmitIndependently(t *testing.T) {
	policy := submitPolicy()
	policy.MaxBoards = 1
	policy.MaxTickets = 8
	g := impl.NewLeaderboardSubmitGate(policy)
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = g.Admit("arena", fmt.Sprintf("player-%02d", n), 10, 60)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if board, ok := g.BoardInfo("arena"); !ok || board.Players != writers || board.Tickets != writers {
		t.Fatalf("BoardInfo = %+v/%v, want %d players and tickets", board, ok, writers)
	}
	if budget := g.Budget(); budget.Tickets != writers || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want %d live tickets and no settlement", budget, writers)
	}
	if stats := g.Stats(); stats.Admitted != writers {
		t.Fatalf("Stats = %+v, want %d admissions", stats, writers)
	}
}

func TestConcurrentDistinctBoardsSettleIndependently(t *testing.T) {
	policy := submitPolicy()
	policy.MaxBoards = 8
	policy.MaxTickets = 8
	g := impl.NewLeaderboardSubmitGate(policy)
	tickets := make([]impl.TicketView, 0, 8)
	for i := 0; i < 8; i++ {
		tickets = append(tickets, submitScore(t, g, fmt.Sprintf("board-%02d", i), fmt.Sprintf("player-%02d", i), 10, 90))
	}
	var wg sync.WaitGroup
	errs := make([]error, len(tickets))
	for i, ticket := range tickets {
		wg.Add(1)
		go func(n int, ticketID string) {
			defer wg.Done()
			_, errs[n] = g.Settle(ticketID, 10)
		}(i, ticket.TicketID)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("settler %d: Settle: %v", i, err)
		}
	}
	if budget := g.Budget(); budget.Used != 80 || budget.Remaining != 920 {
		t.Fatalf("Budget = %+v, want eighty used", budget)
	}
	if stats := g.Stats(); stats.Settled != 8 {
		t.Fatalf("Stats = %+v, want eight settled tickets", stats)
	}
}

// Wide scale: admission and settlement must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideLeaderboardSubmitGateMeetsLatencyBudget(t *testing.T) {
	const maxCompare = 36
	for _, total := range []int{50000, 100000} {
		policy := impl.LeaderboardPolicy{
			MaxBoards:    total,
			MaxTickets:   total,
			MaxPerPlayer: 1,
			SubmitBudget: total * 4,
			MaxScore:     10,
			MaxWindow:    1 << 30,
			MaxCompares:  maxCompare,
		}
		g := impl.NewLeaderboardSubmitGate(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			boardID := fmt.Sprintf("board-%07d", i)
			if _, err := g.Admit(boardID, fmt.Sprintf("player-%07d", i), 2, 1000); err != nil {
				t.Fatalf("%d tickets: Admit(%q): %v", total, boardID, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 72<<20 {
			t.Fatalf("%d tickets use %d bytes, want at most 72 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			ticketID := fmt.Sprintf("player-%07d#1", i%total)
			start := time.Now()
			view, err := g.Settle(ticketID, 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d tickets: Settle(%q): %v", total, ticketID, err)
			}
			if view.Compared <= 0 || view.Compared > maxCompare {
				t.Fatalf("%d tickets: Settle compared %d records, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 260*time.Microsecond {
			t.Fatalf("%d tickets p99 settle = %v, want at most 260us", total, p99)
		}
		if stats := g.Stats(); stats.Tickets != total || stats.Admitted != int64(total) {
			t.Fatalf("%d tickets: Stats = %+v, want every ticket counted", total, stats)
		}
	}
}
