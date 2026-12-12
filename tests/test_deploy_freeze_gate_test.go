package task

import (
	"errors"
	"testing"

	impl "gsb/batch70-go-infra-deploy-freeze-gate"
)

func gatePolicy() impl.GatePolicy {
	return impl.GatePolicy{
		MaxServices:   8,
		MaxDeploys:    32,
		MaxPerService: 6,
		ReleaseBudget: 2000,
		MaxRisk:       5,
		MaxCost:       100,
		MaxWindow:     600,
		MaxCompares:   20,
	}
}

func planDeploy(t *testing.T, g *impl.DeployFreezeGate, deployID, serviceID string, risk, cost, from, to int) impl.DeployView {
	t.Helper()
	deploy, err := g.Admit(deployID, serviceID, risk, cost, from, to)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d,%d,%d): %v", deployID, serviceID, risk, cost, from, to, err)
	}
	return deploy
}

// Admission scenarios cover policy replacement, one ticket per change window,
// overlap rejection and batch entry across services.
func TestApplyPolicyReplacesAndRejectsBounds(t *testing.T) {
	g := impl.NewDeployFreezeGate(gatePolicy())
	next := impl.GatePolicy{
		MaxServices:   16,
		MaxDeploys:    64,
		MaxPerService: 8,
		ReleaseBudget: 4000,
		MaxRisk:       10,
		MaxCost:       200,
		MaxWindow:     900,
		MaxCompares:   40,
	}
	if err := g.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := g.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
	cases := []impl.GatePolicy{
		{MaxServices: 0, MaxDeploys: 64, MaxPerService: 8, ReleaseBudget: 4000, MaxRisk: 10, MaxCost: 200, MaxWindow: 900, MaxCompares: 40},
		{MaxServices: 16, MaxDeploys: 0, MaxPerService: 8, ReleaseBudget: 4000, MaxRisk: 10, MaxCost: 200, MaxWindow: 900, MaxCompares: 40},
		{MaxServices: 16, MaxDeploys: 64, MaxPerService: 0, ReleaseBudget: 4000, MaxRisk: 10, MaxCost: 200, MaxWindow: 900, MaxCompares: 40},
		{MaxServices: 16, MaxDeploys: 64, MaxPerService: 8, ReleaseBudget: 0, MaxRisk: 10, MaxCost: 200, MaxWindow: 900, MaxCompares: 40},
		{MaxServices: 16, MaxDeploys: 64, MaxPerService: 8, ReleaseBudget: 4000, MaxRisk: 0, MaxCost: 200, MaxWindow: 900, MaxCompares: 40},
		{MaxServices: 16, MaxDeploys: 64, MaxPerService: 8, ReleaseBudget: 4000, MaxRisk: 10, MaxCost: 0, MaxWindow: 900, MaxCompares: 40},
		{MaxServices: 16, MaxDeploys: 64, MaxPerService: 8, ReleaseBudget: 4000, MaxRisk: 10, MaxCost: 200, MaxWindow: 0, MaxCompares: 40},
		{MaxServices: 16, MaxDeploys: 64, MaxPerService: 8, ReleaseBudget: 4000, MaxRisk: 10, MaxCost: 200, MaxWindow: 900, MaxCompares: 0},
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

func TestAdmitReservesReleaseBudget(t *testing.T) {
	g := impl.NewDeployFreezeGate(gatePolicy())
	deploy := planDeploy(t, g, "deploy-1", "svc-a", 3, 30, 10, 100)
	if deploy.DeployID != "deploy-1" || deploy.ServiceID != "svc-a" || deploy.Risk != 3 {
		t.Fatalf("Admit = %+v, want deploy-1 for svc-a at risk three", deploy)
	}
	if deploy.Cost != 30 || deploy.Consumed != 0 || deploy.From != 10 || deploy.To != 100 || deploy.Generation != 1 || deploy.Settled || deploy.Released {
		t.Fatalf("Admit = %+v, want a fresh generation-one ticket from 10 to 100", deploy)
	}
	service, ok := g.ServiceInfo("svc-a")
	if !ok || service.Deploys != 1 || service.Reserved != 30 || service.Settled != 0 || service.From != 10 || service.To != 100 {
		t.Fatalf("ServiceInfo = %+v/%v, want one reserved ticket", service, ok)
	}
	if deploys := g.ListDeploys("svc-a"); len(deploys) != 1 || deploys[0].DeployID != "deploy-1" {
		t.Fatalf("ListDeploys = %+v, want deploy-1", deploys)
	}
	if services := g.ListServices(); len(services) != 1 || services[0].ServiceID != "svc-a" {
		t.Fatalf("ListServices = %+v, want svc-a", services)
	}
	if pending := g.Pending(); pending != 1 {
		t.Fatalf("Pending() = %d, want 1", pending)
	}
	if budget := g.Budget(); budget.Limit != 2000 || budget.Used != 0 || budget.Remaining != 2000 || budget.Services != 1 || budget.Deploys != 1 {
		t.Fatalf("Budget = %+v, want an untouched release budget", budget)
	}
	if window := g.WindowInfo(); window.Generation != 1 || window.Services != 1 || window.Deploys != 1 || window.Admitted != 1 || window.Frozen {
		t.Fatalf("WindowInfo = %+v, want one live ticket in a clean gate", window)
	}
	if stats := g.Stats(); stats.Admitted != 1 || stats.Services != 1 || stats.Deploys != 1 {
		t.Fatalf("Stats = %+v, want one admitted ticket", stats)
	}
}

func TestAdmitRejectsDuplicateAndBadRanges(t *testing.T) {
	g := impl.NewDeployFreezeGate(gatePolicy())
	planDeploy(t, g, "deploy-1", "svc-a", 3, 30, 10, 100)
	if _, err := g.Admit("deploy-1", "svc-b", 3, 30, 200, 300); !errors.Is(err, impl.ErrDeployExists) {
		t.Fatalf("reused deploy identifier = %v, want ErrDeployExists", err)
	}
	cases := []struct {
		deployID  string
		serviceID string
		risk      int
		cost      int
		from      int
		to        int
		want      error
	}{
		{"", "svc-b", 3, 10, 10, 100, impl.ErrInvalidArgument},
		{"deploy-2", "", 3, 10, 10, 100, impl.ErrInvalidArgument},
		{"deploy-2", "svc-b", 0, 10, 10, 100, impl.ErrRiskRange},
		{"deploy-2", "svc-b", 6, 10, 10, 100, impl.ErrRiskRange},
		{"deploy-2", "svc-b", 3, 0, 10, 100, impl.ErrInvalidArgument},
		{"deploy-2", "svc-b", 3, 101, 10, 100, impl.ErrCostRange},
		{"deploy-2", "svc-b", 3, 10, -1, 100, impl.ErrWindowRange},
		{"deploy-2", "svc-b", 3, 10, 100, 100, impl.ErrWindowRange},
		{"deploy-2", "svc-b", 3, 10, 10, 601, impl.ErrWindowRange},
	}
	for i, c := range cases {
		if _, err := g.Admit(c.deployID, c.serviceID, c.risk, c.cost, c.from, c.to); !errors.Is(err, c.want) {
			t.Fatalf("case %d: Admit(%q,%q,%d,%d,%d,%d) = %v, want %v", i, c.deployID, c.serviceID, c.risk, c.cost, c.from, c.to, err, c.want)
		}
	}
	if _, ok := g.DeployInfo("deploy-2"); ok {
		t.Fatalf("DeployInfo(deploy-2) reported a ticket after every rejection")
	}
	if stats := g.Stats(); stats.Rejected != 10 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want ten rejections and one admission", stats)
	}
}

func TestAdmitRejectsOverlappingChangeWindow(t *testing.T) {
	g := impl.NewDeployFreezeGate(gatePolicy())
	planDeploy(t, g, "deploy-1", "svc-a", 3, 30, 10, 100)
	if _, err := g.Admit("deploy-2", "svc-a", 3, 30, 50, 150); !errors.Is(err, impl.ErrWindowOverlap) {
		t.Fatalf("overlapping change window = %v, want ErrWindowOverlap", err)
	}
	planDeploy(t, g, "deploy-2", "svc-a", 3, 30, 100, 150)
	if _, err := g.Admit("deploy-3", "svc-a", 3, 30, 120, 140); !errors.Is(err, impl.ErrWindowOverlap) {
		t.Fatalf("window inside the second ticket = %v, want ErrWindowOverlap", err)
	}
	planDeploy(t, g, "deploy-4", "svc-b", 3, 30, 50, 150)
	if _, err := g.Settle("deploy-1", 30); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if _, err := g.Settle("deploy-2", 30); err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	planDeploy(t, g, "deploy-5", "svc-a", 3, 30, 10, 100)
	service, ok := g.ServiceInfo("svc-a")
	if !ok || service.Deploys != 3 {
		t.Fatalf("ServiceInfo = %+v/%v, want three tickets for svc-a", service, ok)
	}
	if budget := g.Budget(); budget.Used != 60 || budget.Remaining != 1940 {
		t.Fatalf("Budget = %+v, want sixty used", budget)
	}
}

func TestAdmitBatchReservesAllServicesAtomically(t *testing.T) {
	policy := gatePolicy()
	policy.MaxServices = 4
	policy.MaxDeploys = 9
	policy.MaxPerService = 4
	g := impl.NewDeployFreezeGate(policy)
	batch, err := g.AdmitBatch([]string{"svc-a", "svc-b", "svc-c"}, []string{"deploy-1", "deploy-2", "deploy-3"}, 2, 20, 10, 100)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if len(batch) != 3 {
		t.Fatalf("AdmitBatch returned %d tickets, want 3", len(batch))
	}
	for i, deploy := range batch {
		if deploy.ServiceID != []string{"svc-a", "svc-b", "svc-c"}[i] || deploy.Risk != 2 || deploy.Cost != 20 || deploy.Generation != 1 {
			t.Fatalf("batch ticket %d = %+v, want a generation-one ticket", i, deploy)
		}
	}
	if _, err := g.AdmitBatch([]string{"svc-a", "svc-d"}, []string{"deploy-4", "deploy-5"}, 2, 20, 200, 300); err != nil {
		t.Fatalf("second AdmitBatch: %v", err)
	}
	if _, err := g.AdmitBatch([]string{"svc-a", "svc-b", "svc-c", "svc-d", "svc-e"}, []string{"deploy-6", "deploy-7", "deploy-8", "deploy-9", "deploy-10"}, 2, 20, 400, 500); !errors.Is(err, impl.ErrServiceCap) {
		t.Fatalf("batch over the service ceiling = %v, want ErrServiceCap", err)
	}
	if _, ok := g.ServiceInfo("svc-e"); ok {
		t.Fatalf("ServiceInfo(svc-e) reported a service after a rejected batch")
	}
	if _, err := g.AdmitBatch([]string{"svc-a"}, []string{"deploy-6", "deploy-7"}, 2, 20, 400, 500); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("batch with mismatched lengths = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.AdmitBatch(nil, nil, 2, 20, 400, 500); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty batch = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.AdmitBatch([]string{"svc-a", "svc-b"}, []string{"deploy-6", "deploy-6"}, 2, 20, 400, 500); !errors.Is(err, impl.ErrDeployExists) {
		t.Fatalf("batch with a repeated ticket = %v, want ErrDeployExists", err)
	}
	if _, err := g.AdmitBatch([]string{"svc-a", "svc-a"}, []string{"deploy-6", "deploy-7"}, 2, 20, 400, 500); !errors.Is(err, impl.ErrWindowOverlap) {
		t.Fatalf("batch with two windows on one service = %v, want ErrWindowOverlap", err)
	}
	if budget := g.Budget(); budget.Deploys != 5 || budget.Services != 4 || budget.Used != 0 {
		t.Fatalf("Budget after rejected batches = %+v, want five tickets in four services", budget)
	}
}

func TestFreezeStateRejectsAllChanges(t *testing.T) {
	g := impl.NewDeployFreezeGate(gatePolicy())
	planDeploy(t, g, "deploy-1", "svc-a", 3, 40, 10, 100)
	frozen, err := g.FreezeState("release-freeze")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "release-freeze" || frozen.Generation != 1 || frozen.Deploys != 1 {
		t.Fatalf("FreezeState = %+v, want the live ticket kept under the frozen gate", frozen)
	}
	if _, err := g.Admit("deploy-2", "svc-b", 2, 10, 200, 300); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.AdmitBatch([]string{"svc-b"}, []string{"deploy-2"}, 2, 10, 200, 300); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("batch admission on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.Release("deploy-1"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("release on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.Settle("deploy-1", 10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("settlement on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.SettleBatch("svc-a", 10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("batch settlement on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.Expire(100); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("expiry on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.Rotate(100); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("rotation on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	if stats := g.Stats(); stats.Frozen != 1 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want one freeze and one admission", stats)
	}
}

func TestThawStateResumesFromFrozenMoment(t *testing.T) {
	g := impl.NewDeployFreezeGate(gatePolicy())
	planDeploy(t, g, "deploy-1", "svc-a", 3, 40, 10, 100)
	if _, err := g.FreezeState("release-freeze"); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	thawed, err := g.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" || thawed.Generation != 1 || thawed.Deploys != 1 {
		t.Fatalf("ThawState = %+v, want a running gate at generation one", thawed)
	}
	if _, err := g.Settle("deploy-1", 10); err != nil {
		t.Fatalf("settlement after thaw: %v", err)
	}
	fresh := planDeploy(t, g, "deploy-2", "svc-b", 2, 10, 200, 300)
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

// Settlement scenarios charge release cost to the shared budget, keep the
// per-ticket remainder and settle a service in change window order.
func TestSettleChargesReleaseBudget(t *testing.T) {
	g := impl.NewDeployFreezeGate(gatePolicy())
	planDeploy(t, g, "deploy-1", "svc-a", 4, 100, 10, 90)
	first, err := g.Settle("deploy-1", 40)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Consumed != 40 || first.Remaining != 60 || first.Deploy.Consumed != 40 || first.Deploy.Settled {
		t.Fatalf("Settle = %+v, want forty consumed and sixty left", first)
	}
	if first.Compared < 1 || first.Compared > 20 {
		t.Fatalf("Settle compared %d records, want 1..20", first.Compared)
	}
	if budget := g.Budget(); budget.Used != 40 || budget.Remaining != 1960 || budget.Deploys != 1 {
		t.Fatalf("Budget = %+v, want forty used", budget)
	}
	service, ok := g.ServiceInfo("svc-a")
	if !ok || service.Reserved != 100 || service.Settled != 40 || service.Deploys != 1 {
		t.Fatalf("ServiceInfo = %+v/%v, want forty of one hundred settled", service, ok)
	}
	second, err := g.Settle("deploy-1", 60)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || !second.Deploy.Settled || second.Deploy.Consumed != 100 {
		t.Fatalf("second Settle = %+v, want the ticket settled", second)
	}
	if budget := g.Budget(); budget.Used != 100 || budget.Remaining != 1900 {
		t.Fatalf("Budget = %+v, want one hundred used", budget)
	}
	if pending := g.Pending(); pending != 0 {
		t.Fatalf("Pending() = %d, want no unsettled ticket", pending)
	}
	usage, err := g.Usage("svc-a")
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	if usage.Deploys != 1 || usage.Reserved != 100 || usage.Settled != 100 || usage.Remaining != 0 {
		t.Fatalf("Usage = %+v, want the fully settled service", usage)
	}
	if stats := g.Stats(); stats.Settled != 1 || stats.Compared <= 0 {
		t.Fatalf("Stats = %+v, want one settled ticket and comparisons counted", stats)
	}
}

func TestSettleRejectsOverdraftReplayAndDrainedBudget(t *testing.T) {
	tight := gatePolicy()
	tight.ReleaseBudget = 30
	g := impl.NewDeployFreezeGate(tight)
	planDeploy(t, g, "deploy-1", "svc-a", 4, 50, 10, 60)
	if _, err := g.Settle("deploy-1", 60); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the ticket cost = %v, want ErrOverdraft", err)
	}
	if _, err := g.Settle("deploy-1", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero settlement = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Settle("ghost", 10); !errors.Is(err, impl.ErrDeployMissing) {
		t.Fatalf("settlement of an unknown ticket = %v, want ErrDeployMissing", err)
	}
	if _, err := g.Settle("deploy-1", 40); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("settlement over the shared budget = %v, want ErrBudgetExhausted", err)
	}
	if budget := g.Budget(); budget.Used != 0 || budget.Remaining != 30 {
		t.Fatalf("Budget after rejected settlements = %+v, want it untouched", budget)
	}
	if _, err := g.Settle("deploy-1", 30); err != nil {
		t.Fatalf("settlement fitting the budget: %v", err)
	}
	if _, err := g.Settle("deploy-1", 10); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("settlement past the drained budget = %v, want ErrBudgetExhausted", err)
	}
	if budget := g.Budget(); budget.Used != 30 || budget.Remaining != 0 {
		t.Fatalf("Budget = %+v, want thirty used", budget)
	}

	full := impl.NewDeployFreezeGate(gatePolicy())
	planDeploy(t, full, "deploy-9", "svc-z", 4, 50, 10, 60)
	if _, err := full.Settle("deploy-9", 50); err != nil {
		t.Fatalf("full settlement: %v", err)
	}
	if _, err := full.Settle("deploy-9", 1); !errors.Is(err, impl.ErrDeploySettled) {
		t.Fatalf("replayed settlement = %v, want ErrDeploySettled", err)
	}
}

func TestSettleBatchSettlesServiceByWindow(t *testing.T) {
	g := impl.NewDeployFreezeGate(gatePolicy())
	planDeploy(t, g, "deploy-1", "svc-a", 3, 40, 10, 40)
	planDeploy(t, g, "deploy-2", "svc-a", 3, 40, 50, 80)
	planDeploy(t, g, "deploy-3", "svc-a", 3, 40, 90, 120)
	views, err := g.SettleBatch("svc-a", 10)
	if err != nil {
		t.Fatalf("SettleBatch: %v", err)
	}
	if len(views) != 3 {
		t.Fatalf("SettleBatch returned %d settlements, want 3", len(views))
	}
	order := []string{views[0].Deploy.DeployID, views[1].Deploy.DeployID, views[2].Deploy.DeployID}
	if order[0] != "deploy-1" || order[1] != "deploy-2" || order[2] != "deploy-3" {
		t.Fatalf("SettleBatch order = %v, want ascending change window", order)
	}
	for i, view := range views {
		if view.Consumed != 10 || view.Remaining != 30 {
			t.Fatalf("settlement %d = %+v, want ten consumed and thirty left", i, view)
		}
	}
	if budget := g.Budget(); budget.Used != 30 || budget.Remaining != 1970 {
		t.Fatalf("Budget = %+v, want thirty used", budget)
	}
	if _, err := g.SettleBatch("svc-a", 40); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("batch over the ticket remainder = %v, want ErrOverdraft", err)
	}
	if budget := g.Budget(); budget.Used != 30 {
		t.Fatalf("Budget after a rejected batch = %+v, want no partial charge", budget)
	}
	if _, err := g.SettleBatch("ghost", 10); !errors.Is(err, impl.ErrServiceMissing) {
		t.Fatalf("batch on an unknown service = %v, want ErrServiceMissing", err)
	}
	if _, err := g.SettleBatch("svc-a", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero per-ticket settlement = %v, want ErrInvalidArgument", err)
	}
	final, err := g.SettleBatch("svc-a", 30)
	if err != nil {
		t.Fatalf("final SettleBatch: %v", err)
	}
	if len(final) != 3 || final[0].Remaining != 0 {
		t.Fatalf("final SettleBatch = %+v, want every ticket settled", final)
	}
	if budget := g.Budget(); budget.Used != 120 || budget.Remaining != 1880 {
		t.Fatalf("Budget = %+v, want one hundred twenty used", budget)
	}
	if pending := g.Pending(); pending != 0 {
		t.Fatalf("Pending() = %d, want every ticket settled", pending)
	}
	if stats := g.Stats(); stats.Settled != 3 {
		t.Fatalf("Stats = %+v, want three settled tickets", stats)
	}
}
