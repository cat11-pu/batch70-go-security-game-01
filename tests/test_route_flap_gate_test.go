package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-infra-route-flap-gate"
)

func flapPolicy() impl.FlapPolicy {
	return impl.FlapPolicy{
		MaxRoutes:    8,
		MaxTickets:   16,
		MaxPerRoute:  1,
		FlapBudget:   1000,
		StableWindow: 600,
		MaxPenalty:   400,
		MaxCompares:  64,
	}
}

func admitRoute(t *testing.T, g *impl.RouteFlapGate, routeID, nextHop string, penalty, deadline int) impl.UpdateView {
	t.Helper()
	ticket, err := g.Admit(routeID, nextHop, penalty, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d): %v", routeID, nextHop, penalty, deadline, err)
	}
	return ticket
}

// Policy and admission scenarios: bounds are replaced atomically and one
// update ticket is issued per route on the current generation.
func TestApplyPolicyReplacesFlapBounds(t *testing.T) {
	g := impl.NewRouteFlapGate(flapPolicy())
	next := impl.FlapPolicy{
		MaxRoutes:    12,
		MaxTickets:   24,
		MaxPerRoute:  2,
		FlapBudget:   1500,
		StableWindow: 900,
		MaxPenalty:   600,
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
	g := impl.NewRouteFlapGate(flapPolicy())
	cases := []impl.FlapPolicy{
		{MaxRoutes: 0, MaxTickets: 16, MaxPerRoute: 1, FlapBudget: 1000, StableWindow: 600, MaxPenalty: 400, MaxCompares: 64},
		{MaxRoutes: 8, MaxTickets: 0, MaxPerRoute: 1, FlapBudget: 1000, StableWindow: 600, MaxPenalty: 400, MaxCompares: 64},
		{MaxRoutes: 8, MaxTickets: 16, MaxPerRoute: 0, FlapBudget: 1000, StableWindow: 600, MaxPenalty: 400, MaxCompares: 64},
		{MaxRoutes: 8, MaxTickets: 16, MaxPerRoute: 1, FlapBudget: 0, StableWindow: 600, MaxPenalty: 400, MaxCompares: 64},
		{MaxRoutes: 8, MaxTickets: 16, MaxPerRoute: 1, FlapBudget: 1000, StableWindow: 0, MaxPenalty: 400, MaxCompares: 64},
		{MaxRoutes: 8, MaxTickets: 16, MaxPerRoute: 1, FlapBudget: 1000, StableWindow: 600, MaxPenalty: 0, MaxCompares: 64},
		{MaxRoutes: 8, MaxTickets: 16, MaxPerRoute: 1, FlapBudget: 1000, StableWindow: 600, MaxPenalty: 400, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := g.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := g.Policy(); got != flapPolicy() {
		t.Fatalf("Policy = %+v, want the original bounds after every rejection", got)
	}
}

func TestAdmitAcceptsRouteUpdateAndReservesPenalty(t *testing.T) {
	g := impl.NewRouteFlapGate(flapPolicy())
	ticket := admitRoute(t, g, "as-64512", "192.0.2.1", 120, 90)
	if ticket.TicketID == "" || ticket.RouteID != "as-64512" || ticket.NextHop != "192.0.2.1" {
		t.Fatalf("Admit = %+v, want a live update ticket for the route", ticket)
	}
	if ticket.Penalty != 120 || ticket.Consumed != 0 || ticket.Deadline != 90 {
		t.Fatalf("Admit = %+v, want a fresh ticket with a 120 penalty at deadline 90", ticket)
	}
	if ticket.Generation != 1 || ticket.Settled {
		t.Fatalf("Admit = %+v, want generation one and unsettled", ticket)
	}
	route, ok := g.RouteInfo("as-64512")
	if !ok || route.NextHop != "192.0.2.1" || route.Tickets != 1 || route.Generation != 1 {
		t.Fatalf("RouteInfo = %+v/%v, want one live route at generation one", route, ok)
	}
	budget := g.Budget()
	if budget.Limit != 1000 || budget.Used != 0 || budget.Remaining != 1000 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the untouched flap budget", budget)
	}
	if stats := g.Stats(); stats.Admitted != 1 || stats.Routes != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats = %+v, want one admitted update", stats)
	}
	pending, err := g.PendingUpdates("as-64512")
	if err != nil {
		t.Fatalf("PendingUpdates: %v", err)
	}
	if len(pending) != 1 || pending[0].TicketID != ticket.TicketID {
		t.Fatalf("PendingUpdates = %+v, want the admitted ticket", pending)
	}
	if got := g.OldestDeadline(); got != 90 {
		t.Fatalf("OldestDeadline = %d, want 90", got)
	}
}

func TestAdmitRejectsDuplicateRouteAndBadRanges(t *testing.T) {
	g := impl.NewRouteFlapGate(flapPolicy())
	admitRoute(t, g, "as-64513", "192.0.2.2", 80, 60)
	if _, err := g.Admit("as-64513", "192.0.2.3", 40, 60); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("second update on the same route = %v, want ErrTicketCap", err)
	}
	if _, err := g.Admit("as-64514", "192.0.2.4", 0, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero penalty = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Admit("as-64514", "192.0.2.4", 40, 0); !errors.Is(err, impl.ErrPenaltyRange) {
		t.Fatalf("deadline at tick zero = %v, want ErrPenaltyRange", err)
	}
	if _, err := g.Admit("as-64514", "192.0.2.4", 40, 601); !errors.Is(err, impl.ErrPenaltyRange) {
		t.Fatalf("deadline past the stable window = %v, want ErrPenaltyRange", err)
	}
	if _, err := g.Admit("as-64514", "192.0.2.4", 401, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("penalty over the policy ceiling = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Admit("", "192.0.2.4", 40, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty route identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Admit("as-64514", "", 40, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty next hop = %v, want ErrInvalidArgument", err)
	}
	if route, ok := g.RouteInfo("as-64514"); ok || route.Tickets != 0 {
		t.Fatalf("RouteInfo after rejected admissions = %+v/%v, want no route", route, ok)
	}
	if stats := g.Stats(); stats.Rejected != 6 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want six rejections and one admission", stats)
	}
}

func TestAdmitSuppressesRepeatedFlipsInWindow(t *testing.T) {
	policy := flapPolicy()
	policy.MaxPerRoute = 3
	g := impl.NewRouteFlapGate(policy)
	first := admitRoute(t, g, "as-64515", "192.0.2.5", 60, 120)
	if _, err := g.Settle(first.TicketID, 60); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if _, err := g.Admit("as-64515", "192.0.2.6", 40, 120); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("update inside a suppressed window = %v, want ErrTicketCap", err)
	}
	if got := g.FlapCount("as-64515"); got != 1 {
		t.Fatalf("FlapCount = %d, want one flip", got)
	}
	if suppressed := g.SuppressedRoutes(); len(suppressed) != 1 || suppressed[0].RouteID != "as-64515" {
		t.Fatalf("SuppressedRoutes = %+v, want the settled route", suppressed)
	}
	if view := g.Expire(120); view.Routes != 1 || view.Released != 0 {
		t.Fatalf("Expire = %+v, want the suppressed window closed", view)
	}
	second := admitRoute(t, g, "as-64515", "192.0.2.6", 40, 240)
	if second.Generation != 1 || second.Deadline != 240 {
		t.Fatalf("Admit after the window = %+v, want a fresh update", second)
	}
	if got := g.FlapCount("as-64515"); got != 2 {
		t.Fatalf("FlapCount after reopening = %d, want two flips", got)
	}
}

// Settlement scenarios: penalty is charged to the shared budget exactly once,
// overdrafts and replays leave the budget alone.
func TestSettleChargesSharedFlapBudget(t *testing.T) {
	g := impl.NewRouteFlapGate(flapPolicy())
	ticket := admitRoute(t, g, "as-64516", "192.0.2.7", 100, 90)
	first, err := g.Settle(ticket.TicketID, 40)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Consumed != 40 || first.Remaining != 60 || first.Ticket.Settled {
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
}

func TestSettleRejectsOverdraftAndReplay(t *testing.T) {
	g := impl.NewRouteFlapGate(flapPolicy())
	ticket := admitRoute(t, g, "as-64517", "192.0.2.8", 50, 60)
	if _, err := g.Settle(ticket.TicketID, 70); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the ticket penalty = %v, want ErrOverdraft", err)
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

// Window maintenance scenarios: extension moves the deadline, release returns
// the unsettled penalty, and expiry reopens silent routes.
func TestExtendWindowKeepsUpdateInsideStableWindow(t *testing.T) {
	g := impl.NewRouteFlapGate(flapPolicy())
	ticket := admitRoute(t, g, "as-64518", "192.0.2.9", 45, 60)
	extended, err := g.ExtendWindow(ticket.TicketID, 120)
	if err != nil {
		t.Fatalf("ExtendWindow: %v", err)
	}
	if extended.Deadline != 120 || extended.TicketID != ticket.TicketID {
		t.Fatalf("ExtendWindow = %+v, want the deadline moved to 120", extended)
	}
	if _, err := g.ExtendWindow(ticket.TicketID, 601); !errors.Is(err, impl.ErrPenaltyRange) {
		t.Fatalf("extension past the stable window = %v, want ErrPenaltyRange", err)
	}
	if _, err := g.ExtendWindow("ghost#1", 120); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("extension of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if route, ok := g.RouteInfo("as-64518"); !ok || route.NextHop != "192.0.2.9" {
		t.Fatalf("RouteInfo = %+v/%v, want the next hop unchanged by extension", route, ok)
	}
}

func TestReleaseUpdateReturnsPenalty(t *testing.T) {
	g := impl.NewRouteFlapGate(flapPolicy())
	ticket := admitRoute(t, g, "as-64519", "192.0.2.10", 70, 90)
	released, err := g.ReleaseUpdate(ticket.TicketID)
	if err != nil {
		t.Fatalf("ReleaseUpdate: %v", err)
	}
	if released.TicketID != ticket.TicketID || released.Penalty != 70 {
		t.Fatalf("ReleaseUpdate = %+v, want the released ticket", released)
	}
	if _, ok := g.UpdateInfo(ticket.TicketID); ok {
		t.Fatalf("UpdateInfo(%q) still reports the released ticket", ticket.TicketID)
	}
	if budget := g.Budget(); budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want the release to return all penalty", budget)
	}
	if _, err := g.ReleaseUpdate(ticket.TicketID); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("released ticket repeated = %v, want ErrTicketMissing", err)
	}
}

func TestExpireReleasesUnusedPenalty(t *testing.T) {
	g := impl.NewRouteFlapGate(flapPolicy())
	short := admitRoute(t, g, "as-64520", "192.0.2.11", 30, 40)
	long := admitRoute(t, g, "as-64521", "192.0.2.12", 70, 90)
	view := g.Expire(60)
	if view.Now != 60 || view.Routes != 1 || view.Tickets != 1 || view.Released != 30 {
		t.Fatalf("Expire = %+v, want one route and thirty penalty released", view)
	}
	if _, ok := g.UpdateInfo(short.TicketID); ok {
		t.Fatalf("UpdateInfo(%q) still reports the expired ticket", short.TicketID)
	}
	if _, ok := g.RouteInfo("as-64520"); ok {
		t.Fatalf("RouteInfo(%q) still reports the expired route", "as-64520")
	}
	if _, ok := g.UpdateInfo(long.TicketID); !ok {
		t.Fatalf("UpdateInfo(%q) lost a ticket inside its deadline", long.TicketID)
	}
	if budget := g.Budget(); budget.Used != 0 || budget.Remaining != 1000 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the released penalty back", budget)
	}
	if stats := g.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired update", stats)
	}
}

func TestRotateDropsPreviousGenerationUpdates(t *testing.T) {
	g := impl.NewRouteFlapGate(flapPolicy())
	ticket := admitRoute(t, g, "as-64522", "192.0.2.13", 80, 120)
	view := g.Rotate(120)
	if view.Generation != 2 || view.Released != 1 || view.Budget != 1000 {
		t.Fatalf("Rotate = %+v, want generation two and one released ticket", view)
	}
	if g.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", g.Generation())
	}
	if _, err := g.Settle(ticket.TicketID, 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-generation ticket = %v, want ErrStaleGeneration", err)
	}
	if budget := g.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want a clean generation two budget", budget)
	}
	fresh := admitRoute(t, g, "as-64522", "192.0.2.13", 50, 90)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
}

func TestFreezeThawStopsRouteUpdates(t *testing.T) {
	g := impl.NewRouteFlapGate(flapPolicy())
	frozen, err := g.FreezeState("bgp-drain")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "bgp-drain" || frozen.Generation != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen gate at generation one", frozen)
	}
	if _, err := g.Admit("as-64523", "192.0.2.14", 40, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen gate = %v, want ErrFrozen", err)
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
	ticket := admitRoute(t, g, "as-64523", "192.0.2.14", 40, 60)
	if ticket.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want generation one", ticket)
	}
	if _, err := g.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := g.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and one admission", stats)
	}
}

// Recovery scenarios: a snapshot resumes on another instance and a malformed
// payload leaves the previous routes untouched.
func TestSnapshotRestoreKeepsFlapState(t *testing.T) {
	g := impl.NewRouteFlapGate(flapPolicy())
	first := admitRoute(t, g, "as-64524", "192.0.2.15", 100, 90)
	second := admitRoute(t, g, "as-64525", "192.0.2.16", 60, 120)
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

	target := impl.NewRouteFlapGate(impl.FlapPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if budget := target.Budget(); budget.Used != 40 || budget.Remaining != 960 || budget.Limit != 1000 {
		t.Fatalf("Budget after restore = %+v, want forty used", budget)
	}
	if ticket, ok := target.UpdateInfo(first.TicketID); !ok || ticket.Consumed != 40 || ticket.Settled {
		t.Fatalf("UpdateInfo after restore = %+v/%v, want forty consumed and still live", ticket, ok)
	}
	if _, err := target.Settle(second.TicketID, 60); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget after restoring settlement = %+v, want one hundred used", budget)
	}
}

func TestSnapshotRestoreRejectsBadPayloadAtomically(t *testing.T) {
	g := impl.NewRouteFlapGate(flapPolicy())
	ticket := admitRoute(t, g, "as-64526", "192.0.2.17", 100, 90)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewRouteFlapGate(flapPolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-route-flap-gate"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 0 || budget.Tickets != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous routes", i, budget)
		}
		if restored, ok := target.UpdateInfo(ticket.TicketID); !ok || restored.Settled {
			t.Fatalf("UpdateInfo after rejected payload %d = %+v/%v, want the live ticket", i, restored, ok)
		}
	}
}

// Concurrency scenarios use distinct route keys; the same route key is
// exercised only by sequential admission tests.
func TestConcurrentDistinctRoutesUpdateIndependently(t *testing.T) {
	g := impl.NewRouteFlapGate(flapPolicy())
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = g.Admit(fmt.Sprintf("as-%05d", n), fmt.Sprintf("198.51.100.%d", n+1), 10, 60)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if routes := g.ListRoutes(); len(routes) != writers {
		t.Fatalf("ListRoutes = %+v, want %d routes", routes, writers)
	}
	if budget := g.Budget(); budget.Tickets != writers || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want %d live tickets and no settlement", budget, writers)
	}
}

// Wide scale: admission and settlement must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideRouteFlapGateMeetsLatencyBudget(t *testing.T) {
	const maxCompare = 24
	for _, total := range []int{50000, 100000} {
		policy := impl.FlapPolicy{
			MaxRoutes:    total,
			MaxTickets:   total,
			MaxPerRoute:  1,
			FlapBudget:   total * 4,
			StableWindow: 1 << 30,
			MaxPenalty:   1 << 20,
			MaxCompares:  maxCompare,
		}
		g := impl.NewRouteFlapGate(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			routeID := fmt.Sprintf("as-%07d", i)
			if _, err := g.Admit(routeID, fmt.Sprintf("203.0.%d.%d", i/250, i%250+1), 2, 1000); err != nil {
				t.Fatalf("%d tickets: Admit(%q): %v", total, routeID, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 76<<20 {
			t.Fatalf("%d tickets use %d bytes, want at most 76 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			ticketID := fmt.Sprintf("as-%07d#1", i%total)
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
		if p99 > 340*time.Microsecond {
			t.Fatalf("%d tickets p99 settle = %v, want at most 340us", total, p99)
		}
		if _, limit := g.CompareBudget(); limit != maxCompare {
			t.Fatalf("%d tickets: CompareBudget limit = %d, want %d", total, limit, maxCompare)
		}
		if stats := g.Stats(); stats.Tickets != total || stats.Admitted != int64(total) {
			t.Fatalf("%d tickets: Stats = %+v, want every ticket counted", total, stats)
		}
	}
}
