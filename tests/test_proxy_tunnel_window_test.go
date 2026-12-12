package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-infra-proxy-tunnel-window"
)

func tunnelPolicy() impl.TunnelPolicy {
	return impl.TunnelPolicy{
		MaxTunnels:   8,
		MaxTickets:   16,
		MaxPerTunnel: 1,
		IdleBudget:   1200,
		MaxWindow:    600,
		MaxCompares:  64,
	}
}

func openTunnel(t *testing.T, w *impl.ProxyTunnelWindow, tunnelID, peer string, window, deadline int) impl.TicketView {
	t.Helper()
	ticket, err := w.Admit(tunnelID, peer, window, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d): %v", tunnelID, peer, window, deadline, err)
	}
	return ticket
}

// Policy and admission scenarios: bounds are replaced atomically and one
// heartbeat ticket is issued per tunnel on the current generation.
func TestApplyPolicyReplacesTunnelBounds(t *testing.T) {
	w := impl.NewProxyTunnelWindow(tunnelPolicy())
	next := impl.TunnelPolicy{
		MaxTunnels:   12,
		MaxTickets:   24,
		MaxPerTunnel: 2,
		IdleBudget:   1800,
		MaxWindow:    900,
		MaxCompares:  96,
	}
	if err := w.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := w.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	w := impl.NewProxyTunnelWindow(tunnelPolicy())
	cases := []impl.TunnelPolicy{
		{MaxTunnels: 0, MaxTickets: 16, MaxPerTunnel: 1, IdleBudget: 1200, MaxWindow: 600, MaxCompares: 64},
		{MaxTunnels: 8, MaxTickets: 0, MaxPerTunnel: 1, IdleBudget: 1200, MaxWindow: 600, MaxCompares: 64},
		{MaxTunnels: 8, MaxTickets: 16, MaxPerTunnel: 0, IdleBudget: 1200, MaxWindow: 600, MaxCompares: 64},
		{MaxTunnels: 8, MaxTickets: 16, MaxPerTunnel: 1, IdleBudget: 0, MaxWindow: 600, MaxCompares: 64},
		{MaxTunnels: 8, MaxTickets: 16, MaxPerTunnel: 1, IdleBudget: 1200, MaxWindow: 0, MaxCompares: 64},
		{MaxTunnels: 8, MaxTickets: 16, MaxPerTunnel: 1, IdleBudget: 1200, MaxWindow: 600, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := w.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := w.Policy(); got != tunnelPolicy() {
		t.Fatalf("Policy = %+v, want the original bounds after every rejection", got)
	}
}

func TestAdmitOpensTunnelAndReservesIdle(t *testing.T) {
	w := impl.NewProxyTunnelWindow(tunnelPolicy())
	ticket := openTunnel(t, w, "edge-a", "10.0.0.7:443", 120, 90)
	if ticket.TicketID == "" || ticket.TunnelID != "edge-a" || ticket.Window != 120 {
		t.Fatalf("Admit = %+v, want a live heartbeat ticket with a 120 tick window", ticket)
	}
	if ticket.Consumed != 0 || ticket.Deadline != 90 || ticket.Generation != 1 || ticket.Settled {
		t.Fatalf("Admit = %+v, want a fresh generation one ticket at deadline 90", ticket)
	}
	tunnel, ok := w.TunnelInfo("edge-a")
	if !ok || tunnel.Peer != "10.0.0.7:443" || tunnel.Idle != 120 || tunnel.Tickets != 1 {
		t.Fatalf("TunnelInfo = %+v/%v, want one live tunnel with its idle window", tunnel, ok)
	}
	budget := w.Budget()
	if budget.Limit != 1200 || budget.Used != 0 || budget.Remaining != 1200 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the untouched idle budget", budget)
	}
	if stats := w.Stats(); stats.Admitted != 1 || stats.Tunnels != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats = %+v, want one admitted tunnel", stats)
	}
	pending, err := w.PendingTickets("edge-a")
	if err != nil {
		t.Fatalf("PendingTickets: %v", err)
	}
	if len(pending) != 1 || pending[0].TicketID != ticket.TicketID {
		t.Fatalf("PendingTickets = %+v, want the admitted ticket", pending)
	}
}

func TestAdmitRejectsDuplicateTunnelAndBadRanges(t *testing.T) {
	w := impl.NewProxyTunnelWindow(tunnelPolicy())
	openTunnel(t, w, "edge-b", "10.0.0.8:443", 80, 60)
	if _, err := w.Admit("edge-b", "10.0.0.9:443", 40, 60); !errors.Is(err, impl.ErrTicketCap) {
		t.Fatalf("second heartbeat on the same tunnel = %v, want ErrTicketCap", err)
	}
	if _, err := w.Admit("edge-c", "10.0.0.10:443", 0, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero idle window = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("edge-c", "10.0.0.10:443", 40, 0); !errors.Is(err, impl.ErrWindowRange) {
		t.Fatalf("deadline at tick zero = %v, want ErrWindowRange", err)
	}
	if _, err := w.Admit("edge-c", "10.0.0.10:443", 40, 601); !errors.Is(err, impl.ErrWindowRange) {
		t.Fatalf("deadline past the policy window = %v, want ErrWindowRange", err)
	}
	if _, err := w.Admit("", "10.0.0.10:443", 40, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty tunnel identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("edge-c", "", 40, 60); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty peer address = %v, want ErrInvalidArgument", err)
	}
	if tunnel, ok := w.TunnelInfo("edge-c"); ok || tunnel.Tickets != 0 {
		t.Fatalf("TunnelInfo after rejected admissions = %+v/%v, want no tunnel", tunnel, ok)
	}
	if stats := w.Stats(); stats.Rejected != 6 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want six rejections and one admission", stats)
	}
}

// Settlement scenarios: idle window is charged to the shared budget exactly
// once, overdrafts and replays leave the budget alone.
func TestSettleChargesSharedIdleBudget(t *testing.T) {
	w := impl.NewProxyTunnelWindow(tunnelPolicy())
	ticket := openTunnel(t, w, "edge-d", "10.0.0.11:443", 100, 90)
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
	if budget := w.Budget(); budget.Used != 40 || budget.Remaining != 1160 {
		t.Fatalf("Budget = %+v, want forty used", budget)
	}
	second, err := w.Settle(ticket.TicketID, 60)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || !second.Ticket.Settled {
		t.Fatalf("second Settle = %+v, want the ticket settled", second)
	}
	if budget := w.Budget(); budget.Used != 100 || budget.Remaining != 1100 {
		t.Fatalf("Budget = %+v, want one hundred used", budget)
	}
	if stats := w.Stats(); stats.Settled != 1 || stats.Compares <= 0 {
		t.Fatalf("Stats = %+v, want one settled ticket and non-zero comparisons", stats)
	}
}

func TestSettleRejectsOverdraftAndReplay(t *testing.T) {
	w := impl.NewProxyTunnelWindow(tunnelPolicy())
	ticket := openTunnel(t, w, "edge-e", "10.0.0.12:443", 50, 60)
	if _, err := w.Settle(ticket.TicketID, 70); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the ticket window = %v, want ErrOverdraft", err)
	}
	if _, err := w.Settle("ghost#1", 10); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("settlement of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if _, err := w.Settle(ticket.TicketID, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero settlement = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Settle(ticket.TicketID, 50); err != nil {
		t.Fatalf("full settlement: %v", err)
	}
	if _, err := w.Settle(ticket.TicketID, 10); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("replayed settlement = %v, want ErrTicketSettled", err)
	}
	if budget := w.Budget(); budget.Used != 50 || budget.Remaining != 1150 {
		t.Fatalf("Budget = %+v, want fifty used after rejected retries", budget)
	}
}

// Window maintenance scenarios: renewal moves the deadline, release returns
// the unsettled idle window, and expiry closes silent tunnels.
func TestRenewWindowMovesDeadlineInsidePolicy(t *testing.T) {
	w := impl.NewProxyTunnelWindow(tunnelPolicy())
	ticket := openTunnel(t, w, "edge-f", "10.0.0.13:443", 45, 60)
	renewed, err := w.RenewWindow(ticket.TicketID, 120)
	if err != nil {
		t.Fatalf("RenewWindow: %v", err)
	}
	if renewed.Deadline != 120 || renewed.TicketID != ticket.TicketID {
		t.Fatalf("RenewWindow = %+v, want the deadline moved to 120", renewed)
	}
	if _, err := w.RenewWindow(ticket.TicketID, 601); !errors.Is(err, impl.ErrWindowRange) {
		t.Fatalf("renewal past the policy window = %v, want ErrWindowRange", err)
	}
	if _, err := w.RenewWindow("ghost#1", 120); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("renewal of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if tunnel, ok := w.TunnelInfo("edge-f"); !ok || tunnel.Idle != 45 {
		t.Fatalf("TunnelInfo = %+v/%v, want the idle window unchanged by renewal", tunnel, ok)
	}
}

func TestReleaseTunnelReturnsIdleWindow(t *testing.T) {
	w := impl.NewProxyTunnelWindow(tunnelPolicy())
	ticket := openTunnel(t, w, "edge-g", "10.0.0.14:443", 70, 90)
	released, err := w.ReleaseTunnel("edge-g")
	if err != nil {
		t.Fatalf("ReleaseTunnel: %v", err)
	}
	if released.TunnelID != "edge-g" || released.Idle != 70 {
		t.Fatalf("ReleaseTunnel = %+v, want the released tunnel", released)
	}
	if _, ok := w.TunnelInfo("edge-g"); ok {
		t.Fatalf("TunnelInfo(%q) still reports the released tunnel", "edge-g")
	}
	if _, ok := w.TicketInfo(ticket.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports a ticket of the released tunnel", ticket.TicketID)
	}
	if budget := w.Budget(); budget.Used != 0 || budget.Remaining != 1200 {
		t.Fatalf("Budget = %+v, want the release to return the idle window", budget)
	}
	if _, err := w.ReleaseTunnel("edge-g"); !errors.Is(err, impl.ErrTunnelMissing) {
		t.Fatalf("released tunnel repeated = %v, want ErrTunnelMissing", err)
	}
}

func TestExpireClosesIdleTunnels(t *testing.T) {
	w := impl.NewProxyTunnelWindow(tunnelPolicy())
	short := openTunnel(t, w, "edge-h", "10.0.0.15:443", 30, 40)
	long := openTunnel(t, w, "edge-i", "10.0.0.16:443", 70, 90)
	view := w.Expire(60)
	if view.Now != 60 || view.Tunnels != 1 || view.Tickets != 1 || view.Released != 30 {
		t.Fatalf("Expire = %+v, want one tunnel and thirty idle ticks released", view)
	}
	if _, ok := w.TicketInfo(short.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the expired ticket", short.TicketID)
	}
	if _, ok := w.TunnelInfo("edge-h"); ok {
		t.Fatalf("TunnelInfo(%q) still reports the expired tunnel", "edge-h")
	}
	if _, ok := w.TicketInfo(long.TicketID); !ok {
		t.Fatalf("TicketInfo(%q) lost a ticket inside its deadline", long.TicketID)
	}
	if budget := w.Budget(); budget.Used != 0 || budget.Remaining != 1200 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the released idle window back", budget)
	}
	if stats := w.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired tunnel", stats)
	}
}

func TestRotateDropsPreviousGenerationTickets(t *testing.T) {
	w := impl.NewProxyTunnelWindow(tunnelPolicy())
	ticket := openTunnel(t, w, "edge-j", "10.0.0.17:443", 80, 120)
	view := w.Rotate(120)
	if view.Generation != 2 || view.Released != 1 || view.Budget != 1200 {
		t.Fatalf("Rotate = %+v, want generation two and one released ticket", view)
	}
	if w.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", w.Generation())
	}
	if _, err := w.Settle(ticket.TicketID, 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-generation ticket = %v, want ErrStaleGeneration", err)
	}
	if budget := w.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1200 {
		t.Fatalf("Budget = %+v, want a clean generation two budget", budget)
	}
	fresh := openTunnel(t, w, "edge-j", "10.0.0.17:443", 50, 90)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
}

func TestFreezeThawStopsTunnelAdmission(t *testing.T) {
	w := impl.NewProxyTunnelWindow(tunnelPolicy())
	frozen, err := w.FreezeState("edge-drain")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "edge-drain" || frozen.Generation != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen window set at generation one", frozen)
	}
	if _, err := w.Admit("edge-k", "10.0.0.18:443", 40, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	thawed, err := w.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" {
		t.Fatalf("ThawState = %+v, want a running window set", thawed)
	}
	ticket := openTunnel(t, w, "edge-k", "10.0.0.18:443", 40, 60)
	if ticket.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want generation one", ticket)
	}
	if _, err := w.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := w.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and one admission", stats)
	}
}

// Recovery scenarios: a snapshot resumes on another instance and a malformed
// payload leaves the previous window untouched.
func TestSnapshotRestoreKeepsTunnelState(t *testing.T) {
	w := impl.NewProxyTunnelWindow(tunnelPolicy())
	first := openTunnel(t, w, "edge-l", "10.0.0.19:443", 100, 90)
	second := openTunnel(t, w, "edge-m", "10.0.0.20:443", 60, 120)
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

	target := impl.NewProxyTunnelWindow(impl.TunnelPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if budget := target.Budget(); budget.Used != 40 || budget.Remaining != 1160 || budget.Limit != 1200 {
		t.Fatalf("Budget after restore = %+v, want forty used", budget)
	}
	if ticket, ok := target.TicketInfo(first.TicketID); !ok || ticket.Consumed != 40 || ticket.Settled {
		t.Fatalf("TicketInfo after restore = %+v/%v, want forty consumed and still live", ticket, ok)
	}
	if _, err := target.Settle(second.TicketID, 60); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Remaining != 1100 {
		t.Fatalf("Budget after restoring settlement = %+v, want one hundred used", budget)
	}
}

func TestSnapshotRestoreRejectsBadPayloadAtomically(t *testing.T) {
	w := impl.NewProxyTunnelWindow(tunnelPolicy())
	ticket := openTunnel(t, w, "edge-n", "10.0.0.21:443", 100, 90)
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewProxyTunnelWindow(tunnelPolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-tunnel-window"), []byte("{")} {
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

// Concurrency scenarios use distinct tunnel keys; the same tunnel key is
// exercised only by sequential admission tests.
func TestConcurrentDistinctTunnelsAdmitIndependently(t *testing.T) {
	w := impl.NewProxyTunnelWindow(tunnelPolicy())
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = w.Admit(fmt.Sprintf("tunnel-%02d", n), fmt.Sprintf("10.1.0.%d:443", n+1), 10, 60)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if tunnels := w.ListTunnels(); len(tunnels) != writers {
		t.Fatalf("ListTunnels = %+v, want %d tunnels", tunnels, writers)
	}
	if budget := w.Budget(); budget.Tickets != writers || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want %d live tickets and no settlement", budget, writers)
	}
}

// Wide scale: admission and settlement must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideTunnelWindowMeetsLatencyAndMemoryBudget(t *testing.T) {
	const maxCompare = 18
	for _, total := range []int{40000, 80000} {
		policy := impl.TunnelPolicy{
			MaxTunnels:   total,
			MaxTickets:   total,
			MaxPerTunnel: 1,
			IdleBudget:   total * 3,
			MaxWindow:    1 << 30,
			MaxCompares:  maxCompare,
		}
		w := impl.NewProxyTunnelWindow(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			tunnelID := fmt.Sprintf("tunnel-%07d", i)
			if _, err := w.Admit(tunnelID, fmt.Sprintf("10.2.%d.%d:443", i/250, i%250+1), 2, 1000); err != nil {
				t.Fatalf("%d tickets: Admit(%q): %v", total, tunnelID, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 56<<20 {
			t.Fatalf("%d tickets use %d bytes, want at most 56 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			ticketID := fmt.Sprintf("tunnel-%07d#1", i%total)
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
		if p99 > 260*time.Microsecond {
			t.Fatalf("%d tickets p99 settle = %v, want at most 260us", total, p99)
		}
		if _, limit := w.CompareBudget(); limit != maxCompare {
			t.Fatalf("%d tickets: CompareBudget limit = %d, want %d", total, limit, maxCompare)
		}
		if stats := w.Stats(); stats.Tickets != total || stats.Admitted != int64(total) {
			t.Fatalf("%d tickets: Stats = %+v, want every ticket counted", total, stats)
		}
	}
}
