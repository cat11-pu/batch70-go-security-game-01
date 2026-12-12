package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-infra-deploy-freeze-gate"
)

// Recovery scenarios release reserved budget, close expired windows, rotate a
// generation and resume from an opaque snapshot.
func TestReleaseReturnsReservedBudget(t *testing.T) {
	g := impl.NewDeployFreezeGate(gatePolicy())
	planDeploy(t, g, "deploy-1", "svc-a", 3, 100, 10, 100)
	if _, err := g.Settle("deploy-1", 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	released, err := g.Release("deploy-1")
	if err != nil {
		t.Fatalf("Release: %v", err)
	}
	if !released.Released || released.Consumed != 40 || released.Settled || released.Generation != 1 {
		t.Fatalf("Release = %+v, want the partially settled ticket released", released)
	}
	if budget := g.Budget(); budget.Used != 40 || budget.Remaining != 1960 {
		t.Fatalf("Budget = %+v, want only the settled forty kept", budget)
	}
	if pending := g.Pending(); pending != 0 {
		t.Fatalf("Pending() = %d, want the released ticket out of the live set", pending)
	}
	if _, err := g.Release("deploy-1"); !errors.Is(err, impl.ErrDeployReleased) {
		t.Fatalf("second release = %v, want ErrDeployReleased", err)
	}
	if _, err := g.Release("ghost"); !errors.Is(err, impl.ErrDeployMissing) {
		t.Fatalf("release of an unknown ticket = %v, want ErrDeployMissing", err)
	}

	planDeploy(t, g, "deploy-2", "svc-b", 3, 40, 200, 300)
	if _, err := g.Settle("deploy-2", 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if _, err := g.Release("deploy-2"); !errors.Is(err, impl.ErrDeploySettled) {
		t.Fatalf("release of a settled ticket = %v, want ErrDeploySettled", err)
	}

	planDeploy(t, g, "deploy-3", "svc-c", 3, 20, 400, 500)
	if _, err := g.Release("deploy-3"); err != nil {
		t.Fatalf("Release of an untouched ticket: %v", err)
	}
	if budget := g.Budget(); budget.Used != 80 || budget.Remaining != 1920 {
		t.Fatalf("Budget = %+v, want eighty used and the reserved twenty returned", budget)
	}
	if stats := g.Stats(); stats.Released != 2 {
		t.Fatalf("Stats = %+v, want two released tickets", stats)
	}
}

func TestExpireClosesDeployPastWindow(t *testing.T) {
	g := impl.NewDeployFreezeGate(gatePolicy())
	planDeploy(t, g, "deploy-1", "svc-a", 3, 20, 10, 40)
	planDeploy(t, g, "deploy-2", "svc-a", 4, 40, 50, 90)
	planDeploy(t, g, "deploy-3", "svc-b", 2, 30, 10, 30)
	if _, err := g.Settle("deploy-2", 10); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	view, err := g.Expire(60)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if view.Now != 60 || view.Deploys != 2 || view.Services != 1 || view.Released != 50 || view.Generation != 1 {
		t.Fatalf("Expire = %+v, want two tickets released and svc-b closed", view)
	}
	if _, ok := g.DeployInfo("deploy-1"); ok {
		t.Fatalf("DeployInfo(deploy-1) still reports the closed ticket")
	}
	if _, ok := g.ServiceInfo("svc-b"); ok {
		t.Fatalf("ServiceInfo(svc-b) still reports the closed service")
	}
	deploys := g.ListDeploys("svc-a")
	if len(deploys) != 1 || deploys[0].DeployID != "deploy-2" {
		t.Fatalf("ListDeploys(svc-a) = %+v, want deploy-2 inside its window", deploys)
	}
	if budget := g.Budget(); budget.Deploys != 1 || budget.Used != 10 || budget.Remaining != 1990 {
		t.Fatalf("Budget = %+v, want the closed cost released and the settlement kept", budget)
	}
	second, err := g.Expire(100)
	if err != nil {
		t.Fatalf("second Expire: %v", err)
	}
	if second.Deploys != 1 || second.Services != 1 || second.Released != 40 {
		t.Fatalf("second Expire = %+v, want the last ticket released", second)
	}
	if services := g.ListServices(); len(services) != 0 {
		t.Fatalf("ListServices = %+v, want every service closed", services)
	}
	if stats := g.Stats(); stats.Expired != 3 {
		t.Fatalf("Stats = %+v, want three expired tickets", stats)
	}
}

func TestRotateMovesToNextGeneration(t *testing.T) {
	g := impl.NewDeployFreezeGate(gatePolicy())
	planDeploy(t, g, "deploy-1", "svc-a", 4, 80, 10, 120)
	planDeploy(t, g, "deploy-2", "svc-b", 2, 50, 10, 120)
	view, err := g.Rotate(120)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if view.Generation != 2 || view.Released != 2 || view.Budget != 2000 || view.Now != 120 {
		t.Fatalf("Rotate = %+v, want generation two and two retired tickets", view)
	}
	if got := g.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if _, err := g.Settle("deploy-1", 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of a retired ticket = %v, want ErrStaleGeneration", err)
	}
	if _, ok := g.DeployInfo("deploy-1"); ok {
		t.Fatalf("DeployInfo(deploy-1) still reports the retired ticket")
	}
	if services := g.ListServices(); len(services) != 0 {
		t.Fatalf("ListServices = %+v, want every service retired", services)
	}
	if budget := g.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 2000 || budget.Deploys != 0 {
		t.Fatalf("Budget = %+v, want a clean generation-two budget", budget)
	}
	fresh := planDeploy(t, g, "deploy-1", "svc-a", 4, 40, 10, 90)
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

func TestSnapshotRestoreKeepsGateState(t *testing.T) {
	g := impl.NewDeployFreezeGate(gatePolicy())
	planDeploy(t, g, "deploy-1", "svc-a", 4, 100, 10, 90)
	planDeploy(t, g, "deploy-2", "svc-b", 2, 60, 20, 120)
	if _, err := g.Settle("deploy-1", 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewDeployFreezeGate(impl.GatePolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if got := target.Policy(); got != g.Policy() {
		t.Fatalf("Policy after restore = %+v, want %+v", got, g.Policy())
	}
	if budget := target.Budget(); budget.Used != 40 || budget.Remaining != 1960 || budget.Limit != 2000 || budget.Deploys != 2 {
		t.Fatalf("Budget after restore = %+v, want forty used over two tickets", budget)
	}
	restored, ok := target.DeployInfo("deploy-1")
	if !ok || restored.Consumed != 40 || restored.Settled || restored.Risk != 4 || restored.From != 10 || restored.To != 90 {
		t.Fatalf("DeployInfo after restore = %+v/%v, want the partially settled ticket", restored, ok)
	}
	service, ok := target.ServiceInfo("svc-a")
	if !ok || service.Deploys != 1 || service.Reserved != 100 || service.Settled != 40 || service.From != 10 || service.To != 90 {
		t.Fatalf("ServiceInfo after restore = %+v/%v, want forty of one hundred settled", service, ok)
	}
	deploys := target.ListDeploys("svc-a")
	if len(deploys) != 1 || deploys[0].DeployID != "deploy-1" {
		t.Fatalf("ListDeploys after restore = %+v, want deploy-1", deploys)
	}
	usage, err := target.Usage("svc-b")
	if err != nil || usage.Remaining != 60 || usage.Settled != 0 {
		t.Fatalf("Usage(svc-b) after restore = %+v/%v, want the untouched sixty", usage, err)
	}
	if _, err := target.Settle("deploy-2", 60); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Remaining != 1900 {
		t.Fatalf("Budget after restoring the settlement = %+v, want one hundred used", budget)
	}
}

func TestSnapshotRestoreRejectsBadPayloadAtomically(t *testing.T) {
	g := impl.NewDeployFreezeGate(gatePolicy())
	planDeploy(t, g, "deploy-1", "svc-a", 4, 100, 10, 90)
	planDeploy(t, g, "deploy-2", "svc-b", 2, 60, 20, 120)
	if _, err := g.Settle("deploy-1", 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewDeployFreezeGate(gatePolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	payloads := [][]byte{nil, {}, []byte("not-a-deploy-freeze-gate"), []byte("{")}
	for i, payload := range payloads {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 40 || budget.Deploys != 2 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous gate", i, budget)
		}
		if restored, ok := target.DeployInfo("deploy-1"); !ok || restored.Consumed != 40 {
			t.Fatalf("DeployInfo after rejected payload %d = %+v/%v, want the live ticket", i, restored, ok)
		}
	}
}

func TestVerifyReportsBalancedTables(t *testing.T) {
	g := impl.NewDeployFreezeGate(gatePolicy())
	if err := g.Verify(); err != nil {
		t.Fatalf("Verify on an empty gate = %v, want nil", err)
	}
	planDeploy(t, g, "deploy-1", "svc-a", 3, 40, 10, 90)
	planDeploy(t, g, "deploy-2", "svc-b", 2, 20, 20, 120)
	if err := g.Verify(); err != nil {
		t.Fatalf("Verify after admission = %v, want nil", err)
	}
	if _, err := g.Settle("deploy-1", 10); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if _, err := g.Release("deploy-2"); err != nil {
		t.Fatalf("Release: %v", err)
	}
	if err := g.Verify(); err != nil {
		t.Fatalf("Verify after settlement and release = %v, want nil", err)
	}
	if _, err := g.Expire(100); err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if err := g.Verify(); err != nil {
		t.Fatalf("Verify after expiry = %v, want nil", err)
	}
	planDeploy(t, g, "deploy-3", "svc-c", 2, 10, 200, 300)
	if _, err := g.Rotate(300); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if err := g.Verify(); err != nil {
		t.Fatalf("Verify after rotation = %v, want nil", err)
	}
}

// Concurrency scenarios use distinct services and distinct ticket identifiers;
// the same service is exercised only by the sequential admission tests.
func TestConcurrentDistinctServicesDeployIndependently(t *testing.T) {
	policy := gatePolicy()
	policy.MaxServices = 8
	policy.MaxDeploys = 8
	policy.MaxPerService = 1
	policy.ReleaseBudget = 1000
	policy.MaxCost = 10
	policy.MaxCompares = 8
	g := impl.NewDeployFreezeGate(policy)
	const workers = 8
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = g.Admit(fmt.Sprintf("deploy-%02d", n), fmt.Sprintf("svc-%02d", n), 3, 10, n*10, n*10+5)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if services := g.ListServices(); len(services) != workers {
		t.Fatalf("ListServices = %+v, want %d services", services, workers)
	}
	if budget := g.Budget(); budget.Deploys != workers || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want %d live tickets and no settlement", budget, workers)
	}

	var settleWG sync.WaitGroup
	settleErrs := make([]error, workers)
	for i := 0; i < workers; i++ {
		settleWG.Add(1)
		go func(n int) {
			defer settleWG.Done()
			_, settleErrs[n] = g.Settle(fmt.Sprintf("deploy-%02d", n), 10)
		}(i)
	}
	settleWG.Wait()
	for i, err := range settleErrs {
		if err != nil {
			t.Fatalf("settler %d: Settle: %v", i, err)
		}
	}
	if budget := g.Budget(); budget.Used != 80 || budget.Remaining != 920 {
		t.Fatalf("Budget = %+v, want eighty used", budget)
	}
	if stats := g.Stats(); stats.Settled != 8 || stats.Admitted != 8 {
		t.Fatalf("Stats = %+v, want eight admissions and eight settlements", stats)
	}
}

// Wide scale: admission and settlement must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideDeployFreezeMeetsMemoryBudget(t *testing.T) {
	const maxCompare = 44
	const services = 12
	for _, total := range []int{25000, 50000} {
		policy := impl.GatePolicy{
			MaxServices:   services,
			MaxDeploys:    total,
			MaxPerService: total / services,
			ReleaseBudget: total * 2,
			MaxRisk:       5,
			MaxCost:       8,
			MaxWindow:     1 << 20,
			MaxCompares:   maxCompare,
		}
		g := impl.NewDeployFreezeGate(policy)
		deployIDs := make([]string, 0, total)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			deployID := fmt.Sprintf("deploy-%07d", i)
			planDeploy(t, g, deployID, fmt.Sprintf("svc-%02d", i%services), i%5+1, 2, i*2, i*2+1)
			deployIDs = append(deployIDs, deployID)
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 84<<20 {
			t.Fatalf("%d tickets use %d bytes, want at most 84 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			start := time.Now()
			view, err := g.Settle(deployIDs[i%total], 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d tickets: Settle(%q): %v", total, deployIDs[i%total], err)
			}
			if view.Compared < 1 || view.Compared > maxCompare {
				t.Fatalf("%d tickets: Settle compared %d records, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 320*time.Microsecond {
			t.Fatalf("%d tickets p99 settle = %v, want at most 320us", total, p99)
		}
		if stats := g.Stats(); stats.Deploys != total || stats.Admitted != int64(total) {
			t.Fatalf("%d tickets: Stats = %+v, want every ticket counted", total, stats)
		}
	}
}
