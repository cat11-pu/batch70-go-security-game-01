package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-game-quest-event-window"
)

func questPolicy() impl.WindowPolicy {
	return impl.WindowPolicy{
		MaxQuests:       8,
		MaxEvents:       32,
		MaxPerQuest:     8,
		AggregateBudget: 1000,
		MaxSeq:          100000,
		MaxDeadline:     600,
		MaxCompares:     256,
	}
}

func admitEvent(t *testing.T, w *impl.QuestEventWindow, questID, eventID string, weight, deadline int) impl.EventView {
	t.Helper()
	view, err := w.Admit(questID, eventID, weight, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d): %v", questID, eventID, weight, deadline, err)
	}
	return view
}

// Admission scenarios: sequence assignment, duplicate rejection, and the
// per-window ceiling.
func TestAdmitAssignsSequenceWithinQuestWindow(t *testing.T) {
	w := impl.NewQuestEventWindow(questPolicy())
	first := admitEvent(t, w, "chain-a", "kill-01", 30, 120)
	if first.QuestID != "chain-a" || first.EventID != "kill-01" || first.Seq != 1 || first.Weight != 30 || first.Generation != 1 || first.Aggregated {
		t.Fatalf("Admit = %+v, want a live first ticket at generation one", first)
	}
	if first.Deadline != 120 {
		t.Fatalf("Admit = %+v, want the requested deadline", first)
	}
	second := admitEvent(t, w, "chain-a", "kill-02", 50, 120)
	if second.Seq != 2 {
		t.Fatalf("second Admit = %+v, want sequence two", second)
	}
	quest, ok := w.QuestInfo("chain-a")
	if !ok || quest.Events != 2 || quest.Seq != 2 || quest.Aggregated != 0 || quest.Progress != 0 || quest.Generation != 1 {
		t.Fatalf("QuestInfo = %+v/%v, want two live events and no progress", quest, ok)
	}
	weighted, err := w.SetQuestWeight("chain-a", 3)
	if err != nil {
		t.Fatalf("SetQuestWeight: %v", err)
	}
	if weighted.Weight != 3 || weighted.Events != 2 {
		t.Fatalf("SetQuestWeight = %+v, want the weight replaced", weighted)
	}
	if budget := w.Budget(); budget.Limit != 1000 || budget.Used != 0 || budget.Remaining != 1000 || budget.Events != 2 {
		t.Fatalf("Budget = %+v, want the untouched aggregate budget", budget)
	}
	if stats := w.Stats(); stats.Admitted != 2 || stats.Quests != 1 || stats.Events != 2 {
		t.Fatalf("Stats = %+v, want two admitted events", stats)
	}
}

func TestAdmitRejectsDuplicateEventAndBadWeight(t *testing.T) {
	w := impl.NewQuestEventWindow(questPolicy())
	admitEvent(t, w, "chain-a", "kill-01", 30, 120)
	if _, err := w.Admit("chain-a", "kill-01", 20, 120); !errors.Is(err, impl.ErrEventExists) {
		t.Fatalf("duplicate event = %v, want ErrEventExists", err)
	}
	if _, err := w.Admit("chain-a", "kill-02", 0, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero weight = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("", "kill-02", 10, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty quest identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("chain-a", "kill-02", 10, 0); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("deadline at frame zero = %v, want ErrDeadlineRange", err)
	}
	if _, err := w.Admit("chain-a", "kill-02", 10, 601); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("deadline past the policy window = %v, want ErrDeadlineRange", err)
	}
	if quest, ok := w.QuestInfo("chain-a"); !ok || quest.Events != 1 || quest.Seq != 1 {
		t.Fatalf("QuestInfo after rejected events = %+v/%v, want the untouched window", quest, ok)
	}
	if stats := w.Stats(); stats.Rejected != 5 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want five rejections and one admission", stats)
	}
}

func TestAdmitRejectsEventOverQuestCap(t *testing.T) {
	policy := questPolicy()
	policy.MaxQuests = 2
	policy.MaxEvents = 4
	policy.MaxPerQuest = 2
	w := impl.NewQuestEventWindow(policy)
	admitEvent(t, w, "quest-a", "kill-01", 10, 120)
	admitEvent(t, w, "quest-a", "kill-02", 10, 120)
	if _, err := w.Admit("quest-a", "kill-03", 10, 120); !errors.Is(err, impl.ErrEventCap) {
		t.Fatalf("event over the per-quest ceiling = %v, want ErrEventCap", err)
	}
	admitEvent(t, w, "quest-b", "kill-01", 10, 120)
	if _, err := w.Admit("quest-c", "kill-01", 10, 120); !errors.Is(err, impl.ErrQuestCap) {
		t.Fatalf("third quest window = %v, want ErrQuestCap", err)
	}
	if _, ok := w.EventInfo("quest-a", "kill-03"); ok {
		t.Fatal("EventInfo reports a rejected event")
	}
	if quest, ok := w.QuestInfo("quest-a"); !ok || quest.Events != 2 {
		t.Fatalf("QuestInfo = %+v/%v, want two events", quest, ok)
	}
	if budget := w.Budget(); budget.Events != 3 || budget.Quests != 2 {
		t.Fatalf("Budget = %+v, want three events over two quests", budget)
	}
}

// Aggregation scenarios: forward-only sequences, budget conservation across
// quests, and unknown-window rejection.
func TestSettleAggregatesEventsUpToSequence(t *testing.T) {
	w := impl.NewQuestEventWindow(questPolicy())
	admitEvent(t, w, "chain-a", "kill-01", 30, 120)
	admitEvent(t, w, "chain-a", "kill-02", 50, 120)
	admitEvent(t, w, "chain-a", "kill-03", 20, 120)
	view, err := w.Settle("chain-a", 2)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if view.Aggregated != 2 || view.Weight != 80 || view.Seq != 2 || view.Remaining != 920 {
		t.Fatalf("Settle = %+v, want two events and eighty weight", view)
	}
	if view.Compared < 0 || view.Compared > 256 {
		t.Fatalf("Settle compared %d records, want 0..256", view.Compared)
	}
	quest, ok := w.QuestInfo("chain-a")
	if !ok || quest.Aggregated != 2 || quest.Progress != 80 || quest.Seq != 2 || quest.Events != 3 {
		t.Fatalf("QuestInfo = %+v/%v, want two aggregated events", quest, ok)
	}
	if budget := w.Budget(); budget.Used != 80 || budget.Remaining != 920 {
		t.Fatalf("Budget = %+v, want eighty used", budget)
	}
	second, err := w.Settle("chain-a", 3)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Aggregated != 1 || second.Weight != 20 || second.Remaining != 900 {
		t.Fatalf("second Settle = %+v, want the last event", second)
	}
	if budget := w.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget = %+v, want one hundred used", budget)
	}
	if stats := w.Stats(); stats.Aggregated != 3 || stats.Compares <= 0 {
		t.Fatalf("Stats = %+v, want three aggregated events and comparisons", stats)
	}
}

func TestSettleRejectsStaleSequenceAndReplay(t *testing.T) {
	w := impl.NewQuestEventWindow(questPolicy())
	admitEvent(t, w, "chain-a", "kill-01", 30, 120)
	admitEvent(t, w, "chain-a", "kill-02", 50, 120)
	admitEvent(t, w, "chain-a", "kill-03", 20, 120)
	if _, err := w.Settle("chain-a", 2); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if _, err := w.Settle("chain-a", 2); !errors.Is(err, impl.ErrStaleSeq) {
		t.Fatalf("replayed sequence = %v, want ErrStaleSeq", err)
	}
	if _, err := w.Settle("chain-a", 1); !errors.Is(err, impl.ErrStaleSeq) {
		t.Fatalf("sequence before the window = %v, want ErrStaleSeq", err)
	}
	if _, err := w.Settle("chain-a", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero sequence = %v, want ErrInvalidArgument", err)
	}
	if budget := w.Budget(); budget.Used != 80 || budget.Remaining != 920 {
		t.Fatalf("Budget = %+v, want eighty used after rejected repeats", budget)
	}
	if quest, ok := w.QuestInfo("chain-a"); !ok || quest.Progress != 80 || quest.Seq != 2 {
		t.Fatalf("QuestInfo after rejected repeats = %+v/%v, want the first aggregation", quest, ok)
	}
}

func TestSettleConservesBudgetAcrossQuests(t *testing.T) {
	policy := questPolicy()
	policy.AggregateBudget = 100
	w := impl.NewQuestEventWindow(policy)
	admitEvent(t, w, "quest-a", "kill-01", 60, 120)
	admitEvent(t, w, "quest-b", "kill-01", 60, 120)
	if _, err := w.Settle("quest-a", 1); err != nil {
		t.Fatalf("Settle(quest-a): %v", err)
	}
	if _, err := w.Settle("quest-b", 1); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("aggregation over the shared budget = %v, want ErrBudgetExhausted", err)
	}
	if quest, ok := w.QuestInfo("quest-b"); !ok || quest.Aggregated != 0 || quest.Progress != 0 {
		t.Fatalf("QuestInfo(quest-b) = %+v/%v, want no progress after the rejection", quest, ok)
	}
	if event, ok := w.EventInfo("quest-b", "kill-01"); !ok || event.Aggregated {
		t.Fatalf("EventInfo(quest-b) = %+v/%v, want the event still live", event, ok)
	}
	if budget := w.Budget(); budget.Used != 60 || budget.Remaining != 40 {
		t.Fatalf("Budget = %+v, want the first quest charged only", budget)
	}
}

func TestSettleRejectsUnknownQuest(t *testing.T) {
	w := impl.NewQuestEventWindow(questPolicy())
	if _, err := w.Settle("ghost", 1); !errors.Is(err, impl.ErrQuestMissing) {
		t.Fatalf("aggregation on an unknown quest = %v, want ErrQuestMissing", err)
	}
	if _, err := w.Settle("", 1); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("aggregation on an empty quest id = %v, want ErrInvalidArgument", err)
	}
	admitEvent(t, w, "chain-a", "kill-01", 30, 120)
	if _, err := w.Settle("chain-a", 5); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("sequence past the window = %v, want ErrInvalidArgument", err)
	}
	if budget := w.Budget(); budget.Used != 0 {
		t.Fatalf("Budget = %+v, want nothing charged by rejected aggregation", budget)
	}
}

// Expiry and rotation scenarios.
func TestExpireReleasesEventsAtDeadline(t *testing.T) {
	w := impl.NewQuestEventWindow(questPolicy())
	admitEvent(t, w, "short", "kill-01", 25, 40)
	admitEvent(t, w, "long", "kill-01", 45, 90)
	view := w.Expire(60)
	if view.Now != 60 || view.Events != 1 || view.Quests != 1 || view.Released != 25 {
		t.Fatalf("Expire = %+v, want one event and twenty-five weight released", view)
	}
	if _, ok := w.EventInfo("short", "kill-01"); ok {
		t.Fatal("EventInfo still reports the expired event")
	}
	if _, ok := w.EventInfo("long", "kill-01"); !ok {
		t.Fatal("EventInfo lost an event inside its deadline")
	}
	if budget := w.Budget(); budget.Used != 0 || budget.Events != 1 {
		t.Fatalf("Budget = %+v, want the released weight back", budget)
	}
	if stats := w.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired event", stats)
	}
}

func TestExpireLeavesFrozenWindows(t *testing.T) {
	w := impl.NewQuestEventWindow(questPolicy())
	admitEvent(t, w, "short", "kill-01", 25, 40)
	frozen, err := w.FreezeState("quest-cutscene")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "quest-cutscene" {
		t.Fatalf("FreezeState = %+v, want a frozen window", frozen)
	}
	if view := w.Expire(60); view.Events != 0 || view.Released != 0 {
		t.Fatalf("Expire on a frozen window = %+v, want nothing released", view)
	}
	if _, ok := w.EventInfo("short", "kill-01"); !ok {
		t.Fatal("Expire removed an event from a frozen window")
	}
	if _, err := w.ThawState("resume"); err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if view := w.Expire(60); view.Events != 1 || view.Released != 25 {
		t.Fatalf("Expire after thaw = %+v, want the expired event released", view)
	}
	if stats := w.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and one expiry", stats)
	}
}

func TestRotateAdvancesGenerationAndDropsOldEvents(t *testing.T) {
	w := impl.NewQuestEventWindow(questPolicy())
	admitEvent(t, w, "chain-a", "kill-01", 40, 120)
	view := w.Rotate(120)
	if view.Generation != 2 || view.Released != 1 || view.Budget != 1000 {
		t.Fatalf("Rotate = %+v, want generation two and one released event", view)
	}
	if w.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", w.Generation())
	}
	if _, err := w.Settle("chain-a", 1); !errors.Is(err, impl.ErrQuestMissing) {
		t.Fatalf("aggregation of an old quest window = %v, want ErrQuestMissing", err)
	}
	if _, ok := w.EventInfo("chain-a", "kill-01"); ok {
		t.Fatal("EventInfo still reports an event of the old generation")
	}
	fresh := admitEvent(t, w, "chain-a", "kill-02", 50, 90)
	if fresh.Generation != 2 || fresh.Seq != 1 {
		t.Fatalf("Admit after rotation = %+v, want a fresh sequence at generation two", fresh)
	}
	if budget := w.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want a clean generation two budget", budget)
	}
}

// Window maintenance scenarios: renew and release.
func TestRenewEventExtendsDeadline(t *testing.T) {
	w := impl.NewQuestEventWindow(questPolicy())
	admitEvent(t, w, "chain-a", "kill-01", 30, 60)
	renewed, err := w.RenewEvent("chain-a", "kill-01", 120)
	if err != nil {
		t.Fatalf("RenewEvent: %v", err)
	}
	if renewed.Deadline != 120 || renewed.EventID != "kill-01" {
		t.Fatalf("RenewEvent = %+v, want the deadline moved to 120", renewed)
	}
	if _, err := w.RenewEvent("chain-a", "kill-01", 601); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("renewal past the policy window = %v, want ErrDeadlineRange", err)
	}
	if _, err := w.RenewEvent("chain-a", "ghost", 120); !errors.Is(err, impl.ErrEventMissing) {
		t.Fatalf("renewal of an unknown event = %v, want ErrEventMissing", err)
	}
	if _, err := w.Settle("chain-a", 1); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if _, err := w.RenewEvent("chain-a", "kill-01", 120); !errors.Is(err, impl.ErrEventAggregated) {
		t.Fatalf("renewal of an aggregated event = %v, want ErrEventAggregated", err)
	}
}

func TestReleaseEventReturnsWeight(t *testing.T) {
	w := impl.NewQuestEventWindow(questPolicy())
	admitEvent(t, w, "chain-a", "kill-01", 30, 120)
	admitEvent(t, w, "chain-a", "kill-02", 20, 120)
	if _, err := w.Settle("chain-a", 1); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if _, err := w.ReleaseEvent("chain-a", "kill-01"); !errors.Is(err, impl.ErrEventAggregated) {
		t.Fatalf("release of an aggregated event = %v, want ErrEventAggregated", err)
	}
	released, err := w.ReleaseEvent("chain-a", "kill-02")
	if err != nil {
		t.Fatalf("ReleaseEvent: %v", err)
	}
	if released.EventID != "kill-02" || released.Weight != 20 {
		t.Fatalf("ReleaseEvent = %+v, want the unaggregated event", released)
	}
	if _, ok := w.EventInfo("chain-a", "kill-02"); ok {
		t.Fatal("EventInfo still reports the released event")
	}
	if budget := w.Budget(); budget.Events != 1 || budget.Used != 30 {
		t.Fatalf("Budget = %+v, want one live event and thirty used", budget)
	}
	if _, err := w.ReleaseEvent("chain-a", "kill-02"); !errors.Is(err, impl.ErrEventMissing) {
		t.Fatalf("repeated release = %v, want ErrEventMissing", err)
	}
}

// Recovery scenarios: freeze keeps the window, and a snapshot resumes on
// another instance.
func TestFreezeThawResumesAggregation(t *testing.T) {
	w := impl.NewQuestEventWindow(questPolicy())
	admitEvent(t, w, "chain-a", "kill-01", 30, 120)
	frozen, err := w.FreezeState("quest-cutscene")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "quest-cutscene" || frozen.Generation != 1 || frozen.Events != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen window with one event", frozen)
	}
	if _, err := w.Admit("chain-a", "kill-02", 10, 120); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.Settle("chain-a", 1); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("aggregation on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	thawed, err := w.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" {
		t.Fatalf("ThawState = %+v, want a running window", thawed)
	}
	if _, err := w.Settle("chain-a", 1); err != nil {
		t.Fatalf("Settle after thaw: %v", err)
	}
	if _, err := w.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := w.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Aggregated != 1 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and one aggregation", stats)
	}
}

func TestSnapshotRestoreKeepsWindowsAndBudget(t *testing.T) {
	w := impl.NewQuestEventWindow(questPolicy())
	admitEvent(t, w, "chain-a", "kill-01", 30, 120)
	admitEvent(t, w, "chain-a", "kill-02", 50, 120)
	admitEvent(t, w, "chain-a", "kill-03", 20, 120)
	if _, err := w.Settle("chain-a", 2); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewQuestEventWindow(impl.WindowPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if budget := target.Budget(); budget.Used != 80 || budget.Remaining != 920 || budget.Events != 3 {
		t.Fatalf("Budget after restore = %+v, want eighty used over three events", budget)
	}
	quest, ok := target.QuestInfo("chain-a")
	if !ok || quest.Aggregated != 2 || quest.Progress != 80 || quest.Seq != 2 {
		t.Fatalf("QuestInfo after restore = %+v/%v, want the aggregated window", quest, ok)
	}
	if event, ok := target.EventInfo("chain-a", "kill-03"); !ok || event.Aggregated || event.Seq != 3 {
		t.Fatalf("EventInfo after restore = %+v/%v, want the live third event", event, ok)
	}
	if _, err := target.Settle("chain-a", 3); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget after restoring aggregation = %+v, want one hundred used", budget)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-quest-window"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 100 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous state", i, budget)
		}
		if quest, ok := target.QuestInfo("chain-a"); !ok || quest.Progress != 100 {
			t.Fatalf("QuestInfo after rejected payload %d = %+v/%v, want the previous window", i, quest, ok)
		}
	}
}

// Concurrency scenarios use different quests and different events; the same
// window is exercised only by sequential aggregation tests.
func TestConcurrentDistinctQuestsSettleIndependently(t *testing.T) {
	w := impl.NewQuestEventWindow(questPolicy())
	const quests = 8
	for i := 0; i < quests; i++ {
		admitEvent(t, w, fmt.Sprintf("quest-%02d", i), "kill-01", 10, 120)
	}
	var wg sync.WaitGroup
	errs := make([]error, quests)
	for i := 0; i < quests; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = w.Settle(fmt.Sprintf("quest-%02d", n), 1)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("quest %d: Settle: %v", i, err)
		}
	}
	if budget := w.Budget(); budget.Used != 80 || budget.Remaining != 920 {
		t.Fatalf("Budget = %+v, want eighty used across eight quests", budget)
	}
	if stats := w.Stats(); stats.Aggregated != 8 {
		t.Fatalf("Stats = %+v, want eight aggregated events", stats)
	}
}

func TestConcurrentDistinctEventsAdmitOnce(t *testing.T) {
	policy := questPolicy()
	policy.MaxPerQuest = 8
	w := impl.NewQuestEventWindow(policy)
	const writers = 8
	var wg sync.WaitGroup
	errs := make([]error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = w.Admit("chain-a", fmt.Sprintf("kill-%02d", n), 5, 120)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	quest, ok := w.QuestInfo("chain-a")
	if !ok || quest.Events != writers || quest.Seq != writers {
		t.Fatalf("QuestInfo = %+v/%v, want %d events with distinct sequences", quest, ok, writers)
	}
	seen := make(map[int]bool, writers)
	for i := 0; i < writers; i++ {
		event, ok := w.EventInfo("chain-a", fmt.Sprintf("kill-%02d", i))
		if !ok {
			t.Fatalf("EventInfo(kill-%02d) missing", i)
		}
		if seen[event.Seq] {
			t.Fatalf("sequence %d assigned twice", event.Seq)
		}
		seen[event.Seq] = true
	}
}

// Wide scale: aggregation must stay inside the p99, memory and comparison
// budgets at both target sizes.
func TestWideQuestWindowMeetsLatencyAndMemory(t *testing.T) {
	const maxCompare = 256
	const quests = 64
	for _, total := range []int{40000, 80000} {
		perQuest := total / quests
		policy := impl.WindowPolicy{
			MaxQuests:       quests,
			MaxEvents:       total,
			MaxPerQuest:     perQuest,
			AggregateBudget: total * 4,
			MaxSeq:          perQuest + 10,
			MaxDeadline:     1 << 30,
			MaxCompares:     maxCompare,
		}
		w := impl.NewQuestEventWindow(policy)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			questID := fmt.Sprintf("quest-%02d", i%quests)
			eventID := fmt.Sprintf("event-%06d", i)
			if _, err := w.Admit(questID, eventID, 2, 1000); err != nil {
				t.Fatalf("%d events: Admit(%q,%q): %v", total, questID, eventID, err)
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 64<<20 {
			t.Fatalf("%d events use %d bytes, want at most 64 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			questID := fmt.Sprintf("quest-%02d", i%quests)
			upto := (i/quests + 1) * perQuest / 32
			start := time.Now()
			view, err := w.Settle(questID, upto)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d events: Settle(%q,%d): %v", total, questID, upto, err)
			}
			if view.Compared <= 0 || view.Compared > maxCompare {
				t.Fatalf("%d events: Settle compared %d records, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 400*time.Microsecond {
			t.Fatalf("%d events p99 settle = %v, want at most 400us", total, p99)
		}
		if stats := w.Stats(); stats.Events != total || stats.Admitted != int64(total) {
			t.Fatalf("%d events: Stats = %+v, want every event counted", total, stats)
		}
	}
}
