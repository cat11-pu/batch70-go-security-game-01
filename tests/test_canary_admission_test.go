package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-infra-canary-admission"
)

func canaryPolicy() impl.CanaryPolicy {
	return impl.CanaryPolicy{
		MaxServices:   8,
		MaxTickets:    16,
		MaxPerService: 1,
		SampleBudget:  1000,
		MaxWeight:     400,
		MaxHold:       600,
		MaxCompares:   64,
	}
}

func openCanaryTicket(t *testing.T, g *impl.CanaryAdmissionGate, serviceID string, weight, quota, deadline int) impl.TicketView {
	t.Helper()
	view, err := g.Admit(serviceID, weight, quota, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%d,%d,%d): %v", serviceID, weight, quota, deadline, err)
	}
	return view
}

// Admission scenarios: a canary ticket is issued against the shared sample
// budget, repeated service keys are rejected, and grouped admission respects
// the per-service ceiling.
func TestApplyPolicyReplacesCanaryBounds(t *testing.T) {
	g := impl.NewCanaryAdmissionGate(canaryPolicy())
	next := impl.CanaryPolicy{
		MaxServices:   12,
		MaxTickets:    24,
		MaxPerService: 2,
		SampleBudget:  1500,
		MaxWeight:     500,
		MaxHold:       900,
		MaxCompares:   96,
	}
	if err := g.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := g.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	g := impl.NewCanaryAdmissionGate(canaryPolicy())
	cases := []impl.CanaryPolicy{
		{MaxServices: 0, MaxTickets: 16, MaxPerService: 1, SampleBudget: 1000, MaxWeight: 400, MaxHold: 600, MaxCompares: 64},
		{MaxServices: 8, MaxTickets: 0, MaxPerService: 1, SampleBudget: 1000, MaxWeight: 400, MaxHold: 600, MaxCompares: 64},
		{MaxServices: 8, MaxTickets: 16, MaxPerService: 0, SampleBudget: 1000, MaxWeight: 400, MaxHold: 600, MaxCompares: 64},
		{MaxServices: 8, MaxTickets: 16, MaxPerService: 1, SampleBudget: 0, MaxWeight: 400, MaxHold: 600, MaxCompares: 64},
		{MaxServices: 8, MaxTickets: 16, MaxPerService: 1, SampleBudget: 1000, MaxWeight: 0, MaxHold: 600, MaxCompares: 64},
		{MaxServices: 8, MaxTickets: 16, MaxPerService: 1, SampleBudget: 1000, MaxWeight: 400, MaxHold: 600, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := g.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := g.Policy(); got != canaryPolicy() {
		t.Fatalf("Policy = %+v, want the original bounds after every rejection", got)
	}
}

func TestAdmitIssuesCanaryTicketAndReservesQuota(t *testing.T) {
	g := impl.NewCanaryAdmissionGate(canaryPolicy())
	ticket := openCanaryTicket(t, g, "checkout", 120, 300, 90)
	if ticket.TicketID == "" || ticket.ServiceID != "checkout" || ticket.Weight != 120 || ticket.Generation != 1 || ticket.Settled {
		t.Fatalf("Admit = %+v, want a live canary ticket at generation one", ticket)
	}
	if ticket.Quota != 300 || ticket.Observed != 0 || ticket.Deadline != 90 {
		t.Fatalf("Admit = %+v, want a fresh observation window with the requested deadline", ticket)
	}
	service, ok := g.ServiceInfo("checkout")
	if !ok || service.Tickets != 1 || service.Weight != 0 || service.Generation != 1 {
		t.Fatalf("ServiceInfo = %+v/%v, want one live ticket and no promotion yet", service, ok)
	}
	budget := g.Budget()
	if budget.Limit != 1000 || budget.Used != 0 || budget.Remaining != 1000 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the untouched sample budget", budget)
	}
	if stats := g.Stats(); stats.Admitted != 1 || stats.Services != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats = %+v, want one admitted ticket", stats)
	}
}

func TestAdmitRejectsDuplicateServiceAndBadRanges(t *testing.T) {
	g := impl.NewCanaryAdmissionGate(canaryPolicy())
	openCanaryTicket(t, g, "payments", 100, 50, 60)
	if _, err := g.Admit("payments", 100, 40, 60); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("second ticket on the same service = %v, want ErrTicketCap", err)
	}
	if _, err := g.Admit("search", 500, 40, 60); !errors.Is(err, impl.ErrWeightRange) {
		t.Fatalf("weight over the policy range = %v, want ErrWeightRange", err)
	}
	if _, err := g.Admit("search", 100, 0, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero quota = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Admit("search", 100, 40, 0); !errors.Is(err, impl.ErrWindowRange) {
		t.Fatalf("deadline at point zero = %v, want ErrWindowRange", err)
	}
	if _, err := g.Admit("", 100, 40, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty service identifier = %v, want ErrInvalidArgument", err)
	}
	if service, ok := g.ServiceInfo("ghost"); ok || service.Tickets != 0 {
		t.Fatalf("ServiceInfo after rejected admissions = %+v/%v, want no service", service, ok)
	}
	if stats := g.Stats(); stats.Rejected != 5 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want five rejections and one admission", stats)
	}
}

func TestAdmitBatchHonoursPerServiceCeiling(t *testing.T) {
	policy := canaryPolicy()
	policy.MaxServices = 4
	policy.MaxTickets = 8
	policy.MaxPerService = 3
	g := impl.NewCanaryAdmissionGate(policy)
	group, err := g.AdmitBatch("edge", 3, 50, 40, 120)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if len(group) != 3 {
		t.Fatalf("AdmitBatch returned %d tickets, want 3", len(group))
	}
	for i, ticket := range group {
		if ticket.ServiceID != "edge" || ticket.Weight != 50 || ticket.Quota != 40 || ticket.Settled {
			t.Fatalf("AdmitBatch ticket %d = %+v, want a live edge ticket", i, ticket)
		}
	}
	if _, err := g.AdmitBatch("edge", 1, 50, 40, 120); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("batch over the per-service ceiling = %v, want ErrTicketCap", err)
	}
	if _, err := g.AdmitBatch("edge", 0, 50, 40, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty batch = %v, want ErrInvalidArgument", err)
	}
	if service, ok := g.ServiceInfo("edge"); !ok || service.Tickets != 3 {
		t.Fatalf("ServiceInfo = %+v/%v, want three live tickets", service, ok)
	}
}

// Settlement scenarios: partial observation accumulates, a full window
// promotes the service, and replays or overdrafts leave the budget alone.
func TestSettleChargesSharedSampleBudget(t *testing.T) {
	g := impl.NewCanaryAdmissionGate(canaryPolicy())
	ticket := openCanaryTicket(t, g, "catalog", 5, 100, 90)
	first, err := g.Settle(ticket.TicketID, 40)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Observed != 40 || first.Remaining != 60 || first.Ticket.Settled {
		t.Fatalf("Settle = %+v, want forty observed and sixty left", first)
	}
	if first.Compared < 0 || first.Compared > 64 {
		t.Fatalf("Settle compared %d records, want 0..64", first.Compared)
	}
	if budget := g.Budget(); budget.Used != 40 || budget.Remaining != 960 {
		t.Fatalf("Budget = %+v, want forty samples used", budget)
	}
	second, err := g.Settle(ticket.TicketID, 60)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || !second.Ticket.Settled || second.Promoted != 5 {
		t.Fatalf("second Settle = %+v, want the ticket settled and the service promoted to five", second)
	}
	if budget := g.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget = %+v, want one hundred samples used", budget)
	}
	if stats := g.Stats(); stats.Settled != 1 || stats.Compared <= 0 {
		t.Fatalf("Stats = %+v, want one settled ticket and non-zero comparisons", stats)
	}
}

func TestSettleRejectsOverdraftAndReplay(t *testing.T) {
	g := impl.NewCanaryAdmissionGate(canaryPolicy())
	ticket := openCanaryTicket(t, g, "shipping", 2, 50, 60)
	if _, err := g.Settle(ticket.TicketID, 70); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the observation quota = %v, want ErrOverdraft", err)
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
		t.Fatalf("Budget = %+v, want fifty samples used after rejected retries", budget)
	}
}

// Expiry scenarios: deadlines return unobserved samples, a rotation drops the
// previous generation, and a frozen gate keeps the current window intact.
func TestExpireReturnsUnobservedQuotaAtDeadline(t *testing.T) {
	g := impl.NewCanaryAdmissionGate(canaryPolicy())
	short := openCanaryTicket(t, g, "short", 1, 30, 40)
	long := openCanaryTicket(t, g, "long", 1, 70, 90)
	view := g.Expire(60)
	if view.Now != 60 || view.Tickets != 1 || view.Services != 1 || view.Released != 30 {
		t.Fatalf("Expire = %+v, want one ticket and thirty unobserved samples released", view)
	}
	if _, ok := g.TicketInfo(short.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the expired ticket", short.TicketID)
	}
	if _, ok := g.TicketInfo(long.TicketID); !ok {
		t.Fatalf("TicketInfo(%q) lost a ticket inside its deadline", long.TicketID)
	}
	if budget := g.Budget(); budget.Used != 0 || budget.Remaining != 1000 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the unobserved quota back", budget)
	}
	if services := g.ListServices(); len(services) != 1 || services[0].ServiceID != "long" {
		t.Fatalf("ListServices = %+v, want the service with a live ticket", services)
	}
	if stats := g.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired ticket", stats)
	}
}

func TestRotateDropsPreviousGenerationTickets(t *testing.T) {
	g := impl.NewCanaryAdmissionGate(canaryPolicy())
	ticket := openCanaryTicket(t, g, "flash", 4, 80, 120)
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
	fresh := openCanaryTicket(t, g, "flash", 4, 50, 90)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
}

func TestFreezeThawStopsAdmissionAndSettlement(t *testing.T) {
	g := impl.NewCanaryAdmissionGate(canaryPolicy())
	frozen, err := g.FreezeState("incident-hold")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "incident-hold" || frozen.Generation != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen gate at generation one", frozen)
	}
	if _, err := g.Admit("flash", 3, 40, 60); !errors.Is(err, impl.ErrFrozen) {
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
	ticket := openCanaryTicket(t, g, "flash", 3, 40, 60)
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
// payload leaves the previous window untouched.
func TestSnapshotRestoreKeepsCanaryState(t *testing.T) {
	policy := canaryPolicy()
	policy.MaxPerService = 2
	g := impl.NewCanaryAdmissionGate(policy)
	first := openCanaryTicket(t, g, "flash", 4, 100, 90)
	second := openCanaryTicket(t, g, "media", 2, 60, 120)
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

	target := impl.NewCanaryAdmissionGate(impl.CanaryPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if budget := target.Budget(); budget.Used != 40 || budget.Remaining != 960 || budget.Limit != 1000 {
		t.Fatalf("Budget after restore = %+v, want forty samples used", budget)
	}
	if ticket, ok := target.TicketInfo(first.TicketID); !ok || ticket.Observed != 40 || ticket.Settled {
		t.Fatalf("TicketInfo after restore = %+v/%v, want forty observed and still live", ticket, ok)
	}
	if _, err := target.Settle(second.TicketID, 60); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget after restoring settlement = %+v, want one hundred samples used", budget)
	}
}

func TestSnapshotRestoreRejectsBadPayloadAtomically(t *testing.T) {
	g := impl.NewCanaryAdmissionGate(canaryPolicy())
	ticket := openCanaryTicket(t, g, "flash", 4, 100, 90)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewCanaryAdmissionGate(canaryPolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-canary-gate"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 0 || budget.Tickets != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous window", i, budget)
		}
		if restored, ok := target.TicketInfo(ticket.TicketID); !ok || restored.Settled {
			t.Fatalf("TicketInfo after rejected payload %d = %+v/%v, want the live ticket", i, restored, ok)
		}
	}
}

// Concurrency scenarios use different service keys and different tickets; the
// same key is exercised only by sequential admission tests.
func TestConcurrentDistinctServicesAdmitIndependently(t *testing.T) {
	g := impl.NewCanaryAdmissionGate(canaryPolicy())
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = g.Admit(fmt.Sprintf("svc-%02d", n), 2, 10, 60)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if services := g.ListServices(); len(services) != writers {
		t.Fatalf("ListServices = %+v, want %d services", services, writers)
	}
	if budget := g.Budget(); budget.Tickets != writers || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want %d live tickets and no settlement", budget, writers)
	}
}

func TestConcurrentDistinctTicketsSettleOnce(t *testing.T) {
	policy := canaryPolicy()
	policy.MaxPerService = 8
	policy.MaxTickets = 8
	g := impl.NewCanaryAdmissionGate(policy)
	group, err := g.AdmitBatch("salvo", 8, 3, 10, 90)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	var wg sync.WaitGroup
	errs := make([]error, len(group))
	for i, ticket := range group {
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
		t.Fatalf("Budget = %+v, want eighty samples used", budget)
	}
	if stats := g.Stats(); stats.Settled != 8 {
		t.Fatalf("Stats = %+v, want eight settled tickets", stats)
	}
}

// Wide scale: admission and settlement must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideCanaryGateMeetsLatencyAndCompareBudget(t *testing.T) {
	const maxCompare = 26
	for _, services := range []int{30000, 60000} {
		policy := impl.CanaryPolicy{
			MaxServices:   services,
			MaxTickets:    services * 2,
			MaxPerService: 2,
			SampleBudget:  services * 8,
			MaxWeight:     400,
			MaxHold:       1 << 30,
			MaxCompares:   maxCompare,
		}
		g := impl.NewCanaryAdmissionGate(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < services; i++ {
			serviceID := fmt.Sprintf("svc-%07d", i)
			group, err := g.AdmitBatch(serviceID, 2, 50+i%8, 4, 1000)
			if err != nil {
				t.Fatalf("%d services: AdmitBatch(%q): %v", services, serviceID, err)
			}
			if len(group) != 2 {
				t.Fatalf("%d services: AdmitBatch(%q) returned %d tickets, want 2", services, serviceID, len(group))
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 72<<20 {
			t.Fatalf("%d services use %d bytes, want at most 72 MiB", services, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			ticketID := fmt.Sprintf("svc-%07d#1", i%services)
			start := time.Now()
			view, err := g.Settle(ticketID, 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d services: Settle(%q): %v", services, ticketID, err)
			}
			if view.Compared <= 0 || view.Compared > maxCompare {
				t.Fatalf("%d services: Settle compared %d records, want 1..%d", services, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 270*time.Microsecond {
			t.Fatalf("%d services p99 settle = %v, want at most 270us", services, p99)
		}
		if stats := g.Stats(); stats.Tickets != services*2 || stats.Admitted != int64(services*2) {
			t.Fatalf("%d services: Stats = %+v, want every ticket counted", services, stats)
		}
	}
}
