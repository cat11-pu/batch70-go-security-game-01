package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-security-session-ticket-lease"
)

func sessionPolicy() impl.SessionPolicy {
	return impl.SessionPolicy{
		MaxSessions:         8,
		MaxLeases:           16,
		MaxLeasesPerSession: 1,
		RequestBudget:       1000,
		MaxRequests:         200,
		MaxTTL:              600,
		MaxCompares:         64,
	}
}

func loginSession(t *testing.T, s *impl.SessionTicketLease, sessionID string, requests, ttl int) impl.LeaseView {
	t.Helper()
	lease, err := s.Admit(sessionID, requests, ttl)
	if err != nil {
		t.Fatalf("Admit(%q,%d,%d): %v", sessionID, requests, ttl, err)
	}
	return lease
}

// Admission scenarios cover policy replacement, one lease per login session,
// the per-session lease ceiling and the request grant range.
func TestApplyPolicyReplacesAndRejectsBounds(t *testing.T) {
	s := impl.NewSessionTicketLease(sessionPolicy())
	next := impl.SessionPolicy{
		MaxSessions:         12,
		MaxLeases:           24,
		MaxLeasesPerSession: 2,
		RequestBudget:       1500,
		MaxRequests:         300,
		MaxTTL:              900,
		MaxCompares:         96,
	}
	if err := s.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := s.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
	cases := []impl.SessionPolicy{
		{MaxSessions: 0, MaxLeases: 24, MaxLeasesPerSession: 2, RequestBudget: 1500, MaxRequests: 300, MaxTTL: 900, MaxCompares: 96},
		{MaxSessions: 12, MaxLeases: 0, MaxLeasesPerSession: 2, RequestBudget: 1500, MaxRequests: 300, MaxTTL: 900, MaxCompares: 96},
		{MaxSessions: 12, MaxLeases: 24, MaxLeasesPerSession: 0, RequestBudget: 1500, MaxRequests: 300, MaxTTL: 900, MaxCompares: 96},
		{MaxSessions: 12, MaxLeases: 24, MaxLeasesPerSession: 2, RequestBudget: 0, MaxRequests: 300, MaxTTL: 900, MaxCompares: 96},
		{MaxSessions: 12, MaxLeases: 24, MaxLeasesPerSession: 2, RequestBudget: 1500, MaxRequests: 0, MaxTTL: 900, MaxCompares: 96},
		{MaxSessions: 12, MaxLeases: 24, MaxLeasesPerSession: 2, RequestBudget: 1500, MaxRequests: 300, MaxTTL: 0, MaxCompares: 96},
		{MaxSessions: 12, MaxLeases: 24, MaxLeasesPerSession: 2, RequestBudget: 1500, MaxRequests: 300, MaxTTL: 900, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := s.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := s.Policy(); got != next {
		t.Fatalf("Policy = %+v, want the accepted bounds after every rejection", got)
	}
}

func TestAdmitIssuesSessionLease(t *testing.T) {
	s := impl.NewSessionTicketLease(sessionPolicy())
	lease := loginSession(t, s, "alice", 50, 120)
	if lease.LeaseID == "" || lease.SessionID != "alice" || lease.Grant != 50 {
		t.Fatalf("Admit = %+v, want a fifty request lease for alice", lease)
	}
	if lease.Consumed != 0 || lease.ExpiresAt != 120 || lease.Generation != 1 || lease.Settled || lease.Revoked {
		t.Fatalf("Admit = %+v, want a fresh generation-one lease", lease)
	}
	session, ok := s.SessionInfo("alice")
	if !ok || session.Leases != 1 || session.Requests != 50 || session.Consumed != 0 || session.Generation != 1 || session.Revoked {
		t.Fatalf("SessionInfo = %+v/%v, want one live lease with fifty requests", session, ok)
	}
	if budget := s.Budget(); budget.Limit != 1000 || budget.Used != 0 || budget.Remaining != 1000 || budget.Sessions != 1 || budget.Leases != 1 {
		t.Fatalf("Budget = %+v, want the untouched request budget", budget)
	}
	if stats := s.Stats(); stats.Admitted != 1 || stats.Sessions != 1 || stats.Leases != 1 {
		t.Fatalf("Stats = %+v, want one admitted lease", stats)
	}
}

func TestAdmitRejectsDuplicateAndBadRanges(t *testing.T) {
	s := impl.NewSessionTicketLease(sessionPolicy())
	loginSession(t, s, "alice", 50, 120)
	cases := []struct {
		sessionID string
		requests  int
		ttl       int
		want      error
	}{
		{"alice", 20, 60, impl.ErrLeaseCap},
		{"", 20, 60, impl.ErrInvalidArgument},
		{"bob", 0, 60, impl.ErrInvalidArgument},
		{"bob", 201, 60, impl.ErrRequestRange},
		{"bob", 20, 0, impl.ErrTTLRange},
		{"bob", 20, 601, impl.ErrTTLRange},
	}
	for i, c := range cases {
		if _, err := s.Admit(c.sessionID, c.requests, c.ttl); !errors.Is(err, c.want) {
			t.Fatalf("case %d: Admit(%q,%d,%d) = %v, want %v", i, c.sessionID, c.requests, c.ttl, err, c.want)
		}
	}
	if session, ok := s.SessionInfo("bob"); ok || session.Leases != 0 {
		t.Fatalf("SessionInfo(bob) after every rejection = %+v/%v, want no session", session, ok)
	}
	if stats := s.Stats(); stats.Rejected != 6 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want six rejections and one admission", stats)
	}
}

func TestAdmitKeepsPerSessionCeiling(t *testing.T) {
	policy := sessionPolicy()
	policy.MaxSessions = 4
	policy.MaxLeases = 8
	policy.MaxLeasesPerSession = 2
	s := impl.NewSessionTicketLease(policy)
	loginSession(t, s, "bob", 10, 60)
	loginSession(t, s, "bob", 10, 60)
	if _, err := s.Admit("bob", 10, 60); !errors.Is(err, impl.ErrLeaseCap) {
		t.Fatalf("lease over the per-session ceiling = %v, want ErrLeaseCap", err)
	}
	session, ok := s.SessionInfo("bob")
	if !ok || session.Leases != 2 || session.Requests != 20 || session.Consumed != 0 {
		t.Fatalf("SessionInfo = %+v/%v, want two leases and twenty granted requests", session, ok)
	}
	leases := s.ListLeases("bob")
	if len(leases) != 2 {
		t.Fatalf("ListLeases = %+v, want two leases", leases)
	}
	for i, lease := range leases {
		if lease.SessionID != "bob" || lease.Grant != 10 {
			t.Fatalf("ListLeases lease %d = %+v, want a bob lease with ten requests", i, lease)
		}
	}
	if budget := s.Budget(); budget.Sessions != 1 || budget.Leases != 2 || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want two live leases and no settlement", budget)
	}
}

// Settlement scenarios cover request quota against the shared budget, replay
// and overdraft rejection, and the exhausted budget face.
func TestSettleConsumesRequestGrant(t *testing.T) {
	s := impl.NewSessionTicketLease(sessionPolicy())
	lease := loginSession(t, s, "impact", 100, 120)
	first, err := s.Settle(lease.LeaseID, 40)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Consumed != 40 || first.Remaining != 60 || first.Lease.Consumed != 40 || first.Lease.Settled {
		t.Fatalf("Settle = %+v, want forty requests consumed and sixty left", first)
	}
	if first.Compared < 1 || first.Compared > 64 {
		t.Fatalf("Settle compared %d lease records, want 1..64", first.Compared)
	}
	if budget := s.Budget(); budget.Used != 40 || budget.Remaining != 960 {
		t.Fatalf("Budget = %+v, want forty requests used", budget)
	}
	if session, ok := s.SessionInfo("impact"); !ok || session.Consumed != 40 {
		t.Fatalf("SessionInfo = %+v/%v, want forty requests consumed", session, ok)
	}
	second, err := s.Settle(lease.LeaseID, 60)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || !second.Lease.Settled || second.Lease.Consumed != 100 {
		t.Fatalf("second Settle = %+v, want the lease fully consumed", second)
	}
	if budget := s.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget = %+v, want one hundred requests used", budget)
	}
	if stats := s.Stats(); stats.Settled != 2 || stats.Compares <= 0 {
		t.Fatalf("Stats = %+v, want two settlements and non-zero comparisons", stats)
	}
}

func TestSettleRejectsOverdraftAndReplay(t *testing.T) {
	s := impl.NewSessionTicketLease(sessionPolicy())
	lease := loginSession(t, s, "recoil", 50, 60)
	if _, err := s.Settle(lease.LeaseID, 70); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the request grant = %v, want ErrOverdraft", err)
	}
	if _, err := s.Settle("lease-ghost-1", 10); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("settlement of an unknown lease = %v, want ErrLeaseMissing", err)
	}
	if _, err := s.Settle(lease.LeaseID, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero settlement = %v, want ErrInvalidArgument", err)
	}
	if _, err := s.Settle(lease.LeaseID, 50); err != nil {
		t.Fatalf("full settlement: %v", err)
	}
	if _, err := s.Settle(lease.LeaseID, 10); !errors.Is(err, impl.ErrLeaseSettled) {
		t.Fatalf("replayed settlement = %v, want ErrLeaseSettled", err)
	}
	if _, err := s.RenewLease(lease.LeaseID, 10, 90); !errors.Is(err, impl.ErrLeaseSettled) {
		t.Fatalf("renewal of a settled lease = %v, want ErrLeaseSettled", err)
	}
	if budget := s.Budget(); budget.Used != 50 || budget.Remaining != 950 {
		t.Fatalf("Budget = %+v, want fifty requests used after rejected retries", budget)
	}

	tight := sessionPolicy()
	tight.RequestBudget = 30
	small := impl.NewSessionTicketLease(tight)
	spare := loginSession(t, small, "tight", 50, 60)
	if _, err := small.Settle(spare.LeaseID, 40); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("settlement past the request budget = %v, want ErrBudgetExhausted", err)
	}
	if budget := small.Budget(); budget.Used != 0 || budget.Remaining != 30 {
		t.Fatalf("Budget after a rejected settlement = %+v, want the request budget untouched", budget)
	}
}

// Expiry and rotation scenarios: deadlines revoke tickets with their leases,
// and a rotation invalidates the previous generation.
func TestExpireRevokesLeasesAtDeadline(t *testing.T) {
	s := impl.NewSessionTicketLease(sessionPolicy())
	short := loginSession(t, s, "short-sess", 30, 40)
	long := loginSession(t, s, "long-sess", 70, 90)
	view := s.Expire(60)
	if view.Now != 60 || view.Leases != 1 || view.Sessions != 1 || view.Released != 30 || view.Generation != 1 {
		t.Fatalf("Expire = %+v, want one lease and thirty unconsumed requests released", view)
	}
	if _, ok := s.LeaseInfo(short.LeaseID); ok {
		t.Fatalf("LeaseInfo(%q) still reports the expired lease", short.LeaseID)
	}
	if _, ok := s.LeaseInfo(long.LeaseID); !ok {
		t.Fatalf("LeaseInfo(%q) lost a lease inside its expiry", long.LeaseID)
	}
	if _, ok := s.SessionInfo("short-sess"); ok {
		t.Fatalf("SessionInfo(short-sess) still reports the expired ticket")
	}
	if budget := s.Budget(); budget.Used != 0 || budget.Remaining != 1000 || budget.Sessions != 1 || budget.Leases != 1 {
		t.Fatalf("Budget = %+v, want one live lease and an untouched request budget", budget)
	}
	if sessions := s.ListSessions(); len(sessions) != 1 || sessions[0].SessionID != "long-sess" {
		t.Fatalf("ListSessions = %+v, want only the live session ticket", sessions)
	}
	if stats := s.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired lease", stats)
	}
	again := s.Expire(60)
	if again.Leases != 0 || again.Sessions != 0 || again.Released != 0 {
		t.Fatalf("second Expire = %+v, want nothing left to revoke", again)
	}
}

func TestRotateDropsPreviousGenerationLeases(t *testing.T) {
	s := impl.NewSessionTicketLease(sessionPolicy())
	lease := loginSession(t, s, "carol", 80, 120)
	view := s.Rotate(120)
	if view.Now != 120 || view.Generation != 2 || view.Revoked != 1 || view.Budget != 1000 {
		t.Fatalf("Rotate = %+v, want generation two and one revoked lease", view)
	}
	if s.Generation() != 2 || s.Frozen() {
		t.Fatalf("Generation/Frozen = %d/%v, want 2/false", s.Generation(), s.Frozen())
	}
	if _, err := s.Settle(lease.LeaseID, 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-generation lease = %v, want ErrStaleGeneration", err)
	}
	if budget := s.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1000 || budget.Leases != 0 {
		t.Fatalf("Budget = %+v, want a clean generation two budget", budget)
	}
	if _, ok := s.SessionInfo("carol"); ok {
		t.Fatalf("SessionInfo(carol) still reports the rotated ticket")
	}
	fresh := loginSession(t, s, "carol", 40, 90)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
	if stats := s.Stats(); stats.Rotated != 1 {
		t.Fatalf("Stats = %+v, want one rotation", stats)
	}
}

// Freeze, renewal and revocation scenarios: a frozen service rejects renewal,
// a renewal moves the expiry, and a revocation closes the ticket.
func TestFreezeThawStopsRenewal(t *testing.T) {
	s := impl.NewSessionTicketLease(sessionPolicy())
	lease := loginSession(t, s, "dave", 40, 90)
	frozen, err := s.FreezeState("incident")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "incident" || frozen.Generation != 1 || frozen.Leases != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen service holding one lease", frozen)
	}
	if _, err := s.RenewLease(lease.LeaseID, 5, 120); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("renewal on a frozen service = %v, want ErrFrozen", err)
	}
	if _, err := s.Admit("erin", 10, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen service = %v, want ErrFrozen", err)
	}
	if _, err := s.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	if held, ok := s.LeaseInfo(lease.LeaseID); !ok || held.Consumed != 0 || held.ExpiresAt != 90 {
		t.Fatalf("LeaseInfo during freeze = %+v/%v, want the lease untouched", held, ok)
	}
	thawed, err := s.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" {
		t.Fatalf("ThawState = %+v, want a running service", thawed)
	}
	renewed, err := s.RenewLease(lease.LeaseID, 5, 120)
	if err != nil {
		t.Fatalf("RenewLease after thaw: %v", err)
	}
	if renewed.ExpiresAt != 120 || renewed.Consumed != 5 {
		t.Fatalf("RenewLease after thaw = %+v, want five consumed and expiry 120", renewed)
	}
	if _, err := s.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if budget := s.Budget(); budget.Used != 5 {
		t.Fatalf("Budget = %+v, want the renewal after thaw charged", budget)
	}
	if stats := s.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 1 || stats.Renewed != 1 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw, one admission and one renewal", stats)
	}
}

func TestRenewLeaseExtendsExpiry(t *testing.T) {
	s := impl.NewSessionTicketLease(sessionPolicy())
	lease := loginSession(t, s, "erin", 60, 60)
	if _, err := s.Settle(lease.LeaseID, 20); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	renewed, err := s.RenewLease(lease.LeaseID, 10, 180)
	if err != nil {
		t.Fatalf("RenewLease: %v", err)
	}
	if renewed.ExpiresAt != 180 || renewed.Consumed != 30 || renewed.Grant != 60 || renewed.Settled {
		t.Fatalf("RenewLease = %+v, want ten consumed and the expiry moved to 180", renewed)
	}
	if _, err := s.RenewLease(lease.LeaseID, 0, 180); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("renewal without a request = %v, want ErrInvalidArgument", err)
	}
	if _, err := s.RenewLease(lease.LeaseID, 10, 601); !errors.Is(err, impl.ErrTTLRange) {
		t.Fatalf("renewal past the policy window = %v, want ErrTTLRange", err)
	}
	if _, err := s.RenewLease("lease-ghost-1", 10, 180); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("renewal of an unknown lease = %v, want ErrLeaseMissing", err)
	}
	if budget := s.Budget(); budget.Used != 30 || budget.Remaining != 970 {
		t.Fatalf("Budget = %+v, want thirty requests used", budget)
	}
	if stats := s.Stats(); stats.Renewed != 1 {
		t.Fatalf("Stats = %+v, want one renewal", stats)
	}
}

func TestRevokeLeaseClosesSession(t *testing.T) {
	s := impl.NewSessionTicketLease(sessionPolicy())
	lease := loginSession(t, s, "frank", 80, 90)
	if _, err := s.Settle(lease.LeaseID, 30); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	revoked, err := s.RevokeLease(lease.LeaseID)
	if err != nil {
		t.Fatalf("RevokeLease: %v", err)
	}
	if revoked.LeaseID != lease.LeaseID || revoked.Consumed != 30 || revoked.Grant != 80 || !revoked.Revoked {
		t.Fatalf("RevokeLease = %+v, want the lease closed with thirty requests consumed", revoked)
	}
	if _, ok := s.LeaseInfo(lease.LeaseID); ok {
		t.Fatalf("LeaseInfo(%q) still reports the revoked lease", lease.LeaseID)
	}
	if _, ok := s.SessionInfo("frank"); ok {
		t.Fatalf("SessionInfo(frank) still reports the revoked ticket")
	}
	if budget := s.Budget(); budget.Used != 30 || budget.Remaining != 970 || budget.Leases != 0 {
		t.Fatalf("Budget = %+v, want thirty requests kept and no live lease", budget)
	}
	if _, err := s.RevokeLease(lease.LeaseID); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("revoked lease repeated = %v, want ErrLeaseMissing", err)
	}
	if stats := s.Stats(); stats.Revoked != 1 {
		t.Fatalf("Stats = %+v, want one revocation", stats)
	}
}

// Recovery scenarios: an opaque snapshot resumes on another instance and a
// malformed payload leaves the running service untouched.
func TestSnapshotRestoreKeepsLeaseState(t *testing.T) {
	s := impl.NewSessionTicketLease(sessionPolicy())
	alice := loginSession(t, s, "alice", 100, 90)
	bob := loginSession(t, s, "bob", 60, 120)
	if _, err := s.Settle(alice.LeaseID, 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewSessionTicketLease(impl.SessionPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if budget := target.Budget(); budget.Used != 40 || budget.Remaining != 960 || budget.Limit != 1000 {
		t.Fatalf("Budget after restore = %+v, want forty requests used", budget)
	}
	if restored, ok := target.LeaseInfo(alice.LeaseID); !ok || restored.Consumed != 40 || restored.Settled {
		t.Fatalf("LeaseInfo after restore = %+v/%v, want forty consumed and still live", restored, ok)
	}
	if _, err := target.Settle(bob.LeaseID, 60); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget after restoring a settlement = %+v, want one hundred requests used", budget)
	}
	if session, ok := target.SessionInfo("alice"); !ok || session.Consumed != 40 || session.Leases != 1 {
		t.Fatalf("SessionInfo after restore = %+v/%v, want forty consumed", session, ok)
	}
	if sessions := target.ListSessions(); len(sessions) != 2 {
		t.Fatalf("ListSessions after restore = %+v, want both sessions", sessions)
	}
}

func TestSnapshotRestoreRejectsBadPayloadAtomically(t *testing.T) {
	s := impl.NewSessionTicketLease(sessionPolicy())
	lease := loginSession(t, s, "alice", 100, 90)
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewSessionTicketLease(sessionPolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-session-lease"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 0 || budget.Leases != 1 || budget.Sessions != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous state", i, budget)
		}
		if held, ok := target.LeaseInfo(lease.LeaseID); !ok || held.Settled || held.Consumed != 0 {
			t.Fatalf("LeaseInfo after rejected payload %d = %+v/%v, want the live lease", i, held, ok)
		}
	}
}

// Concurrency scenarios use different session tickets and different leases;
// the same lease is renewed only by sequential tests.
func TestConcurrentDistinctSessionsAdmitIndependently(t *testing.T) {
	s := impl.NewSessionTicketLease(sessionPolicy())
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = s.Admit(fmt.Sprintf("user-%02d", n), 10, 60)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if sessions := s.ListSessions(); len(sessions) != writers {
		t.Fatalf("ListSessions = %+v, want %d session tickets", sessions, writers)
	}
	if budget := s.Budget(); budget.Sessions != writers || budget.Leases != writers || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want %d live leases and no settlement", budget, writers)
	}
}

func TestConcurrentDistinctLeasesSettleOnce(t *testing.T) {
	policy := sessionPolicy()
	policy.MaxSessions = 2
	policy.MaxLeases = 8
	policy.MaxLeasesPerSession = 8
	s := impl.NewSessionTicketLease(policy)
	leases := make([]impl.LeaseView, 0, 8)
	for i := 0; i < 8; i++ {
		leases = append(leases, loginSession(t, s, "batch", 10, 90))
	}
	var wg sync.WaitGroup
	errs := make([]error, len(leases))
	for i, lease := range leases {
		wg.Add(1)
		go func(n int, leaseID string) {
			defer wg.Done()
			_, errs[n] = s.Settle(leaseID, 10)
		}(i, lease.LeaseID)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("settler %d: Settle: %v", i, err)
		}
	}
	if budget := s.Budget(); budget.Used != 80 || budget.Remaining != 920 {
		t.Fatalf("Budget = %+v, want eighty requests used", budget)
	}
	if stats := s.Stats(); stats.Settled != 8 {
		t.Fatalf("Stats = %+v, want eight settlements", stats)
	}
	if session, ok := s.SessionInfo("batch"); !ok || session.Consumed != 80 {
		t.Fatalf("SessionInfo = %+v/%v, want eighty requests consumed", session, ok)
	}
}

// Wide scale: admission and settlement must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideSessionLeaseMeetsLatencyAndMemoryBudget(t *testing.T) {
	const maxCompare = 32
	for _, total := range []int{40000, 80000} {
		policy := impl.SessionPolicy{
			MaxSessions:         total,
			MaxLeases:           total,
			MaxLeasesPerSession: 1,
			RequestBudget:       total * 4,
			MaxRequests:         8,
			MaxTTL:              1 << 30,
			MaxCompares:         maxCompare,
		}
		s := impl.NewSessionTicketLease(policy)
		leases := make([]string, 0, total)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			sessionID := fmt.Sprintf("user-%07d", i)
			lease, err := s.Admit(sessionID, 2, 1000)
			if err != nil {
				t.Fatalf("%d leases: Admit(%q): %v", total, sessionID, err)
			}
			leases = append(leases, lease.LeaseID)
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 64<<20 {
			t.Fatalf("%d leases use %d bytes, want at most 64 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			leaseID := leases[i%total]
			start := time.Now()
			view, err := s.Settle(leaseID, 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d leases: Settle(%q): %v", total, leaseID, err)
			}
			if view.Compared < 1 || view.Compared > maxCompare {
				t.Fatalf("%d leases: Settle compared %d records, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 300*time.Microsecond {
			t.Fatalf("%d leases p99 settle = %v, want at most 300us", total, p99)
		}
		if stats := s.Stats(); stats.Leases != total || stats.Admitted != int64(total) {
			t.Fatalf("%d leases: Stats = %+v, want every lease counted", total, stats)
		}
	}
}
