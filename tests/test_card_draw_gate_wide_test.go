package task

import (
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-game-card-draw-gate"
)

// Concurrency scenarios use different decks and different tickets; the same
// ticket is exercised only by sequential drawing tests.
func TestConcurrentDistinctDecksAdmitIndependently(t *testing.T) {
	g := impl.NewCardDrawGate(drawPolicy())
	const decks = 8
	var wg sync.WaitGroup
	errs := make([]error, decks)
	for i := 0; i < decks; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = g.AdmitDeck(fmt.Sprintf("deck-%02d", n), 1)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("deck %d: AdmitDeck: %v", i, err)
		}
	}
	if listed := g.ListDecks(); len(listed) != decks {
		t.Fatalf("ListDecks = %d windows, want %d", len(listed), decks)
	}
	if budget := g.Budget(); budget.Decks != decks {
		t.Fatalf("Budget = %+v, want one deck per window", budget)
	}
	if stats := g.Stats(); stats.Decks != decks {
		t.Fatalf("Stats = %+v, want eight deck windows", stats)
	}
}

func TestConcurrentDistinctTicketsDrawOnce(t *testing.T) {
	g := impl.NewCardDrawGate(drawPolicy())
	startDeck(t, g, "deck-a", 1)
	const writers = 8
	for i := 0; i < writers; i++ {
		admitDraw(t, g, "deck-a", fmt.Sprintf("card-%02d", i), 10, 200)
	}
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = g.Draw(fmt.Sprintf("card-%02d", n))
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("ticket %d: Draw: %v", i, err)
		}
	}
	if budget := g.Budget(); budget.Used != writers*10 || budget.Remaining != 1200-writers*10 {
		t.Fatalf("Budget = %+v, want one charge per distinct ticket", budget)
	}
	if deck, ok := g.DeckInfo("deck-a"); !ok || deck.Drawn != writers || deck.Seq != writers {
		t.Fatalf("DeckInfo = %+v/%v, want %d drawn tickets", deck, ok, writers)
	}
	for i := 0; i < writers; i++ {
		ticket, ok := g.TicketInfo(fmt.Sprintf("card-%02d", i))
		if !ok || !ticket.Drawn {
			t.Fatalf("TicketInfo(card-%02d) = %+v/%v, want a drawn ticket", i, ticket, ok)
		}
	}
}

// Wide scale: drawing must stay inside the p99, memory and comparison budgets
// at both target sizes.
func TestWideCardDrawGateMeetsCompareBudget(t *testing.T) {
	const maxCompare = 128
	const decks = 64
	for _, total := range []int{50000, 100000} {
		perDeck := total / decks
		policy := impl.DrawPolicy{
			MaxDecks:    decks,
			MaxTickets:  total,
			MaxPerDeck:  perDeck,
			DrawBudget:  total * 4,
			MaxRound:    perDeck + 10,
			MaxDeadline: 1 << 30,
			MaxCompares: maxCompare,
		}
		g := impl.NewCardDrawGate(policy)
		for i := 0; i < decks; i++ {
			if _, err := g.AdmitDeck(fmt.Sprintf("deck-%02d", i), 1); err != nil {
				t.Fatalf("%d tickets: AdmitDeck(%d): %v", total, i, err)
			}
		}

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			deckID := fmt.Sprintf("deck-%02d", i%decks)
			ticketID := fmt.Sprintf("card-%06d", i)
			if _, err := g.Admit(deckID, ticketID, 2, 1000); err != nil {
				t.Fatalf("%d tickets: Admit(%q,%q): %v", total, deckID, ticketID, err)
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
			ticketID := fmt.Sprintf("card-%06d", i)
			start := time.Now()
			view, err := g.Draw(ticketID)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d tickets: Draw(%q): %v", total, ticketID, err)
			}
			if view.Compared <= 0 || view.Compared > maxCompare {
				t.Fatalf("%d tickets: Draw compared %d records, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 600*time.Microsecond {
			t.Fatalf("%d tickets p99 draw = %v, want at most 600us", total, p99)
		}
		if stats := g.Stats(); stats.Tickets != total || stats.Drawn != probes {
			t.Fatalf("%d tickets: Stats = %+v, want every ticket and probe counted", total, stats)
		}
	}
}
