package task

import (
	"errors"
	"testing"

	impl "gsb/batch70-go-security-rate-anomaly-gate"
)

func ratePolicy() impl.RateAnomalyPolicy {
	return impl.RateAnomalyPolicy{
		MaxFlows:       8,
		MaxTickets:     16,
		MaxPerFlow:     2,
		ThrottleBudget: 1000,
		MaxRate:        100,
		MaxBurst:       200,
		MaxDeadline:    600,
		MaxCompares:    28,
	}
}

func admitFlow(t *testing.T, g *impl.RateAnomalyGate, flowID string, rate, burst, deadline int) impl.TicketView {
	t.Helper()
	ticket, err := g.Admit(flowID, rate, burst, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%d,%d,%d): %v", flowID, rate, burst, deadline, err)
	}
	return ticket
}

// Admission scenarios: a baseline fixes one flow, group admission stays atomic
// and range checks leave no residue.
func TestApplyPolicyReplacesAndRejectsBounds(t *testing.T) {
	g := impl.NewRateAnomalyGate(ratePolicy())
	next := impl.RateAnomalyPolicy{
		MaxFlows:       12,
		MaxTickets:     24,
		MaxPerFlow:     3,
		ThrottleBudget: 1500,
		MaxRate:        120,
		MaxBurst:       300,
		MaxDeadline:    900,
		MaxCompares:    36,
	}
	if err := g.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := g.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
	cases := []impl.RateAnomalyPolicy{
		{MaxFlows: 0, MaxTickets: 24, MaxPerFlow: 3, ThrottleBudget: 1500, MaxRate: 120, MaxBurst: 300, MaxDeadline: 900, MaxCompares: 36},
		{MaxFlows: 12, MaxTickets: 0, MaxPerFlow: 3, ThrottleBudget: 1500, MaxRate: 120, MaxBurst: 300, MaxDeadline: 900, MaxCompares: 36},
		{MaxFlows: 12, MaxTickets: 24, MaxPerFlow: 0, ThrottleBudget: 1500, MaxRate: 120, MaxBurst: 300, MaxDeadline: 900, MaxCompares: 36},
		{MaxFlows: 12, MaxTickets: 24, MaxPerFlow: 3, ThrottleBudget: 0, MaxRate: 120, MaxBurst: 300, MaxDeadline: 900, MaxCompares: 36},
		{MaxFlows: 12, MaxTickets: 24, MaxPerFlow: 3, ThrottleBudget: 1500, MaxRate: 0, MaxBurst: 300, MaxDeadline: 900, MaxCompares: 36},
		{MaxFlows: 12, MaxTickets: 24, MaxPerFlow: 3, ThrottleBudget: 1500, MaxRate: 120, MaxBurst: 0, MaxDeadline: 900, MaxCompares: 36},
		{MaxFlows: 12, MaxTickets: 24, MaxPerFlow: 3, ThrottleBudget: 1500, MaxRate: 120, MaxBurst: 300, MaxDeadline: 0, MaxCompares: 36},
		{MaxFlows: 12, MaxTickets: 24, MaxPerFlow: 3, ThrottleBudget: 1500, MaxRate: 120, MaxBurst: 300, MaxDeadline: 900, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := g.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := g.Policy(); got != next {
		t.Fatalf("Policy = %+v, want the accepted bounds after every rejection", got)
	}
}

func TestAdmitOpensThrottleTicket(t *testing.T) {
	g := impl.NewRateAnomalyGate(ratePolicy())
	ticket := admitFlow(t, g, "flow-alpha", 20, 40, 90)
	if ticket.TicketID == "" || ticket.FlowID != "flow-alpha" || ticket.Rate != 20 {
		t.Fatalf("Admit = %+v, want a ticket bound to flow-alpha at rate 20", ticket)
	}
	if ticket.Burst != 40 || ticket.Throttled != 0 || ticket.Deadline != 90 || ticket.Generation != 1 || ticket.Settled {
		t.Fatalf("Admit = %+v, want a fresh generation-one ticket", ticket)
	}
	flow, ok := g.FlowInfo("flow-alpha")
	if !ok || flow.Baseline != 20 || flow.Burst != 40 || flow.Tickets != 1 || flow.Throttled != 0 || flow.Deviations != 0 || flow.Generation != 1 {
		t.Fatalf("FlowInfo = %+v/%v, want one live flow", flow, ok)
	}
	if budget := g.Budget(); budget.Limit != 1000 || budget.Used != 0 || budget.Remaining != 1000 || budget.Flows != 1 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want an untouched throttle budget", budget)
	}
	usage, err := g.Usage("flow-alpha")
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	if usage.Tickets != 1 || usage.Reserved != 40 || usage.Settled != 0 || usage.Remaining != 40 || usage.Generation != 1 {
		t.Fatalf("Usage = %+v, want forty reserved and nothing settled", usage)
	}
	if window := g.WindowInfo(); window.Generation != 1 || window.Flows != 1 || window.Tickets != 1 || window.Admitted != 1 || window.Settled != 0 || window.Throttled != 0 || window.Frozen {
		t.Fatalf("WindowInfo = %+v, want one live flow in a clean window", window)
	}
	if stats := g.Stats(); stats.Admitted != 1 || stats.Flows != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats = %+v, want one admitted flow", stats)
	}
}

func TestAdmitRejectsFlowCeilingAndBadRanges(t *testing.T) {
	g := impl.NewRateAnomalyGate(ratePolicy())
	admitFlow(t, g, "flow-a", 20, 40, 60)
	if _, err := g.Admit("flow-a", 25, 40, 60); !errors.Is(err, impl.ErrBaselineMismatch) {
		t.Fatalf("admission with another baseline = %v, want ErrBaselineMismatch", err)
	}
	admitFlow(t, g, "flow-a", 20, 30, 60)
	if _, err := g.Admit("flow-a", 20, 20, 60); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("third ticket on the same flow = %v, want ErrTicketCap", err)
	}
	cases := []struct {
		flowID   string
		rate     int
		burst    int
		deadline int
		want     error
	}{
		{"", 20, 40, 60, impl.ErrInvalidArgument},
		{"flow-b", 0, 40, 60, impl.ErrRateRange},
		{"flow-b", 101, 40, 60, impl.ErrRateRange},
		{"flow-b", 20, 0, 60, impl.ErrInvalidArgument},
		{"flow-b", 20, -1, 60, impl.ErrBurstRange},
		{"flow-b", 20, 201, 60, impl.ErrBurstRange},
		{"flow-b", 20, 40, 0, impl.ErrDeadlineRange},
		{"flow-b", 20, 40, 601, impl.ErrDeadlineRange},
	}
	for i, c := range cases {
		if _, err := g.Admit(c.flowID, c.rate, c.burst, c.deadline); !errors.Is(err, c.want) {
			t.Fatalf("case %d: Admit(%q,%d,%d,%d) = %v, want %v", i, c.flowID, c.rate, c.burst, c.deadline, err, c.want)
		}
	}
	if _, ok := g.FlowInfo("flow-b"); ok {
		t.Fatalf("FlowInfo(flow-b) reported a flow after every rejection")
	}
	if stats := g.Stats(); stats.Rejected != 10 || stats.Admitted != 2 {
		t.Fatalf("Stats = %+v, want ten rejections and two admissions", stats)
	}

	tight := ratePolicy()
	tight.MaxFlows = 1
	tight.MaxTickets = 2
	small := impl.NewRateAnomalyGate(tight)
	admitFlow(t, small, "flow-only", 20, 10, 60)
	if _, err := small.Admit("flow-other", 20, 10, 60); !errors.Is(err, impl.ErrFlowCap) {
		t.Fatalf("admission past the flow ceiling = %v, want ErrFlowCap", err)
	}
}

func TestAdmitBatchOpensDistinctFlowsAtomically(t *testing.T) {
	policy := ratePolicy()
	policy.MaxFlows = 4
	policy.MaxTickets = 8
	g := impl.NewRateAnomalyGate(policy)
	batch, err := g.AdmitBatch([]string{"flow-a", "flow-b", "flow-c"}, 15, 30, 120)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if len(batch) != 3 {
		t.Fatalf("AdmitBatch returned %d tickets, want 3", len(batch))
	}
	for i, ticket := range batch {
		if ticket.FlowID == "" || ticket.Rate != 15 || ticket.Burst != 30 || ticket.Generation != 1 {
			t.Fatalf("batch ticket %d = %+v, want a generation-one flow ticket", i, ticket)
		}
	}
	if _, err := g.AdmitBatch([]string{"flow-d"}, 15, 30, 120); err != nil {
		t.Fatalf("second AdmitBatch: %v", err)
	}
	if _, err := g.AdmitBatch([]string{"flow-e"}, 15, 30, 120); !errors.Is(err, impl.ErrFlowCap) {
		t.Fatalf("batch over the flow ceiling = %v, want ErrFlowCap", err)
	}
	if _, err := g.AdmitBatch([]string{"flow-a", "flow-a"}, 15, 30, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("batch with a repeated flow = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.AdmitBatch([]string{"flow-a", "flow-y"}, 16, 30, 120); !errors.Is(err, impl.ErrBaselineMismatch) {
		t.Fatalf("batch with a conflicting baseline = %v, want ErrBaselineMismatch", err)
	}
	if _, err := g.AdmitBatch([]string{"flow-a"}, 15, 30, 120); err != nil {
		t.Fatalf("second ticket for flow-a: %v", err)
	}
	if _, err := g.AdmitBatch([]string{"flow-a"}, 15, 30, 120); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("batch over the per-flow ceiling = %v, want ErrTicketCap", err)
	}
	if _, err := g.AdmitBatch(nil, 15, 30, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty batch = %v, want ErrInvalidArgument", err)
	}
	if _, ok := g.FlowInfo("flow-y"); ok {
		t.Fatalf("FlowInfo(flow-y) reported a flow after a rejected batch")
	}
	if budget := g.Budget(); budget.Flows != 4 || budget.Tickets != 5 || budget.Used != 0 {
		t.Fatalf("Budget after rejected batches = %+v, want five live tickets", budget)
	}
}

func TestAdjustBaselineMovesWithinPolicy(t *testing.T) {
	g := impl.NewRateAnomalyGate(ratePolicy())
	ticket := admitFlow(t, g, "flow-a", 20, 50, 90)
	moved, err := g.AdjustBaseline("flow-a", 35)
	if err != nil {
		t.Fatalf("AdjustBaseline: %v", err)
	}
	if moved.Baseline != 35 || moved.Burst != 50 || moved.Tickets != 1 || moved.Generation != 1 {
		t.Fatalf("AdjustBaseline = %+v, want baseline 35 with the same ticket", moved)
	}
	if _, err := g.AdjustBaseline("flow-a", 0); !errors.Is(err, impl.ErrRateRange) {
		t.Fatalf("baseline at zero = %v, want ErrRateRange", err)
	}
	if _, err := g.AdjustBaseline("flow-a", 101); !errors.Is(err, impl.ErrRateRange) {
		t.Fatalf("baseline past the policy range = %v, want ErrRateRange", err)
	}
	if _, err := g.AdjustBaseline("ghost", 20); !errors.Is(err, impl.ErrFlowMissing) {
		t.Fatalf("baseline of an unknown flow = %v, want ErrFlowMissing", err)
	}
	flow, ok := g.FlowInfo("flow-a")
	if !ok || flow.Baseline != 35 || flow.Throttled != 0 {
		t.Fatalf("FlowInfo after rejected adjustments = %+v/%v, want baseline 35", flow, ok)
	}
	if _, err := g.Settle(ticket.TicketID, 10); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if stats := g.Stats(); stats.Adjusted != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats = %+v, want one adjustment and two rejections", stats)
	}
}

// Settlement scenarios charge burst to the shared throttle budget and flag
// settlements above the flow baseline.
func TestSettleChargesThrottleBudget(t *testing.T) {
	g := impl.NewRateAnomalyGate(ratePolicy())
	ticket := admitFlow(t, g, "flow-impact", 20, 100, 90)
	first, err := g.Settle(ticket.TicketID, 40)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Throttled != 40 || first.Remaining != 60 || first.Ticket.Throttled != 40 || first.Ticket.Settled || !first.Limited {
		t.Fatalf("Settle = %+v, want forty throttled and sixty left", first)
	}
	if first.Compared < 1 || first.Compared > 28 {
		t.Fatalf("Settle compared %d records, want 1..28", first.Compared)
	}
	if budget := g.Budget(); budget.Used != 40 || budget.Remaining != 960 {
		t.Fatalf("Budget = %+v, want forty used", budget)
	}
	if flow, ok := g.FlowInfo("flow-impact"); !ok || flow.Throttled != 40 || flow.Deviations != 1 || flow.Tickets != 1 {
		t.Fatalf("FlowInfo = %+v/%v, want forty throttled and one deviation", flow, ok)
	}
	usage, err := g.Usage("flow-impact")
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	if usage.Settled != 40 || usage.Remaining != 60 || usage.Reserved != 100 {
		t.Fatalf("Usage = %+v, want forty of one hundred settled", usage)
	}
	second, err := g.Settle(ticket.TicketID, 60)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || !second.Ticket.Settled || second.Ticket.Throttled != 100 {
		t.Fatalf("second Settle = %+v, want the ticket settled", second)
	}
	if budget := g.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget = %+v, want one hundred used", budget)
	}
	if stats := g.Stats(); stats.Settled != 1 || stats.Compared <= 0 {
		t.Fatalf("Stats = %+v, want one settled ticket and comparisons counted", stats)
	}
}

func TestSettleFlagsDeviationFromBaseline(t *testing.T) {
	g := impl.NewRateAnomalyGate(ratePolicy())
	ticket := admitFlow(t, g, "flow-steady", 50, 100, 90)
	low, err := g.Settle(ticket.TicketID, 20)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if low.Limited || low.Remaining != 80 {
		t.Fatalf("Settle at twenty = %+v, want no limitation", low)
	}
	flow, ok := g.FlowInfo("flow-steady")
	if !ok || flow.Deviations != 0 {
		t.Fatalf("FlowInfo after a steady settlement = %+v/%v, want no deviation", flow, ok)
	}
	high, err := g.Settle(ticket.TicketID, 70)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if !high.Limited || high.Remaining != 10 {
		t.Fatalf("Settle at seventy = %+v, want the deviation flagged", high)
	}
	flow, ok = g.FlowInfo("flow-steady")
	if !ok || flow.Deviations != 1 || flow.Throttled != 90 {
		t.Fatalf("FlowInfo after the deviation = %+v/%v, want one deviation", flow, ok)
	}
	final, err := g.Settle(ticket.TicketID, 10)
	if err != nil {
		t.Fatalf("third Settle: %v", err)
	}
	if final.Limited || !final.Ticket.Settled {
		t.Fatalf("Settle at ten = %+v, want the ticket settled without a deviation", final)
	}
	if budget := g.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget = %+v, want one hundred used", budget)
	}
}

func TestSettleRejectsOverdraftAndReplay(t *testing.T) {
	g := impl.NewRateAnomalyGate(ratePolicy())
	ticket := admitFlow(t, g, "flow-recoil", 10, 50, 60)
	if _, err := g.Settle(ticket.TicketID, 70); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the ticket burst = %v, want ErrOverdraft", err)
	}
	if _, err := g.Settle("ghost#1", 10); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("settlement of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if _, err := g.Settle(ticket.TicketID, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero settlement = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Settle(ticket.TicketID, -1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative settlement = %v, want ErrInvalidArgument", err)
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

func TestSettleRejectsOverBudget(t *testing.T) {
	policy := ratePolicy()
	policy.ThrottleBudget = 30
	g := impl.NewRateAnomalyGate(policy)
	ticket := admitFlow(t, g, "flow-tight", 10, 50, 60)
	if _, err := g.Settle(ticket.TicketID, 40); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("settlement over the shared budget = %v, want ErrBudgetExhausted", err)
	}
	if budget := g.Budget(); budget.Used != 0 || budget.Remaining != 30 {
		t.Fatalf("Budget after an over-budget settlement = %+v, want it untouched", budget)
	}
	if _, err := g.Settle(ticket.TicketID, 30); err != nil {
		t.Fatalf("settlement fitting the budget: %v", err)
	}
	if _, err := g.Settle(ticket.TicketID, 20); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("settlement past the drained budget = %v, want ErrBudgetExhausted", err)
	}
	if budget := g.Budget(); budget.Used != 30 || budget.Remaining != 0 {
		t.Fatalf("Budget = %+v, want thirty used", budget)
	}
}

func TestSettleBatchSettlesFlowAtomically(t *testing.T) {
	policy := ratePolicy()
	policy.MaxPerFlow = 3
	policy.MaxTickets = 8
	g := impl.NewRateAnomalyGate(policy)
	for i := 0; i < 3; i++ {
		admitFlow(t, g, "flow-a", 10, 40, 90)
	}
	admitFlow(t, g, "flow-b", 10, 40, 90)
	views, err := g.SettleBatch("flow-a", 10)
	if err != nil {
		t.Fatalf("SettleBatch: %v", err)
	}
	if len(views) != 3 {
		t.Fatalf("SettleBatch returned %d settlements, want 3", len(views))
	}
	order := []string{views[0].Ticket.TicketID, views[1].Ticket.TicketID, views[2].Ticket.TicketID}
	for i := 1; i < len(order); i++ {
		if order[i-1] >= order[i] {
			t.Fatalf("SettleBatch order = %v, want ticket identifier order", order)
		}
	}
	for i, view := range views {
		if view.Throttled != 10 || view.Remaining != 30 || view.Limited {
			t.Fatalf("settlement %d = %+v, want ten throttled and thirty left", i, view)
		}
	}
	if budget := g.Budget(); budget.Used != 30 || budget.Remaining != 970 {
		t.Fatalf("Budget = %+v, want thirty used", budget)
	}
	if _, err := g.SettleBatch("flow-a", 40); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("batch over the ticket remainder = %v, want ErrOverdraft", err)
	}
	if budget := g.Budget(); budget.Used != 30 {
		t.Fatalf("Budget after a rejected batch = %+v, want no partial charge", budget)
	}
	if _, err := g.SettleBatch("ghost", 10); !errors.Is(err, impl.ErrFlowMissing) {
		t.Fatalf("batch on an unknown flow = %v, want ErrFlowMissing", err)
	}
	if _, err := g.SettleBatch("flow-b", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero per-ticket settlement = %v, want ErrInvalidArgument", err)
	}
	final, err := g.SettleBatch("flow-a", 30)
	if err != nil {
		t.Fatalf("final SettleBatch: %v", err)
	}
	if len(final) != 3 || final[0].Remaining != 0 || !final[0].Ticket.Settled {
		t.Fatalf("final SettleBatch = %+v, want every ticket settled", final)
	}
	if budget := g.Budget(); budget.Used != 120 || budget.Remaining != 880 {
		t.Fatalf("Budget = %+v, want one hundred twenty used", budget)
	}
	usage, err := g.Usage("flow-a")
	if err != nil || usage.Settled != 120 || usage.Remaining != 0 {
		t.Fatalf("Usage(flow-a) = %+v/%v, want the whole flow settled", usage, err)
	}
	if _, err := g.SettleBatch("flow-a", 10); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("batch without a live ticket = %v, want ErrTicketMissing", err)
	}
	if stats := g.Stats(); stats.Settled != 3 {
		t.Fatalf("Stats = %+v, want three settled tickets", stats)
	}
}

// Window scenarios expire the baseline window, rotate the generation and
// resume from an opaque snapshot.
func TestExpireClosesWindowAndReleasesBurst(t *testing.T) {
	g := impl.NewRateAnomalyGate(ratePolicy())
	short := admitFlow(t, g, "flow-a", 20, 30, 40)
	long := admitFlow(t, g, "flow-a", 20, 70, 90)
	other := admitFlow(t, g, "flow-b", 30, 50, 30)
	view, err := g.Expire(60)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if view.Now != 60 || view.Flows != 1 || view.Tickets != 2 || view.Released != 80 || view.Generation != 1 {
		t.Fatalf("Expire = %+v, want two tickets and eighty burst released", view)
	}
	if _, ok := g.TicketInfo(short.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the closed ticket", short.TicketID)
	}
	if _, ok := g.TicketInfo(long.TicketID); !ok {
		t.Fatalf("TicketInfo(%q) lost a ticket inside its deadline", long.TicketID)
	}
	if _, ok := g.TicketInfo(other.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports a closed flow ticket", other.TicketID)
	}
	if _, ok := g.FlowInfo("flow-b"); ok {
		t.Fatalf("FlowInfo(flow-b) still reports a closed flow")
	}
	if flows := g.ListFlows(); len(flows) != 1 || flows[0].FlowID != "flow-a" {
		t.Fatalf("ListFlows = %+v, want flow-a only", flows)
	}
	if budget := g.Budget(); budget.Used != 0 || budget.Remaining != 1000 || budget.Tickets != 1 || budget.Flows != 1 {
		t.Fatalf("Budget = %+v, want the released burst back", budget)
	}
	second, err := g.Expire(200)
	if err != nil {
		t.Fatalf("second Expire: %v", err)
	}
	if second.Tickets != 1 || second.Flows != 1 || second.Released != 70 {
		t.Fatalf("second Expire = %+v, want the last ticket released", second)
	}
	if stats := g.Stats(); stats.Expired != 3 {
		t.Fatalf("Stats = %+v, want three expired tickets", stats)
	}
}

func TestRotateClearsBaselineWindow(t *testing.T) {
	g := impl.NewRateAnomalyGate(ratePolicy())
	ticket := admitFlow(t, g, "flow-a", 20, 80, 120)
	admitFlow(t, g, "flow-b", 30, 50, 120)
	if _, err := g.Settle(ticket.TicketID, 20); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	view, err := g.Rotate(120)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if view.Generation != 2 || view.Released != 2 || view.Budget != 1000 || view.Now != 120 {
		t.Fatalf("Rotate = %+v, want generation two and two retired tickets", view)
	}
	if g.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", g.Generation())
	}
	if _, err := g.Settle(ticket.TicketID, 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of a retired ticket = %v, want ErrStaleGeneration", err)
	}
	if _, ok := g.TicketInfo(ticket.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the retired ticket", ticket.TicketID)
	}
	if flows := g.ListFlows(); len(flows) != 0 {
		t.Fatalf("ListFlows = %+v, want every flow retired", flows)
	}
	if budget := g.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1000 || budget.Tickets != 0 || budget.Flows != 0 {
		t.Fatalf("Budget = %+v, want a clean generation-two budget", budget)
	}
	if window := g.WindowInfo(); window.Generation != 2 || window.Flows != 0 || window.Tickets != 0 || window.Admitted != 0 || window.Frozen {
		t.Fatalf("WindowInfo = %+v, want a clean generation-two window", window)
	}
	fresh := admitFlow(t, g, "flow-a", 40, 30, 90)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
	if stats := g.Stats(); stats.Rotated != 1 {
		t.Fatalf("Stats = %+v, want one rotation", stats)
	}
	if next, err := g.Rotate(300); err != nil || next.Generation != 3 {
		t.Fatalf("second Rotate = %+v/%v, want generation three", next, err)
	}
}

func TestFreezeThawHoldsThrottleState(t *testing.T) {
	g := impl.NewRateAnomalyGate(ratePolicy())
	ticket := admitFlow(t, g, "flow-a", 20, 40, 60)
	frozen, err := g.FreezeState("baseline-drift")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "baseline-drift" || frozen.Generation != 1 || frozen.Flows != 1 || frozen.Tickets != 1 {
		t.Fatalf("FreezeState = %+v, want the live flow kept under the frozen gate", frozen)
	}
	if flow, ok := g.FlowInfo("flow-a"); !ok || flow.Baseline != 20 {
		t.Fatalf("FlowInfo while frozen = %+v/%v, want the baseline held", flow, ok)
	}
	if _, err := g.Admit("flow-b", 20, 10, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.AdmitBatch([]string{"flow-c"}, 20, 10, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("batch admission on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.AdjustBaseline("flow-a", 30); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("baseline adjustment on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.Settle(ticket.TicketID, 10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("settlement on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.SettleBatch("flow-a", 10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("batch settlement on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.Expire(10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("expiry on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.Rotate(10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("rotation on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.RenewTicket(ticket.TicketID, 90); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("renewal on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.ReleaseTicket(ticket.TicketID); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("release on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	thawed, err := g.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" || thawed.Generation != 1 {
		t.Fatalf("ThawState = %+v, want a running gate at generation one", thawed)
	}
	if _, err := g.Settle(ticket.TicketID, 10); err != nil {
		t.Fatalf("settlement after thaw: %v", err)
	}
	fresh := admitFlow(t, g, "flow-b", 20, 20, 60)
	if fresh.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want generation one", fresh)
	}
	if _, err := g.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := g.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 2 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and two admissions", stats)
	}
}

func TestRenewAndReleaseTicket(t *testing.T) {
	g := impl.NewRateAnomalyGate(ratePolicy())
	ticket := admitFlow(t, g, "flow-engine", 20, 45, 60)
	renewed, err := g.RenewTicket(ticket.TicketID, 150)
	if err != nil {
		t.Fatalf("RenewTicket: %v", err)
	}
	if renewed.Deadline != 150 || renewed.TicketID != ticket.TicketID {
		t.Fatalf("RenewTicket = %+v, want the deadline moved to 150", renewed)
	}
	if _, err := g.RenewTicket(ticket.TicketID, 601); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("renewal past the policy window = %v, want ErrDeadlineRange", err)
	}
	if _, err := g.RenewTicket(ticket.TicketID, 0); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("renewal at deadline zero = %v, want ErrDeadlineRange", err)
	}
	if _, err := g.RenewTicket("ghost#1", 120); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("renewal of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	released, err := g.ReleaseTicket(ticket.TicketID)
	if err != nil {
		t.Fatalf("ReleaseTicket: %v", err)
	}
	if released.TicketID != ticket.TicketID || released.Burst != 45 {
		t.Fatalf("ReleaseTicket = %+v, want the released ticket", released)
	}
	if _, ok := g.TicketInfo(ticket.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the released ticket", ticket.TicketID)
	}
	if flow, ok := g.FlowInfo("flow-engine"); ok || flow.Tickets != 0 {
		t.Fatalf("FlowInfo after release = %+v/%v, want the flow gone", flow, ok)
	}
	if budget := g.Budget(); budget.Used != 0 || budget.Remaining != 1000 || budget.Tickets != 0 {
		t.Fatalf("Budget = %+v, want the release to return all burst", budget)
	}
	if _, err := g.ReleaseTicket(ticket.TicketID); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("released ticket repeated = %v, want ErrTicketMissing", err)
	}
	if stats := g.Stats(); stats.Released != 1 || stats.Renewed != 1 {
		t.Fatalf("Stats = %+v, want one renewal and one release", stats)
	}
}

func TestSnapshotRestoreKeepsGateState(t *testing.T) {
	g := impl.NewRateAnomalyGate(ratePolicy())
	first := admitFlow(t, g, "flow-a", 20, 100, 90)
	second := admitFlow(t, g, "flow-b", 30, 60, 120)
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

	target := impl.NewRateAnomalyGate(impl.RateAnomalyPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if got := target.Policy(); got != g.Policy() {
		t.Fatalf("Policy after restore = %+v, want %+v", got, g.Policy())
	}
	if budget := target.Budget(); budget.Used != 40 || budget.Remaining != 960 || budget.Limit != 1000 || budget.Tickets != 2 {
		t.Fatalf("Budget after restore = %+v, want forty used over two tickets", budget)
	}
	restored, ok := target.TicketInfo(first.TicketID)
	if !ok || restored.Throttled != 40 || restored.Settled || restored.Rate != 20 || restored.Deadline != 90 {
		t.Fatalf("TicketInfo after restore = %+v/%v, want the partially settled ticket", restored, ok)
	}
	flow, ok := target.FlowInfo("flow-a")
	if !ok || flow.Throttled != 40 || flow.Baseline != 20 || flow.Deviations != 1 {
		t.Fatalf("FlowInfo after restore = %+v/%v, want forty throttled", flow, ok)
	}
	usage, err := target.Usage("flow-b")
	if err != nil || usage.Remaining != 60 || usage.Settled != 0 {
		t.Fatalf("Usage(flow-b) after restore = %+v/%v, want the untouched sixty", usage, err)
	}
	if _, err := target.Settle(second.TicketID, 60); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget after restoring settlement = %+v, want one hundred used", budget)
	}
}

func TestSnapshotRestoreRejectsBadPayloadAtomically(t *testing.T) {
	g := impl.NewRateAnomalyGate(ratePolicy())
	ticket := admitFlow(t, g, "flow-a", 20, 100, 90)
	if _, err := g.Settle(ticket.TicketID, 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewRateAnomalyGate(ratePolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-rate-anomaly-gate"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 40 || budget.Tickets != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous window", i, budget)
		}
		if restored, ok := target.TicketInfo(ticket.TicketID); !ok || restored.Throttled != 40 {
			t.Fatalf("TicketInfo after rejected payload %d = %+v/%v, want the live ticket", i, restored, ok)
		}
	}
}
