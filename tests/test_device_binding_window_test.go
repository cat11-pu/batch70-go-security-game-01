package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-security-device-binding-window"
)

func devicePolicy() impl.BindingPolicy {
	return impl.BindingPolicy{
		MaxDevices:    8,
		MaxTickets:    16,
		MaxPerDevice:  1,
		BindingBudget: 1000,
		MaxTrust:      10,
		MaxWindow:     600,
		MaxCompares:   64,
	}
}

func bindDevice(t *testing.T, w *impl.DeviceBindingWindow, deviceID string, trust, cost, deadline int) impl.TicketView {
	t.Helper()
	ticket, err := w.Admit(deviceID, trust, cost, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%d,%d,%d): %v", deviceID, trust, cost, deadline, err)
	}
	return ticket
}

// Window policy scenarios replace the bounds of a device binding window and
// keep the previous bounds when a replacement is rejected.
func TestWindowPolicySwapAndRejectionKeepOldBounds(t *testing.T) {
	w := impl.NewDeviceBindingWindow(devicePolicy())
	next := impl.BindingPolicy{
		MaxDevices:    12,
		MaxTickets:    24,
		MaxPerDevice:  2,
		BindingBudget: 1500,
		MaxTrust:      12,
		MaxWindow:     900,
		MaxCompares:   96,
	}
	if err := w.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := w.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
	rejected := []impl.BindingPolicy{
		{MaxDevices: 0, MaxTickets: 24, MaxPerDevice: 2, BindingBudget: 1500, MaxTrust: 12, MaxWindow: 900, MaxCompares: 96},
		{MaxDevices: 12, MaxTickets: 0, MaxPerDevice: 2, BindingBudget: 1500, MaxTrust: 12, MaxWindow: 900, MaxCompares: 96},
		{MaxDevices: 12, MaxTickets: 24, MaxPerDevice: 0, BindingBudget: 1500, MaxTrust: 12, MaxWindow: 900, MaxCompares: 96},
		{MaxDevices: 12, MaxTickets: 24, MaxPerDevice: 2, BindingBudget: 0, MaxTrust: 12, MaxWindow: 900, MaxCompares: 96},
		{MaxDevices: 12, MaxTickets: 24, MaxPerDevice: 2, BindingBudget: 1500, MaxTrust: 12, MaxWindow: 900, MaxCompares: 0},
	}
	for i, policy := range rejected {
		if err := w.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := w.Policy(); got != next {
		t.Fatalf("Policy = %+v, want the accepted bounds after every rejection", got)
	}
}

// Admission scenarios open a binding window for a device fingerprint and
// reserve its cost from the shared budget.
func TestAdmitOpensDeviceWindowAndReservesCost(t *testing.T) {
	w := impl.NewDeviceBindingWindow(devicePolicy())
	ticket := bindDevice(t, w, "phone-imei", 5, 120, 90)
	if ticket.TicketID == "" || ticket.DeviceID != "phone-imei" || ticket.Cost != 120 || ticket.Generation != 1 || ticket.Settled {
		t.Fatalf("Admit = %+v, want a live generation-one ticket", ticket)
	}
	if ticket.Consumed != 0 || ticket.Deadline != 90 {
		t.Fatalf("Admit = %+v, want a fresh ticket with the requested deadline", ticket)
	}
	device, ok := w.DeviceInfo("phone-imei")
	if !ok || device.Tickets != 1 || device.Trust != 5 || device.Generation != 1 {
		t.Fatalf("DeviceInfo = %+v/%v, want one live ticket at generation one", device, ok)
	}
	if budget := w.Budget(); budget.Limit != 1000 || budget.Used != 0 || budget.Remaining != 1000 || budget.Devices != 1 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the untouched binding budget", budget)
	}
	if window := w.WindowInfo(); window.Generation != 1 || window.Devices != 1 || window.Tickets != 1 || window.Frozen {
		t.Fatalf("WindowInfo = %+v, want one live device ticket", window)
	}
	if stats := w.Stats(); stats.Admitted != 1 || stats.Devices != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats = %+v, want one admitted ticket", stats)
	}
}

func TestAdmitRejectsSecondTicketAndOutOfRangeInput(t *testing.T) {
	w := impl.NewDeviceBindingWindow(devicePolicy())
	bindDevice(t, w, "tablet-sn", 3, 80, 60)
	if _, err := w.Admit("tablet-sn", 3, 40, 60); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("second ticket on the same device = %v, want ErrTicketCap", err)
	}
	if _, err := w.Admit("laptop-sn", 99, 40, 60); !errors.Is(err, impl.ErrTrustRange) {
		t.Fatalf("trust over the policy range = %v, want ErrTrustRange", err)
	}
	if _, err := w.Admit("laptop-sn", 4, 0, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero cost = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("laptop-sn", 4, 40, 0); !errors.Is(err, impl.ErrWindowRange) {
		t.Fatalf("deadline at point zero = %v, want ErrWindowRange", err)
	}
	if _, err := w.Admit("laptop-sn", 4, 40, 601); !errors.Is(err, impl.ErrWindowRange) {
		t.Fatalf("deadline past the policy window = %v, want ErrWindowRange", err)
	}
	if _, err := w.Admit("", 4, 40, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty device identifier = %v, want ErrInvalidArgument", err)
	}
	if device, ok := w.DeviceInfo("laptop-sn"); ok || device.Tickets != 0 {
		t.Fatalf("DeviceInfo after rejected admissions = %+v/%v, want no device", device, ok)
	}
	if stats := w.Stats(); stats.Rejected != 6 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want six rejections and one admission", stats)
	}
}

func TestAdmitWindowHonoursPerDeviceCeiling(t *testing.T) {
	policy := devicePolicy()
	policy.MaxDevices = 4
	policy.MaxTickets = 8
	policy.MaxPerDevice = 3
	w := impl.NewDeviceBindingWindow(policy)
	group, err := w.AdmitWindow("kiosk-01", 3, 4, 50, 120)
	if err != nil {
		t.Fatalf("AdmitWindow: %v", err)
	}
	if len(group) != 3 {
		t.Fatalf("AdmitWindow returned %d tickets, want 3", len(group))
	}
	for i, ticket := range group {
		if ticket.DeviceID != "kiosk-01" || ticket.Cost != 50 || ticket.Settled {
			t.Fatalf("AdmitWindow ticket %d = %+v, want a live kiosk ticket", i, ticket)
		}
	}
	if _, err := w.AdmitWindow("kiosk-01", 1, 4, 50, 120); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("window over the per-device ceiling = %v, want ErrTicketCap", err)
	}
	if _, err := w.AdmitWindow("kiosk-01", 0, 4, 50, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty window group = %v, want ErrInvalidArgument", err)
	}
	if device, ok := w.DeviceInfo("kiosk-01"); !ok || device.Tickets != 3 {
		t.Fatalf("DeviceInfo = %+v/%v, want three live tickets", device, ok)
	}
	if stats := w.Stats(); stats.Admitted != 3 || stats.Rejected != 2 {
		t.Fatalf("Stats = %+v, want three admissions and two rejections", stats)
	}
}

// Settlement scenarios consume the ticket window and charge the shared budget;
// replays and overdrafts leave the budget alone.
func TestSettleChargesSharedBindingBudget(t *testing.T) {
	w := impl.NewDeviceBindingWindow(devicePolicy())
	ticket := bindDevice(t, w, "phone-a", 5, 100, 90)
	first, err := w.Settle(ticket.TicketID, 40)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Consumed != 40 || first.Remaining != 60 || first.Ticket.Settled {
		t.Fatalf("Settle = %+v, want forty consumed and sixty left", first)
	}
	if first.Compared < 0 || first.Compared > 64 {
		t.Fatalf("Settle compared %d records, want 0..64", first.Compared)
	}
	if budget := w.Budget(); budget.Used != 40 || budget.Remaining != 960 {
		t.Fatalf("Budget = %+v, want forty used", budget)
	}
	second, err := w.Settle(ticket.TicketID, 60)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || !second.Ticket.Settled {
		t.Fatalf("second Settle = %+v, want the ticket settled", second)
	}
	if budget := w.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget = %+v, want one hundred used", budget)
	}
	if w.Pending() != 0 {
		t.Fatalf("Pending() = %d, want no unsettled ticket", w.Pending())
	}
	if stats := w.Stats(); stats.Settled != 1 || stats.Compared <= 0 {
		t.Fatalf("Stats = %+v, want one settled ticket and comparisons counted", stats)
	}
}

func TestSettleRejectsOverdraftReplayAndDrainedBudget(t *testing.T) {
	w := impl.NewDeviceBindingWindow(devicePolicy())
	ticket := bindDevice(t, w, "phone-b", 2, 50, 60)
	if _, err := w.Settle(ticket.TicketID, 70); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("verification over the ticket window = %v, want ErrOverdraft", err)
	}
	if _, err := w.Settle("ghost#1", 10); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("verification of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if _, err := w.Settle(ticket.TicketID, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero verification = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Settle(ticket.TicketID, 50); err != nil {
		t.Fatalf("full verification: %v", err)
	}
	if _, err := w.Settle(ticket.TicketID, 10); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("replayed verification = %v, want ErrTicketSettled", err)
	}
	if budget := w.Budget(); budget.Used != 50 || budget.Remaining != 950 {
		t.Fatalf("Budget = %+v, want fifty used after rejected retries", budget)
	}

	tight := devicePolicy()
	tight.BindingBudget = 30
	tightWindow := impl.NewDeviceBindingWindow(tight)
	tightTicket := bindDevice(t, tightWindow, "phone-c", 2, 50, 60)
	if _, err := tightWindow.Settle(tightTicket.TicketID, 40); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("verification over the shared budget = %v, want ErrBudgetExhausted", err)
	}
	if budget := tightWindow.Budget(); budget.Used != 0 || budget.Remaining != 30 {
		t.Fatalf("Budget after an over-budget verification = %+v, want it untouched", budget)
	}
	if _, err := tightWindow.Settle(tightTicket.TicketID, 30); err != nil {
		t.Fatalf("verification fitting the budget: %v", err)
	}
	if _, err := tightWindow.Settle(tightTicket.TicketID, 20); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("verification past the drained budget = %v, want ErrBudgetExhausted", err)
	}
	if budget := tightWindow.Budget(); budget.Used != 30 || budget.Remaining != 0 {
		t.Fatalf("Budget = %+v, want thirty used", budget)
	}
}

func TestRenewAndReleaseTicketWindow(t *testing.T) {
	w := impl.NewDeviceBindingWindow(devicePolicy())
	ticket := bindDevice(t, w, "phone-d", 3, 45, 60)
	renewed, err := w.RenewTicket(ticket.TicketID, 120)
	if err != nil {
		t.Fatalf("RenewTicket: %v", err)
	}
	if renewed.Deadline != 120 || renewed.TicketID != ticket.TicketID {
		t.Fatalf("RenewTicket = %+v, want the deadline moved to 120", renewed)
	}
	if _, err := w.RenewTicket(ticket.TicketID, 601); !errors.Is(err, impl.ErrWindowRange) {
		t.Fatalf("renewal past the policy window = %v, want ErrWindowRange", err)
	}
	if _, err := w.RenewTicket("ghost#1", 120); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("renewal of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	released, err := w.ReleaseTicket(ticket.TicketID)
	if err != nil {
		t.Fatalf("ReleaseTicket: %v", err)
	}
	if released.TicketID != ticket.TicketID || released.Cost != 45 {
		t.Fatalf("ReleaseTicket = %+v, want the released ticket", released)
	}
	if _, ok := w.TicketInfo(ticket.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the released ticket", ticket.TicketID)
	}
	if budget := w.Budget(); budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want the release to return all window", budget)
	}
	if _, err := w.ReleaseTicket(ticket.TicketID); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("released ticket repeated = %v, want ErrTicketMissing", err)
	}
}

// Expiry and rotation scenarios drop tickets at the window edge and on a new
// generation.
func TestExpireDropsStaleDeviceTickets(t *testing.T) {
	w := impl.NewDeviceBindingWindow(devicePolicy())
	short := bindDevice(t, w, "phone-old", 1, 30, 40)
	bindDevice(t, w, "phone-new", 1, 70, 90)
	view, err := w.Expire(60)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if view.Now != 60 || view.Tickets != 1 || view.Devices != 1 || view.Released != 30 || view.Generation != 1 {
		t.Fatalf("Expire = %+v, want one ticket and thirty window released", view)
	}
	if _, ok := w.TicketInfo(short.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the expired ticket", short.TicketID)
	}
	if devices := w.ListDevices(); len(devices) != 1 || devices[0].DeviceID != "phone-new" {
		t.Fatalf("ListDevices = %+v, want the device with a live ticket", devices)
	}
	if budget := w.Budget(); budget.Used != 0 || budget.Remaining != 1000 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the released window back", budget)
	}
	if stats := w.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired ticket", stats)
	}
}

func TestRotateRetiresOldGenerationTickets(t *testing.T) {
	w := impl.NewDeviceBindingWindow(devicePolicy())
	old := bindDevice(t, w, "phone-rot", 4, 80, 120)
	view, err := w.Rotate(120)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if view.Generation != 2 || view.Released != 1 || view.Budget != 1000 {
		t.Fatalf("Rotate = %+v, want generation two and one released ticket", view)
	}
	if w.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", w.Generation())
	}
	if _, err := w.Settle(old.TicketID, 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("verification of an old-generation ticket = %v, want ErrStaleGeneration", err)
	}
	if budget := w.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want a clean generation-two budget", budget)
	}
	fresh := bindDevice(t, w, "phone-rot", 4, 50, 90)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
}

// Freeze scenarios stop admission, verification, expiry and rotation together.
func TestFreezeThawSuspendsBindingWindow(t *testing.T) {
	w := impl.NewDeviceBindingWindow(devicePolicy())
	ticket := bindDevice(t, w, "phone-frz", 5, 100, 90)
	frozen, err := w.FreezeState("fingerprint-review")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "fingerprint-review" || frozen.Generation != 1 || frozen.Tickets != 1 {
		t.Fatalf("FreezeState = %+v, want the live ticket kept under a frozen window", frozen)
	}
	if _, err := w.Admit("phone-late", 3, 40, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.Settle(ticket.TicketID, 10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("verification on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.Expire(60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("expiry on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.Rotate(60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("rotation on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	thawed, err := w.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" || thawed.Generation != 1 {
		t.Fatalf("ThawState = %+v, want a running window at generation one", thawed)
	}
	if _, err := w.Settle(ticket.TicketID, 10); err != nil {
		t.Fatalf("verification after thaw: %v", err)
	}
	fresh := bindDevice(t, w, "phone-late", 3, 40, 60)
	if fresh.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want generation one", fresh)
	}
	if _, err := w.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := w.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 2 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and two admissions", stats)
	}
}

// Recovery scenarios resume from an opaque snapshot and reject bad payloads
// without leaving half a window behind.
func TestSnapshotRestoreKeepsDeviceWindowState(t *testing.T) {
	policy := devicePolicy()
	policy.MaxPerDevice = 2
	w := impl.NewDeviceBindingWindow(policy)
	first := bindDevice(t, w, "phone-snap", 4, 100, 90)
	second := bindDevice(t, w, "watch-snap", 2, 60, 120)
	if _, err := w.Settle(first.TicketID, 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewDeviceBindingWindow(impl.BindingPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if budget := target.Budget(); budget.Used != 40 || budget.Remaining != 960 || budget.Limit != 1000 {
		t.Fatalf("Budget after restore = %+v, want forty used", budget)
	}
	if ticket, ok := target.TicketInfo(first.TicketID); !ok || ticket.Consumed != 40 || ticket.Settled {
		t.Fatalf("TicketInfo after restore = %+v/%v, want forty consumed and still live", ticket, ok)
	}
	if _, err := target.Settle(second.TicketID, 60); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget after restoring the verification = %+v, want one hundred used", budget)
	}
}

func TestRestoreRejectsBadPayloadAtomically(t *testing.T) {
	w := impl.NewDeviceBindingWindow(devicePolicy())
	ticket := bindDevice(t, w, "phone-bad", 4, 100, 90)
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewDeviceBindingWindow(devicePolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	payloads := [][]byte{nil, {}, []byte("not-a-device-binding-window"), []byte("{")}
	for i, payload := range payloads {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 0 || budget.Tickets != 1 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous window", i, budget)
		}
		if restored, ok := target.TicketInfo(ticket.TicketID); !ok || restored.Settled {
			t.Fatalf("TicketInfo after rejected payload %d = %+v/%v, want the live ticket", i, restored, ok)
		}
	}
}

// Concurrency scenarios use distinct device keys and distinct tickets; the
// same device is exercised only by the sequential admission tests.
func TestConcurrentDistinctDevicesAdmitIndependently(t *testing.T) {
	policy := devicePolicy()
	policy.MaxDevices = 8
	policy.MaxTickets = 8
	w := impl.NewDeviceBindingWindow(policy)
	const workers = 8
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = w.Admit(fmt.Sprintf("device-%02d", n), 2, 10, 60)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("worker %d: Admit: %v", i, err)
		}
	}
	if devices := w.ListDevices(); len(devices) != workers {
		t.Fatalf("ListDevices = %+v, want %d devices", devices, workers)
	}
	if budget := w.Budget(); budget.Tickets != workers || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want %d live tickets and no verification", budget, workers)
	}
}

func TestConcurrentDistinctTicketsSettleOnce(t *testing.T) {
	policy := devicePolicy()
	policy.MaxPerDevice = 8
	policy.MaxTickets = 8
	w := impl.NewDeviceBindingWindow(policy)
	group, err := w.AdmitWindow("pooled", 8, 3, 10, 90)
	if err != nil {
		t.Fatalf("AdmitWindow: %v", err)
	}
	var wg sync.WaitGroup
	errs := make([]error, len(group))
	for i, ticket := range group {
		wg.Add(1)
		go func(n int, ticketID string) {
			defer wg.Done()
			_, errs[n] = w.Settle(ticketID, 10)
		}(i, ticket.TicketID)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("settler %d: Settle: %v", i, err)
		}
	}
	if budget := w.Budget(); budget.Used != 80 || budget.Remaining != 920 {
		t.Fatalf("Budget = %+v, want eighty used", budget)
	}
	if stats := w.Stats(); stats.Settled != 8 {
		t.Fatalf("Stats = %+v, want eight settled tickets", stats)
	}
}

// Query scenarios expose live tickets, usage and pending counts.
func TestListsUsageAndPendingTrackLiveState(t *testing.T) {
	policy := devicePolicy()
	policy.MaxPerDevice = 2
	w := impl.NewDeviceBindingWindow(policy)
	phone := bindDevice(t, w, "phone-list", 3, 40, 90)
	bindDevice(t, w, "watch-list", 2, 60, 120)
	if _, err := w.Settle(phone.TicketID, 10); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	devices := w.ListDevices()
	if len(devices) != 2 || devices[0].DeviceID != "phone-list" || devices[1].DeviceID != "watch-list" {
		t.Fatalf("ListDevices = %+v, want both devices in identifier order", devices)
	}
	tickets := w.ListTickets("phone-list")
	if len(tickets) != 1 || tickets[0].TicketID != phone.TicketID || tickets[0].Consumed != 10 {
		t.Fatalf("ListTickets = %+v, want the partially settled phone ticket", tickets)
	}
	usage, err := w.Usage("phone-list")
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	if usage.DeviceID != "phone-list" || usage.Tickets != 1 || usage.Reserved != 40 || usage.Settled != 10 || usage.Remaining != 30 {
		t.Fatalf("Usage = %+v, want ten of forty settled", usage)
	}
	if w.Pending() != 2 {
		t.Fatalf("Pending() = %d, want two live tickets", w.Pending())
	}
	if window := w.WindowInfo(); window.Devices != 2 || window.Tickets != 2 || window.Admitted != 2 || window.Settled != 0 {
		t.Fatalf("WindowInfo = %+v, want two live tickets and no settled ticket", window)
	}
}

// Wide scale: admission and verification must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideDeviceWindowMeetsLatencyAndMemoryBudget(t *testing.T) {
	const maxCompare = 24
	for _, total := range []int{40000, 80000} {
		policy := impl.BindingPolicy{
			MaxDevices:    total,
			MaxTickets:    total,
			MaxPerDevice:  1,
			BindingBudget: total * 4,
			MaxTrust:      10,
			MaxWindow:     1 << 30,
			MaxCompares:   maxCompare,
		}
		w := impl.NewDeviceBindingWindow(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			deviceID := fmt.Sprintf("device-%07d", i)
			if _, err := w.Admit(deviceID, i%10, 2, 1000); err != nil {
				t.Fatalf("%d tickets: Admit(%q): %v", total, deviceID, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 72<<20 {
			t.Fatalf("%d tickets use %d bytes, want at most 72 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			ticketID := fmt.Sprintf("device-%07d#1", i%total)
			start := time.Now()
			view, err := w.Settle(ticketID, 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d tickets: Settle(%q): %v", total, ticketID, err)
			}
			if view.Compared <= 0 || view.Compared > maxCompare {
				t.Fatalf("%d tickets: Settle compared %d records, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 380*time.Microsecond {
			t.Fatalf("%d tickets p99 settle = %v, want at most 380us", total, p99)
		}
		if stats := w.Stats(); stats.Tickets != total || stats.Admitted != int64(total) {
			t.Fatalf("%d tickets: Stats = %+v, want every ticket counted", total, stats)
		}
	}
}
