package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-game-trade-offer-lease"
)

func tradePolicy() impl.TradePolicy {
	return impl.TradePolicy{
		MaxTraders:    8,
		MaxLeases:     16,
		MaxPerPair:    1,
		LeaseTTL:      60,
		MaxQuantity:   100,
		ConfirmBudget: 1000,
		CompareBudget: 32,
	}
}

func openOffer(t *testing.T, l *impl.TradeOfferLease, fromID, toID, itemID string, quantity, at, expiresAt int) impl.OfferLease {
	t.Helper()
	lease, err := l.Admit(fromID, toID, itemID, quantity, at, expiresAt)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%q,%d,%d,%d): %v", fromID, toID, itemID, quantity, at, expiresAt, err)
	}
	return lease
}

// Admission scenarios: an offer binds both traders, one pair only holds one
// open offer and frozen traders cannot open new offers.
func TestApplyPolicyAdoptsTradeBounds(t *testing.T) {
	l := impl.NewTradeOfferLease(tradePolicy())
	next := impl.TradePolicy{
		MaxTraders:    12,
		MaxLeases:     24,
		MaxPerPair:    2,
		LeaseTTL:      120,
		MaxQuantity:   200,
		ConfirmBudget: 1500,
		CompareBudget: 48,
	}
	if err := l.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := l.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
	if got := l.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
	if traders := l.ListTraders(); len(traders) != 0 {
		t.Fatalf("ListTraders = %+v, want none", traders)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	l := impl.NewTradeOfferLease(tradePolicy())
	cases := []impl.TradePolicy{
		{MaxTraders: 0, MaxLeases: 16, MaxPerPair: 1, LeaseTTL: 60, MaxQuantity: 100, ConfirmBudget: 1000, CompareBudget: 32},
		{MaxTraders: 8, MaxLeases: 0, MaxPerPair: 1, LeaseTTL: 60, MaxQuantity: 100, ConfirmBudget: 1000, CompareBudget: 32},
		{MaxTraders: 8, MaxLeases: 16, MaxPerPair: 0, LeaseTTL: 60, MaxQuantity: 100, ConfirmBudget: 1000, CompareBudget: 32},
		{MaxTraders: 8, MaxLeases: 16, MaxPerPair: 1, LeaseTTL: 0, MaxQuantity: 100, ConfirmBudget: 1000, CompareBudget: 32},
		{MaxTraders: 8, MaxLeases: 16, MaxPerPair: 1, LeaseTTL: 60, MaxQuantity: 0, ConfirmBudget: 1000, CompareBudget: 32},
		{MaxTraders: 8, MaxLeases: 16, MaxPerPair: 1, LeaseTTL: 60, MaxQuantity: 100, ConfirmBudget: 0, CompareBudget: 32},
		{MaxTraders: 8, MaxLeases: 16, MaxPerPair: 1, LeaseTTL: 60, MaxQuantity: 100, ConfirmBudget: 1000, CompareBudget: 0},
	}
	for i, policy := range cases {
		if err := l.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := l.Policy(); got != tradePolicy() {
		t.Fatalf("Policy = %+v, want the original bounds after every rejection", got)
	}
}

func TestAdmitIssuesTwoSidedLeaseAndBindsPair(t *testing.T) {
	l := impl.NewTradeOfferLease(tradePolicy())
	lease := openOffer(t, l, "alice", "bob", "iron", 5, 10, 60)
	if lease.LeaseID == "" || lease.FromID != "alice" || lease.ToID != "bob" || lease.ItemID != "iron" {
		t.Fatalf("Admit = %+v, want the alice to bob iron offer", lease)
	}
	if lease.Quantity != 5 || lease.Round != 1 || lease.ExpiresAt != 60 || lease.Generation != 1 || lease.State != impl.LeasePending {
		t.Fatalf("Admit = %+v, want a pending first-round offer", lease)
	}
	if stored, ok := l.LeaseInfo(lease.LeaseID); !ok || stored != lease {
		t.Fatalf("LeaseInfo = %+v/%v, want the admitted lease", stored, ok)
	}
	pair, ok := l.PairInfo("alice", "bob")
	if !ok || pair.LeaseID != lease.LeaseID || pair.OpenOffers != 1 || pair.PendingConfirms != 2 || pair.Generation != 1 {
		t.Fatalf("PairInfo = %+v/%v, want the offer binding both parties", pair, ok)
	}
	reverse, ok := l.PairInfo("bob", "alice")
	if !ok || reverse.PairKey != pair.PairKey || reverse.LeaseID != lease.LeaseID {
		t.Fatalf("reverse PairInfo = %+v/%v, want the same pair", reverse, ok)
	}
	alice, ok := l.TraderInfo("alice")
	if !ok || alice.Offers != 1 || alice.OpenOffers != 1 || alice.Frozen || alice.Generation != 1 {
		t.Fatalf("TraderInfo = %+v/%v, want alice holding one open offer", alice, ok)
	}
	if offered, err := l.LeasesFor("bob"); err != nil || len(offered) != 1 || offered[0].LeaseID != lease.LeaseID {
		t.Fatalf("LeasesFor = %+v/%v, want the offer on bob", offered, err)
	}
	traders := l.ListTraders()
	if len(traders) != 2 || traders[0].TraderID != "alice" || traders[1].TraderID != "bob" {
		t.Fatalf("ListTraders = %+v, want alice then bob", traders)
	}
	budget := l.Budget()
	if budget.Limit != 1000 || budget.Used != 0 || budget.Remaining != 1000 || budget.Leases != 1 || budget.Traders != 2 {
		t.Fatalf("Budget = %+v, want the untouched confirmation budget", budget)
	}
	if stats := l.Stats(); stats.Traders != 2 || stats.Leases != 1 || stats.OpenOffers != 1 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want one open offer across two traders", stats)
	}
}

func TestAdmitRejectsDuplicatePairAndBadQuantity(t *testing.T) {
	l := impl.NewTradeOfferLease(tradePolicy())
	openOffer(t, l, "alice", "bob", "iron", 5, 10, 60)
	if _, err := l.Admit("alice", "bob", "gold", 1, 11, 61); !errors.Is(err, impl.ErrPairBusy) {
		t.Fatalf("second offer on the same pair = %v, want ErrPairBusy", err)
	}
	if _, err := l.Admit("bob", "alice", "gold", 1, 11, 61); !errors.Is(err, impl.ErrPairBusy) {
		t.Fatalf("reversed offer on the same pair = %v, want ErrPairBusy", err)
	}
	if _, err := l.Admit("alice", "alice", "gold", 1, 11, 61); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("self offer = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.Admit("alice", "carol", "", 1, 11, 61); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty item = %v, want ErrInvalidArgument", err)
	}
	if _, err := l.Admit("alice", "carol", "gold", 0, 11, 61); !errors.Is(err, impl.ErrQuantityRange) {
		t.Fatalf("zero quantity = %v, want ErrQuantityRange", err)
	}
	if _, err := l.Admit("alice", "carol", "gold", 101, 11, 61); !errors.Is(err, impl.ErrQuantityRange) {
		t.Fatalf("quantity over the policy range = %v, want ErrQuantityRange", err)
	}
	if _, err := l.Admit("alice", "carol", "gold", 1, 10, 71); !errors.Is(err, impl.ErrTTLRange) {
		t.Fatalf("deadline beyond the policy TTL = %v, want ErrTTLRange", err)
	}
	if _, err := l.Admit("alice", "carol", "gold", 1, 10, 10); !errors.Is(err, impl.ErrTTLRange) {
		t.Fatalf("deadline at the opening round = %v, want ErrTTLRange", err)
	}
	if stats := l.Stats(); stats.Rejected != 8 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want eight rejections and one admission", stats)
	}
	if pair, ok := l.PairInfo("alice", "bob"); !ok || pair.OpenOffers != 1 {
		t.Fatalf("PairInfo after rejected offers = %+v/%v, want the original pair", pair, ok)
	}
}

func TestAdmitRejectsFrozenTrader(t *testing.T) {
	l := impl.NewTradeOfferLease(tradePolicy())
	lease := openOffer(t, l, "alice", "bob", "iron", 5, 10, 60)
	if _, err := l.Withdraw(lease.LeaseID, "alice", 12); err != nil {
		t.Fatalf("Withdraw: %v", err)
	}
	frozen, err := l.FreezeState("alice", "report")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "report" || frozen.TraderID != "alice" {
		t.Fatalf("FreezeState = %+v, want alice frozen for a report", frozen)
	}
	if !l.Frozen("alice") {
		t.Fatal("Frozen(alice) = false after FreezeState")
	}
	if _, err := l.Admit("alice", "bob", "gold", 1, 13, 73); !errors.Is(err, impl.ErrTraderFrozen) {
		t.Fatalf("offer from a frozen trader = %v, want ErrTraderFrozen", err)
	}
	if _, err := l.Admit("bob", "alice", "gold", 1, 13, 73); !errors.Is(err, impl.ErrTraderFrozen) {
		t.Fatalf("offer to a frozen trader = %v, want ErrTraderFrozen", err)
	}
	openOffer(t, l, "bob", "carol", "gold", 1, 13, 73)
	if _, err := l.FreezeState("ghost", "report"); !errors.Is(err, impl.ErrTraderMissing) {
		t.Fatalf("freeze of an unknown trader = %v, want ErrTraderMissing", err)
	}
	thawed, err := l.ThawState("alice", "cleared")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "cleared" {
		t.Fatalf("ThawState = %+v, want a running trader", thawed)
	}
	openOffer(t, l, "alice", "bob", "silver", 2, 14, 74)
	if _, err := l.ThawState("alice", "cleared"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := l.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 3 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and three admissions", stats)
	}
}

// Renewal scenarios: a lease advances by round while its deadline stays inside
// the policy TTL and expired leases cannot be extended.
func TestRenewExtendsLeaseAndRound(t *testing.T) {
	l := impl.NewTradeOfferLease(tradePolicy())
	lease := openOffer(t, l, "alice", "bob", "iron", 5, 10, 60)
	renewed, err := l.Renew(lease.LeaseID, 20, 80)
	if err != nil {
		t.Fatalf("Renew: %v", err)
	}
	if renewed.Round != 2 || renewed.ExpiresAt != 80 || renewed.State != impl.LeasePending {
		t.Fatalf("Renew = %+v, want round two until eighty", renewed)
	}
	if _, err := l.Renew(lease.LeaseID, 80, 140); !errors.Is(err, impl.ErrLeaseExpired) {
		t.Fatalf("renewal at the deadline = %v, want ErrLeaseExpired", err)
	}
	if _, err := l.Renew(lease.LeaseID, 30, 30); !errors.Is(err, impl.ErrTTLRange) {
		t.Fatalf("renewal at the current round = %v, want ErrTTLRange", err)
	}
	if _, err := l.Renew(lease.LeaseID, 30, 151); !errors.Is(err, impl.ErrTTLRange) {
		t.Fatalf("renewal beyond the policy TTL = %v, want ErrTTLRange", err)
	}
	if _, err := l.Renew("offer-ghost", 30, 90); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("renewal of an unknown lease = %v, want ErrLeaseMissing", err)
	}
	if _, err := l.Withdraw(lease.LeaseID, "alice", 30); err != nil {
		t.Fatalf("Withdraw: %v", err)
	}
	if _, err := l.Renew(lease.LeaseID, 31, 91); !errors.Is(err, impl.ErrLeaseClosed) {
		t.Fatalf("renewal of a closed lease = %v, want ErrLeaseClosed", err)
	}
	if stats := l.Stats(); stats.Renewed != 1 || stats.Withdrawn != 1 {
		t.Fatalf("Stats = %+v, want one renewal and one withdrawal", stats)
	}
}

// Confirmation scenarios: each party confirms once, both confirmations close
// the lease and every confirmation charges the shared budget.
func TestSettleFirstConfirmationKeepsLeasePending(t *testing.T) {
	l := impl.NewTradeOfferLease(tradePolicy())
	lease := openOffer(t, l, "alice", "bob", "iron", 5, 10, 60)
	view, err := l.Settle(lease.LeaseID, "alice")
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if view.State != impl.LeasePending || view.ConfirmedBy != 1 || view.PendingConfirms != 1 || view.Generation != 1 {
		t.Fatalf("Settle = %+v, want one of two confirmations on a pending lease", view)
	}
	if view.Compared < 1 || view.Compared > 32 {
		t.Fatalf("Settle compared %d records, want 1..32", view.Compared)
	}
	if pair, ok := l.PairInfo("alice", "bob"); !ok || pair.PendingConfirms != 1 || pair.OpenOffers != 1 {
		t.Fatalf("PairInfo = %+v/%v, want one pending confirmation", pair, ok)
	}
	if budget := l.Budget(); budget.Used != 1 || budget.Remaining != 999 {
		t.Fatalf("Budget = %+v, want one confirmation charged", budget)
	}
	if stored, ok := l.SettlementOf(lease.LeaseID); !ok || stored.ConfirmedBy != 1 {
		t.Fatalf("SettlementOf = %+v/%v, want the first confirmation", stored, ok)
	}
	if stats := l.Stats(); stats.Confirmed != 1 || stats.OpenOffers != 1 {
		t.Fatalf("Stats = %+v, want one confirmation and one open lease", stats)
	}
}

func TestSettleSecondConfirmationClosesLease(t *testing.T) {
	l := impl.NewTradeOfferLease(tradePolicy())
	lease := openOffer(t, l, "alice", "bob", "iron", 5, 10, 60)
	if _, err := l.Settle(lease.LeaseID, "alice"); err != nil {
		t.Fatalf("first Settle: %v", err)
	}
	view, err := l.Settle(lease.LeaseID, "bob")
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if view.State != impl.LeaseConfirmed || view.ConfirmedBy != 2 || view.PendingConfirms != 0 {
		t.Fatalf("second Settle = %+v, want the lease confirmed", view)
	}
	if stored, ok := l.LeaseInfo(lease.LeaseID); !ok || stored.State != impl.LeaseConfirmed {
		t.Fatalf("LeaseInfo = %+v/%v, want the confirmed lease", stored, ok)
	}
	if pair, ok := l.PairInfo("alice", "bob"); !ok || pair.OpenOffers != 0 || pair.PendingConfirms != 0 {
		t.Fatalf("PairInfo = %+v/%v, want the pair freed", pair, ok)
	}
	if budget := l.Budget(); budget.Used != 2 || budget.Remaining != 998 {
		t.Fatalf("Budget = %+v, want two confirmations charged", budget)
	}
	openOffer(t, l, "alice", "bob", "gold", 2, 61, 111)
	if stats := l.Stats(); stats.Admitted != 2 || stats.Confirmed != 2 || stats.OpenOffers != 1 {
		t.Fatalf("Stats = %+v, want two admissions and two confirmations", stats)
	}
}

func TestSettleRejectsDuplicatePartyAndBudget(t *testing.T) {
	policy := tradePolicy()
	policy.ConfirmBudget = 1
	l := impl.NewTradeOfferLease(policy)
	lease := openOffer(t, l, "alice", "bob", "iron", 5, 10, 60)
	if _, err := l.Settle(lease.LeaseID, "alice"); err != nil {
		t.Fatalf("first Settle: %v", err)
	}
	if budget := l.Budget(); budget.Used != 1 || budget.Remaining != 0 {
		t.Fatalf("Budget = %+v, want the only confirmation charged", budget)
	}
	if _, err := l.Settle(lease.LeaseID, "bob"); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("confirmation over the shared budget = %v, want ErrBudgetExhausted", err)
	}
	if _, err := l.Settle(lease.LeaseID, "alice"); !errors.Is(err, impl.ErrDuplicateConfirm) {
		t.Fatalf("duplicate confirmation by one party = %v, want ErrDuplicateConfirm", err)
	}
	if _, err := l.Settle(lease.LeaseID, "carol"); !errors.Is(err, impl.ErrPartyInvalid) {
		t.Fatalf("confirmation by a stranger = %v, want ErrPartyInvalid", err)
	}
	if _, err := l.Settle("offer-ghost", "alice"); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("confirmation of an unknown lease = %v, want ErrLeaseMissing", err)
	}
	larger := policy
	larger.ConfirmBudget = 10
	if err := l.ApplyPolicy(larger); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if _, err := l.Settle(lease.LeaseID, "bob"); err != nil {
		t.Fatalf("confirmation after raising the budget: %v", err)
	}
	if _, err := l.Settle(lease.LeaseID, "alice"); !errors.Is(err, impl.ErrLeaseClosed) {
		t.Fatalf("confirmation of a closed lease = %v, want ErrLeaseClosed", err)
	}
	if stats := l.Stats(); stats.Confirmed != 2 || stats.Rejected != 5 {
		t.Fatalf("Stats = %+v, want two confirmations and five rejections", stats)
	}
}

func TestWithdrawReleasesPairBeforeConfirmation(t *testing.T) {
	l := impl.NewTradeOfferLease(tradePolicy())
	lease := openOffer(t, l, "alice", "bob", "iron", 5, 10, 60)
	withdrawn, err := l.Withdraw(lease.LeaseID, "alice", 15)
	if err != nil {
		t.Fatalf("Withdraw: %v", err)
	}
	if withdrawn.State != impl.LeaseWithdrawn || withdrawn.Generation != 1 {
		t.Fatalf("Withdraw = %+v, want a withdrawn first-generation lease", withdrawn)
	}
	if _, err := l.Withdraw(lease.LeaseID, "bob", 16); !errors.Is(err, impl.ErrLeaseClosed) {
		t.Fatalf("second withdrawal = %v, want ErrLeaseClosed", err)
	}
	if _, err := l.Withdraw(lease.LeaseID, "carol", 16); !errors.Is(err, impl.ErrPartyInvalid) {
		t.Fatalf("withdrawal by a stranger = %v, want ErrPartyInvalid", err)
	}
	if _, err := l.Withdraw("offer-ghost", "alice", 16); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("withdrawal of an unknown lease = %v, want ErrLeaseMissing", err)
	}
	if pair, ok := l.PairInfo("alice", "bob"); !ok || pair.OpenOffers != 0 {
		t.Fatalf("PairInfo = %+v/%v, want the pair freed", pair, ok)
	}
	openOffer(t, l, "alice", "bob", "gold", 3, 17, 77)
	if stats := l.Stats(); stats.Withdrawn != 1 || stats.Admitted != 2 {
		t.Fatalf("Stats = %+v, want one withdrawal and two admissions", stats)
	}
}

// Expiry and rotation scenarios: deadlines close open offers and a new
// generation drops every lease of the previous one.
func TestExpireClosesOpenLeasesAtDeadline(t *testing.T) {
	l := impl.NewTradeOfferLease(tradePolicy())
	short := openOffer(t, l, "alice", "bob", "iron", 5, 10, 30)
	long := openOffer(t, l, "carol", "dave", "gold", 2, 10, 80)
	sweep, err := l.Expire(30)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if sweep.Now != 30 || sweep.Leases != 2 || sweep.Expired != 1 || sweep.Pending != 1 || sweep.Generation != 1 {
		t.Fatalf("Expire = %+v, want one open lease expired and one kept", sweep)
	}
	if stored, ok := l.LeaseInfo(short.LeaseID); !ok || stored.State != impl.LeaseExpired {
		t.Fatalf("LeaseInfo = %+v/%v, want the expired lease", stored, ok)
	}
	if stored, ok := l.LeaseInfo(long.LeaseID); !ok || stored.State != impl.LeasePending {
		t.Fatalf("LeaseInfo = %+v/%v, want the live lease", stored, ok)
	}
	if pair, ok := l.PairInfo("alice", "bob"); !ok || pair.OpenOffers != 0 {
		t.Fatalf("PairInfo after expiry = %+v/%v, want the pair freed", pair, ok)
	}
	again, err := l.Expire(30)
	if err != nil {
		t.Fatalf("second Expire: %v", err)
	}
	if again.Expired != 0 || again.Pending != 1 {
		t.Fatalf("second Expire = %+v, want nothing more expired", again)
	}
	last, err := l.Expire(80)
	if err != nil {
		t.Fatalf("third Expire: %v", err)
	}
	if last.Expired != 1 || last.Pending != 0 {
		t.Fatalf("third Expire = %+v, want the remaining lease expired", last)
	}
	if stats := l.Stats(); stats.Expired != 2 {
		t.Fatalf("Stats = %+v, want two expired leases", stats)
	}
}

func TestRotateDropsPreviousGenerationLeases(t *testing.T) {
	l := impl.NewTradeOfferLease(tradePolicy())
	first := openOffer(t, l, "alice", "bob", "iron", 5, 10, 60)
	openOffer(t, l, "carol", "dave", "gold", 2, 10, 90)
	report, err := l.Rotate(2)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if report.Generation != 2 || report.Leases != 2 || report.Released != 2 || report.OpenOffers != 0 {
		t.Fatalf("Rotate = %+v, want generation two with both leases released", report)
	}
	if got := l.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if _, err := l.Rotate(2); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("Rotate to the current generation = %v, want ErrGenerationStale", err)
	}
	if _, err := l.Rotate(1); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("Rotate to an older generation = %v, want ErrGenerationStale", err)
	}
	if _, err := l.Settle(first.LeaseID, "alice"); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("confirmation of an old-generation lease = %v, want ErrGenerationStale", err)
	}
	if _, err := l.Renew(first.LeaseID, 20, 80); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("renewal of an old-generation lease = %v, want ErrGenerationStale", err)
	}
	fresh := openOffer(t, l, "alice", "bob", "iron", 4, 21, 81)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
	if stats := l.Stats(); stats.Rotated != 1 || stats.OpenOffers != 1 || stats.Admitted != 3 {
		t.Fatalf("Stats = %+v, want one rotation and one fresh offer", stats)
	}
}

func TestFreezeThawStopsNewOffersOnly(t *testing.T) {
	l := impl.NewTradeOfferLease(tradePolicy())
	lease := openOffer(t, l, "alice", "bob", "iron", 5, 10, 100)
	frozen, err := l.FreezeState("alice", "audit")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "audit" {
		t.Fatalf("FreezeState = %+v, want alice frozen for an audit", frozen)
	}
	renewed, err := l.Renew(lease.LeaseID, 20, 120)
	if err != nil {
		t.Fatalf("Renew of an existing lease on a frozen trader: %v", err)
	}
	if renewed.Round != 2 {
		t.Fatalf("Renew = %+v, want round two", renewed)
	}
	if _, err := l.Settle(lease.LeaseID, "alice"); err != nil {
		t.Fatalf("confirmation of an existing lease on a frozen trader: %v", err)
	}
	if _, err := l.Settle(lease.LeaseID, "bob"); err != nil {
		t.Fatalf("second confirmation of an existing lease: %v", err)
	}
	if _, err := l.Admit("alice", "carol", "gold", 1, 21, 81); !errors.Is(err, impl.ErrTraderFrozen) {
		t.Fatalf("new offer from a frozen trader = %v, want ErrTraderFrozen", err)
	}
	if _, err := l.Admit("carol", "alice", "gold", 1, 21, 81); !errors.Is(err, impl.ErrTraderFrozen) {
		t.Fatalf("new offer to a frozen trader = %v, want ErrTraderFrozen", err)
	}
	thawed, err := l.ThawState("alice", "cleared")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen {
		t.Fatalf("ThawState = %+v, want an unfrozen trader", thawed)
	}
	openOffer(t, l, "alice", "carol", "gold", 1, 22, 82)
	if _, err := l.ThawState("alice", "cleared"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := l.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Renewed != 1 || stats.Confirmed != 2 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw, one renewal and two confirmations", stats)
	}
}

// Recovery and concurrency scenarios: a snapshot resumes on another instance,
// malformed payloads are rejected atomically and different leases confirm
// independently.
func TestSnapshotRestoreKeepsLeasesAndConfirmations(t *testing.T) {
	policy := tradePolicy()
	policy.MaxPerPair = 2
	src := impl.NewTradeOfferLease(policy)
	first := openOffer(t, src, "alice", "bob", "iron", 5, 10, 60)
	second := openOffer(t, src, "carol", "dave", "gold", 2, 10, 90)
	if _, err := src.Settle(first.LeaseID, "alice"); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	payload, err := src.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(payload) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewTradeOfferLease(impl.TradePolicy{})
	if err := target.Restore(payload); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if got := target.Policy(); got != src.Policy() {
		t.Fatalf("Policy after restore = %+v, want %+v", got, src.Policy())
	}
	if got := target.Generation(); got != 1 {
		t.Fatalf("Generation after restore = %d, want 1", got)
	}
	if stored, ok := target.LeaseInfo(first.LeaseID); !ok || stored.State != impl.LeasePending {
		t.Fatalf("LeaseInfo after restore = %+v/%v, want the pending lease", stored, ok)
	}
	if confirms, err := target.Confirms(first.LeaseID); err != nil || confirms.ConfirmedBy != 1 || confirms.PendingConfirms != 1 {
		t.Fatalf("Confirms after restore = %+v/%v, want one confirmation", confirms, err)
	}
	if pair, ok := target.PairInfo("alice", "bob"); !ok || pair.OpenOffers != 1 || pair.PendingConfirms != 1 {
		t.Fatalf("PairInfo after restore = %+v/%v, want the open pair", pair, ok)
	}
	if stored, ok := target.LeaseInfo(second.LeaseID); !ok || stored.State != impl.LeasePending {
		t.Fatalf("LeaseInfo after restore = %+v/%v, want the second pending lease", stored, ok)
	}
	if budget := target.Budget(); budget.Used != 1 || budget.Remaining != 999 || budget.Limit != 1000 {
		t.Fatalf("Budget after restore = %+v, want one confirmation charged", budget)
	}
	if _, err := target.Settle(first.LeaseID, "bob"); err != nil {
		t.Fatalf("second confirmation after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 2 || budget.Remaining != 998 {
		t.Fatalf("Budget after restored confirmation = %+v, want two charged", budget)
	}
	for i, bad := range [][]byte{nil, {}, []byte("not-a-trade-lease"), []byte("{")} {
		if err := target.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		stored, ok := target.LeaseInfo(second.LeaseID)
		if !ok || stored.State != impl.LeasePending {
			t.Fatalf("LeaseInfo after payload %d = %+v/%v, want the untouched lease", i, stored, ok)
		}
	}
	if stats := target.Stats(); stats.Traders != 4 || stats.Leases != 2 || stats.Confirmed != 2 {
		t.Fatalf("Stats after restore = %+v, want four traders and two confirmations", stats)
	}
}

func TestConcurrentDistinctLeasesConfirmIndependently(t *testing.T) {
	policy := tradePolicy()
	policy.MaxTraders = 16
	policy.MaxLeases = 8
	policy.ConfirmBudget = 100
	l := impl.NewTradeOfferLease(policy)
	leases := make([]impl.OfferLease, 0, 8)
	for i := 0; i < 8; i++ {
		leases = append(leases, openOffer(t, l, fmt.Sprintf("seller-%02d", i), fmt.Sprintf("buyer-%02d", i), "iron", 1, 10, 60))
	}
	var wg sync.WaitGroup
	errs := make([]error, 0, len(leases)*2)
	parties := make([]string, 0, len(leases)*2)
	for _, lease := range leases {
		for _, party := range []string{lease.FromID, lease.ToID} {
			wg.Add(1)
			errs = append(errs, nil)
			parties = append(parties, party)
			index := len(errs) - 1
			go func(leaseID, partyID string) {
				defer wg.Done()
				_, errs[index] = l.Settle(leaseID, partyID)
			}(lease.LeaseID, party)
		}
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("party %s: Settle: %v", parties[i], err)
		}
	}
	for _, lease := range leases {
		stored, ok := l.LeaseInfo(lease.LeaseID)
		if !ok || stored.State != impl.LeaseConfirmed {
			t.Fatalf("LeaseInfo(%q) = %+v/%v, want the confirmed lease", lease.LeaseID, stored, ok)
		}
	}
	if budget := l.Budget(); budget.Used != 16 || budget.Remaining != 84 {
		t.Fatalf("Budget = %+v, want sixteen confirmations charged", budget)
	}
	if stats := l.Stats(); stats.Confirmed != 16 || stats.OpenOffers != 0 {
		t.Fatalf("Stats = %+v, want sixteen confirmations and no open lease", stats)
	}
}

// Wide scale: confirmation and renewal must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideTradeLeaseMeetsCompareBudget(t *testing.T) {
	const maxCompare = 40
	for _, total := range []int{30000, 60000} {
		policy := impl.TradePolicy{
			MaxTraders:    total * 2,
			MaxLeases:     total,
			MaxPerPair:    1,
			LeaseTTL:      1 << 30,
			MaxQuantity:   10,
			ConfirmBudget: total * 2,
			CompareBudget: maxCompare,
		}
		l := impl.NewTradeOfferLease(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		leaseIDs := make([]string, 0, total)
		for i := 0; i < total; i++ {
			lease := openOffer(t, l, fmt.Sprintf("seller-%07d", i), fmt.Sprintf("buyer-%07d", i), "iron", 1, 1, 1<<20)
			leaseIDs = append(leaseIDs, lease.LeaseID)
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 64<<20 {
			t.Fatalf("%d leases use %d bytes, want at most 64 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			start := time.Now()
			view, err := l.Settle(leaseIDs[i%total], "seller")
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d leases: Settle(%q): %v", total, leaseIDs[i%total], err)
			}
			if view.Compared < 1 || view.Compared > maxCompare {
				t.Fatalf("%d leases: Settle compared %d records, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 200*time.Microsecond {
			t.Fatalf("%d leases p99 confirmation = %v, want at most 200us", total, p99)
		}
		if stats := l.Stats(); stats.Leases != total || stats.Admitted != int64(total) || stats.OpenOffers != total {
			t.Fatalf("%d leases: Stats = %+v, want every lease open", total, stats)
		}
		if count := l.CompareCount(); count <= 0 {
			t.Fatalf("%d leases: CompareCount() = %d, want a positive count", total, count)
		}
	}
}
