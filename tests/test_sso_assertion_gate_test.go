package task

import (
	"errors"
	"fmt"
	"testing"

	impl "gsb/batch70-go-security-sso-assertion-gate"
)

func assertionPolicy() impl.AssertionPolicy {
	return impl.AssertionPolicy{
		MaxIssuers:             8,
		MaxAudiences:           6,
		MaxAssertions:          32,
		MaxAssertionsPerIssuer: 8,
		AudienceQuota:          300,
		TrustBudget:            1200,
		MaxIssueSkew:           5,
		MaxLifetime:            300,
		MaxSignature:           64,
		MaxCost:                200,
		MaxCompares:            40,
	}
}

func presentAssertion(t *testing.T, g *impl.SsoAssertionGate, assertionID, issuerID, audienceID string, issuedAt, expiresAt, signature, cost int) impl.AssertionView {
	t.Helper()
	assertion, err := g.Admit(assertionID, issuerID, audienceID, issuedAt, expiresAt, signature, cost)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%q,%d,%d,%d,%d): %v", assertionID, issuerID, audienceID, issuedAt, expiresAt, signature, cost, err)
	}
	return assertion
}

// Admission scenarios cover policy replacement, one assertion per identifier,
// the trusted signature range, audience quotas, batch entry and the issue-time
// window.
func TestApplyPolicyReplacesAndRejectsBounds(t *testing.T) {
	g := impl.NewSsoAssertionGate(assertionPolicy())
	next := impl.AssertionPolicy{
		MaxIssuers:             16,
		MaxAudiences:           12,
		MaxAssertions:          64,
		MaxAssertionsPerIssuer: 16,
		AudienceQuota:          600,
		TrustBudget:            2400,
		MaxIssueSkew:           10,
		MaxLifetime:            600,
		MaxSignature:           128,
		MaxCost:                400,
		MaxCompares:            64,
	}
	if err := g.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := g.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
	cases := []impl.AssertionPolicy{
		{MaxIssuers: 0, MaxAudiences: 12, MaxAssertions: 64, MaxAssertionsPerIssuer: 16, AudienceQuota: 600, TrustBudget: 2400, MaxIssueSkew: 10, MaxLifetime: 600, MaxSignature: 128, MaxCost: 400, MaxCompares: 64},
		{MaxIssuers: 16, MaxAudiences: 0, MaxAssertions: 64, MaxAssertionsPerIssuer: 16, AudienceQuota: 600, TrustBudget: 2400, MaxIssueSkew: 10, MaxLifetime: 600, MaxSignature: 128, MaxCost: 400, MaxCompares: 64},
		{MaxIssuers: 16, MaxAudiences: 12, MaxAssertions: 0, MaxAssertionsPerIssuer: 16, AudienceQuota: 600, TrustBudget: 2400, MaxIssueSkew: 10, MaxLifetime: 600, MaxSignature: 128, MaxCost: 400, MaxCompares: 64},
		{MaxIssuers: 16, MaxAudiences: 12, MaxAssertions: 64, MaxAssertionsPerIssuer: 0, AudienceQuota: 600, TrustBudget: 2400, MaxIssueSkew: 10, MaxLifetime: 600, MaxSignature: 128, MaxCost: 400, MaxCompares: 64},
		{MaxIssuers: 16, MaxAudiences: 12, MaxAssertions: 64, MaxAssertionsPerIssuer: 16, AudienceQuota: 0, TrustBudget: 2400, MaxIssueSkew: 10, MaxLifetime: 600, MaxSignature: 128, MaxCost: 400, MaxCompares: 64},
		{MaxIssuers: 16, MaxAudiences: 12, MaxAssertions: 64, MaxAssertionsPerIssuer: 16, AudienceQuota: 600, TrustBudget: 0, MaxIssueSkew: 10, MaxLifetime: 600, MaxSignature: 128, MaxCost: 400, MaxCompares: 64},
		{MaxIssuers: 16, MaxAudiences: 12, MaxAssertions: 64, MaxAssertionsPerIssuer: 16, AudienceQuota: 600, TrustBudget: 2400, MaxIssueSkew: 0, MaxLifetime: 600, MaxSignature: 128, MaxCost: 400, MaxCompares: 64},
		{MaxIssuers: 16, MaxAudiences: 12, MaxAssertions: 64, MaxAssertionsPerIssuer: 16, AudienceQuota: 600, TrustBudget: 2400, MaxIssueSkew: 10, MaxLifetime: 0, MaxSignature: 128, MaxCost: 400, MaxCompares: 64},
		{MaxIssuers: 16, MaxAudiences: 12, MaxAssertions: 64, MaxAssertionsPerIssuer: 16, AudienceQuota: 600, TrustBudget: 2400, MaxIssueSkew: 10, MaxLifetime: 600, MaxSignature: 0, MaxCost: 400, MaxCompares: 64},
		{MaxIssuers: 16, MaxAudiences: 12, MaxAssertions: 64, MaxAssertionsPerIssuer: 16, AudienceQuota: 600, TrustBudget: 2400, MaxIssueSkew: 10, MaxLifetime: 600, MaxSignature: 128, MaxCost: 0, MaxCompares: 64},
		{MaxIssuers: 16, MaxAudiences: 12, MaxAssertions: 64, MaxAssertionsPerIssuer: 16, AudienceQuota: 600, TrustBudget: 2400, MaxIssueSkew: 10, MaxLifetime: 600, MaxSignature: 128, MaxCost: 400, MaxCompares: 0},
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

func TestAdmitAcceptsAssertionInIssueWindow(t *testing.T) {
	g := impl.NewSsoAssertionGate(assertionPolicy())
	assertion := presentAssertion(t, g, "sso-1", "issuer-1", "aud-app", 100, 250, 7, 100)
	if assertion.AssertionID != "sso-1" || assertion.IssuerID != "issuer-1" || assertion.AudienceID != "aud-app" {
		t.Fatalf("Admit = %+v, want sso-1 from issuer-1 to aud-app", assertion)
	}
	if assertion.IssuedAt != 100 || assertion.ExpiresAt != 250 || assertion.Signature != 7 {
		t.Fatalf("Admit = %+v, want issue time 100, expiry 250 and signature 7", assertion)
	}
	if assertion.Cost != 100 || assertion.Filled != 0 || assertion.Generation != 1 || assertion.Settled {
		t.Fatalf("Admit = %+v, want a fresh generation-one assertion at cost 100", assertion)
	}
	issuer, err := g.IssuerUsage("issuer-1")
	if err != nil || issuer.Assertions != 1 || issuer.Reserved != 100 || issuer.Settled != 0 || issuer.Generation != 1 {
		t.Fatalf("IssuerUsage = %+v/%v, want one reserved assertion", issuer, err)
	}
	audience, err := g.AudienceUsage("aud-app")
	if err != nil || audience.Assertions != 1 || audience.Reserved != 100 || audience.Limit != 300 || audience.Remaining != 200 {
		t.Fatalf("AudienceUsage = %+v/%v, want one hundred of three hundred reserved", audience, err)
	}
	if g.Pending() != 1 {
		t.Fatalf("Pending() = %d, want 1", g.Pending())
	}
	if budget := g.Budget(); budget.Limit != 1200 || budget.Used != 0 || budget.Remaining != 1200 || budget.Issuers != 1 || budget.Audiences != 1 || budget.Assertions != 1 {
		t.Fatalf("Budget = %+v, want an untouched trust budget", budget)
	}
	if gate := g.GateInfo(); gate.Generation != 1 || gate.Issuers != 1 || gate.Audiences != 1 || gate.Assertions != 1 || gate.Admitted != 0 || gate.Settled != 0 || gate.Frozen {
		t.Fatalf("GateInfo = %+v, want one live assertion in a clean gate", gate)
	}
	if window := g.WindowInfo(); window.Clock != 100 || window.Skew != 5 || window.Oldest != 95 || window.Newest != 105 || window.Assertions != 1 {
		t.Fatalf("WindowInfo = %+v, want the issue window around clock 100", window)
	}
	if stats := g.Stats(); stats.Admitted != 1 || stats.Issuers != 1 || stats.Audiences != 1 || stats.Assertions != 1 {
		t.Fatalf("Stats = %+v, want one admitted assertion", stats)
	}
}

func TestAdmitRejectsDuplicateAssertion(t *testing.T) {
	g := impl.NewSsoAssertionGate(assertionPolicy())
	presentAssertion(t, g, "sso-1", "issuer-1", "aud-app", 100, 250, 7, 100)
	if _, err := g.Admit("sso-1", "issuer-2", "aud-web", 100, 250, 8, 60); !errors.Is(err, impl.ErrAssertionExists) {
		t.Fatalf("second presentation of the same assertion = %v, want ErrAssertionExists", err)
	}
	current, ok := g.AssertionInfo("sso-1")
	if !ok || current.IssuerID != "issuer-1" || current.Cost != 100 || current.Filled != 0 || current.Settled {
		t.Fatalf("AssertionInfo = %+v/%v, want the first assertion untouched", current, ok)
	}
	issuer, err := g.IssuerUsage("issuer-1")
	if err != nil || issuer.Assertions != 1 || issuer.Reserved != 100 {
		t.Fatalf("IssuerUsage = %+v/%v, want the first reservation only", issuer, err)
	}
	if _, err := g.IssuerUsage("issuer-2"); !errors.Is(err, impl.ErrIssuerMissing) {
		t.Fatalf("IssuerUsage(issuer-2) = %v, want ErrIssuerMissing", err)
	}
	if stats := g.Stats(); stats.Admitted != 1 || stats.Rejected != 1 {
		t.Fatalf("Stats = %+v, want one admission and one rejection", stats)
	}
}

func TestAdmitRejectsSignatureAndAudience(t *testing.T) {
	g := impl.NewSsoAssertionGate(assertionPolicy())
	if _, err := g.Admit("sso-1", "issuer-1", "aud-app", 100, 250, 0, 50); !errors.Is(err, impl.ErrSignatureRange) {
		t.Fatalf("missing signature = %v, want ErrSignatureRange", err)
	}
	if _, err := g.Admit("sso-1", "issuer-1", "aud-app", 100, 250, 65, 50); !errors.Is(err, impl.ErrSignatureRange) {
		t.Fatalf("signature past the trusted range = %v, want ErrSignatureRange", err)
	}

	capped := assertionPolicy()
	capped.MaxAudiences = 2
	c := impl.NewSsoAssertionGate(capped)
	presentAssertion(t, c, "sso-1", "issuer-1", "aud-one", 100, 250, 7, 20)
	presentAssertion(t, c, "sso-2", "issuer-2", "aud-two", 100, 250, 7, 20)
	if _, err := c.Admit("sso-3", "issuer-3", "aud-three", 100, 250, 7, 20); !errors.Is(err, impl.ErrAudienceCap) {
		t.Fatalf("third audience = %v, want ErrAudienceCap", err)
	}
	if _, err := c.IssuerUsage("issuer-3"); !errors.Is(err, impl.ErrIssuerMissing) {
		t.Fatalf("IssuerUsage(issuer-3) = %v, want no issuer after a rejected audience", err)
	}

	quoted := assertionPolicy()
	quoted.MaxAudiences = 2
	quoted.AudienceQuota = 50
	q := impl.NewSsoAssertionGate(quoted)
	presentAssertion(t, q, "sso-1", "issuer-1", "aud-one", 100, 250, 7, 40)
	if _, err := q.Admit("sso-2", "issuer-1", "aud-one", 100, 250, 7, 20); !errors.Is(err, impl.ErrAudienceQuota) {
		t.Fatalf("assertion over the audience quota = %v, want ErrAudienceQuota", err)
	}
	presentAssertion(t, q, "sso-2", "issuer-1", "aud-two", 100, 250, 7, 20)
	if usage, err := q.AudienceUsage("aud-one"); err != nil || usage.Reserved != 40 || usage.Remaining != 10 {
		t.Fatalf("AudienceUsage(aud-one) = %+v/%v, want only the accepted reservation", usage, err)
	}
}

func TestAdmitRejectsLifetimeAndIssueWindow(t *testing.T) {
	g := impl.NewSsoAssertionGate(assertionPolicy())
	cases := []struct {
		assertionID string
		issuedAt    int
		expiresAt   int
		signature   int
		cost        int
		want        error
	}{
		{"sso-1", -1, 200, 7, 20, impl.ErrInvalidArgument},
		{"sso-1", 100, 100, 7, 20, impl.ErrLifetimeRange},
		{"sso-1", 100, 401, 7, 20, impl.ErrLifetimeRange},
		{"sso-1", 100, 200, 7, 0, impl.ErrInvalidArgument},
		{"sso-1", 100, 200, 7, 201, impl.ErrCostRange},
	}
	for i, c := range cases {
		if _, err := g.Admit(c.assertionID, "issuer-1", "aud-app", c.issuedAt, c.expiresAt, c.signature, c.cost); !errors.Is(err, c.want) {
			t.Fatalf("case %d: Admit = %v, want %v", i, err, c.want)
		}
	}
	presentAssertion(t, g, "sso-1", "issuer-1", "aud-app", 100, 200, 7, 20)
	if _, err := g.Admit("sso-2", "issuer-2", "aud-web", 94, 200, 7, 20); !errors.Is(err, impl.ErrIssueWindow) {
		t.Fatalf("issue time five steps behind the clock = %v, want ErrIssueWindow", err)
	}
	if _, err := g.Admit("sso-2", "issuer-2", "aud-web", 106, 200, 7, 20); !errors.Is(err, impl.ErrIssueWindow) {
		t.Fatalf("issue time five steps ahead of the clock = %v, want ErrIssueWindow", err)
	}
	presentAssertion(t, g, "sso-2", "issuer-2", "aud-web", 95, 200, 7, 20)
	presentAssertion(t, g, "sso-3", "issuer-3", "aud-cli", 105, 200, 7, 20)
	if stats := g.Stats(); stats.Admitted != 3 || stats.Rejected != 7 {
		t.Fatalf("Stats = %+v, want three admissions and seven rejections", stats)
	}
}

func TestAdmitBatchKeepsIssuerAtomic(t *testing.T) {
	policy := assertionPolicy()
	policy.MaxIssuers = 4
	policy.MaxAudiences = 4
	policy.MaxAssertions = 10
	policy.MaxAssertionsPerIssuer = 8
	policy.AudienceQuota = 100
	g := impl.NewSsoAssertionGate(policy)
	batch := []impl.Assertion{
		{AssertionID: "sso-1", IssuedAt: 100, ExpiresAt: 200, Signature: 5},
		{AssertionID: "sso-2", IssuedAt: 100, ExpiresAt: 200, Signature: 5},
		{AssertionID: "sso-3", IssuedAt: 100, ExpiresAt: 200, Signature: 5},
	}
	views, err := g.AdmitBatch("issuer-1", "aud-app", batch, 50)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if len(views) != 3 {
		t.Fatalf("AdmitBatch returned %d assertions, want 3", len(views))
	}
	for i, view := range views {
		if view.IssuerID != "issuer-1" || view.AudienceID != "aud-app" || view.Cost != 50 || view.Generation != 1 {
			t.Fatalf("batch assertion %d = %+v, want a generation-one issuer-1 assertion", i, view)
		}
	}
	if _, err := g.AdmitBatch("issuer-1", "aud-app", []impl.Assertion{{AssertionID: "sso-4", IssuedAt: 100, ExpiresAt: 200, Signature: 5}}, 50); err != nil {
		t.Fatalf("second AdmitBatch: %v", err)
	}
	tooMany := make([]impl.Assertion, 0, 9)
	for i := 0; i < 9; i++ {
		tooMany = append(tooMany, impl.Assertion{AssertionID: fmt.Sprintf("sso-%d", 10+i), IssuedAt: 100, ExpiresAt: 200, Signature: 5})
	}
	if _, err := g.AdmitBatch("issuer-1", "aud-app", tooMany, 5); !errors.Is(err, impl.ErrIssuerQuota) {
		t.Fatalf("batch over the issuer quota = %v, want ErrIssuerQuota", err)
	}
	overCap := make([]impl.Assertion, 0, 7)
	for i := 0; i < 7; i++ {
		overCap = append(overCap, impl.Assertion{AssertionID: fmt.Sprintf("sso-%d", 20+i), IssuedAt: 100, ExpiresAt: 200, Signature: 5})
	}
	if _, err := g.AdmitBatch("issuer-2", "aud-web", overCap, 5); !errors.Is(err, impl.ErrAssertionCap) {
		t.Fatalf("batch over the assertion ceiling = %v, want ErrAssertionCap", err)
	}
	if _, err := g.AdmitBatch("issuer-2", "aud-web", nil, 5); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty batch = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.AdmitBatch("issuer-2", "aud-web", []impl.Assertion{
		{AssertionID: "sso-30", IssuedAt: 100, ExpiresAt: 200, Signature: 5},
		{AssertionID: "sso-30", IssuedAt: 100, ExpiresAt: 200, Signature: 5},
	}, 5); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("batch with a repeated assertion = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.AdmitBatch("issuer-2", "aud-web", []impl.Assertion{{AssertionID: "sso-30", IssuedAt: 100, ExpiresAt: 200, Signature: 0}}, 5); !errors.Is(err, impl.ErrSignatureRange) {
		t.Fatalf("batch with an untrusted signature = %v, want ErrSignatureRange", err)
	}
	if budget := g.Budget(); budget.Assertions != 4 || budget.Issuers != 1 || budget.Audiences != 1 || budget.Used != 0 {
		t.Fatalf("Budget after rejected batches = %+v, want four assertions from one issuer", budget)
	}
}

// Settlement scenarios charge assertion cost to the shared trust budget and keep
// the per-assertion remainder.
func TestSettleChargesTrustBudget(t *testing.T) {
	g := impl.NewSsoAssertionGate(assertionPolicy())
	presentAssertion(t, g, "sso-1", "issuer-1", "aud-app", 100, 250, 7, 100)
	first, err := g.Settle("sso-1", 40)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Consumed != 40 || first.Remaining != 60 || first.Assertion.Filled != 40 {
		t.Fatalf("Settle = %+v, want forty consumed and sixty left", first)
	}
	if first.Compared < 1 || first.Compared > 40 {
		t.Fatalf("Settle compared %d records, want 1..40", first.Compared)
	}
	if budget := g.Budget(); budget.Used != 40 || budget.Remaining != 1160 {
		t.Fatalf("Budget = %+v, want forty used", budget)
	}
	audience, err := g.AudienceUsage("aud-app")
	if err != nil || audience.Reserved != 100 || audience.Settled != 40 || audience.Remaining != 60 {
		t.Fatalf("AudienceUsage = %+v/%v, want forty of one hundred settled", audience, err)
	}
	second, err := g.Settle("sso-1", 60)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || !second.Assertion.Settled || second.Assertion.Filled != 100 {
		t.Fatalf("second Settle = %+v, want the assertion settled", second)
	}
	if budget := g.Budget(); budget.Used != 100 || budget.Remaining != 1100 {
		t.Fatalf("Budget = %+v, want one hundred used", budget)
	}
	if g.Pending() != 0 {
		t.Fatalf("Pending() = %d, want no unsettled assertion", g.Pending())
	}
	if stats := g.Stats(); stats.Settled != 1 || stats.Compared <= 0 {
		t.Fatalf("Stats = %+v, want one settled assertion and comparisons counted", stats)
	}
}

func TestSettleRejectsOverdraftAndReplay(t *testing.T) {
	g := impl.NewSsoAssertionGate(assertionPolicy())
	presentAssertion(t, g, "sso-1", "issuer-1", "aud-app", 100, 250, 7, 50)
	if _, err := g.Settle("sso-1", 70); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the assertion cost = %v, want ErrOverdraft", err)
	}
	if _, err := g.Settle("ghost", 10); !errors.Is(err, impl.ErrAssertionMissing) {
		t.Fatalf("settlement of an unknown assertion = %v, want ErrAssertionMissing", err)
	}
	if _, err := g.Settle("sso-1", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero settlement = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Settle("sso-1", 50); err != nil {
		t.Fatalf("full settlement: %v", err)
	}
	if _, err := g.Settle("sso-1", 10); !errors.Is(err, impl.ErrAssertionSettled) {
		t.Fatalf("replayed settlement = %v, want ErrAssertionSettled", err)
	}
	if budget := g.Budget(); budget.Used != 50 || budget.Remaining != 1150 {
		t.Fatalf("Budget = %+v, want fifty used after rejected retries", budget)
	}

	tight := assertionPolicy()
	tight.TrustBudget = 30
	tight.AudienceQuota = 100
	x := impl.NewSsoAssertionGate(tight)
	presentAssertion(t, x, "sso-1", "issuer-1", "aud-app", 100, 250, 7, 50)
	if _, err := x.Settle("sso-1", 40); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("settlement over the shared budget = %v, want ErrBudgetExhausted", err)
	}
	if budget := x.Budget(); budget.Used != 0 || budget.Remaining != 30 {
		t.Fatalf("Budget after an over-budget settlement = %+v, want it untouched", budget)
	}
	if _, err := x.Settle("sso-1", 30); err != nil {
		t.Fatalf("settlement fitting the budget: %v", err)
	}
	if _, err := x.Settle("sso-1", 20); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("settlement past the drained budget = %v, want ErrBudgetExhausted", err)
	}
	if budget := x.Budget(); budget.Used != 30 || budget.Remaining != 0 {
		t.Fatalf("Budget = %+v, want thirty used", budget)
	}
}

func TestSettleBatchChargesIssuerInOrder(t *testing.T) {
	policy := assertionPolicy()
	policy.MaxAssertionsPerIssuer = 4
	g := impl.NewSsoAssertionGate(policy)
	presentAssertion(t, g, "sso-b", "issuer-1", "aud-b", 100, 250, 7, 40)
	presentAssertion(t, g, "sso-a", "issuer-1", "aud-a", 100, 250, 7, 40)
	presentAssertion(t, g, "sso-c", "issuer-1", "aud-c", 100, 250, 7, 40)
	views, err := g.SettleBatch("issuer-1", 10)
	if err != nil {
		t.Fatalf("SettleBatch: %v", err)
	}
	if len(views) != 3 {
		t.Fatalf("SettleBatch returned %d settlements, want 3", len(views))
	}
	order := []string{views[0].Assertion.AssertionID, views[1].Assertion.AssertionID, views[2].Assertion.AssertionID}
	if order[0] != "sso-a" || order[1] != "sso-b" || order[2] != "sso-c" {
		t.Fatalf("SettleBatch order = %v, want ascending assertion identifiers", order)
	}
	for i, view := range views {
		if view.Consumed != 10 || view.Remaining != 30 {
			t.Fatalf("settlement %d = %+v, want ten consumed and thirty left", i, view)
		}
	}
	if budget := g.Budget(); budget.Used != 30 || budget.Remaining != 1170 {
		t.Fatalf("Budget = %+v, want thirty used", budget)
	}
	if _, err := g.SettleBatch("issuer-1", 40); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("batch over the assertion remainder = %v, want ErrOverdraft", err)
	}
	if budget := g.Budget(); budget.Used != 30 {
		t.Fatalf("Budget after a rejected batch = %+v, want no partial charge", budget)
	}
	if _, err := g.SettleBatch("issuer-9", 10); !errors.Is(err, impl.ErrIssuerMissing) {
		t.Fatalf("batch on an unknown issuer = %v, want ErrIssuerMissing", err)
	}
	if _, err := g.SettleBatch("issuer-1", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero per-assertion settlement = %v, want ErrInvalidArgument", err)
	}
	final, err := g.SettleBatch("issuer-1", 30)
	if err != nil {
		t.Fatalf("final SettleBatch: %v", err)
	}
	if len(final) != 3 || final[0].Remaining != 0 {
		t.Fatalf("final SettleBatch = %+v, want every assertion settled", final)
	}
	if budget := g.Budget(); budget.Used != 120 || budget.Remaining != 1080 {
		t.Fatalf("Budget = %+v, want one hundred twenty used", budget)
	}
	if g.Pending() != 0 {
		t.Fatalf("Pending() = %d, want every assertion settled", g.Pending())
	}
	if stats := g.Stats(); stats.Settled != 3 {
		t.Fatalf("Stats = %+v, want three settled assertions", stats)
	}
}
