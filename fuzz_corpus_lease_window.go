package task

// Admit lends one corpus lease for a corpus key on the current generation. The
// run quota is reserved from the shared loan budget before the lease becomes
// visible.
func (p *FuzzCorpusLease) Admit(leaseID, corpusID string, priority, runs, deadline int) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// AdmitBatch lends several leases under one corpus key as a single admission.
// The whole batch is accepted or rejected without a partial reservation.
func (p *FuzzCorpusLease) AdmitBatch(corpusID string, leaseIDs []string, priority, runs, deadline int) ([]LeaseView, error) {
	return nil, errNotImplemented
}

// RenewLease moves the deadline of a live lease forward inside the policy
// window.
func (p *FuzzCorpusLease) RenewLease(leaseID string, deadline int) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// ReleaseLease removes one live lease early and returns its unexecuted runs to
// the shared budget.
func (p *FuzzCorpusLease) ReleaseLease(leaseID string) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// LeaseInfo returns the public view of one corpus lease.
func (p *FuzzCorpusLease) LeaseInfo(leaseID string) (LeaseView, bool) {
	return LeaseView{}, false
}

// CorpusInfo returns the public view of one corpus key.
func (p *FuzzCorpusLease) CorpusInfo(corpusID string) (CorpusView, bool) {
	return CorpusView{}, false
}

// ListCorpus returns every live corpus key in identifier order.
func (p *FuzzCorpusLease) ListCorpus() []CorpusView {
	return nil
}

// Usage reports the budget consumption of one corpus key.
func (p *FuzzCorpusLease) Usage(corpusID string) (UsageView, error) {
	return UsageView{}, errNotImplemented
}
