package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-game-vehicle-control-lease"
)

func controlPolicy() impl.ControlPolicy {
	return impl.ControlPolicy{
		MaxVehicles:   8,
		MaxLeases:     16,
		LeaseTTL:      20,
		MaxInputs:     8,
		CompareBudget: 16,
	}
}

func claimControl(t *testing.T, w *impl.VehicleControlLease, vehicle, driver string, at int64) impl.ControlLease {
	t.Helper()
	lease, err := w.Claim(vehicle, driver, at)
	if err != nil {
		t.Fatalf("Claim(%q,%q,%d): %v", vehicle, driver, at, err)
	}
	return lease
}

func renewControl(t *testing.T, w *impl.VehicleControlLease, leaseID string, input, at int64) impl.ControlReceipt {
	t.Helper()
	receipt, err := w.Renew(leaseID, input, at)
	if err != nil {
		t.Fatalf("Renew(%q,%d,%d): %v", leaseID, input, at, err)
	}
	return receipt
}

func settleControl(t *testing.T, w *impl.VehicleControlLease, leaseID string, at int64) impl.ControlReceipt {
	t.Helper()
	receipt, err := w.Settle(leaseID, at)
	if err != nil {
		t.Fatalf("Settle(%q,%d): %v", leaseID, at, err)
	}
	return receipt
}

func TestApplyPolicyAdoptsControlBounds(t *testing.T) {
	w := impl.NewVehicleControlLease(controlPolicy())
	want := impl.ControlPolicy{
		MaxVehicles:   12,
		MaxLeases:     40,
		LeaseTTL:      30,
		MaxInputs:     6,
		CompareBudget: 12,
	}
	if err := w.ApplyPolicy(want); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := w.Policy(); got != want {
		t.Fatalf("Policy() = %+v, want %+v", got, want)
	}
	noVehicles := want
	noVehicles.MaxVehicles = 0
	if err := w.ApplyPolicy(noVehicles); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyPolicy with zero vehicles = %v, want ErrInvalidArgument", err)
	}
	noLeases := want
	noLeases.MaxLeases = 0
	if err := w.ApplyPolicy(noLeases); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyPolicy with zero leases = %v, want ErrInvalidArgument", err)
	}
	noTTL := want
	noTTL.LeaseTTL = -1
	if err := w.ApplyPolicy(noTTL); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyPolicy with a negative lease ttl = %v, want ErrInvalidArgument", err)
	}
	noInputs := want
	noInputs.MaxInputs = 0
	if err := w.ApplyPolicy(noInputs); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyPolicy with zero inputs = %v, want ErrInvalidArgument", err)
	}
	noCompare := want
	noCompare.CompareBudget = 0
	if err := w.ApplyPolicy(noCompare); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyPolicy with a zero compare budget = %v, want ErrInvalidArgument", err)
	}
	if got := w.Policy(); got != want {
		t.Fatalf("Policy() after rejected replacements = %+v, want %+v", got, want)
	}
	if list := w.ListSeats(); len(list) != 0 {
		t.Fatalf("ListSeats() = %+v, want none", list)
	}
	if got := w.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
}

func TestClaimIssuesControlLease(t *testing.T) {
	w := impl.NewVehicleControlLease(controlPolicy())
	lease := claimControl(t, w, "kart-01", "pilot", 0)
	want := impl.ControlLease{
		LeaseID:    "kart-01/pilot#1",
		VehicleID:  "kart-01",
		DriverID:   "pilot",
		Seq:        1,
		Generation: 1,
	}
	if lease != want {
		t.Fatalf("Claim = %+v, want %+v", lease, want)
	}
	seat, ok := w.SeatInfo("kart-01")
	if !ok || seat.DriverID != "pilot" || seat.LeaseID != "kart-01/pilot#1" || seat.Inputs != 0 || seat.ExpiresAt != 0 || seat.Generation != 1 {
		t.Fatalf("SeatInfo = %+v/%v, want the pilot holding the kart seat", seat, ok)
	}
	if seat.Frozen || seat.Handovers != 0 {
		t.Fatalf("SeatInfo = %+v, want an unfrozen seat without handovers", seat)
	}
	if stored, ok := w.LeaseInfo("kart-01/pilot#1"); !ok || stored != want {
		t.Fatalf("LeaseInfo = %+v/%v, want the claimed lease", stored, ok)
	}
	if list := w.ListSeats(); len(list) != 1 || list[0].VehicleID != "kart-01" {
		t.Fatalf("ListSeats() = %+v, want the kart-01 seat", list)
	}
}

func TestClaimRejectsSecondDriver(t *testing.T) {
	w := impl.NewVehicleControlLease(controlPolicy())
	claimControl(t, w, "kart-01", "pilot", 0)
	if _, err := w.Claim("kart-01", "rival", 1); !errors.Is(err, impl.ErrSeatBusy) {
		t.Fatalf("second driver on one vehicle = %v, want ErrSeatBusy", err)
	}
	if _, err := w.Claim("kart-01", "", 1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty driver = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Claim("", "pilot", 1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty vehicle = %v, want ErrInvalidArgument", err)
	}
	settleControl(t, w, "kart-01/pilot#1", 2)
	next := claimControl(t, w, "kart-01", "rival", 3)
	if next.Seq != 2 || next.LeaseID != "kart-01/rival#2" {
		t.Fatalf("claim after a settlement = %+v, want the second lease of the kart", next)
	}
	if stats := w.Stats(); stats.Claimed != 2 || stats.Rejected != 3 || stats.Seats != 1 || stats.Leases != 1 {
		t.Fatalf("Stats() = %+v, want two claimed and three rejected", stats)
	}
}

func TestClaimRejectsFrozenSeat(t *testing.T) {
	w := impl.NewVehicleControlLease(controlPolicy())
	claimControl(t, w, "kart-01", "pilot", 0)
	view, err := w.FreezeState("kart-01")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !view.Frozen || view.DriverID != "pilot" || view.LeaseID != "kart-01/pilot#1" {
		t.Fatalf("FreezeState = %+v, want a frozen seat still held by the pilot", view)
	}
	if _, err := w.Claim("kart-01", "rival", 1); !errors.Is(err, impl.ErrVehicleFrozen) {
		t.Fatalf("Claim for another driver on a frozen seat = %v, want ErrVehicleFrozen", err)
	}
	if _, err := w.Claim("kart-01", "pilot", 1); !errors.Is(err, impl.ErrVehicleFrozen) {
		t.Fatalf("Claim for the current driver on a frozen seat = %v, want ErrVehicleFrozen", err)
	}
	if _, err := w.FreezeState("ghost"); !errors.Is(err, impl.ErrVehicleMissing) {
		t.Fatalf("FreezeState on an unknown vehicle = %v, want ErrVehicleMissing", err)
	}
	if _, err := w.FreezeState("kart-01"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("FreezeState on a frozen seat = %v, want ErrInvalidArgument", err)
	}
	if stats := w.Stats(); stats.Frozen != 1 || stats.Rejected != 3 {
		t.Fatalf("Stats() = %+v, want one freeze and three rejections", stats)
	}
}

func TestRenewExtendsLeaseOnInput(t *testing.T) {
	w := impl.NewVehicleControlLease(controlPolicy())
	claimControl(t, w, "kart-01", "pilot", 0)
	receipt := renewControl(t, w, "kart-01/pilot#1", 1, 10)
	want := impl.ControlReceipt{
		LeaseID:    "kart-01/pilot#1",
		VehicleID:  "kart-01",
		DriverID:   "pilot",
		Inputs:     1,
		ExpiresAt:  30,
		Generation: 1,
	}
	if receipt != want {
		t.Fatalf("Renew = %+v, want %+v", receipt, want)
	}
	second := renewControl(t, w, "kart-01/pilot#1", 2, 14)
	if second.Inputs != 2 || second.ExpiresAt != 34 {
		t.Fatalf("second Renew = %+v, want two inputs and an expiry of 34", second)
	}
	if expiry, ok := w.ControlExpiry("kart-01"); !ok || expiry != 34 {
		t.Fatalf("ControlExpiry = %d/%v, want 34", expiry, ok)
	}
	seat, ok := w.SeatInfo("kart-01")
	if !ok || seat.Inputs != 2 || seat.ExpiresAt != 34 {
		t.Fatalf("SeatInfo = %+v/%v, want two inputs and an expiry of 34", seat, ok)
	}
}

func TestRenewRejectsStaleInputAndLimit(t *testing.T) {
	policy := controlPolicy()
	policy.MaxInputs = 2
	w := impl.NewVehicleControlLease(policy)
	claimControl(t, w, "kart-01", "pilot", 0)
	renewControl(t, w, "kart-01/pilot#1", 1, 5)
	if _, err := w.Renew("kart-01/pilot#1", 1, 6); !errors.Is(err, impl.ErrInputStale) {
		t.Fatalf("repeated input = %v, want ErrInputStale", err)
	}
	if _, err := w.Renew("kart-01/pilot#1", 3, 6); !errors.Is(err, impl.ErrInputStale) {
		t.Fatalf("input skipping a sequence = %v, want ErrInputStale", err)
	}
	if _, err := w.Renew("kart-01/pilot#1", 0, 6); !errors.Is(err, impl.ErrInputStale) {
		t.Fatalf("zero input = %v, want ErrInputStale", err)
	}
	renewControl(t, w, "kart-01/pilot#1", 2, 6)
	if _, err := w.Renew("kart-01/pilot#1", 3, 7); !errors.Is(err, impl.ErrInputLimit) {
		t.Fatalf("input above the policy cap = %v, want ErrInputLimit", err)
	}
	if _, err := w.Renew("kart-01/ghost#1", 1, 7); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("Renew on an unknown lease = %v, want ErrLeaseMissing", err)
	}
	if stats := w.Stats(); stats.Renewed != 2 || stats.Rejected != 5 {
		t.Fatalf("Stats() = %+v, want two renewals and five rejections", stats)
	}
}

func TestSettleReleasesControl(t *testing.T) {
	w := impl.NewVehicleControlLease(controlPolicy())
	claimControl(t, w, "kart-01", "pilot", 0)
	renewControl(t, w, "kart-01/pilot#1", 1, 5)
	receipt := settleControl(t, w, "kart-01/pilot#1", 6)
	if !receipt.Released || receipt.Inputs != 1 || receipt.VehicleID != "kart-01" {
		t.Fatalf("Settle = %+v, want the kart handed back after one input", receipt)
	}
	seat, ok := w.SeatInfo("kart-01")
	if !ok || seat.DriverID != "" || seat.LeaseID != "" || seat.Inputs != 0 || seat.ExpiresAt != 0 {
		t.Fatalf("SeatInfo after settlement = %+v/%v, want a free seat", seat, ok)
	}
	if _, ok := w.ControlExpiry("kart-01"); ok {
		t.Fatal("ControlExpiry reported a free seat")
	}
	if _, err := w.Settle("kart-01/pilot#1", 7); !errors.Is(err, impl.ErrLeaseSettled) {
		t.Fatalf("second Settle = %v, want ErrLeaseSettled", err)
	}
	if _, err := w.Renew("kart-01/pilot#1", 2, 7); !errors.Is(err, impl.ErrLeaseSettled) {
		t.Fatalf("Renew after settlement = %v, want ErrLeaseSettled", err)
	}
	if stored, ok := w.LeaseInfo("kart-01/pilot#1"); !ok || !stored.Settled {
		t.Fatalf("LeaseInfo = %+v/%v, want a settled lease", stored, ok)
	}
	if stats := w.Stats(); stats.Settled != 1 || stats.Renewed != 1 || stats.Leases != 0 {
		t.Fatalf("Stats() = %+v, want one settlement and no live lease", stats)
	}
}

func TestHandOverTransfersControl(t *testing.T) {
	w := impl.NewVehicleControlLease(controlPolicy())
	claimControl(t, w, "kart-01", "pilot", 0)
	renewControl(t, w, "kart-01/pilot#1", 1, 5)
	receipt, err := w.HandOver("kart-01", "rival", 7)
	if err != nil {
		t.Fatalf("HandOver: %v", err)
	}
	if receipt.LeaseID != "kart-01/rival#2" || receipt.DriverID != "rival" || receipt.Handovers != 1 || receipt.Released || receipt.Inputs != 0 {
		t.Fatalf("HandOver = %+v, want a fresh rival lease with one handover", receipt)
	}
	seat, ok := w.SeatInfo("kart-01")
	if !ok || seat.DriverID != "rival" || seat.LeaseID != "kart-01/rival#2" || seat.Handovers != 1 {
		t.Fatalf("SeatInfo after handover = %+v/%v, want the rival lease", seat, ok)
	}
	if old, ok := w.LeaseInfo("kart-01/pilot#1"); !ok || !old.Settled {
		t.Fatalf("LeaseInfo(pilot) = %+v/%v, want the settled first lease", old, ok)
	}
	if _, err := w.HandOver("kart-01", "rival", 8); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("handover to the current driver = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.HandOver("ghost", "rival", 8); !errors.Is(err, impl.ErrVehicleMissing) {
		t.Fatalf("handover on an unknown vehicle = %v, want ErrVehicleMissing", err)
	}
	claimControl(t, w, "bike-02", "solo", 8)
	settleControl(t, w, "bike-02/solo#1", 9)
	if _, err := w.HandOver("bike-02", "rival", 10); !errors.Is(err, impl.ErrLeaseMissing) {
		t.Fatalf("handover on an empty seat = %v, want ErrLeaseMissing", err)
	}
	if stats := w.Stats(); stats.Handovers != 1 || stats.Claimed != 2 || stats.Settled != 1 {
		t.Fatalf("Stats() = %+v, want one handover, two claims and one settlement", stats)
	}
}

func TestFreezeStateLocksCurrentDriver(t *testing.T) {
	w := impl.NewVehicleControlLease(controlPolicy())
	claimControl(t, w, "kart-01", "pilot", 0)
	renewControl(t, w, "kart-01/pilot#1", 1, 4)
	if _, err := w.FreezeState("kart-01"); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	renewed := renewControl(t, w, "kart-01/pilot#1", 2, 8)
	if renewed.Inputs != 2 || renewed.ExpiresAt != 28 {
		t.Fatalf("Renew while frozen = %+v, want the current driver to keep renewing", renewed)
	}
	if _, err := w.HandOver("kart-01", "rival", 9); !errors.Is(err, impl.ErrVehicleFrozen) {
		t.Fatalf("HandOver while frozen = %v, want ErrVehicleFrozen", err)
	}
	settleControl(t, w, "kart-01/pilot#1", 10)
	if _, err := w.Claim("kart-01", "rival", 11); !errors.Is(err, impl.ErrVehicleFrozen) {
		t.Fatalf("Claim on a frozen empty seat = %v, want ErrVehicleFrozen", err)
	}
	thawed, err := w.ThawState("kart-01")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen {
		t.Fatalf("ThawState = %+v, want an unfrozen seat", thawed)
	}
	if _, err := w.ThawState("kart-01"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ThawState on an unfrozen seat = %v, want ErrInvalidArgument", err)
	}
	next := claimControl(t, w, "kart-01", "rival", 12)
	if next.Seq != 2 || next.Generation != 1 {
		t.Fatalf("Claim after thaw = %+v, want the second lease of generation one", next)
	}
	if stats := w.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Settled != 1 || stats.Claimed != 2 {
		t.Fatalf("Stats() = %+v, want one freeze, one thaw, one settlement and two claims", stats)
	}
}

func TestExpireReleasesTimedOutSeat(t *testing.T) {
	w := impl.NewVehicleControlLease(controlPolicy())
	claimControl(t, w, "kart-01", "pilot", 0)
	renewControl(t, w, "kart-01/pilot#1", 1, 5)
	claimControl(t, w, "bike-02", "scout", 0)
	renewControl(t, w, "bike-02/scout#1", 1, 10)
	kept, err := w.Expire(24)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if kept.Released != 0 || kept.Seats != 2 || kept.Leases != 2 {
		t.Fatalf("Expire = %+v, want both seats kept", kept)
	}
	released, err := w.Expire(25)
	if err != nil {
		t.Fatalf("second Expire: %v", err)
	}
	if released.Released != 1 || released.Seats != 1 || released.Leases != 1 {
		t.Fatalf("second Expire = %+v, want the kart lease released", released)
	}
	seat, ok := w.SeatInfo("kart-01")
	if !ok || seat.DriverID != "" || seat.LeaseID != "" || seat.ExpiresAt != 0 {
		t.Fatalf("SeatInfo after expiry = %+v/%v, want a free kart seat", seat, ok)
	}
	if expired, ok := w.LeaseInfo("kart-01/pilot#1"); !ok || !expired.Expired || expired.Settled {
		t.Fatalf("LeaseInfo after expiry = %+v/%v, want an expired unsettled lease", expired, ok)
	}
	if _, ok := w.ControlExpiry("kart-01"); ok {
		t.Fatal("ControlExpiry reported an expired seat")
	}
	if stats := w.Stats(); stats.Expired != 1 || stats.Claimed != 2 {
		t.Fatalf("Stats() = %+v, want one expiry and two claims", stats)
	}
}

func TestRotateAdvancesGeneration(t *testing.T) {
	w := impl.NewVehicleControlLease(controlPolicy())
	claimControl(t, w, "kart-01", "pilot", 0)
	claimControl(t, w, "bike-02", "scout", 0)
	report, err := w.Rotate(2)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if report.Generation != 2 || report.Seats != 0 || report.Leases != 0 || report.Released != 2 {
		t.Fatalf("Rotate = %+v, want generation two with two released leases", report)
	}
	if got := w.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if _, err := w.Rotate(2); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("Rotate to the current generation = %v, want ErrGenerationStale", err)
	}
	if _, err := w.Rotate(1); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("Rotate to an older generation = %v, want ErrGenerationStale", err)
	}
	lease := claimControl(t, w, "kart-01", "pilot", 3)
	if lease.Seq != 1 || lease.Generation != 2 {
		t.Fatalf("Claim after rotate = %+v, want the first lease of generation two", lease)
	}
	if stats := w.Stats(); stats.Rotated != 1 || stats.Leases != 1 || stats.Claimed != 3 {
		t.Fatalf("Stats() = %+v, want one rotation and one live lease", stats)
	}
}

func TestSeatInfoAndListing(t *testing.T) {
	w := impl.NewVehicleControlLease(controlPolicy())
	claimControl(t, w, "zeta", "raid", 0)
	claimControl(t, w, "alpha", "raid", 0)
	claimControl(t, w, "mid", "solo", 0)
	list := w.ListSeats()
	if len(list) != 3 {
		t.Fatalf("ListSeats returned %d seats, want 3", len(list))
	}
	want := []string{"alpha", "mid", "zeta"}
	for i, id := range want {
		if list[i].VehicleID != id {
			t.Fatalf("ListSeats[%d] = %q, want %q", i, list[i].VehicleID, id)
		}
	}
	if _, ok := w.SeatInfo("ghost"); ok {
		t.Fatal("SeatInfo reported an unknown vehicle")
	}
	if _, ok := w.LeaseInfo("ghost#1"); ok {
		t.Fatal("LeaseInfo reported an unknown lease")
	}
	leases, err := w.LeasesFor("alpha")
	if err != nil || len(leases) != 1 || leases[0].DriverID != "raid" {
		t.Fatalf("LeasesFor(alpha) = %+v/%v, want the raid lease", leases, err)
	}
	if used, limit := w.CompareBudget(); limit != int64(controlPolicy().CompareBudget) {
		t.Fatalf("CompareBudget limit = %d, want %d", limit, controlPolicy().CompareBudget)
	} else if used < 0 || used > limit {
		t.Fatalf("CompareBudget used = %d, want 0..%d", used, limit)
	}
	if stats := w.Stats(); stats.Seats != 3 || stats.Leases != 3 || stats.Claimed != 3 {
		t.Fatalf("Stats() = %+v, want three seats and three leases", stats)
	}
}

func TestConcurrentRenewDistinctLeases(t *testing.T) {
	w := impl.NewVehicleControlLease(controlPolicy())
	const writers = 8
	for i := 0; i < writers; i++ {
		claimControl(t, w, fmt.Sprintf("kart-%02d", i), fmt.Sprintf("driver-%d", i), 0)
	}
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = w.Renew(fmt.Sprintf("kart-%02d/driver-%d#1", n, n), 1, 7)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Renew: %v", i, err)
		}
		expiry, ok := w.ControlExpiry(fmt.Sprintf("kart-%02d", i))
		if !ok || expiry != 27 {
			t.Fatalf("writer %d: ControlExpiry = %d/%v, want 27", i, expiry, ok)
		}
	}
	if stats := w.Stats(); stats.Renewed != writers || stats.Leases != writers {
		t.Fatalf("Stats() = %+v, want %d renewed leases", stats, writers)
	}
}

func TestCaptureRestoreRoundTripKeepsControl(t *testing.T) {
	src := impl.NewVehicleControlLease(controlPolicy())
	claimControl(t, src, "kart-01", "pilot", 0)
	renewControl(t, src, "kart-01/pilot#1", 1, 5)
	if _, err := src.HandOver("kart-01", "rival", 6); err != nil {
		t.Fatalf("HandOver: %v", err)
	}
	claimControl(t, src, "bike-02", "solo", 0)
	payload, err := src.CaptureState()
	if err != nil {
		t.Fatalf("CaptureState: %v", err)
	}
	if len(payload) == 0 {
		t.Fatal("CaptureState returned an empty payload")
	}

	target := impl.NewVehicleControlLease(impl.ControlPolicy{MaxVehicles: 1, MaxLeases: 1, LeaseTTL: 1, MaxInputs: 1, CompareBudget: 1})
	if err := target.RestoreState(payload); err != nil {
		t.Fatalf("RestoreState: %v", err)
	}
	if got := target.Policy(); got != src.Policy() {
		t.Fatalf("Policy after restore = %+v, want %+v", got, src.Policy())
	}
	if got := target.Generation(); got != src.Generation() {
		t.Fatalf("Generation after restore = %d, want %d", got, src.Generation())
	}
	seat, ok := target.SeatInfo("kart-01")
	if !ok || seat.DriverID != "rival" || seat.LeaseID != "kart-01/rival#2" || seat.Handovers != 1 {
		t.Fatalf("SeatInfo after restore = %+v/%v, want the rival lease with one handover", seat, ok)
	}
	if leases, err := target.LeasesFor("kart-01"); err != nil || len(leases) != 2 || !leases[0].Settled {
		t.Fatalf("LeasesFor after restore = %+v/%v, want a settled pilot lease and a live rival lease", leases, err)
	}
	if stats := target.Stats(); stats.Claimed != 2 || stats.Handovers != 1 || stats.Leases != 2 {
		t.Fatalf("Stats after restore = %+v, want two claims and one handover", stats)
	}
	renewed := renewControl(t, target, "kart-01/rival#2", 1, 8)
	if renewed.ExpiresAt != 28 || renewed.Inputs != 1 {
		t.Fatalf("Renew after restore = %+v, want an expiry of 28", renewed)
	}
}

func TestRestoreRejectsMalformedPayloadAtomically(t *testing.T) {
	w := impl.NewVehicleControlLease(controlPolicy())
	claimControl(t, w, "kart-01", "pilot", 0)
	payloads := [][]byte{
		nil,
		{},
		[]byte("not-a-control-table"),
		[]byte("{"),
		[]byte(`{"seats":[],"leases":[]}`),
	}
	for i, payload := range payloads {
		if err := w.RestoreState(payload); !errors.Is(err, impl.ErrBadState) {
			t.Fatalf("RestoreState(payload %d) = %v, want ErrBadState", i, err)
		}
		seat, ok := w.SeatInfo("kart-01")
		if !ok || seat.DriverID != "pilot" || seat.LeaseID != "kart-01/pilot#1" {
			t.Fatalf("SeatInfo after payload %d = %+v/%v, want the untouched seat", i, seat, ok)
		}
		if stats := w.Stats(); stats.Claimed != 1 || stats.Leases != 1 {
			t.Fatalf("Stats after payload %d = %+v, want the untouched counters", i, stats)
		}
	}
}

func TestWideScaleClaimP99(t *testing.T) {
	policy := impl.ControlPolicy{
		MaxVehicles:   50000,
		MaxLeases:     50000,
		LeaseTTL:      100,
		MaxInputs:     8,
		CompareBudget: 16,
	}
	w := impl.NewVehicleControlLease(policy)
	const vehicles = 50000
	const inputs = 4

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)

	claimDurations := make([]time.Duration, 0, vehicles)
	for i := 0; i < vehicles; i++ {
		vehicleID := fmt.Sprintf("vehicle-%05d", i)
		driverID := fmt.Sprintf("driver-%05d", i)
		start := time.Now()
		lease, err := w.Claim(vehicleID, driverID, 0)
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("%s: Claim: %v", vehicleID, err)
		}
		if lease.LeaseID != vehicleID+"/"+driverID+"#1" {
			t.Fatalf("%s: lease = %q, want the first lease", vehicleID, lease.LeaseID)
		}
		claimDurations = append(claimDurations, elapsed)
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 40<<20 {
		t.Fatalf("%d leases use %d bytes, want at most 40 MiB", vehicles, used)
	}

	sort.Slice(claimDurations, func(i, j int) bool { return claimDurations[i] < claimDurations[j] })
	p99 := claimDurations[len(claimDurations)*99/100-1]
	if p99 > 180*time.Microsecond {
		t.Fatalf("p99 claim = %v, want at most 180us", p99)
	}

	renewed := 0
	for i := 0; i < vehicles; i++ {
		vehicleID := fmt.Sprintf("vehicle-%05d", i)
		driverID := fmt.Sprintf("driver-%05d", i)
		leaseID := vehicleID + "/" + driverID + "#1"
		for n := int64(1); n <= inputs; n++ {
			receipt, err := w.Renew(leaseID, n, 50)
			if err != nil {
				t.Fatalf("%s: Renew: %v", leaseID, err)
			}
			if receipt.ExpiresAt != 150 {
				t.Fatalf("%s: expiry = %d, want 150", leaseID, receipt.ExpiresAt)
			}
			used, limit := w.CompareBudget()
			if limit != int64(policy.CompareBudget) {
				t.Fatalf("%s: compare limit = %d, want %d", leaseID, limit, policy.CompareBudget)
			}
			if used <= 0 || used > limit {
				t.Fatalf("%s: claim check compared %d leases, want 1..%d", leaseID, used, limit)
			}
			renewed++
		}
	}
	if renewed != vehicles*inputs {
		t.Fatalf("renewed %d input events, want %d", renewed, vehicles*inputs)
	}
	if stats := w.Stats(); stats.Claimed != vehicles || stats.Renewed != int64(vehicles*inputs) || stats.Leases != vehicles || stats.Seats != vehicles {
		t.Fatalf("Stats() = %+v, want %d leased vehicles", stats, vehicles)
	}
	if expiry, ok := w.ControlExpiry("vehicle-00000"); !ok || expiry != 150 {
		t.Fatalf("ControlExpiry(vehicle-00000) = %d/%v, want 150", expiry, ok)
	}
}
