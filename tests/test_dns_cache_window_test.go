package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-infra-dns-cache-window"
)

func cachePolicy() impl.CachePolicy {
	return impl.CachePolicy{
		MaxEntries:  8,
		MaxTickets:  16,
		MaxPerName:  2,
		MinTTL:      5,
		MaxTTL:      600,
		TTLBudget:   20000,
		MaxCompares: 36,
	}
}

func admitName(t *testing.T, w *impl.DNSCacheWindow, name, zone string, addrs, ttl, deadline int) impl.CacheTicket {
	t.Helper()
	ticket, err := w.Admit(name, zone, addrs, ttl, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d,%d): %v", name, zone, addrs, ttl, deadline, err)
	}
	return ticket
}

// Admission scenarios: a resolution result reserves its ttl from the shared
// budget, repeated names are rejected, and the ttl range is enforced.
func TestApplyPolicyReplacesCacheBounds(t *testing.T) {
	w := impl.NewDNSCacheWindow(cachePolicy())
	next := impl.CachePolicy{
		MaxEntries:  12,
		MaxTickets:  24,
		MaxPerName:  3,
		MinTTL:      10,
		MaxTTL:      900,
		TTLBudget:   30000,
		MaxCompares: 48,
	}
	if err := w.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := w.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
}

func TestApplyPolicyRejectsInvalidBounds(t *testing.T) {
	w := impl.NewDNSCacheWindow(cachePolicy())
	cases := []impl.CachePolicy{
		{MaxEntries: 0, MaxTickets: 16, MaxPerName: 2, MinTTL: 5, MaxTTL: 600, TTLBudget: 20000, MaxCompares: 36},
		{MaxEntries: 8, MaxTickets: 0, MaxPerName: 2, MinTTL: 5, MaxTTL: 600, TTLBudget: 20000, MaxCompares: 36},
		{MaxEntries: 8, MaxTickets: 16, MaxPerName: 0, MinTTL: 5, MaxTTL: 600, TTLBudget: 20000, MaxCompares: 36},
		{MaxEntries: 8, MaxTickets: 16, MaxPerName: 2, MinTTL: 0, MaxTTL: 600, TTLBudget: 20000, MaxCompares: 36},
		{MaxEntries: 8, MaxTickets: 16, MaxPerName: 2, MinTTL: 300, MaxTTL: 100, TTLBudget: 20000, MaxCompares: 36},
		{MaxEntries: 8, MaxTickets: 16, MaxPerName: 2, MinTTL: 5, MaxTTL: 600, TTLBudget: 0, MaxCompares: 36},
		{MaxEntries: 8, MaxTickets: 16, MaxPerName: 2, MinTTL: 5, MaxTTL: 600, TTLBudget: 20000, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := w.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := w.Policy(); got != cachePolicy() {
		t.Fatalf("Policy = %+v, want the original bounds after every rejection", got)
	}
}

func TestAdmitInstallsResolutionEntry(t *testing.T) {
	w := impl.NewDNSCacheWindow(cachePolicy())
	ticket := admitName(t, w, "api.example.com", "edge-a", 3, 120, 300)
	if ticket.TicketID == "" || ticket.Name != "api.example.com" || ticket.Zone != "edge-a" {
		t.Fatalf("Admit = %+v, want a ticket for api.example.com in edge-a", ticket)
	}
	if ticket.TTL != 120 || ticket.Deadline != 300 || ticket.Generation != 1 || ticket.Settled {
		t.Fatalf("Admit = %+v, want a live ticket at generation one", ticket)
	}
	entry, ok := w.EntryInfo("api.example.com")
	if !ok || entry.Addrs != 3 || entry.ExpiresAt != 300 || entry.Tickets != 1 || entry.Frozen {
		t.Fatalf("EntryInfo = %+v/%v, want one resident entry", entry, ok)
	}
	if budget := w.Budget(); budget.Limit != 20000 || budget.Reserved != 120 || budget.Used != 0 || budget.Remaining != 19880 {
		t.Fatalf("Budget = %+v, want one hundred twenty reserved", budget)
	}
	if stats := w.Stats(); stats.Admitted != 1 || stats.Entries != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats = %+v, want one admitted resolution", stats)
	}
}

func TestAdmitRejectsDuplicateNameAndBadTTL(t *testing.T) {
	w := impl.NewDNSCacheWindow(cachePolicy())
	admitName(t, w, "api.example.com", "edge-a", 3, 120, 300)
	refreshed, err := w.Refresh("api.example.com", 80, 400)
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if refreshed.TicketID == "" || refreshed.Name != "api.example.com" || refreshed.TTL != 80 || refreshed.Deadline != 400 {
		t.Fatalf("Refresh = %+v, want a refresh ticket with ttl 80", refreshed)
	}
	if _, err := w.Refresh("api.example.com", 80, 400); !errors.Is(err, impl.ErrTicketExists) {
		t.Fatalf("refresh over the per-name ceiling = %v, want ErrTicketExists", err)
	}
	if _, err := w.Refresh("ghost.example.com", 80, 400); !errors.Is(err, impl.ErrNameMissing) {
		t.Fatalf("refresh of an unknown name = %v, want ErrNameMissing", err)
	}
	if _, err := w.Admit("api.example.com", "edge-a", 3, 60, 200); !errors.Is(err, impl.ErrEntryExists) {
		t.Fatalf("second resolution for the same name = %v, want ErrEntryExists", err)
	}
	if _, err := w.Admit("", "edge-a", 3, 60, 200); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty name = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("cdn.example.com", "", 3, 60, 200); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty zone = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("cdn.example.com", "edge-a", 0, 60, 200); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero addresses = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("cdn.example.com", "edge-a", 3, 4, 200); !errors.Is(err, impl.ErrTTLRange) {
		t.Fatalf("ttl below the policy minimum = %v, want ErrTTLRange", err)
	}
	if _, err := w.Admit("cdn.example.com", "edge-a", 3, 601, 200); !errors.Is(err, impl.ErrTTLRange) {
		t.Fatalf("ttl above the policy maximum = %v, want ErrTTLRange", err)
	}
	if _, err := w.Admit("cdn.example.com", "edge-a", 3, 60, 0); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("deadline at position zero = %v, want ErrDeadlineRange", err)
	}
	if stats := w.Stats(); stats.Rejected != 9 || stats.Admitted != 1 || stats.Refreshed != 1 {
		t.Fatalf("Stats = %+v, want nine rejections, one admission and one refresh", stats)
	}
}

// Resolution scenarios: entries answer inside the window, misses surface after
// the deadline, and refresh tickets carry their own budget.
func TestResolveHitsInsideTTLWindow(t *testing.T) {
	w := impl.NewDNSCacheWindow(cachePolicy())
	admitName(t, w, "api.example.com", "edge-a", 3, 120, 300)
	view, err := w.Resolve("api.example.com", 100)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if !view.Hit || view.Addrs != 3 || view.ExpiresAt != 300 || view.Generation != 1 {
		t.Fatalf("Resolve = %+v, want a hit with three addresses", view)
	}
	if view.Compared <= 0 || view.Compared > 36 {
		t.Fatalf("Resolve compared %d records, want 1..36", view.Compared)
	}
	if late, err := w.Resolve("api.example.com", 299); err != nil || !late.Hit {
		t.Fatalf("Resolve at 299 = %+v/%v, want a hit one tick before the deadline", late, err)
	}
	if stats := w.Stats(); stats.Resolved != 2 || stats.Hits != 2 || stats.Compares <= 0 {
		t.Fatalf("Stats = %+v, want two hits and non-zero comparisons", stats)
	}
	entry, ok := w.EntryInfo("api.example.com")
	if !ok || entry.Hits != 2 {
		t.Fatalf("EntryInfo = %+v/%v, want two recorded hits", entry, ok)
	}
}

func TestResolveMissesAfterExpiry(t *testing.T) {
	w := impl.NewDNSCacheWindow(cachePolicy())
	admitName(t, w, "api.example.com", "edge-a", 3, 120, 100)
	view, err := w.Resolve("api.example.com", 100)
	if err != nil {
		t.Fatalf("Resolve at the deadline: %v", err)
	}
	if view.Hit || view.Addrs != 0 {
		t.Fatalf("Resolve = %+v, want a miss at the deadline", view)
	}
	if _, err := w.Resolve("ghost.example.com", 100); !errors.Is(err, impl.ErrNameMissing) {
		t.Fatalf("resolve of an unknown name = %v, want ErrNameMissing", err)
	}
	if entry, ok := w.EntryInfo("api.example.com"); !ok || entry.ExpiresAt != 100 {
		t.Fatalf("EntryInfo = %+v/%v, want the entry still resident before expiry", entry, ok)
	}
	if stats := w.Stats(); stats.Hits != 0 || stats.Resolved != 1 {
		t.Fatalf("Stats = %+v, want one resolved miss", stats)
	}
}

func TestSettleConsumesTTLBudget(t *testing.T) {
	w := impl.NewDNSCacheWindow(cachePolicy())
	ticket := admitName(t, w, "api.example.com", "edge-a", 3, 100, 300)
	first, err := w.Settle(ticket.TicketID, 40)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Remaining != 60 || first.TTL != 100 || first.Name != "api.example.com" {
		t.Fatalf("Settle = %+v, want forty consumed and sixty left", first)
	}
	if first.Compared <= 0 || first.Compared > 36 {
		t.Fatalf("Settle compared %d records, want 1..36", first.Compared)
	}
	if budget := w.Budget(); budget.Used != 40 || budget.Reserved != 60 || budget.Remaining != 19900 {
		t.Fatalf("Budget = %+v, want forty used", budget)
	}
	second, err := w.Settle(ticket.TicketID, 60)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 {
		t.Fatalf("second Settle = %+v, want the ticket settled", second)
	}
	if settled, ok := w.TicketInfo(ticket.TicketID); !ok || !settled.Settled {
		t.Fatalf("TicketInfo = %+v/%v, want a settled ticket", settled, ok)
	}
	if budget := w.Budget(); budget.Used != 100 || budget.Reserved != 0 || budget.Remaining != 19900 {
		t.Fatalf("Budget = %+v, want one hundred used", budget)
	}
	if stats := w.Stats(); stats.Settled != 1 || stats.Compares <= 0 {
		t.Fatalf("Stats = %+v, want one settled ticket", stats)
	}
}

func TestSettleRejectsOverdraftAndReplay(t *testing.T) {
	w := impl.NewDNSCacheWindow(cachePolicy())
	ticket := admitName(t, w, "api.example.com", "edge-a", 3, 50, 300)
	if _, err := w.Settle(ticket.TicketID, 60); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the ticket ttl = %v, want ErrOverdraft", err)
	}
	if _, err := w.Settle(ticket.TicketID, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero settlement = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Settle("ghost#4", 10); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("settlement of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if _, err := w.Settle(ticket.TicketID, 50); err != nil {
		t.Fatalf("full settlement: %v", err)
	}
	if _, err := w.Settle(ticket.TicketID, 10); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("replayed settlement = %v, want ErrTicketSettled", err)
	}
	if budget := w.Budget(); budget.Used != 50 || budget.Reserved != 0 || budget.Remaining != 20000-50 {
		t.Fatalf("Budget = %+v, want fifty used after rejected retries", budget)
	}
}

// Expiry and rotation scenarios: deadlines evict entries, a rotation drops the
// previous generation, and a frozen zone keeps its entries resident.
func TestExpireEvictsAtDeadline(t *testing.T) {
	w := impl.NewDNSCacheWindow(cachePolicy())
	admitName(t, w, "short.example.com", "edge-a", 2, 80, 40)
	admitName(t, w, "long.example.com", "edge-a", 4, 120, 90)
	view := w.Expire(60)
	if view.Now != 60 || view.Entries != 1 || view.Tickets != 1 || view.Released != 80 {
		t.Fatalf("Expire = %+v, want one entry and eighty ttl released", view)
	}
	if _, ok := w.EntryInfo("short.example.com"); ok {
		t.Fatalf("EntryInfo(short.example.com) still reports the evicted entry")
	}
	if _, ok := w.EntryInfo("long.example.com"); !ok {
		t.Fatalf("EntryInfo(long.example.com) lost an entry inside its deadline")
	}
	if budget := w.Budget(); budget.Reserved != 120 || budget.Used != 0 || budget.Entries != 1 {
		t.Fatalf("Budget = %+v, want the evicted ttl back", budget)
	}
	if stats := w.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired entry", stats)
	}
}

func TestRotateDropsPreviousGenerationEntries(t *testing.T) {
	w := impl.NewDNSCacheWindow(cachePolicy())
	ticket := admitName(t, w, "api.example.com", "edge-a", 3, 100, 200)
	view := w.Rotate(200)
	if view.Generation != 2 || view.Released != 1 || view.Budget != 20000 {
		t.Fatalf("Rotate = %+v, want generation two and one released entry", view)
	}
	if w.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", w.Generation())
	}
	if _, err := w.Settle(ticket.TicketID, 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of an old-generation ticket = %v, want ErrStaleGeneration", err)
	}
	if entries := w.ListEntries(); len(entries) != 0 {
		t.Fatalf("ListEntries = %+v, want no entry in generation two", entries)
	}
	fresh := admitName(t, w, "api.example.com", "edge-a", 3, 60, 90)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
}

func TestFreezeThawExtendsCacheWindow(t *testing.T) {
	w := impl.NewDNSCacheWindow(cachePolicy())
	ticket := admitName(t, w, "api.example.com", "edge-a", 3, 60, 100)
	frozen, err := w.FreezeState("edge-a")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Zone != "edge-a" || frozen.Generation != 1 || frozen.Entries != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen zone at generation one", frozen)
	}
	if hit, err := w.Resolve("api.example.com", 500); err != nil || !hit.Hit {
		t.Fatalf("Resolve on a frozen zone = %+v/%v, want a hit past the deadline", hit, err)
	}
	if _, err := w.Refresh("api.example.com", 60, 600); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("refresh on a frozen zone = %v, want ErrFrozen", err)
	}
	if _, err := w.Settle(ticket.TicketID, 10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("settlement on a frozen zone = %v, want ErrFrozen", err)
	}
	if _, err := w.Admit("cdn.example.com", "edge-a", 2, 60, 600); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen zone = %v, want ErrFrozen", err)
	}
	if _, err := w.FreezeState("edge-a"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	thawed, err := w.ThawState("edge-a")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Zone != "edge-a" {
		t.Fatalf("ThawState = %+v, want a running zone", thawed)
	}
	if miss, err := w.Resolve("api.example.com", 500); err != nil || miss.Hit {
		t.Fatalf("Resolve after thaw = %+v/%v, want a miss past the deadline", miss, err)
	}
	if _, err := w.ThawState("edge-a"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := w.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and one admission", stats)
	}
}

// Recovery scenarios: a snapshot resumes on another instance and a malformed
// payload leaves the previous window untouched.
func TestSnapshotRestoreKeepsCacheState(t *testing.T) {
	w := impl.NewDNSCacheWindow(cachePolicy())
	api := admitName(t, w, "api.example.com", "edge-a", 3, 120, 300)
	admitName(t, w, "cdn.example.com", "edge-b", 2, 80, 200)
	if _, err := w.Settle(api.TicketID, 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	payload, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(payload) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	target := impl.NewDNSCacheWindow(impl.CachePolicy{})
	if err := target.Restore(payload); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 {
		t.Fatalf("restored generation = %d, want 1", target.Generation())
	}
	if budget := target.Budget(); budget.Reserved != 160 || budget.Used != 40 || budget.Remaining != 19800 {
		t.Fatalf("Budget after restore = %+v, want forty used", budget)
	}
	if entry, ok := target.EntryInfo("api.example.com"); !ok || entry.ExpiresAt != 300 || entry.Tickets != 1 {
		t.Fatalf("EntryInfo after restore = %+v/%v, want the api entry", entry, ok)
	}
	if view, err := target.Resolve("api.example.com", 150); err != nil || !view.Hit || view.Addrs != 3 {
		t.Fatalf("Resolve after restore = %+v/%v, want a hit", view, err)
	}
	if _, err := target.Refresh("cdn.example.com", 60, 400); err != nil {
		t.Fatalf("Refresh after restore: %v", err)
	}
	if budget := target.Budget(); budget.Reserved != 140 || budget.Used != 40 {
		t.Fatalf("Budget after refresh = %+v, want sixty more reserved", budget)
	}
}

func TestSnapshotRestoreRejectsBadPayloadAtomically(t *testing.T) {
	w := impl.NewDNSCacheWindow(cachePolicy())
	ticket := admitName(t, w, "api.example.com", "edge-a", 3, 100, 200)
	payload, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewDNSCacheWindow(cachePolicy())
	if err := target.Restore(payload); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, bad := range [][]byte{nil, {}, []byte("not-a-cache-window"), []byte("{")} {
		if err := target.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Tickets != 1 || budget.Reserved != 100 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous window", i, budget)
		}
		if restored, ok := target.TicketInfo(ticket.TicketID); !ok || restored.Settled {
			t.Fatalf("TicketInfo after rejected payload %d = %+v/%v, want the live ticket", i, restored, ok)
		}
	}
}

// Concurrency scenarios use different names; the same name is exercised only
// by sequential refresh tests.
func TestConcurrentDistinctNamesResolveIndependently(t *testing.T) {
	w := impl.NewDNSCacheWindow(cachePolicy())
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = w.Admit(fmt.Sprintf("name-%02d.example.com", n), "edge-a", 2, 100, 300)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if entries := w.ListEntries(); len(entries) != writers {
		t.Fatalf("ListEntries = %d entries, want %d", len(entries), writers)
	}
	if budget := w.Budget(); budget.Tickets != writers || budget.Reserved != writers*100 {
		t.Fatalf("Budget = %+v, want %d reserved tickets", budget, writers)
	}
	if stats := w.Stats(); stats.Admitted != int64(writers) {
		t.Fatalf("Stats = %+v, want %d admissions", stats, writers)
	}
}

// Wide scale: admission and resolution must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideCacheWindowMeetsMemoryAndCompareBudget(t *testing.T) {
	const maxCompare = 36
	const probes = 2000
	for _, total := range []int{60000, 120000} {
		policy := impl.CachePolicy{
			MaxEntries:  total,
			MaxTickets:  total,
			MaxPerName:  1,
			MinTTL:      5,
			MaxTTL:      600,
			TTLBudget:   total * 100,
			MaxCompares: maxCompare,
		}
		w := impl.NewDNSCacheWindow(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		admissions := make([]time.Duration, 0, total)
		for i := 0; i < total; i++ {
			start := time.Now()
			if _, err := w.Admit(fmt.Sprintf("name-%07d.example.com", i), "edge-a", 3, 100, 1000); err != nil {
				t.Fatalf("%d entries: Admit: %v", total, err)
			}
			admissions = append(admissions, time.Since(start))
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 48<<20 {
			t.Fatalf("%d entries use %d bytes, want at most 48 MiB", total, used)
		}
		sort.Slice(admissions, func(i, j int) bool { return admissions[i] < admissions[j] })
		if p99 := admissions[len(admissions)*99/100-1]; p99 > 180*time.Microsecond {
			t.Fatalf("%d entries admit p99 = %v, want at most 180us", total, p99)
		}

		lookups := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			start := time.Now()
			view, err := w.Resolve(fmt.Sprintf("name-%07d.example.com", i), 500)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d entries: Resolve(%d): %v", total, i, err)
			}
			if !view.Hit || view.Compared <= 0 || view.Compared > maxCompare {
				t.Fatalf("%d entries: Resolve = %+v, want a hit comparing 1..%d records", total, view, maxCompare)
			}
			lookups = append(lookups, elapsed)
		}
		sort.Slice(lookups, func(i, j int) bool { return lookups[i] < lookups[j] })
		if p99 := lookups[len(lookups)*99/100-1]; p99 > 180*time.Microsecond {
			t.Fatalf("%d entries resolve p99 = %v, want at most 180us", total, p99)
		}
		if stats := w.Stats(); stats.Entries != total || stats.Admitted != int64(total) {
			t.Fatalf("%d entries: Stats = %+v, want every entry counted", total, stats)
		}
	}
}
