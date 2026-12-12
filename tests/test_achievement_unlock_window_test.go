package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-game-achievement-unlock-window"
)

func unlockPolicy() impl.UnlockPolicy {
	return impl.UnlockPolicy{
		MaxAchievements: 8,
		MaxEvents:       64,
		WindowSpan:      30,
		Threshold:       3,
		CompareBudget:   16,
	}
}

func admitEvent(t *testing.T, w *impl.AchievementUnlockWindow, achievement, event string, weight int, at int64) impl.ProgressTicket {
	t.Helper()
	ticket, err := w.Admit(achievement, event, weight, at)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d): %v", achievement, event, weight, at, err)
	}
	return ticket
}

func settleTicket(t *testing.T, w *impl.AchievementUnlockWindow, ticketID string, at int64) impl.UnlockReceipt {
	t.Helper()
	receipt, err := w.Settle(ticketID, at)
	if err != nil {
		t.Fatalf("Settle(%q,%d): %v", ticketID, at, err)
	}
	return receipt
}

func TestApplyPolicyAdoptsUnlockBounds(t *testing.T) {
	w := impl.NewAchievementUnlockWindow(unlockPolicy())
	want := impl.UnlockPolicy{
		MaxAchievements: 10,
		MaxEvents:       80,
		WindowSpan:      40,
		Threshold:       5,
		CompareBudget:   12,
	}
	if err := w.ApplyPolicy(want); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := w.Policy(); got != want {
		t.Fatalf("Policy() = %+v, want %+v", got, want)
	}
	noAchievements := want
	noAchievements.MaxAchievements = 0
	if err := w.ApplyPolicy(noAchievements); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyPolicy with zero achievements = %v, want ErrInvalidArgument", err)
	}
	noEvents := want
	noEvents.MaxEvents = 0
	if err := w.ApplyPolicy(noEvents); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyPolicy with zero events = %v, want ErrInvalidArgument", err)
	}
	noSpan := want
	noSpan.WindowSpan = -1
	if err := w.ApplyPolicy(noSpan); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyPolicy with a negative window span = %v, want ErrInvalidArgument", err)
	}
	noThreshold := want
	noThreshold.Threshold = 0
	if err := w.ApplyPolicy(noThreshold); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyPolicy with a zero threshold = %v, want ErrInvalidArgument", err)
	}
	noCompare := want
	noCompare.CompareBudget = 0
	if err := w.ApplyPolicy(noCompare); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ApplyPolicy with a zero compare budget = %v, want ErrInvalidArgument", err)
	}
	if got := w.Policy(); got != want {
		t.Fatalf("Policy() after rejected replacements = %+v, want %+v", got, want)
	}
	if list := w.ListAchievements(); len(list) != 0 {
		t.Fatalf("ListAchievements() = %+v, want none", list)
	}
	if got := w.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
}

func TestAdmitAccumulatesProgress(t *testing.T) {
	w := impl.NewAchievementUnlockWindow(unlockPolicy())
	ticket := admitEvent(t, w, "first-blood", "kill-1", 1, 5)
	want := impl.ProgressTicket{
		TicketID:      "first-blood/kill-1",
		AchievementID: "first-blood",
		EventID:       "kill-1",
		Weight:        1,
		Seq:           1,
		Generation:    1,
	}
	if ticket != want {
		t.Fatalf("Admit = %+v, want %+v", ticket, want)
	}
	view, ok := w.AchievementInfo("first-blood")
	if !ok || view.Progress != 1 || view.Settled != 0 || view.Events != 1 || view.Pending != 1 || view.Deadline != 35 {
		t.Fatalf("AchievementInfo = %+v/%v, want one pending event with an open window", view, ok)
	}
	if view.State != "open" || view.Unlocked || view.Generation != 1 {
		t.Fatalf("AchievementInfo = %+v, want an open locked window", view)
	}
	second := admitEvent(t, w, "first-blood", "kill-2", 2, 6)
	if second.Seq != 2 || second.TicketID != "first-blood/kill-2" {
		t.Fatalf("second Admit = %+v, want the second event of the window", second)
	}
	if progress, ok := w.Progress("first-blood"); !ok || progress != 3 {
		t.Fatalf("Progress = %d/%v, want 3", progress, ok)
	}
	if deadline, ok := w.WindowDeadline("first-blood"); !ok || deadline != 35 {
		t.Fatalf("WindowDeadline = %d/%v, want 35", deadline, ok)
	}
	if list := w.ListAchievements(); len(list) != 1 || list[0].Progress != 3 {
		t.Fatalf("ListAchievements() = %+v, want one window with progress 3", list)
	}
}

func TestAdmitRejectsDuplicateEvent(t *testing.T) {
	w := impl.NewAchievementUnlockWindow(unlockPolicy())
	admitEvent(t, w, "first-blood", "kill-1", 1, 0)
	if _, err := w.Admit("first-blood", "kill-1", 1, 1); !errors.Is(err, impl.ErrEventDuplicate) {
		t.Fatalf("repeated event key = %v, want ErrEventDuplicate", err)
	}
	if _, err := w.Admit("", "kill-2", 1, 1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty achievement = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("first-blood", "", 1, 1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty event = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("first-blood", "kill-2", 0, 1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero weight = %v, want ErrInvalidArgument", err)
	}
	if progress, ok := w.Progress("first-blood"); !ok || progress != 1 {
		t.Fatalf("Progress after rejections = %d/%v, want 1", progress, ok)
	}
	if stats := w.Stats(); stats.Admitted != 1 || stats.Rejected != 4 || stats.Achievements != 1 {
		t.Fatalf("Stats() = %+v, want one admitted and four rejected", stats)
	}
}

func TestAdmitRejectsFrozenAchievement(t *testing.T) {
	w := impl.NewAchievementUnlockWindow(unlockPolicy())
	admitEvent(t, w, "first-blood", "kill-1", 1, 0)
	view, err := w.FreezeState("first-blood")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if view.State != "frozen" || view.Progress != 1 || view.Pending != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen window keeping its progress", view)
	}
	if _, err := w.Admit("first-blood", "kill-2", 1, 1); !errors.Is(err, impl.ErrAchievementFrozen) {
		t.Fatalf("Admit on a frozen window = %v, want ErrAchievementFrozen", err)
	}
	if _, err := w.Settle("first-blood/kill-1", 2); !errors.Is(err, impl.ErrAchievementFrozen) {
		t.Fatalf("Settle on a frozen window = %v, want ErrAchievementFrozen", err)
	}
	if _, err := w.FreezeState("ghost"); !errors.Is(err, impl.ErrAchievementMissing) {
		t.Fatalf("FreezeState on an unknown achievement = %v, want ErrAchievementMissing", err)
	}
	if _, err := w.FreezeState("first-blood"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("FreezeState on a frozen window = %v, want ErrInvalidArgument", err)
	}
	thawed, err := w.ThawState("first-blood")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.State != "open" {
		t.Fatalf("ThawState = %+v, want an open window", thawed)
	}
	if _, err := w.ThawState("first-blood"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ThawState on an open window = %v, want ErrInvalidArgument", err)
	}
	admitEvent(t, w, "first-blood", "kill-2", 1, 3)
	if stats := w.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 2 || stats.Rejected != 5 {
		t.Fatalf("Stats() = %+v, want one freeze, one thaw, two admissions and five rejections", stats)
	}
}

func TestAdmitRejectsClosedWindow(t *testing.T) {
	w := impl.NewAchievementUnlockWindow(unlockPolicy())
	admitEvent(t, w, "first-blood", "kill-1", 1, 5)
	if _, err := w.Admit("first-blood", "kill-2", 1, 36); !errors.Is(err, impl.ErrWindowClosed) {
		t.Fatalf("event past the deadline = %v, want ErrWindowClosed", err)
	}
	report, err := w.Expire(40)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if report.Closed != 1 || report.Unlocked != 0 || report.Achievements != 1 || report.Events != 1 {
		t.Fatalf("Expire = %+v, want one closed window below the threshold", report)
	}
	view, ok := w.AchievementInfo("first-blood")
	if !ok || view.State != "closed" || view.Progress != 1 || view.Unlocked {
		t.Fatalf("AchievementInfo after expiry = %+v/%v, want a closed locked window", view, ok)
	}
	if _, err := w.Admit("first-blood", "kill-3", 1, 41); !errors.Is(err, impl.ErrWindowClosed) {
		t.Fatalf("event after window closure = %v, want ErrWindowClosed", err)
	}
	if stats := w.Stats(); stats.Closed != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want one closure and two rejections", stats)
	}
}

func TestAdmitRespectsProgressBudget(t *testing.T) {
	policy := unlockPolicy()
	policy.MaxEvents = 4
	w := impl.NewAchievementUnlockWindow(policy)
	admitEvent(t, w, "first-blood", "kill-1", 2, 0)
	admitEvent(t, w, "first-blood", "kill-2", 2, 1)
	if _, err := w.Admit("first-blood", "kill-3", 1, 2); !errors.Is(err, impl.ErrProgressBudget) {
		t.Fatalf("event above the progress budget = %v, want ErrProgressBudget", err)
	}
	if progress, ok := w.Progress("first-blood"); !ok || progress != 4 {
		t.Fatalf("Progress after the rejected event = %d/%v, want 4", progress, ok)
	}
	if stats := w.Stats(); stats.Admitted != 2 || stats.Rejected != 1 || stats.Events != 2 {
		t.Fatalf("Stats() = %+v, want two admitted and one rejected", stats)
	}
}

func TestSettleUnlocksOnceThresholdReached(t *testing.T) {
	w := impl.NewAchievementUnlockWindow(unlockPolicy())
	admitEvent(t, w, "first-blood", "kill-1", 1, 0)
	admitEvent(t, w, "first-blood", "kill-2", 2, 1)
	first := settleTicket(t, w, "first-blood/kill-1", 2)
	if first.Unlocked || first.Progress != 1 || first.Threshold != 3 {
		t.Fatalf("first Settle = %+v, want one settled point below the threshold", first)
	}
	second := settleTicket(t, w, "first-blood/kill-2", 3)
	want := impl.UnlockReceipt{
		AchievementID: "first-blood",
		TicketID:      "first-blood#unlock",
		Unlocked:      true,
		Progress:      3,
		Threshold:     3,
		Generation:    1,
		At:            3,
	}
	if second != want {
		t.Fatalf("second Settle = %+v, want %+v", second, want)
	}
	stored, ok := w.Unlocked("first-blood")
	if !ok || stored != want {
		t.Fatalf("Unlocked = %+v/%v, want the unlock ticket", stored, ok)
	}
	if stats := w.Stats(); stats.Settled != 2 || stats.Unlocked != 1 {
		t.Fatalf("Stats() = %+v, want two settlements and one unlock", stats)
	}
}

func TestSettleConsumesTicketOnce(t *testing.T) {
	w := impl.NewAchievementUnlockWindow(unlockPolicy())
	admitEvent(t, w, "first-blood", "kill-1", 1, 0)
	settleTicket(t, w, "first-blood/kill-1", 1)
	if _, err := w.Settle("first-blood/kill-1", 2); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("second Settle = %v, want ErrTicketSettled", err)
	}
	if _, err := w.Settle("first-blood/ghost", 2); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("Settle on an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if tickets, err := w.TicketsFor("first-blood"); err != nil || len(tickets) != 1 || !tickets[0].Settled {
		t.Fatalf("TicketsFor = %+v/%v, want one settled ticket", tickets, err)
	}
	if pending, err := w.Pending("first-blood"); err != nil || len(pending) != 0 {
		t.Fatalf("Pending = %+v/%v, want none", pending, err)
	}
	if count, ok := w.PendingCount("first-blood"); !ok || count != 0 {
		t.Fatalf("PendingCount = %d/%v, want 0", count, ok)
	}
	if stats := w.Stats(); stats.Settled != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats() = %+v, want one settlement and two rejections", stats)
	}
}

func TestSettleKeepsSingleUnlockTicket(t *testing.T) {
	w := impl.NewAchievementUnlockWindow(unlockPolicy())
	for i := 1; i <= 4; i++ {
		admitEvent(t, w, "first-blood", fmt.Sprintf("kill-%d", i), 1, int64(i))
	}
	for i := 1; i <= 3; i++ {
		settleTicket(t, w, fmt.Sprintf("first-blood/kill-%d", i), int64(i+10))
	}
	extra := settleTicket(t, w, "first-blood/kill-4", 14)
	if extra.Unlocked || extra.Progress != 4 {
		t.Fatalf("Settle after the unlock = %+v, want no second unlock", extra)
	}
	unlock, ok := w.Unlocked("first-blood")
	if !ok || unlock.Progress != 3 || unlock.TicketID != "first-blood#unlock" {
		t.Fatalf("Unlocked = %+v/%v, want the single threshold unlock ticket", unlock, ok)
	}
	view, ok := w.AchievementInfo("first-blood")
	if !ok || !view.Unlocked || view.Settled != 4 || view.Progress != 4 || view.Pending != 0 {
		t.Fatalf("AchievementInfo = %+v/%v, want a fully settled unlocked window", view, ok)
	}
	if _, err := w.Admit("first-blood", "kill-5", 1, 20); !errors.Is(err, impl.ErrWindowClosed) {
		t.Fatalf("Admit after the unlock = %v, want ErrWindowClosed", err)
	}
	if stats := w.Stats(); stats.Settled != 4 || stats.Unlocked != 1 {
		t.Fatalf("Stats() = %+v, want four settlements and one unlock", stats)
	}
}

func TestExpireClosesWindowAndUnlocks(t *testing.T) {
	policy := unlockPolicy()
	policy.WindowSpan = 10
	policy.Threshold = 2
	w := impl.NewAchievementUnlockWindow(policy)
	admitEvent(t, w, "first-blood", "kill-1", 2, 5)
	kept, err := w.Expire(14)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if kept.Closed != 0 || kept.Unlocked != 0 || kept.Achievements != 1 {
		t.Fatalf("Expire before the deadline = %+v, want the window kept", kept)
	}
	closed, err := w.Expire(15)
	if err != nil {
		t.Fatalf("second Expire: %v", err)
	}
	if closed.Closed != 1 || closed.Unlocked != 1 || closed.Events != 1 {
		t.Fatalf("second Expire = %+v, want the window closed and unlocked", closed)
	}
	unlock, ok := w.Unlocked("first-blood")
	if !ok || !unlock.Unlocked || unlock.Progress != 2 || unlock.At != 15 {
		t.Fatalf("Unlocked after expiry = %+v/%v, want the close unlock ticket", unlock, ok)
	}
	if view, ok := w.AchievementInfo("first-blood"); !ok || view.State != "closed" || !view.Unlocked {
		t.Fatalf("AchievementInfo after expiry = %+v/%v, want a closed unlocked window", view, ok)
	}
	if stats := w.Stats(); stats.Closed != 1 || stats.Unlocked != 1 {
		t.Fatalf("Stats() = %+v, want one closure and one unlock", stats)
	}
}

func TestFreezeStatePausesAccumulation(t *testing.T) {
	w := impl.NewAchievementUnlockWindow(unlockPolicy())
	admitEvent(t, w, "first-blood", "kill-1", 3, 0)
	if _, err := w.FreezeState("first-blood"); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if _, err := w.Admit("first-blood", "kill-2", 1, 1); !errors.Is(err, impl.ErrAchievementFrozen) {
		t.Fatalf("Admit while frozen = %v, want ErrAchievementFrozen", err)
	}
	if _, err := w.Settle("first-blood/kill-1", 2); !errors.Is(err, impl.ErrAchievementFrozen) {
		t.Fatalf("Settle while frozen = %v, want ErrAchievementFrozen", err)
	}
	if _, err := w.FreezeState("first-blood"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("FreezeState on a frozen window = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.ThawState("first-blood"); err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if _, err := w.ThawState("first-blood"); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("ThawState on an open window = %v, want ErrInvalidArgument", err)
	}
	receipt := settleTicket(t, w, "first-blood/kill-1", 5)
	if !receipt.Unlocked || receipt.Progress != 3 {
		t.Fatalf("Settle after thaw = %+v, want the threshold unlock", receipt)
	}
	if _, err := w.FreezeState("first-blood"); !errors.Is(err, impl.ErrWindowClosed) {
		t.Fatalf("FreezeState after the unlock = %v, want ErrWindowClosed", err)
	}
	if stats := w.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 1 || stats.Settled != 1 || stats.Rejected != 5 {
		t.Fatalf("Stats() = %+v, want one freeze, one thaw and five rejections", stats)
	}
}

func TestRotateAdvancesGeneration(t *testing.T) {
	w := impl.NewAchievementUnlockWindow(unlockPolicy())
	admitEvent(t, w, "first-blood", "kill-1", 1, 0)
	admitEvent(t, w, "boss-rush", "kill-1", 2, 0)
	report, err := w.Rotate(2)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if report.Generation != 2 || report.Closed != 2 || report.Achievements != 0 || report.Events != 0 {
		t.Fatalf("Rotate = %+v, want generation two with two flushed windows", report)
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
	ticket := admitEvent(t, w, "first-blood", "kill-1", 1, 3)
	if ticket.Seq != 1 || ticket.Generation != 2 {
		t.Fatalf("Admit after rotate = %+v, want the first event of generation two", ticket)
	}
	if stats := w.Stats(); stats.Rotated != 1 || stats.Events != 1 || stats.Admitted != 3 {
		t.Fatalf("Stats() = %+v, want one rotation and one live window", stats)
	}
}

func TestAchievementInfoAndListing(t *testing.T) {
	w := impl.NewAchievementUnlockWindow(unlockPolicy())
	admitEvent(t, w, "zeta", "event-1", 1, 0)
	admitEvent(t, w, "alpha", "event-1", 1, 0)
	admitEvent(t, w, "mid", "event-1", 1, 0)
	admitEvent(t, w, "mid", "event-2", 1, 1)
	list := w.ListAchievements()
	if len(list) != 3 {
		t.Fatalf("ListAchievements returned %d windows, want 3", len(list))
	}
	want := []string{"alpha", "mid", "zeta"}
	for i, id := range want {
		if list[i].AchievementID != id {
			t.Fatalf("ListAchievements[%d] = %q, want %q", i, list[i].AchievementID, id)
		}
	}
	if _, ok := w.AchievementInfo("ghost"); ok {
		t.Fatal("AchievementInfo reported an unknown achievement")
	}
	if _, ok := w.Progress("ghost"); ok {
		t.Fatal("Progress reported an unknown achievement")
	}
	if _, ok := w.WindowDeadline("ghost"); ok {
		t.Fatal("WindowDeadline reported an unknown achievement")
	}
	tickets, err := w.TicketsFor("mid")
	if err != nil || len(tickets) != 2 || tickets[0].TicketID != "mid/event-1" || tickets[1].TicketID != "mid/event-2" {
		t.Fatalf("TicketsFor = %+v/%v, want both mid tickets in order", tickets, err)
	}
	settleTicket(t, w, "mid/event-1", 2)
	if pending, err := w.Pending("mid"); err != nil || len(pending) != 1 || pending[0].EventID != "event-2" {
		t.Fatalf("Pending = %+v/%v, want only event-2", pending, err)
	}
	if count, ok := w.PendingCount("mid"); !ok || count != 1 {
		t.Fatalf("PendingCount = %d/%v, want 1", count, ok)
	}
	if count, ok := w.EventCount("mid"); !ok || count != 2 {
		t.Fatalf("EventCount = %d/%v, want 2", count, ok)
	}
	view, ok := w.AchievementInfo("mid")
	if !ok || view.Progress != 2 || view.Settled != 1 || view.Pending != 1 || view.Events != 2 {
		t.Fatalf("AchievementInfo(mid) = %+v/%v, want two events with one settled", view, ok)
	}
	if used, limit := w.CompareBudget(); limit != int64(unlockPolicy().CompareBudget) {
		t.Fatalf("CompareBudget limit = %d, want %d", limit, unlockPolicy().CompareBudget)
	} else if used < 0 || used > limit {
		t.Fatalf("CompareBudget used = %d, want 0..%d", used, limit)
	}
}

func TestConcurrentSettleDistinctTickets(t *testing.T) {
	policy := unlockPolicy()
	policy.Threshold = 8
	w := impl.NewAchievementUnlockWindow(policy)
	const writers = 8
	for i := 0; i < writers; i++ {
		admitEvent(t, w, "boss-rush", fmt.Sprintf("phase-%d", i), 1, 0)
	}
	var wg sync.WaitGroup
	errs := make([]error, writers)
	unlocks := make([]bool, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			receipt, err := w.Settle(fmt.Sprintf("boss-rush/phase-%d", n), 5)
			errs[n] = err
			unlocks[n] = receipt.Unlocked
		}(i)
	}
	wg.Wait()
	issued := 0
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Settle: %v", i, err)
		}
		if unlocks[i] {
			issued++
		}
	}
	if issued != 1 {
		t.Fatalf("unlock tickets issued = %d, want exactly 1", issued)
	}
	if unlock, ok := w.Unlocked("boss-rush"); !ok || unlock.Progress != 8 {
		t.Fatalf("Unlocked after the race = %+v/%v, want progress 8", unlock, ok)
	}
	if stats := w.Stats(); stats.Settled != writers || stats.Unlocked != 1 {
		t.Fatalf("Stats() = %+v, want %d settlements and one unlock", stats, writers)
	}
}

func TestCaptureRestoreRoundTripKeepsProgress(t *testing.T) {
	src := impl.NewAchievementUnlockWindow(unlockPolicy())
	admitEvent(t, src, "first-blood", "kill-1", 1, 5)
	admitEvent(t, src, "first-blood", "kill-2", 1, 6)
	admitEvent(t, src, "first-blood", "kill-3", 1, 7)
	settleTicket(t, src, "first-blood/kill-1", 8)
	payload, err := src.CaptureState()
	if err != nil {
		t.Fatalf("CaptureState: %v", err)
	}
	if len(payload) == 0 {
		t.Fatal("CaptureState returned an empty payload")
	}

	target := impl.NewAchievementUnlockWindow(impl.UnlockPolicy{MaxAchievements: 1, MaxEvents: 1, WindowSpan: 1, Threshold: 1, CompareBudget: 1})
	if err := target.RestoreState(payload); err != nil {
		t.Fatalf("RestoreState: %v", err)
	}
	if got := target.Policy(); got != src.Policy() {
		t.Fatalf("Policy after restore = %+v, want %+v", got, src.Policy())
	}
	if got := target.Generation(); got != src.Generation() {
		t.Fatalf("Generation after restore = %d, want %d", got, src.Generation())
	}
	view, ok := target.AchievementInfo("first-blood")
	if !ok || view.Progress != 3 || view.Settled != 1 || view.Pending != 2 || view.Deadline != 35 {
		t.Fatalf("AchievementInfo after restore = %+v/%v, want three events with one settled", view, ok)
	}
	if count, ok := target.PendingCount("first-blood"); !ok || count != 2 {
		t.Fatalf("PendingCount after restore = %d/%v, want 2", count, ok)
	}
	if stats := target.Stats(); stats.Admitted != 3 || stats.Settled != 1 || stats.Events != 3 {
		t.Fatalf("Stats after restore = %+v, want three admissions and one settlement", stats)
	}
	second := settleTicket(t, target, "first-blood/kill-2", 9)
	if second.Unlocked || second.Progress != 2 {
		t.Fatalf("Settle after restore = %+v, want progress 2 without an unlock", second)
	}
	third := settleTicket(t, target, "first-blood/kill-3", 10)
	if !third.Unlocked || third.TicketID != "first-blood#unlock" || third.Progress != 3 {
		t.Fatalf("threshold Settle after restore = %+v, want the unlock ticket", third)
	}
}

func TestRestoreRejectsMalformedPayloadAtomically(t *testing.T) {
	w := impl.NewAchievementUnlockWindow(unlockPolicy())
	admitEvent(t, w, "first-blood", "kill-1", 1, 0)
	payloads := [][]byte{
		nil,
		{},
		[]byte("not-an-unlock-window"),
		[]byte("{"),
		[]byte(`{"achievements":[],"tickets":[]}`),
	}
	for i, payload := range payloads {
		if err := w.RestoreState(payload); !errors.Is(err, impl.ErrBadState) {
			t.Fatalf("RestoreState(payload %d) = %v, want ErrBadState", i, err)
		}
		view, ok := w.AchievementInfo("first-blood")
		if !ok || view.Progress != 1 || view.Events != 1 || view.Pending != 1 {
			t.Fatalf("AchievementInfo after payload %d = %+v/%v, want the untouched window", i, view, ok)
		}
		if stats := w.Stats(); stats.Admitted != 1 || stats.Events != 1 {
			t.Fatalf("Stats after payload %d = %+v, want the untouched counters", i, stats)
		}
	}
}

func TestWideScaleUnlockCompares(t *testing.T) {
	policy := impl.UnlockPolicy{
		MaxAchievements: 6000,
		MaxEvents:       200000,
		WindowSpan:      1000,
		Threshold:       8,
		CompareBudget:   24,
	}
	w := impl.NewAchievementUnlockWindow(policy)
	const achievements = 6000
	const events = 50000

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)

	admitDurations := make([]time.Duration, 0, events)
	for i := 0; i < achievements; i++ {
		achievementID := fmt.Sprintf("achievement-%04d", i)
		count := 8
		if i < 2000 {
			count = 9
		}
		for n := 0; n < count; n++ {
			start := time.Now()
			ticket, err := w.Admit(achievementID, fmt.Sprintf("event-%02d", n), 1, 10)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%s: Admit: %v", achievementID, err)
			}
			if ticket.AchievementID != achievementID {
				t.Fatalf("%s: achievement = %q, want %q", achievementID, ticket.AchievementID, achievementID)
			}
			admitDurations = append(admitDurations, elapsed)
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 36<<20 {
		t.Fatalf("%d events use %d bytes, want at most 36 MiB", events, used)
	}

	sort.Slice(admitDurations, func(i, j int) bool { return admitDurations[i] < admitDurations[j] })
	p99 := admitDurations[len(admitDurations)*99/100-1]
	if p99 > 200*time.Microsecond {
		t.Fatalf("p99 admission = %v, want at most 200us", p99)
	}

	settled := 0
	for i := 0; i < achievements; i++ {
		achievementID := fmt.Sprintf("achievement-%04d", i)
		count := 8
		if i < 2000 {
			count = 9
		}
		for n := 0; n < count; n++ {
			ticketID := fmt.Sprintf("%s/event-%02d", achievementID, n)
			receipt, err := w.Settle(ticketID, 20)
			if err != nil {
				t.Fatalf("%s: Settle: %v", ticketID, err)
			}
			used, limit := w.CompareBudget()
			if limit != int64(policy.CompareBudget) {
				t.Fatalf("%s: compare limit = %d, want %d", ticketID, limit, policy.CompareBudget)
			}
			if used <= 0 || used > limit {
				t.Fatalf("%s: unlock check compared %d events, want 1..%d", ticketID, used, limit)
			}
			if n < 7 && receipt.Unlocked {
				t.Fatalf("%s: unlocked below the threshold", ticketID)
			}
			settled++
		}
		if unlock, ok := w.Unlocked(achievementID); !ok || unlock.Progress != policy.Threshold {
			t.Fatalf("%s: Unlocked = %+v/%v, want one threshold unlock", achievementID, unlock, ok)
		}
	}
	if settled != events {
		t.Fatalf("settled %d tickets, want %d", settled, events)
	}
	if stats := w.Stats(); stats.Admitted != events || stats.Settled != events || stats.Unlocked != achievements || stats.Events != events || stats.Achievements != achievements {
		t.Fatalf("Stats() = %+v, want %d events on %d achievements", stats, events, achievements)
	}
	if progress, ok := w.Progress("achievement-0000"); !ok || progress != 9 {
		t.Fatalf("Progress(achievement-0000) = %d/%v, want 9", progress, ok)
	}
}
