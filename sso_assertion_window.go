package task

// Admit presents one assertion to the gate on the current generation. The
// issuer may keep only one unsettled assertion per identifier, the issue time
// stays inside the gate window, the signature and cost stay inside the policy
// range, and the audience keeps its reserved trust under the configured quota.
func (g *SsoAssertionGate) Admit(assertionID, issuerID, audienceID string, issuedAt, expiresAt, signature, cost int) (AssertionView, error) {
	return AssertionView{}, errNotImplemented
}

// AdmitBatch presents several assertions of one issuer and audience as a single
// batch. Every assertion is admitted or none is, so one bad signature or one
// quota breach leaves the issuer untouched.
func (g *SsoAssertionGate) AdmitBatch(issuerID, audienceID string, assertions []Assertion, cost int) ([]AssertionView, error) {
	return nil, errNotImplemented
}

// Expire closes every assertion whose lifetime ends at or before the given
// point, releases its unspent cost and drops the issuers that become empty.
func (g *SsoAssertionGate) Expire(now int) (ExpireView, error) {
	return ExpireView{}, errNotImplemented
}

// Rotate starts a new gate generation, releases every live assertion and issuer
// of the old generation and clears the shared trust budget.
func (g *SsoAssertionGate) Rotate(now int) (RotateView, error) {
	return RotateView{}, errNotImplemented
}

// AssertionInfo returns the public view of one presented assertion.
func (g *SsoAssertionGate) AssertionInfo(assertionID string) (AssertionView, bool) {
	return AssertionView{}, false
}

// ListAssertions returns every live assertion of one issuer in identifier
// order.
func (g *SsoAssertionGate) ListAssertions(issuerID string) []AssertionView {
	return nil
}

// IssuerUsage reports the trust reserved and settled by one issuer.
func (g *SsoAssertionGate) IssuerUsage(issuerID string) (IssuerView, error) {
	return IssuerView{}, errNotImplemented
}

// ListIssuers returns every live issuer in identifier order.
func (g *SsoAssertionGate) ListIssuers() []IssuerView {
	return nil
}

// AudienceUsage reports the trust reserved and settled by one audience.
func (g *SsoAssertionGate) AudienceUsage(audienceID string) (AudienceView, error) {
	return AudienceView{}, errNotImplemented
}

// ListAudiences returns every live audience in identifier order.
func (g *SsoAssertionGate) ListAudiences() []AudienceView {
	return nil
}

// Pending reports how many live assertions are not yet fully settled.
func (g *SsoAssertionGate) Pending() int {
	return 0
}
