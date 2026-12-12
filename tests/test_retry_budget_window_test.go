package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-infra-retry-budget-window"
)

func testRetryPolicy() impl.RetryPolicy {
	return impl.RetryPolicy{
		MaxWindows: 6,
		MaxBudget:  100,
		MaxTickets: 12,
		WindowTTL:  200,
		TicketTTL:  80,
	}
}

func mustAdmitRetry(t *testing.T, window *impl.RetryBudgetWindow, route string, now int64) impl.RetryTicket {
	t.Helper()
	ticket, err := window.Admit(route, now)
	if err != nil {
		t.Fatalf("Admit(%s) failed: %v", route, err)
	}
	return ticket
}

// 场景：策略
func TestApplyPolicyReplacesWindowBounds(t *testing.T) {
	window := impl.NewRetryBudgetWindow(testRetryPolicy())
	next := impl.RetryPolicy{
		MaxWindows: 9,
		MaxBudget:  150,
		MaxTickets: 18,
		WindowTTL:  300,
		TicketTTL:  120,
	}
	if err := window.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy failed: %v", err)
	}
	if got := window.Policy(); got != next {
		t.Fatalf("Policy() = %+v, want %+v", got, next)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	window := impl.NewRetryBudgetWindow(testRetryPolicy())
	cases := []impl.RetryPolicy{
		{MaxWindows: 0, MaxBudget: 100, MaxTickets: 12, WindowTTL: 200, TicketTTL: 80},
		{MaxWindows: 6, MaxBudget: 0, MaxTickets: 12, WindowTTL: 200, TicketTTL: 80},
		{MaxWindows: 6, MaxBudget: 100, MaxTickets: 0, WindowTTL: 200, TicketTTL: 80},
		{MaxWindows: 6, MaxBudget: 100, MaxTickets: 12, WindowTTL: 0, TicketTTL: 80},
		{MaxWindows: 6, MaxBudget: 100, MaxTickets: 12, WindowTTL: 200, TicketTTL: 0},
	}
	for i, policy := range cases {
		if err := window.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) error = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := window.Policy(); got != testRetryPolicy() {
		t.Fatalf("Policy() = %+v, want the original policy after every rejection", got)
	}
}

// 场景：准入
func TestAdmitReservesBudget(t *testing.T) {
	window := impl.NewRetryBudgetWindow(testRetryPolicy())
	ticket := mustAdmitRetry(t, window, "route-a", 1000)
	if ticket.Phase != impl.TicketReserved || ticket.Generation != 1 ||
		ticket.Attempt != 1 || ticket.ExpiresAt != 1080 {
		t.Fatalf("ticket = %+v, want a reserved generation-1 ticket expiring at 1080", ticket)
	}
	if ticket.TicketID == "" || ticket.Route != "route-a" {
		t.Fatalf("ticket = %+v, want it bound to route-a", ticket)
	}
	view, ok := window.WindowOf("route-a")
	if !ok || view.Phase != impl.WindowActive || view.Generation != 1 ||
		view.Budget != 100 || view.Used != 0 || view.Reserved != 1 ||
		view.Tickets != 1 || view.ExpiresAt != 1200 {
		t.Fatalf("window = %+v/%v, want the active window holding one reservation", view, ok)
	}
	if window.WindowCount() != 1 || window.TicketCount() != 1 || window.PendingTickets() != 1 {
		t.Fatalf("counts = %d/%d/%d, want 1/1/1",
			window.WindowCount(), window.TicketCount(), window.PendingTickets())
	}
	if left := window.BudgetLeft("route-a"); left != 99 {
		t.Fatalf("BudgetLeft() = %d, want 99 after one reservation", left)
	}
	if ids := window.RouteIDs(); len(ids) != 1 || ids[0] != "route-a" {
		t.Fatalf("RouteIDs() = %v, want [route-a]", ids)
	}
	if stats := window.Stats(); stats.Admits != 1 || stats.Pending != 1 {
		t.Fatalf("stats = %+v, want one admit and one pending ticket", stats)
	}
}

func TestAdmitRejectsFrozenWindow(t *testing.T) {
	window := impl.NewRetryBudgetWindow(testRetryPolicy())
	if err := window.FreezeState(1000); err != nil {
		t.Fatalf("FreezeState failed: %v", err)
	}
	if !window.Frozen() {
		t.Fatalf("Frozen() = false after FreezeState")
	}
	if _, err := window.Admit("route-b", 1000); !errors.Is(err, impl.ErrWindowFrozen) {
		t.Fatalf("admission on a frozen window error = %v, want ErrWindowFrozen", err)
	}
	if window.WindowCount() != 0 || window.TicketCount() != 0 {
		t.Fatalf("counts = %d/%d, want zero after the rejected admission",
			window.WindowCount(), window.TicketCount())
	}
	if stats := window.Stats(); stats.Freezes != 1 || stats.Rejections != 1 {
		t.Fatalf("stats = %+v, want one freeze and one rejection", stats)
	}
}

func TestAdmitRejectsExhaustedBudget(t *testing.T) {
	policy := testRetryPolicy()
	policy.MaxBudget = 1
	window := impl.NewRetryBudgetWindow(policy)
	mustAdmitRetry(t, window, "route-c", 1000)
	if _, err := window.Admit("route-c", 1000); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("admission over the budget error = %v, want ErrBudgetExhausted", err)
	}
	view, ok := window.WindowOf("route-c")
	if !ok || view.Reserved != 1 || view.Used != 0 || view.Tickets != 1 {
		t.Fatalf("window = %+v/%v, want the single reservation unchanged", view, ok)
	}
	if window.BudgetLeft("route-c") != 0 {
		t.Fatalf("BudgetLeft() = %d, want 0 after the rejected admission", window.BudgetLeft("route-c"))
	}
}

func TestAdmitRejectsWindowQuota(t *testing.T) {
	policy := testRetryPolicy()
	policy.MaxWindows = 1
	window := impl.NewRetryBudgetWindow(policy)
	mustAdmitRetry(t, window, "route-d", 1000)
	if _, err := window.Admit("route-e", 1000); !errors.Is(err, impl.ErrWindowQuota) {
		t.Fatalf("admission for a new route error = %v, want ErrWindowQuota", err)
	}
	if window.WindowCount() != 1 {
		t.Fatalf("WindowCount() = %d, want 1 after the rejected route", window.WindowCount())
	}
}

func TestAdmitRejectsTicketQuota(t *testing.T) {
	policy := testRetryPolicy()
	policy.MaxTickets = 1
	window := impl.NewRetryBudgetWindow(policy)
	mustAdmitRetry(t, window, "route-f", 1000)
	if _, err := window.Admit("route-f", 1000); !errors.Is(err, impl.ErrTicketQuota) {
		t.Fatalf("admission over the ticket ceiling error = %v, want ErrTicketQuota", err)
	}
	if window.TicketCount() != 1 || window.PendingTickets() != 1 {
		t.Fatalf("counts = %d/%d, want one ticket after the rejection",
			window.TicketCount(), window.PendingTickets())
	}
}

// 场景：结算
func TestSettleConsumesReservedBudget(t *testing.T) {
	window := impl.NewRetryBudgetWindow(testRetryPolicy())
	ticket := mustAdmitRetry(t, window, "route-g", 1000)
	view, err := window.Settle(ticket.TicketID, 1010)
	if err != nil {
		t.Fatalf("Settle failed: %v", err)
	}
	if view.Used != 1 || view.Reserved != 0 || view.Phase != impl.WindowActive {
		t.Fatalf("window = %+v, want one spent unit and no reservation", view)
	}
	stored, ok := window.TicketOf(ticket.TicketID)
	if !ok || stored.Phase != impl.TicketSettled {
		t.Fatalf("ticket = %+v/%v, want the settled ticket", stored, ok)
	}
	if window.PendingTickets() != 0 || window.BudgetLeft("route-g") != 99 {
		t.Fatalf("pending %d left %d, want 0/99 after settlement",
			window.PendingTickets(), window.BudgetLeft("route-g"))
	}
	if stats := window.Stats(); stats.Settles != 1 {
		t.Fatalf("stats = %+v, want one settlement", stats)
	}
}

func TestSettleRejectsUnknownTicket(t *testing.T) {
	window := impl.NewRetryBudgetWindow(testRetryPolicy())
	if _, err := window.Settle("ticket-missing", 1010); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("settle of an unknown ticket error = %v, want ErrTicketMissing", err)
	}
	if window.TicketCount() != 0 || window.WindowCount() != 0 {
		t.Fatalf("counts = %d/%d, want zero after the rejected settlement",
			window.TicketCount(), window.WindowCount())
	}
}

// 场景：到期与轮换
func TestExpireReleasesReservedBudget(t *testing.T) {
	window := impl.NewRetryBudgetWindow(testRetryPolicy())
	ticket := mustAdmitRetry(t, window, "route-h", 1000)
	expired, err := window.Expire(1081)
	if err != nil {
		t.Fatalf("Expire failed: %v", err)
	}
	if expired != 1 {
		t.Fatalf("Expire() = %d, want 1 expired ticket", expired)
	}
	view, ok := window.WindowOf("route-h")
	if !ok || view.Reserved != 0 || view.Used != 0 || view.Phase != impl.WindowActive {
		t.Fatalf("window = %+v/%v, want the active window with the reservation released", view, ok)
	}
	if window.BudgetLeft("route-h") != 100 || window.PendingTickets() != 0 {
		t.Fatalf("left %d pending %d, want 100/0 after expiry",
			window.BudgetLeft("route-h"), window.PendingTickets())
	}
	if stored, ok := window.TicketOf(ticket.TicketID); !ok || stored.Phase != impl.TicketExpired {
		t.Fatalf("ticket = %+v/%v, want the expired ticket", stored, ok)
	}
	if stats := window.Stats(); stats.Expirations != 1 {
		t.Fatalf("stats = %+v, want one expiry", stats)
	}
}

func TestRotateResetsWindowGeneration(t *testing.T) {
	window := impl.NewRetryBudgetWindow(testRetryPolicy())
	stale := mustAdmitRetry(t, window, "route-i", 1000)
	spent := mustAdmitRetry(t, window, "route-j", 1000)
	if _, err := window.Settle(spent.TicketID, 1010); err != nil {
		t.Fatalf("Settle failed: %v", err)
	}
	generation, err := window.Rotate(1500)
	if err != nil {
		t.Fatalf("Rotate failed: %v", err)
	}
	if generation != 2 || window.Generation() != 2 {
		t.Fatalf("generation = %d/%d, want 2 after one rotation", generation, window.Generation())
	}
	view, ok := window.WindowOf("route-i")
	if !ok || view.Generation != 2 || view.Used != 0 || view.Reserved != 0 || view.ExpiresAt != 1700 {
		t.Fatalf("window = %+v/%v, want a fresh generation-2 window expiring at 1700", view, ok)
	}
	if _, err := window.Settle(stale.TicketID, 1505); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of a stale ticket error = %v, want ErrStaleGeneration", err)
	}
	fresh := mustAdmitRetry(t, window, "route-i", 1505)
	if fresh.Generation != 2 || fresh.ExpiresAt != 1585 || fresh.Attempt != 1 {
		t.Fatalf("ticket = %+v, want a generation-2 ticket expiring at 1585", fresh)
	}
	if stats := window.Stats(); stats.Rotations != 1 || stats.Stale != 1 {
		t.Fatalf("stats = %+v, want one rotation and one stale rejection", stats)
	}
}

// 场景：冻结与恢复
func TestFreezeThenThawResumesAdmission(t *testing.T) {
	window := impl.NewRetryBudgetWindow(testRetryPolicy())
	if err := window.FreezeState(1000); err != nil {
		t.Fatalf("FreezeState failed: %v", err)
	}
	if _, err := window.Admit("route-k", 1005); !errors.Is(err, impl.ErrWindowFrozen) {
		t.Fatalf("admission during the freeze error = %v, want ErrWindowFrozen", err)
	}
	if err := window.ThawState(1010); err != nil {
		t.Fatalf("ThawState failed: %v", err)
	}
	if window.Frozen() {
		t.Fatalf("Frozen() = true after ThawState")
	}
	ticket := mustAdmitRetry(t, window, "route-k", 1010)
	if ticket.Generation != 1 || ticket.ExpiresAt != 1090 {
		t.Fatalf("ticket = %+v, want a generation-1 ticket expiring at 1090", ticket)
	}
	if stats := window.Stats(); stats.Freezes != 1 || stats.Thaws != 1 {
		t.Fatalf("stats = %+v, want one freeze and one thaw", stats)
	}
}

func TestSnapshotRestorePreservesWindowState(t *testing.T) {
	policy := testRetryPolicy()
	window := impl.NewRetryBudgetWindow(policy)
	settled := mustAdmitRetry(t, window, "route-l", 1000)
	if _, err := window.Settle(settled.TicketID, 1010); err != nil {
		t.Fatalf("Settle failed: %v", err)
	}
	mustAdmitRetry(t, window, "route-m", 1020)
	if err := window.FreezeState(1030); err != nil {
		t.Fatalf("FreezeState failed: %v", err)
	}
	data := window.Snapshot()
	if len(data) == 0 {
		t.Fatalf("Snapshot() returned an empty payload")
	}
	restored := impl.NewRetryBudgetWindow(policy)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !restored.Frozen() || restored.Generation() != window.Generation() {
		t.Fatalf("restored frozen %v generation %d, want frozen %v generation %d",
			restored.Frozen(), restored.Generation(), window.Frozen(), window.Generation())
	}
	if restored.WindowCount() != 2 || restored.TicketCount() != 2 || restored.PendingTickets() != 1 {
		t.Fatalf("restored counts = %d/%d/%d, want 2/2/1",
			restored.WindowCount(), restored.TicketCount(), restored.PendingTickets())
	}
	spent, ok := restored.WindowOf("route-l")
	if !ok || spent.Used != 1 || spent.Reserved != 0 || spent.ExpiresAt != 1200 {
		t.Fatalf("restored spent window = %+v/%v, want one spent unit", spent, ok)
	}
	live, ok := restored.WindowOf("route-m")
	if !ok || live.Used != 0 || live.Reserved != 1 || live.ExpiresAt != 1220 {
		t.Fatalf("restored live window = %+v/%v, want one reservation", live, ok)
	}
	if restored.BudgetLeft("route-l") != 99 || restored.BudgetLeft("route-m") != 99 {
		t.Fatalf("restored budget left = %d/%d, want 99/99",
			restored.BudgetLeft("route-l"), restored.BudgetLeft("route-m"))
	}
	if stats := restored.Stats(); stats.Admits != 2 || stats.Settles != 1 {
		t.Fatalf("restored stats = %+v, want two admits and one settlement", stats)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	window := impl.NewRetryBudgetWindow(testRetryPolicy())
	cases := [][]byte{
		nil,
		[]byte("{"),
		[]byte(`{"generation":`),
	}
	for i, data := range cases {
		if err := window.Restore(data); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("case %d: Restore error = %v, want ErrBadSnapshot", i, err)
		}
	}
	if window.WindowCount() != 0 || window.TicketCount() != 0 {
		t.Fatalf("counts = %d/%d, want the window untouched by malformed payloads",
			window.WindowCount(), window.TicketCount())
	}
}

// 场景：并发
func TestConcurrentDistinctRoutesAdmit(t *testing.T) {
	policy := testRetryPolicy()
	policy.MaxWindows = 8
	window := impl.NewRetryBudgetWindow(policy)
	const workers = 8
	var wg sync.WaitGroup
	errs := make([]error, workers)
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = window.Admit(fmt.Sprintf("route-%02d", i), 1000)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("admission %d failed: %v", i, err)
		}
	}
	if window.WindowCount() != workers || window.PendingTickets() != workers {
		t.Fatalf("counts = %d/%d, want %d windows and tickets",
			window.WindowCount(), window.PendingTickets(), workers)
	}
	if stats := window.Stats(); stats.Admits != workers {
		t.Fatalf("stats = %+v, want %d admits", stats, workers)
	}
}

// 场景：宽规模
func TestAdmissionLatencyAtWideScale(t *testing.T) {
	policy := impl.RetryPolicy{
		MaxWindows: 3000,
		MaxBudget:  1 << 40,
		MaxTickets: 96000,
		WindowTTL:  1 << 40,
		TicketTTL:  1 << 40,
	}
	window := impl.NewRetryBudgetWindow(policy)
	const admissions = 96000
	durations := make([]time.Duration, 0, admissions)
	for i := 0; i < admissions; i++ {
		begin := time.Now()
		_, err := window.Admit(fmt.Sprintf("route-%04d", i%3000), 1000)
		if err != nil {
			t.Fatalf("admission %d failed: %v", i, err)
		}
		durations = append(durations, time.Since(begin))
	}
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	p99 := durations[len(durations)*99/100]
	if p99 > 200*time.Microsecond {
		t.Fatalf("p99 = %v, want at most 200us over %d admissions", p99, admissions)
	}
	if stats := window.Stats(); stats.Compared > int64(32*admissions) {
		t.Fatalf("compared %d records, want at most %d", stats.Compared, 32*admissions)
	}
	var mem runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&mem)
	if mem.HeapAlloc > 72<<20 {
		t.Fatalf("heap = %d bytes, want at most 72MB", mem.HeapAlloc)
	}
}
