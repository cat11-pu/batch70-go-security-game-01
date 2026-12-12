package task

import (
	"errors"
	"testing"

	impl "gsb/batch70-go-game-card-draw-gate"
)

func drawPolicy() impl.DrawPolicy {
	return impl.DrawPolicy{
		MaxDecks:    10,
		MaxTickets:  40,
		MaxPerDeck:  8,
		DrawBudget:  1200,
		MaxRound:    99,
		MaxDeadline: 600,
		MaxCompares: 128,
	}
}

func startDeck(t *testing.T, g *impl.CardDrawGate, deckID string, round int) impl.DeckView {
	t.Helper()
	view, err := g.AdmitDeck(deckID, round)
	if err != nil {
		t.Fatalf("AdmitDeck(%q,%d): %v", deckID, round, err)
	}
	return view
}

func admitDraw(t *testing.T, g *impl.CardDrawGate, deckID, ticketID string, cost, deadline int) impl.TicketView {
	t.Helper()
	view, err := g.Admit(deckID, ticketID, cost, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d): %v", deckID, ticketID, cost, deadline, err)
	}
	return view
}

// Admission scenarios: starting a round window, ordering, duplicate rejection
// and the per-deck ceiling.
func TestAdmitDeckStartsRoundWindow(t *testing.T) {
	g := impl.NewCardDrawGate(drawPolicy())
	deck := startDeck(t, g, "deck-a", 1)
	if deck.DeckID != "deck-a" || deck.Round != 1 || deck.Tickets != 0 || deck.Seq != 0 || deck.Generation != 1 || deck.Closed {
		t.Fatalf("AdmitDeck = %+v, want an empty live window at generation one", deck)
	}
	if _, err := g.AdmitDeck("deck-a", 2); !errors.Is(err, impl.ErrDeckExists) {
		t.Fatalf("second window for one deck = %v, want ErrDeckExists", err)
	}
	if _, err := g.AdmitDeck("deck-b", 0); !errors.Is(err, impl.ErrRoundRange) {
		t.Fatalf("round zero = %v, want ErrRoundRange", err)
	}
	if _, err := g.AdmitDeck("deck-b", 100); !errors.Is(err, impl.ErrRoundRange) {
		t.Fatalf("round past the policy range = %v, want ErrRoundRange", err)
	}
	if _, err := g.AdmitDeck("", 1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty deck identifier = %v, want ErrInvalidArgument", err)
	}
	if decks := g.ListDecks(); len(decks) != 1 || decks[0].DeckID != "deck-a" {
		t.Fatalf("ListDecks = %+v, want the one live window", decks)
	}
	if stats := g.Stats(); stats.Decks != 1 || stats.Admitted != 0 {
		t.Fatalf("Stats = %+v, want one deck and no tickets", stats)
	}
}

func TestAdmitAssignsOrderWithinWindow(t *testing.T) {
	g := impl.NewCardDrawGate(drawPolicy())
	startDeck(t, g, "deck-a", 3)
	first := admitDraw(t, g, "deck-a", "card-01", 12, 200)
	if first.DeckID != "deck-a" || first.TicketID != "card-01" || first.Round != 3 || first.Seq != 1 || first.Cost != 12 || first.Generation != 1 || first.Drawn || first.Voided {
		t.Fatalf("Admit = %+v, want a live first ticket in round three", first)
	}
	if first.Deadline != 200 {
		t.Fatalf("Admit = %+v, want the requested deadline", first)
	}
	second := admitDraw(t, g, "deck-a", "card-02", 8, 200)
	if second.Seq != 2 {
		t.Fatalf("second Admit = %+v, want sequence two", second)
	}
	deck, ok := g.DeckInfo("deck-a")
	if !ok || deck.Tickets != 2 || deck.Seq != 2 || deck.Drawn != 0 || deck.Round != 3 {
		t.Fatalf("DeckInfo = %+v/%v, want two live tickets in the same round", deck, ok)
	}
	if tickets := g.ListTickets("deck-a"); len(tickets) != 2 || tickets[1].TicketID != "card-02" {
		t.Fatalf("ListTickets = %+v, want two ordered tickets", tickets)
	}
	if budget := g.Budget(); budget.Limit != 1200 || budget.Used != 0 || budget.Remaining != 1200 || budget.Tickets != 2 {
		t.Fatalf("Budget = %+v, want the untouched draw budget", budget)
	}
}

func TestAdmitRejectsDuplicateTicketAndBadCost(t *testing.T) {
	g := impl.NewCardDrawGate(drawPolicy())
	startDeck(t, g, "deck-a", 1)
	admitDraw(t, g, "deck-a", "card-01", 12, 200)
	if _, err := g.Admit("deck-a", "card-01", 5, 200); !errors.Is(err, impl.ErrTicketExists) {
		t.Fatalf("duplicate ticket = %v, want ErrTicketExists", err)
	}
	if _, err := g.Admit("deck-a", "card-02", 0, 200); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero cost = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Admit("ghost", "card-02", 5, 200); !errors.Is(err, impl.ErrDeckMissing) {
		t.Fatalf("ticket on an unknown deck = %v, want ErrDeckMissing", err)
	}
	if _, err := g.Admit("deck-a", "card-02", 5, 0); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("deadline at frame zero = %v, want ErrDeadlineRange", err)
	}
	if _, err := g.Admit("deck-a", "card-02", 5, 601); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("deadline past the policy window = %v, want ErrDeadlineRange", err)
	}
	if deck, ok := g.DeckInfo("deck-a"); !ok || deck.Tickets != 1 || deck.Seq != 1 {
		t.Fatalf("DeckInfo after rejected tickets = %+v/%v, want the untouched window", deck, ok)
	}
	if stats := g.Stats(); stats.Rejected != 5 || stats.Tickets != 1 {
		t.Fatalf("Stats = %+v, want five rejections and one ticket", stats)
	}
}

func TestAdmitRejectsOverDeckCap(t *testing.T) {
	policy := drawPolicy()
	policy.MaxDecks = 2
	policy.MaxTickets = 3
	policy.MaxPerDeck = 2
	g := impl.NewCardDrawGate(policy)
	startDeck(t, g, "deck-a", 1)
	admitDraw(t, g, "deck-a", "card-01", 5, 200)
	admitDraw(t, g, "deck-a", "card-02", 5, 200)
	if _, err := g.Admit("deck-a", "card-03", 5, 200); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("ticket over the per-deck ceiling = %v, want ErrTicketCap", err)
	}
	startDeck(t, g, "deck-b", 1)
	admitDraw(t, g, "deck-b", "card-01", 5, 200)
	if _, err := g.AdmitDeck("deck-c", 1); !errors.Is(err, impl.ErrDeckCap) {
		t.Fatalf("third deck window = %v, want ErrDeckCap", err)
	}
	if _, ok := g.TicketInfo("card-03"); ok {
		t.Fatal("TicketInfo reports a rejected ticket")
	}
	if deck, ok := g.DeckInfo("deck-a"); !ok || deck.Tickets != 2 {
		t.Fatalf("DeckInfo = %+v/%v, want two tickets", deck, ok)
	}
	if budget := g.Budget(); budget.Tickets != 3 || budget.Decks != 2 {
		t.Fatalf("Budget = %+v, want three tickets over two decks", budget)
	}
}

func TestCloseWindowRefusesFurtherTickets(t *testing.T) {
	g := impl.NewCardDrawGate(drawPolicy())
	startDeck(t, g, "deck-a", 1)
	admitDraw(t, g, "deck-a", "card-01", 10, 200)
	closed, err := g.CloseWindow("deck-a", 210)
	if err != nil {
		t.Fatalf("CloseWindow: %v", err)
	}
	if !closed.Closed || closed.Tickets != 1 || closed.Round != 1 {
		t.Fatalf("CloseWindow = %+v, want a closed window keeping its ticket", closed)
	}
	if _, err := g.Admit("deck-a", "card-02", 10, 200); !errors.Is(err, impl.ErrWindowClosed) {
		t.Fatalf("admission into a closed window = %v, want ErrWindowClosed", err)
	}
	if _, err := g.Draw("card-01"); !errors.Is(err, impl.ErrWindowClosed) {
		t.Fatalf("draw from a closed window = %v, want ErrWindowClosed", err)
	}
	if _, err := g.CloseWindow("deck-a", 220); !errors.Is(err, impl.ErrWindowClosed) {
		t.Fatalf("second close = %v, want ErrWindowClosed", err)
	}
	if _, err := g.DrawDeck("ghost"); !errors.Is(err, impl.ErrDeckMissing) {
		t.Fatalf("draw of an unknown deck = %v, want ErrDeckMissing", err)
	}
	if budget := g.Budget(); budget.Used != 0 {
		t.Fatalf("Budget = %+v, want nothing drawn from a closed window", budget)
	}
}

func TestRenewTicketMovesDeadline(t *testing.T) {
	g := impl.NewCardDrawGate(drawPolicy())
	startDeck(t, g, "deck-a", 1)
	admitDraw(t, g, "deck-a", "card-01", 10, 60)
	renewed, err := g.RenewTicket("card-01", 200)
	if err != nil {
		t.Fatalf("RenewTicket: %v", err)
	}
	if renewed.Deadline != 200 || renewed.TicketID != "card-01" {
		t.Fatalf("RenewTicket = %+v, want the deadline moved to 200", renewed)
	}
	if _, err := g.RenewTicket("card-01", 601); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("renewal past the policy window = %v, want ErrDeadlineRange", err)
	}
	if _, err := g.RenewTicket("ghost", 200); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("renewal of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if _, err := g.Draw("card-01"); err != nil {
		t.Fatalf("Draw: %v", err)
	}
	if _, err := g.RenewTicket("card-01", 200); !errors.Is(err, impl.ErrTicketDrawn) {
		t.Fatalf("renewal of a drawn ticket = %v, want ErrTicketDrawn", err)
	}
}

// Drawing scenarios: one ticket at a time, whole-window drains, and the shared
// draw budget.
func TestDrawConsumesTicketAndChargesBudget(t *testing.T) {
	g := impl.NewCardDrawGate(drawPolicy())
	startDeck(t, g, "deck-a", 1)
	admitDraw(t, g, "deck-a", "card-01", 30, 200)
	admitDraw(t, g, "deck-a", "card-02", 50, 200)
	view, err := g.Draw("card-01")
	if err != nil {
		t.Fatalf("Draw: %v", err)
	}
	if view.TicketID != "card-01" || view.DeckID != "deck-a" || view.Round != 1 || view.Seq != 1 || view.Cost != 30 || view.Remaining != 1170 {
		t.Fatalf("Draw = %+v, want the first ticket charged", view)
	}
	if view.Compared <= 0 || view.Compared > 128 {
		t.Fatalf("Draw compared %d records, want 1..128", view.Compared)
	}
	if ticket, ok := g.TicketInfo("card-01"); !ok || !ticket.Drawn {
		t.Fatalf("TicketInfo = %+v/%v, want the first ticket drawn", ticket, ok)
	}
	if deck, ok := g.DeckInfo("deck-a"); !ok || deck.Drawn != 1 || deck.Tickets != 2 {
		t.Fatalf("DeckInfo = %+v/%v, want one drawn ticket", deck, ok)
	}
	if budget := g.Budget(); budget.Used != 30 || budget.Remaining != 1170 || budget.Tickets != 2 {
		t.Fatalf("Budget = %+v, want thirty used", budget)
	}
	if stats := g.Stats(); stats.Drawn != 1 || stats.Compares <= 0 {
		t.Fatalf("Stats = %+v, want one draw and comparisons", stats)
	}
}

func TestDrawRejectsDrawnAndVoidedTicket(t *testing.T) {
	g := impl.NewCardDrawGate(drawPolicy())
	startDeck(t, g, "deck-a", 1)
	admitDraw(t, g, "deck-a", "card-01", 30, 200)
	admitDraw(t, g, "deck-a", "card-02", 20, 200)
	if _, err := g.Draw("card-01"); err != nil {
		t.Fatalf("Draw: %v", err)
	}
	if _, err := g.Draw("card-01"); !errors.Is(err, impl.ErrTicketDrawn) {
		t.Fatalf("repeated draw = %v, want ErrTicketDrawn", err)
	}
	if _, err := g.ReleaseTicket("card-02"); err != nil {
		t.Fatalf("ReleaseTicket: %v", err)
	}
	if _, err := g.Draw("card-02"); !errors.Is(err, impl.ErrTicketVoided) {
		t.Fatalf("draw of a released ticket = %v, want ErrTicketVoided", err)
	}
	if _, err := g.Draw("ghost"); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("draw of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if budget := g.Budget(); budget.Used != 30 || budget.Remaining != 1170 {
		t.Fatalf("Budget = %+v, want only the first ticket charged", budget)
	}
}

func TestDrawDeckDrainsWindowInOrder(t *testing.T) {
	g := impl.NewCardDrawGate(drawPolicy())
	startDeck(t, g, "deck-a", 2)
	admitDraw(t, g, "deck-a", "card-01", 10, 200)
	admitDraw(t, g, "deck-a", "card-02", 15, 200)
	admitDraw(t, g, "deck-a", "card-03", 20, 200)
	view, err := g.DrawDeck("deck-a")
	if err != nil {
		t.Fatalf("DrawDeck: %v", err)
	}
	if view.DeckID != "deck-a" || view.Seq != 3 || view.Cost != 45 || view.Remaining != 1155 {
		t.Fatalf("DrawDeck = %+v, want all three tickets at sequence three", view)
	}
	if view.Compared <= 0 || view.Compared > 128 {
		t.Fatalf("DrawDeck compared %d records, want 1..128", view.Compared)
	}
	deck, ok := g.DeckInfo("deck-a")
	if !ok || deck.Drawn != 3 || deck.Tickets != 3 || deck.Seq != 3 {
		t.Fatalf("DeckInfo = %+v/%v, want the whole window drawn", deck, ok)
	}
	if budget := g.Budget(); budget.Used != 45 || budget.Remaining != 1155 {
		t.Fatalf("Budget = %+v, want forty-five used", budget)
	}
	if _, err := g.DrawDeck("deck-a"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("draining an empty window = %v, want ErrInvalidArgument", err)
	}
}

func TestReleaseTicketReturnsCost(t *testing.T) {
	g := impl.NewCardDrawGate(drawPolicy())
	startDeck(t, g, "deck-a", 1)
	admitDraw(t, g, "deck-a", "card-01", 30, 200)
	admitDraw(t, g, "deck-a", "card-02", 20, 200)
	if _, err := g.Draw("card-01"); err != nil {
		t.Fatalf("Draw: %v", err)
	}
	if _, err := g.ReleaseTicket("card-01"); !errors.Is(err, impl.ErrTicketDrawn) {
		t.Fatalf("release of a drawn ticket = %v, want ErrTicketDrawn", err)
	}
	released, err := g.ReleaseTicket("card-02")
	if err != nil {
		t.Fatalf("ReleaseTicket: %v", err)
	}
	if released.TicketID != "card-02" || released.Cost != 20 || !released.Voided {
		t.Fatalf("ReleaseTicket = %+v, want the voided ticket", released)
	}
	if _, err := g.ReleaseTicket("card-02"); !errors.Is(err, impl.ErrTicketVoided) {
		t.Fatalf("repeated release = %v, want ErrTicketVoided", err)
	}
	if budget := g.Budget(); budget.Tickets != 1 || budget.Used != 30 {
		t.Fatalf("Budget = %+v, want one live ticket and thirty used", budget)
	}
}

// Expiry and rotation scenarios.
func TestExpireVoidsTicketsAtDeadline(t *testing.T) {
	g := impl.NewCardDrawGate(drawPolicy())
	startDeck(t, g, "short", 1)
	startDeck(t, g, "long", 1)
	admitDraw(t, g, "short", "card-short", 25, 40)
	admitDraw(t, g, "long", "card-long", 45, 90)
	view := g.Expire(60)
	if view.Now != 60 || view.Tickets != 1 || view.Decks != 1 || view.Released != 25 {
		t.Fatalf("Expire = %+v, want one ticket and twenty-five cost released", view)
	}
	if _, ok := g.TicketInfo("card-short"); ok {
		t.Fatal("TicketInfo still reports the expired ticket")
	}
	if _, ok := g.TicketInfo("card-long"); !ok {
		t.Fatal("TicketInfo lost a ticket inside its deadline")
	}
	if budget := g.Budget(); budget.Used != 0 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the released cost back", budget)
	}
	if stats := g.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired ticket", stats)
	}
}

func TestExpireLeavesFrozenGate(t *testing.T) {
	g := impl.NewCardDrawGate(drawPolicy())
	startDeck(t, g, "deck-a", 1)
	admitDraw(t, g, "deck-a", "card-01", 25, 40)
	frozen, err := g.FreezeState("deal-cutscene")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "deal-cutscene" {
		t.Fatalf("FreezeState = %+v, want a frozen gate", frozen)
	}
	if view := g.Expire(60); view.Tickets != 0 || view.Released != 0 {
		t.Fatalf("Expire on a frozen gate = %+v, want nothing released", view)
	}
	if _, ok := g.TicketInfo("card-01"); !ok {
		t.Fatal("Expire removed a ticket from a frozen gate")
	}
	if _, err := g.ThawState("resume"); err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if view := g.Expire(60); view.Tickets != 1 || view.Released != 25 {
		t.Fatalf("Expire after thaw = %+v, want the expired ticket released", view)
	}
	if stats := g.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and one expiry", stats)
	}
}

func TestRotateAdvancesGenerationAndDropsDecks(t *testing.T) {
	g := impl.NewCardDrawGate(drawPolicy())
	startDeck(t, g, "deck-a", 4)
	admitDraw(t, g, "deck-a", "card-01", 40, 200)
	view := g.Rotate(220)
	if view.Generation != 2 || view.Released != 1 || view.Budget != 1200 {
		t.Fatalf("Rotate = %+v, want generation two and one released ticket", view)
	}
	if _, ok := g.DeckInfo("deck-a"); ok {
		t.Fatal("DeckInfo still reports a deck of the old generation")
	}
	if _, err := g.Draw("card-01"); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("draw of an old ticket = %v, want ErrTicketMissing", err)
	}
	fresh := startDeck(t, g, "deck-a", 1)
	if fresh.Generation != 2 || fresh.Round != 1 || fresh.Seq != 0 {
		t.Fatalf("AdmitDeck after rotation = %+v, want a fresh window at generation two", fresh)
	}
	ticket := admitDraw(t, g, "deck-a", "card-02", 50, 90)
	if ticket.Generation != 2 || ticket.Seq != 1 {
		t.Fatalf("Admit after rotation = %+v, want a fresh sequence at generation two", ticket)
	}
	if budget := g.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1200 {
		t.Fatalf("Budget = %+v, want a clean generation two budget", budget)
	}
}

// Recovery scenarios: freeze keeps the window, and a snapshot resumes on
// another instance.
func TestFreezeThawResumesDraw(t *testing.T) {
	g := impl.NewCardDrawGate(drawPolicy())
	startDeck(t, g, "deck-a", 1)
	admitDraw(t, g, "deck-a", "card-01", 30, 200)
	frozen, err := g.FreezeState("deal-cutscene")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "deal-cutscene" || frozen.Generation != 1 || frozen.Tickets != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen gate with one ticket", frozen)
	}
	if _, err := g.Admit("deck-a", "card-02", 10, 200); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.Draw("card-01"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("draw on a frozen gate = %v, want ErrFrozen", err)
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
	if _, err := g.Draw("card-01"); err != nil {
		t.Fatalf("Draw after thaw: %v", err)
	}
	if _, err := g.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := g.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Drawn != 1 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and one draw", stats)
	}
}

func TestSnapshotRestoreKeepsDecksAndBudget(t *testing.T) {
	g := impl.NewCardDrawGate(drawPolicy())
	startDeck(t, g, "deck-a", 2)
	admitDraw(t, g, "deck-a", "card-01", 30, 200)
	admitDraw(t, g, "deck-a", "card-02", 50, 200)
	admitDraw(t, g, "deck-a", "card-03", 20, 200)
	if _, err := g.Draw("card-01"); err != nil {
		t.Fatalf("Draw: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewCardDrawGate(impl.DrawPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if budget := target.Budget(); budget.Generation != 1 || budget.Used != 30 || budget.Remaining != 1170 || budget.Tickets != 3 {
		t.Fatalf("Budget after restore = %+v, want thirty used over three tickets", budget)
	}
	deck, ok := target.DeckInfo("deck-a")
	if !ok || deck.Drawn != 1 || deck.Tickets != 3 || deck.Round != 2 || deck.Seq != 3 {
		t.Fatalf("DeckInfo after restore = %+v/%v, want the drawn window", deck, ok)
	}
	if ticket, ok := target.TicketInfo("card-02"); !ok || ticket.Drawn || ticket.Seq != 2 {
		t.Fatalf("TicketInfo after restore = %+v/%v, want the live second ticket", ticket, ok)
	}
	if _, err := target.DrawDeck("deck-a"); err != nil {
		t.Fatalf("DrawDeck after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Remaining != 1100 {
		t.Fatalf("Budget after restoring draws = %+v, want one hundred used", budget)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-draw-gate"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 100 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous state", i, budget)
		}
		if deck, ok := target.DeckInfo("deck-a"); !ok || deck.Drawn != 3 {
			t.Fatalf("DeckInfo after rejected payload %d = %+v/%v, want the previous window", i, deck, ok)
		}
	}
}
