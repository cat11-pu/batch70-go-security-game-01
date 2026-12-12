package task

// Admit issues one two-sided offer lease between two traders. Both parties get
// a confirmation slot and the pair stays busy until the offer closes.
func (l *TradeOfferLease) Admit(fromID, toID, itemID string, quantity, at, expiresAt int) (OfferLease, error) {
	return OfferLease{}, errNotImplemented
}

// Renew advances the round of one open lease and extends its deadline inside
// the policy TTL.
func (l *TradeOfferLease) Renew(leaseID string, at, expiresAt int) (OfferLease, error) {
	return OfferLease{}, errNotImplemented
}

// Settle records one party confirmation. The lease closes once both parties
// have confirmed and each confirmation charges the shared budget.
func (l *TradeOfferLease) Settle(leaseID, partyID string) (ConfirmView, error) {
	return ConfirmView{}, errNotImplemented
}

// Withdraw closes one open lease before both parties confirm and frees its
// pair for a new offer.
func (l *TradeOfferLease) Withdraw(leaseID, partyID string, at int) (OfferLease, error) {
	return OfferLease{}, errNotImplemented
}

// Expire closes every open lease whose deadline has been reached and reports
// the freed pairs.
func (l *TradeOfferLease) Expire(now int) (SweepView, error) {
	return SweepView{}, errNotImplemented
}

// Rotate starts a new generation, drops every lease of the old generation and
// clears the shared confirmation budget.
func (l *TradeOfferLease) Rotate(generation uint64) (RotateReport, error) {
	return RotateReport{}, errNotImplemented
}

// LeaseInfo returns the public view of one offer lease.
func (l *TradeOfferLease) LeaseInfo(leaseID string) (OfferLease, bool) {
	return OfferLease{}, false
}

// LeasesFor returns every lease that names one trader, newest round first.
func (l *TradeOfferLease) LeasesFor(traderID string) ([]OfferLease, error) {
	return nil, errNotImplemented
}

// TraderInfo returns the public view of one trader slot.
func (l *TradeOfferLease) TraderInfo(traderID string) (TraderView, bool) {
	return TraderView{}, false
}

// ListTraders returns every trader slot ordered by trader identifier.
func (l *TradeOfferLease) ListTraders() []TraderView {
	return nil
}

// PairInfo returns the public view of one trading pair in either direction.
func (l *TradeOfferLease) PairInfo(fromID, toID string) (PairView, bool) {
	return PairView{}, false
}

// Confirms returns the confirmation state of one offer lease.
func (l *TradeOfferLease) Confirms(leaseID string) (ConfirmView, error) {
	return ConfirmView{}, errNotImplemented
}

// CompareCount returns the number of lease records compared so far.
func (l *TradeOfferLease) CompareCount() int64 {
	return 0
}

// SettlementOf returns the recorded confirmation state of one offer lease.
func (l *TradeOfferLease) SettlementOf(leaseID string) (ConfirmView, bool) {
	return ConfirmView{}, false
}
