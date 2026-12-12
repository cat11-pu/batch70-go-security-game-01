package task

// Settle consumes cost from one live assertion and charges the same amount to
// the shared trust budget. A partially settled assertion keeps its remaining
// cost.
func (g *SsoAssertionGate) Settle(assertionID string, units int) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// SettleBatch settles every live assertion of one issuer for the same amount in
// assertion identifier order. The whole batch is accepted or rejected without a
// partial charge.
func (g *SsoAssertionGate) SettleBatch(issuerID string, units int) ([]SettleView, error) {
	return nil, errNotImplemented
}
