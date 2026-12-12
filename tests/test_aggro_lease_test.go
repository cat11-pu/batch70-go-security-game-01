package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-game-aggro-lease"
)

func aggroPolicy() impl.LeasePolicy {
	return impl.LeasePolicy{
		MaxMobs:          8,
		MaxTicketsPerMob: 12,
		LeaseTTL:         60,
		MaxHate:          2000,
		MaxCompare:       160,
	}
}

func admitMob(t *testing.T, w *impl.AggroLease, mobID, targetID string, hate, at int64) impl.MobView {
	t.Helper()
	view, err := w.Admit(mobID, targetID, hate, at)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d): %v", mobID, targetID, hate, at, err)
	}
	return view
}

func issueHate(t *testing.T, w *impl.AggroLease, mobID, ticketID string, hate, at int64) impl.TicketView {
	t.Helper()
	view, err := w.IssueTicket(mobID, ticketID, hate, at)
	if err != nil {
		t.Fatalf("IssueTicket(%q,%q,%d,%d): %v", mobID, ticketID, hate, at, err)
	}
	return view
}

// Admission scenarios: one target per mob, duplicate rejection and the mob
// ceiling.
func TestAdmitGrantsLeaseToSingleTarget(t *testing.T) {
	w := impl.NewAggroLease(aggroPolicy())
	mob := admitMob(t, w, "mob-a", "tank-1", 120, 1000)
	if mob.MobID != "mob-a" || mob.TargetID != "tank-1" || mob.State != impl.MobActive || mob.Generation != 1 {
		t.Fatalf("Admit = %+v, want an active first lease at generation one", mob)
	}
	if mob.ExpiresAt != 1060 || mob.Remaining != 120 || mob.Tickets != 0 || mob.Renewals != 0 || mob.SettledHate != 0 {
		t.Fatalf("Admit = %+v, want the policy TTL and the initial hate", mob)
	}
	if budget := w.Budget(); budget.Capacity != 2000 || budget.Used != 120 || budget.Remaining != 1880 || budget.Tickets != 0 {
		t.Fatalf("Budget = %+v, want the initial hate charged", budget)
	}
	usage, err := w.Usage("mob-a")
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	if usage.TargetID != "tank-1" || usage.Hate != 120 || usage.Remaining != 120 || usage.State != impl.MobActive {
		t.Fatalf("Usage = %+v, want the whole lease held by the mob", usage)
	}
	if mobs := w.Mobs(); len(mobs) != 1 || mobs[0] != "mob-a" {
		t.Fatalf("Mobs = %+v, want the one admitted mob", mobs)
	}
	if stats := w.Stats(); stats.Mobs != 1 || stats.Active != 1 || stats.Renewals != 0 {
		t.Fatalf("Stats = %+v, want one active lease", stats)
	}
}

func TestAdmitRejectsDuplicateMobAndOverCap(t *testing.T) {
	policy := aggroPolicy()
	policy.MaxMobs = 2
	w := impl.NewAggroLease(policy)
	admitMob(t, w, "mob-a", "tank-1", 10, 1000)
	admitMob(t, w, "mob-b", "tank-2", 10, 1000)
	if _, err := w.Admit("mob-a", "dps-1", 10, 1000); !errors.Is(err, impl.ErrMobExists) {
		t.Fatalf("second lease for one mob = %v, want ErrMobExists", err)
	}
	if _, err := w.Admit("mob-c", "tank-1", 10, 1000); !errors.Is(err, impl.ErrMobCap) {
		t.Fatalf("third mob lease = %v, want ErrMobCap", err)
	}
	if _, err := w.Admit("mob-c", "tank-1", 0, 1000); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero hate = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("mob-c", "", 10, 1000); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty target = %v, want ErrInvalidArgument", err)
	}
	if mob, ok := w.Mob("mob-a"); !ok || mob.TargetID != "tank-1" {
		t.Fatalf("Mob(mob-a) = %+v/%v, want the original target", mob, ok)
	}
	if stats := w.Stats(); stats.Rejects != 4 || stats.Mobs != 2 {
		t.Fatalf("Stats = %+v, want four rejections and two leases", stats)
	}
}

// Renewal scenarios: hit renewal on the same target and rejection for a
// foreign target or a frozen lease.
func TestRenewExtendsLeaseAndChargesHate(t *testing.T) {
	w := impl.NewAggroLease(aggroPolicy())
	admitMob(t, w, "mob-a", "tank-1", 120, 1000)
	renewed, err := w.Renew("mob-a", "tank-1", 40, 1010)
	if err != nil {
		t.Fatalf("Renew: %v", err)
	}
	if renewed.TargetID != "tank-1" || renewed.ExpiresAt != 1070 || renewed.Remaining != 160 || renewed.Renewals != 1 {
		t.Fatalf("Renew = %+v, want the lease extended by one TTL and forty hate", renewed)
	}
	if budget := w.Budget(); budget.Used != 160 || budget.Remaining != 1840 {
		t.Fatalf("Budget = %+v, want the renewal charged", budget)
	}
	usage, err := w.Usage("mob-a")
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	if usage.Hate != 160 || usage.Remaining != 160 {
		t.Fatalf("Usage = %+v, want the renewed hate", usage)
	}
	if _, err := w.Renew("mob-a", "tank-1", 0, 1010); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero-hate renewal = %v, want ErrInvalidArgument", err)
	}
	if stats := w.Stats(); stats.Renewals != 1 || stats.Rejects != 1 {
		t.Fatalf("Stats = %+v, want one renewal and one rejection", stats)
	}
}

func TestRenewRejectsForeignTargetAndFrozenMob(t *testing.T) {
	w := impl.NewAggroLease(aggroPolicy())
	admitMob(t, w, "mob-a", "tank-1", 120, 1000)
	if _, err := w.Renew("mob-a", "dps-2", 40, 1010); !errors.Is(err, impl.ErrTargetMismatch) {
		t.Fatalf("renewal by a foreign target = %v, want ErrTargetMismatch", err)
	}
	if _, err := w.Transfer("mob-a", "dps-2", 1010); err != nil {
		t.Fatalf("Transfer: %v", err)
	}
	if _, err := w.Renew("mob-a", "tank-1", 40, 1020); !errors.Is(err, impl.ErrTargetMismatch) {
		t.Fatalf("renewal after the target moved = %v, want ErrTargetMismatch", err)
	}
	if _, err := w.FreezeState("mob-a"); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if _, err := w.Renew("mob-a", "dps-2", 40, 1030); !errors.Is(err, impl.ErrMobFrozen) {
		t.Fatalf("renewal on a frozen lease = %v, want ErrMobFrozen", err)
	}
	if _, err := w.Transfer("mob-a", "tank-1", 1030); !errors.Is(err, impl.ErrMobFrozen) {
		t.Fatalf("transfer of a frozen lease = %v, want ErrMobFrozen", err)
	}
	if budget := w.Budget(); budget.Used != 120 {
		t.Fatalf("Budget = %+v, want only the initial hate after rejected renewals", budget)
	}
}

// Ticket scenarios: issuing a hate ticket against the current target, and
// returning it on void.
func TestIssueTicketAndVoidTicketReturnHate(t *testing.T) {
	w := impl.NewAggroLease(aggroPolicy())
	admitMob(t, w, "mob-a", "tank-1", 120, 1000)
	ticket := issueHate(t, w, "mob-a", "hit-01", 35, 1010)
	if ticket.MobID != "mob-a" || ticket.TargetID != "tank-1" || ticket.Hate != 35 || ticket.State != impl.TicketIssued || ticket.Generation != 1 || ticket.SettledAt != 0 {
		t.Fatalf("IssueTicket = %+v, want a live ticket on the current target", ticket)
	}
	if tickets := w.Tickets("mob-a"); len(tickets) != 1 || tickets[0] != "hit-01" {
		t.Fatalf("Tickets = %+v, want the issued ticket", tickets)
	}
	if mob, ok := w.Mob("mob-a"); !ok || mob.Remaining != 155 || mob.Tickets != 1 {
		t.Fatalf("Mob = %+v/%v, want the ticket hate held by the lease", mob, ok)
	}
	if budget := w.Budget(); budget.Used != 155 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the ticket hate charged", budget)
	}
	voided, err := w.VoidTicket("hit-01", 1020)
	if err != nil {
		t.Fatalf("VoidTicket: %v", err)
	}
	if voided.State != impl.TicketVoided || voided.SettledAt != 1020 {
		t.Fatalf("VoidTicket = %+v, want a voided ticket", voided)
	}
	if mob, ok := w.Mob("mob-a"); !ok || mob.Remaining != 120 || mob.Tickets != 0 {
		t.Fatalf("Mob after void = %+v/%v, want the ticket hate returned", mob, ok)
	}
	if _, err := w.VoidTicket("hit-01", 1020); !errors.Is(err, impl.ErrTicketVoided) {
		t.Fatalf("second void = %v, want ErrTicketVoided", err)
	}
	if _, err := w.VoidTicket("ghost", 1020); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("void of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if _, err := w.IssueTicket("mob-a", "hit-01", 10, 1020); !errors.Is(err, impl.ErrTicketExists) {
		t.Fatalf("reissue of a ticket identifier = %v, want ErrTicketExists", err)
	}
	if stats := w.Stats(); stats.Issued != 1 || stats.Voided != 1 || stats.Tickets != 0 {
		t.Fatalf("Stats = %+v, want one issued and one voided ticket", stats)
	}
}

// Settlement scenarios: releasing the whole lease and clearing the target.
func TestSettleReleasesHateAndClearsTarget(t *testing.T) {
	w := impl.NewAggroLease(aggroPolicy())
	admitMob(t, w, "mob-a", "tank-1", 120, 1000)
	issueHate(t, w, "mob-a", "hit-01", 30, 1010)
	settled, err := w.Settle("mob-a", 1100)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if settled.MobID != "mob-a" || settled.TargetID != "tank-1" || settled.Hate != 150 || !settled.Released || settled.Remaining != 0 || settled.At != 1100 {
		t.Fatalf("Settle = %+v, want the whole lease released", settled)
	}
	if mob, ok := w.Mob("mob-a"); !ok || mob.State != impl.MobExpired || mob.TargetID != "" || mob.Remaining != 0 || mob.SettledHate != 150 {
		t.Fatalf("Mob = %+v/%v, want the target cleared after settlement", mob, ok)
	}
	if budget := w.Budget(); budget.Used != 0 || budget.Remaining != 2000 || budget.Tickets != 0 {
		t.Fatalf("Budget = %+v, want the hate returned", budget)
	}
	if record, ok := w.Settlement("mob-a"); !ok || record.Hate != 150 {
		t.Fatalf("Settlement = %+v/%v, want the recorded settlement", record, ok)
	}
	if records := w.Settlements(); len(records) != 1 || records[0] != "mob-a" {
		t.Fatalf("Settlements = %+v, want one recorded settlement", records)
	}
	if ticket, ok := w.Ticket("hit-01"); !ok || ticket.State != impl.TicketSettled {
		t.Fatalf("Ticket = %+v/%v, want the ticket settled with the lease", ticket, ok)
	}
	if _, err := w.Settle("mob-a", 1110); !errors.Is(err, impl.ErrMobExpired) {
		t.Fatalf("second settlement = %v, want ErrMobExpired", err)
	}
	if stats := w.Stats(); stats.Settled != 1 || stats.SettledHate != 150 {
		t.Fatalf("Stats = %+v, want one settlement with one hundred fifty hate", stats)
	}
}

func TestSettleRejectsUnknownMob(t *testing.T) {
	w := impl.NewAggroLease(aggroPolicy())
	if _, err := w.Settle("ghost", 1100); !errors.Is(err, impl.ErrMobMissing) {
		t.Fatalf("settlement of an unknown mob = %v, want ErrMobMissing", err)
	}
	if _, err := w.Settle("", 1100); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("settlement of an empty mob id = %v, want ErrInvalidArgument", err)
	}
	admitMob(t, w, "mob-a", "tank-1", 120, 1000)
	if _, err := w.Settle("mob-a", 1000); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("settlement before the expiry = %v, want ErrInvalidArgument", err)
	}
	if mob, ok := w.Mob("mob-a"); !ok || mob.State != impl.MobActive || mob.Remaining != 120 {
		t.Fatalf("Mob = %+v/%v, want the lease still active", mob, ok)
	}
	if budget := w.Budget(); budget.Used != 120 {
		t.Fatalf("Budget = %+v, want nothing released by rejected settlement", budget)
	}
}

func TestTransferMovesLeaseOnce(t *testing.T) {
	w := impl.NewAggroLease(aggroPolicy())
	admitMob(t, w, "mob-a", "tank-1", 120, 1000)
	moved, err := w.Transfer("mob-a", "dps-2", 1010)
	if err != nil {
		t.Fatalf("Transfer: %v", err)
	}
	if moved.TargetID != "dps-2" || moved.Generation != 1 || moved.Remaining != 120 || moved.ExpiresAt != 1060 {
		t.Fatalf("Transfer = %+v, want the same lease on a new target", moved)
	}
	if ticket, ok := w.Ticket("hit-01"); ok {
		t.Fatalf("Ticket = %+v/%v, want no ticket issued by the transfer", ticket, ok)
	}
	if _, err := w.IssueTicket("mob-a", "hit-01", 25, 1020); err != nil {
		t.Fatalf("IssueTicket after transfer: %v", err)
	}
	back, err := w.Transfer("mob-a", "tank-1", 1030)
	if err != nil {
		t.Fatalf("second Transfer: %v", err)
	}
	if back.TargetID != "tank-1" || back.Remaining != 145 {
		t.Fatalf("second Transfer = %+v, want the original target with the hate kept", back)
	}
	if budget := w.Budget(); budget.Used != 145 {
		t.Fatalf("Budget = %+v, want the transfer to leave the budget untouched", budget)
	}
	if _, err := w.Transfer("mob-a", "", 1040); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("transfer to an empty target = %v, want ErrInvalidArgument", err)
	}
}

// Expiry scenarios: reclaiming leases at TTL while frozen mobs keep theirs.
func TestExpireReclaimsLeasesAtTTL(t *testing.T) {
	w := impl.NewAggroLease(aggroPolicy())
	admitMob(t, w, "short", "tank-1", 25, 1000)
	admitMob(t, w, "long", "tank-2", 45, 1020)
	reclaimed, err := w.Expire(1060)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if len(reclaimed) != 1 || reclaimed[0] != "short" {
		t.Fatalf("Expire = %+v, want only the short lease reclaimed", reclaimed)
	}
	if _, ok := w.Mob("short"); ok {
		t.Fatal("Mob still reports the expired lease")
	}
	if mob, ok := w.Mob("long"); !ok || mob.TargetID != "tank-2" {
		t.Fatalf("Mob(long) = %+v/%v, want the lease inside its TTL", mob, ok)
	}
	if budget := w.Budget(); budget.Used != 45 || budget.Remaining != 1955 {
		t.Fatalf("Budget = %+v, want the expired hate released", budget)
	}
	if stats := w.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired lease", stats)
	}
}

func TestExpireLeavesFrozenMob(t *testing.T) {
	w := impl.NewAggroLease(aggroPolicy())
	admitMob(t, w, "mob-a", "tank-1", 25, 1000)
	if _, err := w.FreezeState("mob-a"); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	reclaimed, err := w.Expire(1200)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if len(reclaimed) != 0 {
		t.Fatalf("Expire on a frozen lease = %+v, want nothing reclaimed", reclaimed)
	}
	if mob, ok := w.Mob("mob-a"); !ok || mob.State != impl.MobFrozen {
		t.Fatalf("Mob = %+v/%v, want the frozen lease kept", mob, ok)
	}
	if _, err := w.ThawState("mob-a"); err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	reclaimed, err = w.Expire(1200)
	if err != nil {
		t.Fatalf("Expire after thaw: %v", err)
	}
	if len(reclaimed) != 1 || reclaimed[0] != "mob-a" {
		t.Fatalf("Expire after thaw = %+v, want the lease reclaimed", reclaimed)
	}
	if stats := w.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and one expiry", stats)
	}
}

// Recovery scenarios: freezing locks the target, and a snapshot resumes on
// another instance.
func TestFreezeThawLocksCurrentTarget(t *testing.T) {
	w := impl.NewAggroLease(aggroPolicy())
	admitMob(t, w, "mob-a", "tank-1", 120, 1000)
	frozen, err := w.FreezeState("mob-a")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if frozen.State != impl.MobFrozen || frozen.TargetID != "tank-1" || frozen.ExpiresAt != 1060 || frozen.Remaining != 120 {
		t.Fatalf("FreezeState = %+v, want the current target locked", frozen)
	}
	if _, err := w.Admit("mob-a", "tank-2", 10, 1010); !errors.Is(err, impl.ErrMobExists) {
		t.Fatalf("admission on a frozen mob = %v, want ErrMobExists", err)
	}
	if _, err := w.FreezeState("mob-a"); !errors.Is(err, impl.ErrMobFrozen) {
		t.Fatalf("second freeze = %v, want ErrMobFrozen", err)
	}
	thawed, err := w.ThawState("mob-a")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.State != impl.MobActive || thawed.TargetID != "tank-1" || thawed.ExpiresAt != 1060 {
		t.Fatalf("ThawState = %+v, want the same target restored", thawed)
	}
	if _, err := w.ThawState("mob-a"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := w.Stats(); stats.Frozen != 1 || stats.Thawed != 1 {
		t.Fatalf("Stats = %+v, want one freeze and one thaw", stats)
	}
}

func TestRotateAdvancesGenerationAndDropsLeases(t *testing.T) {
	w := impl.NewAggroLease(aggroPolicy())
	admitMob(t, w, "mob-a", "tank-1", 120, 1000)
	issueHate(t, w, "mob-a", "hit-01", 30, 1010)
	if err := w.Rotate(2); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if w.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", w.Generation())
	}
	if _, ok := w.Mob("mob-a"); ok {
		t.Fatal("Mob still reports a lease of the old generation")
	}
	if _, ok := w.Ticket("hit-01"); ok {
		t.Fatal("Ticket still reports a ticket of the old generation")
	}
	if record, ok := w.Settlement("mob-a"); ok {
		t.Fatalf("Settlement = %+v/%v, want no settlement across the rotation", record, ok)
	}
	fresh := admitMob(t, w, "mob-a", "dps-2", 55, 1100)
	if fresh.Generation != 2 || fresh.TargetID != "dps-2" || fresh.ExpiresAt != 1160 {
		t.Fatalf("Admit after rotation = %+v, want a fresh lease at generation two", fresh)
	}
	if budget := w.Budget(); budget.Generation != 2 || budget.Used != 55 || budget.Remaining != 1945 {
		t.Fatalf("Budget = %+v, want a clean generation two budget", budget)
	}
	replacement := aggroPolicy()
	replacement.MaxMobs = 4
	replacement.LeaseTTL = 30
	if err := w.ApplyPolicy(replacement); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if current := w.Policy(); current.MaxMobs != 4 || current.LeaseTTL != 30 || current.MaxHate != 2000 {
		t.Fatalf("Policy = %+v, want the replacement bounds", current)
	}
}

func TestSnapshotRestoreKeepsLeasesAndBudget(t *testing.T) {
	w := impl.NewAggroLease(aggroPolicy())
	admitMob(t, w, "mob-a", "tank-1", 120, 1000)
	issueHate(t, w, "mob-a", "hit-01", 30, 1010)
	admitMob(t, w, "mob-b", "tank-2", 45, 1020)
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewAggroLease(impl.LeasePolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 {
		t.Fatalf("Generation() = %d, want 1", target.Generation())
	}
	if budget := target.Budget(); budget.Used != 195 || budget.Remaining != 1805 || budget.Tickets != 1 {
		t.Fatalf("Budget after restore = %+v, want both leases and the ticket", budget)
	}
	mob, ok := target.Mob("mob-a")
	if !ok || mob.TargetID != "tank-1" || mob.Remaining != 150 || mob.Tickets != 1 || mob.ExpiresAt != 1060 {
		t.Fatalf("Mob after restore = %+v/%v, want the renewed lease state", mob, ok)
	}
	if ticket, ok := target.Ticket("hit-01"); !ok || ticket.State != impl.TicketIssued || ticket.Hate != 30 {
		t.Fatalf("Ticket after restore = %+v/%v, want the live ticket", ticket, ok)
	}
	if usage, err := target.Usage("mob-a"); err != nil {
		t.Fatalf("Usage after restore: %v", err)
	} else if usage.Hate != 150 || usage.Tickets != 1 {
		t.Fatalf("Usage after restore = %+v, want the restored usage", usage)
	}
	settled, err := target.Settle("mob-a", 1200)
	if err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if settled.Hate != 150 {
		t.Fatalf("Settle after restore = %+v, want the restored hate released", settled)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-an-aggro-lease"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if mob, ok := target.Mob("mob-b"); !ok || mob.Remaining != 45 {
			t.Fatalf("Mob after rejected payload %d = %+v/%v, want the previous lease", i, mob, ok)
		}
	}
}

// Concurrency scenarios use different mobs; the same mob is exercised only by
// sequential settlement tests.
func TestConcurrentDistinctMobsSettleIndependently(t *testing.T) {
	w := impl.NewAggroLease(aggroPolicy())
	const mobs = 8
	var wg sync.WaitGroup
	admitErrs := make([]error, mobs)
	for i := 0; i < mobs; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, admitErrs[n] = w.Admit(fmt.Sprintf("mob-%02d", n), fmt.Sprintf("target-%02d", n), 10, 1000)
		}(i)
	}
	wg.Wait()
	for i, err := range admitErrs {
		if err != nil {
			t.Fatalf("mob %d: Admit: %v", i, err)
		}
	}
	settleErrs := make([]error, mobs)
	for i := 0; i < mobs; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, settleErrs[n] = w.Settle(fmt.Sprintf("mob-%02d", n), 1200)
		}(i)
	}
	wg.Wait()
	for i, err := range settleErrs {
		if err != nil {
			t.Fatalf("mob %d: Settle: %v", i, err)
		}
	}
	if budget := w.Budget(); budget.Used != 0 || budget.Remaining != 2000 {
		t.Fatalf("Budget = %+v, want every lease released", budget)
	}
	if stats := w.Stats(); stats.Settled != mobs || stats.SettledHate != 80 {
		t.Fatalf("Stats = %+v, want eight settlements with eighty hate", stats)
	}
	if records := w.Settlements(); len(records) != mobs {
		t.Fatalf("Settlements = %+v, want one record per mob", records)
	}
}

// Wide scale: hit renewal must stay inside the p99, memory and comparison
// budgets at both target sizes.
func TestWideAggroLeasesMeetP99(t *testing.T) {
	const maxCompare = 160
	const mobs = 64
	for _, total := range []int{40000, 80000} {
		perMob := total / mobs
		policy := impl.LeasePolicy{
			MaxMobs:          mobs,
			MaxTicketsPerMob: perMob + 10,
			LeaseTTL:         1 << 30,
			MaxHate:          int64(total) * 4,
			MaxCompare:       maxCompare,
		}
		w := impl.NewAggroLease(policy)
		for i := 0; i < mobs; i++ {
			if _, err := w.Admit(fmt.Sprintf("mob-%02d", i), fmt.Sprintf("target-%02d", i), 1, 1000); err != nil {
				t.Fatalf("%d tickets: Admit(%d): %v", total, i, err)
			}
		}

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			mobID := fmt.Sprintf("mob-%02d", i%mobs)
			ticketID := fmt.Sprintf("hit-%06d", i)
			if _, err := w.IssueTicket(mobID, ticketID, 2, 1010); err != nil {
				t.Fatalf("%d tickets: IssueTicket(%q,%q): %v", total, mobID, ticketID, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 64<<20 {
			t.Fatalf("%d tickets use %d bytes, want at most 64 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			mobID := fmt.Sprintf("mob-%02d", i%mobs)
			targetID := fmt.Sprintf("target-%02d", i%mobs)
			start := time.Now()
			view, err := w.Renew(mobID, targetID, 1, int64(2000+i))
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d tickets: Renew(%q,%q): %v", total, mobID, targetID, err)
			}
			if view.Renewals < 1 || view.TargetID != targetID {
				t.Fatalf("%d tickets: Renew = %+v, want a renewal on the same target", total, view)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 400*time.Microsecond {
			t.Fatalf("%d tickets p99 renew = %v, want at most 400us", total, p99)
		}
		if stats := w.Stats(); stats.Tickets != total || stats.Renewals != probes {
			t.Fatalf("%d tickets: Stats = %+v, want every ticket and renewal counted", total, stats)
		}
	}
}
