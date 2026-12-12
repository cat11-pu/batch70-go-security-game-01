package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-security-sso-assertion-gate"
)

func TestPendingCountsUnsettledAssertions(t *testing.T) {
	g := impl.NewSsoAssertionGate(assertionPolicy())
	presentAssertion(t, g, "sso-1", "issuer-1", "aud-one", 100, 250, 7, 30)
	presentAssertion(t, g, "sso-2", "issuer-2", "aud-two", 100, 250, 7, 40)
	presentAssertion(t, g, "sso-3", "issuer-1", "aud-three", 100, 250, 7, 50)
	if g.Pending() != 3 {
		t.Fatalf("Pending() = %d, want 3", g.Pending())
	}
	if _, err := g.Settle("sso-1", 30); err != nil {
		t.Fatalf("Settle(sso-1): %v", err)
	}
	if g.Pending() != 2 {
		t.Fatalf("Pending() = %d, want 2 after one assertion settled", g.Pending())
	}
	if _, err := g.Settle("sso-2", 10); err != nil {
		t.Fatalf("Settle(sso-2): %v", err)
	}
	if g.Pending() != 2 {
		t.Fatalf("Pending() = %d, want a partially settled assertion to stay pending", g.Pending())
	}
	if _, err := g.Settle("sso-2", 30); err != nil {
		t.Fatalf("second Settle(sso-2): %v", err)
	}
	if _, err := g.Settle("sso-3", 50); err != nil {
		t.Fatalf("Settle(sso-3): %v", err)
	}
	if g.Pending() != 0 {
		t.Fatalf("Pending() = %d, want every assertion settled", g.Pending())
	}
	if usage, err := g.IssuerUsage("issuer-1"); err != nil || usage.Settled != 80 || usage.Reserved != 80 {
		t.Fatalf("IssuerUsage(issuer-1) = %+v/%v, want eighty settled", usage, err)
	}
}

// Window scenarios close an expired issue window and rotate a generation.
func TestExpireClosesExpiredAssertions(t *testing.T) {
	g := impl.NewSsoAssertionGate(assertionPolicy())
	presentAssertion(t, g, "sso-1", "issuer-1", "aud-one", 100, 140, 7, 30)
	presentAssertion(t, g, "sso-2", "issuer-1", "aud-two", 101, 140, 7, 40)
	presentAssertion(t, g, "sso-3", "issuer-2", "aud-one", 102, 220, 7, 20)
	view, err := g.Expire(140)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if view.Now != 140 || view.Issuers != 1 || view.Assertions != 2 || view.Released != 70 || view.Generation != 1 {
		t.Fatalf("Expire = %+v, want two assertions released from issuer-1", view)
	}
	if _, ok := g.AssertionInfo("sso-1"); ok {
		t.Fatalf("AssertionInfo(sso-1) still reports the expired assertion")
	}
	if _, err := g.IssuerUsage("issuer-1"); !errors.Is(err, impl.ErrIssuerMissing) {
		t.Fatalf("IssuerUsage(issuer-1) = %v, want ErrIssuerMissing", err)
	}
	if _, err := g.AudienceUsage("aud-two"); !errors.Is(err, impl.ErrAudienceMissing) {
		t.Fatalf("AudienceUsage(aud-two) = %v, want ErrAudienceMissing", err)
	}
	if issuers := g.ListIssuers(); len(issuers) != 1 || issuers[0].IssuerID != "issuer-2" {
		t.Fatalf("ListIssuers = %+v, want only issuer-2", issuers)
	}
	if budget := g.Budget(); budget.Assertions != 1 || budget.Issuers != 1 || budget.Audiences != 1 || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want only the surviving assertion", budget)
	}
	second, err := g.Expire(220)
	if err != nil {
		t.Fatalf("second Expire: %v", err)
	}
	if second.Issuers != 1 || second.Assertions != 1 || second.Released != 20 {
		t.Fatalf("second Expire = %+v, want the last assertion released", second)
	}
	if issuers := g.ListIssuers(); len(issuers) != 0 {
		t.Fatalf("ListIssuers = %+v, want every issuer gone", issuers)
	}
	if stats := g.Stats(); stats.Expired != 3 {
		t.Fatalf("Stats = %+v, want three expired assertions", stats)
	}
}

func TestRotateInvalidatesOldGeneration(t *testing.T) {
	g := impl.NewSsoAssertionGate(assertionPolicy())
	presentAssertion(t, g, "sso-1", "issuer-1", "aud-one", 100, 200, 7, 80)
	presentAssertion(t, g, "sso-2", "issuer-2", "aud-two", 101, 200, 7, 50)
	view, err := g.Rotate(200)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if view.Generation != 2 || view.Released != 2 || view.Budget != 1200 || view.Now != 200 {
		t.Fatalf("Rotate = %+v, want generation two and two retired assertions", view)
	}
	if g.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", g.Generation())
	}
	if _, err := g.Settle("sso-1", 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of a retired assertion = %v, want ErrStaleGeneration", err)
	}
	if _, ok := g.AssertionInfo("sso-1"); ok {
		t.Fatalf("AssertionInfo(sso-1) still reports the retired assertion")
	}
	if issuers := g.ListIssuers(); len(issuers) != 0 {
		t.Fatalf("ListIssuers = %+v, want every issuer retired", issuers)
	}
	if audiences := g.ListAudiences(); len(audiences) != 0 {
		t.Fatalf("ListAudiences = %+v, want every audience retired", audiences)
	}
	if budget := g.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1200 || budget.Assertions != 0 {
		t.Fatalf("Budget = %+v, want a clean generation-two budget", budget)
	}
	fresh := presentAssertion(t, g, "sso-3", "issuer-3", "aud-three", 200, 250, 8, 40)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
	if stats := g.Stats(); stats.Rotated != 1 {
		t.Fatalf("Stats = %+v, want one rotation", stats)
	}
	if next, err := g.Rotate(400); err != nil || next.Generation != 3 {
		t.Fatalf("second Rotate = %+v/%v, want generation three", next, err)
	}
}

func TestFreezeThawStopsTrust(t *testing.T) {
	g := impl.NewSsoAssertionGate(assertionPolicy())
	presentAssertion(t, g, "sso-1", "issuer-1", "aud-app", 100, 250, 7, 100)
	frozen, err := g.FreezeState("issuer-audit")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "issuer-audit" || frozen.Generation != 1 || frozen.Assertions != 1 {
		t.Fatalf("FreezeState = %+v, want the live assertion kept under the frozen gate", frozen)
	}
	if _, err := g.Admit("sso-2", "issuer-2", "aud-web", 100, 250, 7, 20); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.AdmitBatch("issuer-2", "aud-web", []impl.Assertion{{AssertionID: "sso-2", IssuedAt: 100, ExpiresAt: 250, Signature: 7}}, 20); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("batch admission on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.Settle("sso-1", 10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("settlement on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.SettleBatch("issuer-1", 10); !errors.Is(err, impl.ErrFrozen) {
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
	thawed, err := g.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" || thawed.Generation != 1 {
		t.Fatalf("ThawState = %+v, want a running gate at generation one", thawed)
	}
	if _, err := g.Settle("sso-1", 10); err != nil {
		t.Fatalf("settlement after thaw: %v", err)
	}
	fresh := presentAssertion(t, g, "sso-2", "issuer-2", "aud-web", 101, 250, 7, 20)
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

// Recovery scenarios resume an assertion gate from an opaque snapshot.
func TestSnapshotRestoreKeepsAssertionState(t *testing.T) {
	g := impl.NewSsoAssertionGate(assertionPolicy())
	presentAssertion(t, g, "sso-1", "issuer-1", "aud-one", 100, 200, 7, 100)
	presentAssertion(t, g, "sso-2", "issuer-2", "aud-two", 101, 220, 8, 60)
	if _, err := g.Settle("sso-1", 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewSsoAssertionGate(impl.AssertionPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if got := target.Policy(); got != g.Policy() {
		t.Fatalf("Policy after restore = %+v, want %+v", got, g.Policy())
	}
	if target.Clock() != 101 {
		t.Fatalf("Clock() after restore = %d, want 101", target.Clock())
	}
	if budget := target.Budget(); budget.Used != 40 || budget.Remaining != 1160 || budget.Limit != 1200 || budget.Issuers != 2 || budget.Audiences != 2 || budget.Assertions != 2 {
		t.Fatalf("Budget after restore = %+v, want forty used over two assertions", budget)
	}
	restored, ok := target.AssertionInfo("sso-1")
	if !ok || restored.Filled != 40 || restored.Settled || restored.IssuedAt != 100 || restored.Signature != 7 {
		t.Fatalf("AssertionInfo after restore = %+v/%v, want the partially settled assertion", restored, ok)
	}
	issuer, err := target.IssuerUsage("issuer-1")
	if err != nil || issuer.Assertions != 1 || issuer.Reserved != 100 || issuer.Settled != 40 {
		t.Fatalf("IssuerUsage after restore = %+v/%v, want forty of one hundred settled", issuer, err)
	}
	audience, err := target.AudienceUsage("aud-two")
	if err != nil || audience.Reserved != 60 || audience.Settled != 0 || audience.Remaining != 60 {
		t.Fatalf("AudienceUsage(aud-two) after restore = %+v/%v, want the untouched sixty", audience, err)
	}
	if window := target.WindowInfo(); window.Clock != 101 || window.Oldest != 96 || window.Newest != 106 || window.Assertions != 2 {
		t.Fatalf("WindowInfo after restore = %+v, want the issue window around clock 101", window)
	}
	if _, err := target.Settle("sso-2", 60); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Remaining != 1100 {
		t.Fatalf("Budget after restoring the settlement = %+v, want one hundred used", budget)
	}
}

func TestSnapshotRestoreRejectsBadPayloadAtomically(t *testing.T) {
	g := impl.NewSsoAssertionGate(assertionPolicy())
	presentAssertion(t, g, "sso-1", "issuer-1", "aud-one", 100, 200, 7, 100)
	presentAssertion(t, g, "sso-2", "issuer-2", "aud-two", 101, 220, 8, 60)
	if _, err := g.Settle("sso-1", 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewSsoAssertionGate(assertionPolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	payloads := [][]byte{nil, {}, []byte("not-an-assertion-gate"), []byte("{")}
	for i, payload := range payloads {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 40 || budget.Assertions != 2 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous gate", i, budget)
		}
		if restored, ok := target.AssertionInfo("sso-1"); !ok || restored.Filled != 40 {
			t.Fatalf("AssertionInfo after rejected payload %d = %+v/%v, want the live assertion", i, restored, ok)
		}
	}
}

// Concurrency scenarios use distinct issuers, audiences and assertion
// identifiers; the same assertion is exercised only by the sequential
// admission tests.
func TestConcurrentDistinctIssuersAdmitIndependently(t *testing.T) {
	g := impl.NewSsoAssertionGate(assertionPolicy())
	const workers = 8
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = g.Admit(
				fmt.Sprintf("sso-%02d", n),
				fmt.Sprintf("issuer-%02d", n),
				fmt.Sprintf("aud-%02d", n),
				100, 250, 7, 10,
			)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d: Admit: %v", i, err)
		}
	}
	if issuers := g.ListIssuers(); len(issuers) != workers {
		t.Fatalf("ListIssuers = %+v, want %d issuers", issuers, workers)
	}
	if budget := g.Budget(); budget.Assertions != workers || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want %d live assertions and no settlement", budget, workers)
	}

	var settleWG sync.WaitGroup
	settleErrs := make([]error, workers)
	for i := 0; i < workers; i++ {
		settleWG.Add(1)
		go func(n int) {
			defer settleWG.Done()
			_, settleErrs[n] = g.Settle(fmt.Sprintf("sso-%02d", n), 10)
		}(i)
	}
	settleWG.Wait()
	for i, err := range settleErrs {
		if err != nil {
			t.Fatalf("settler %d: Settle: %v", i, err)
		}
	}
	if budget := g.Budget(); budget.Used != 80 || budget.Remaining != 1120 {
		t.Fatalf("Budget = %+v, want eighty used", budget)
	}
	if stats := g.Stats(); stats.Settled != 8 || stats.Admitted != 8 {
		t.Fatalf("Stats = %+v, want eight admissions and eight settlements", stats)
	}
}

func TestGateInfoReportsIssueWindow(t *testing.T) {
	g := impl.NewSsoAssertionGate(assertionPolicy())
	presentAssertion(t, g, "sso-1", "issuer-1", "aud-app", 100, 250, 7, 20)
	if gate := g.GateInfo(); gate.Assertions != 1 || gate.Issuers != 1 || gate.Audiences != 1 {
		t.Fatalf("GateInfo = %+v, want one assertion from one issuer to one audience", gate)
	}
	if window := g.WindowInfo(); window.Clock != 100 || window.Skew != 5 || window.Oldest != 95 || window.Newest != 105 || window.Assertions != 1 {
		t.Fatalf("WindowInfo = %+v, want the issue window around clock 100", window)
	}
	presentAssertion(t, g, "sso-2", "issuer-1", "aud-app", 103, 250, 7, 20)
	if window := g.WindowInfo(); window.Clock != 103 || window.Oldest != 98 || window.Newest != 108 || window.Assertions != 2 {
		t.Fatalf("WindowInfo = %+v, want the issue window to follow clock 103", window)
	}
	presentAssertion(t, g, "sso-3", "issuer-1", "aud-app", 98, 250, 7, 20)
	if window := g.WindowInfo(); window.Clock != 103 || window.Oldest != 98 || window.Newest != 108 || window.Assertions != 3 {
		t.Fatalf("WindowInfo = %+v, want the edge assertion inside the window", window)
	}
	if _, err := g.Admit("sso-4", "issuer-1", "aud-app", 97, 250, 7, 20); !errors.Is(err, impl.ErrIssueWindow) {
		t.Fatalf("issue time below the window edge = %v, want ErrIssueWindow", err)
	}
	view, err := g.Expire(120)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if view.Now != 120 || view.Assertions != 0 || view.Released != 0 {
		t.Fatalf("Expire = %+v, want no assertion closed but the clock advanced", view)
	}
	if g.Clock() != 120 {
		t.Fatalf("Clock() = %d, want 120", g.Clock())
	}
	if window := g.WindowInfo(); window.Clock != 120 || window.Oldest != 115 || window.Newest != 125 || window.Assertions != 3 {
		t.Fatalf("WindowInfo = %+v, want the issue window to follow expiry", window)
	}
	if stats := g.Stats(); stats.Admitted != 3 || stats.Rejected != 1 {
		t.Fatalf("Stats = %+v, want three admissions and one rejection", stats)
	}
}

// Wide scale: admission and settlement must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideSsoGateMeetsLatencyAndMemoryBudget(t *testing.T) {
	const maxCompare = 48
	const issuers = 40
	const audiences = 40
	for _, total := range []int{40000, 80000} {
		policy := impl.AssertionPolicy{
			MaxIssuers:             issuers,
			MaxAudiences:           audiences,
			MaxAssertions:          total,
			MaxAssertionsPerIssuer: total / issuers,
			AudienceQuota:          total * 2,
			TrustBudget:            total * 4,
			MaxIssueSkew:           5,
			MaxLifetime:            1 << 30,
			MaxSignature:           64,
			MaxCost:                8,
			MaxCompares:            maxCompare,
		}
		g := impl.NewSsoAssertionGate(policy)
		assertionIDs := make([]string, 0, total)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			assertionID := fmt.Sprintf("sso-%07d", i)
			issuerID := fmt.Sprintf("issuer-%02d", i%issuers)
			audienceID := fmt.Sprintf("aud-%02d", i%audiences)
			issuedAt := 100 + i*10/total
			presentAssertion(t, g, assertionID, issuerID, audienceID, issuedAt, issuedAt+1000, i%64+1, 2)
			assertionIDs = append(assertionIDs, assertionID)
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 104<<20 {
			t.Fatalf("%d assertions use %d bytes, want at most 104 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			start := time.Now()
			view, err := g.Settle(assertionIDs[i%total], 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d assertions: Settle(%q): %v", total, assertionIDs[i%total], err)
			}
			if view.Compared < 1 || view.Compared > maxCompare {
				t.Fatalf("%d assertions: Settle compared %d records, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 400*time.Microsecond {
			t.Fatalf("%d assertions p99 settle = %v, want at most 400us", total, p99)
		}
		if stats := g.Stats(); stats.Assertions != total || stats.Admitted != int64(total) {
			t.Fatalf("%d assertions: Stats = %+v, want every assertion counted", total, stats)
		}
	}
}
