package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-infra-scheduler-slot-window"
)

func slotPolicy() impl.SlotPolicy {
	return impl.SlotPolicy{
		MaxSlots:        8,
		MaxTasks:        16,
		MaxTasksPerSlot: 4,
		SlotBudget:      1000,
		MaxPriority:     10,
		MaxCost:         200,
		MaxDeadline:     600,
		MaxCompares:     28,
	}
}

func scheduleTask(t *testing.T, w *impl.SchedulerSlotWindow, taskID, slotID string, priority, cost, deadline int) impl.TaskView {
	t.Helper()
	task, err := w.Admit(taskID, slotID, priority, cost, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d,%d): %v", taskID, slotID, priority, cost, deadline, err)
	}
	return task
}

// Admission scenarios cover policy replacement, one task per identifier, batch
// entry, reprioritising and slot capacity.
func TestApplyPolicyReplacesAndRejectsBounds(t *testing.T) {
	w := impl.NewSchedulerSlotWindow(slotPolicy())
	next := impl.SlotPolicy{
		MaxSlots:        16,
		MaxTasks:        32,
		MaxTasksPerSlot: 8,
		SlotBudget:      2000,
		MaxPriority:     12,
		MaxCost:         300,
		MaxDeadline:     900,
		MaxCompares:     40,
	}
	if err := w.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := w.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
	cases := []impl.SlotPolicy{
		{MaxSlots: 0, MaxTasks: 32, MaxTasksPerSlot: 8, SlotBudget: 2000, MaxPriority: 12, MaxCost: 300, MaxDeadline: 900, MaxCompares: 40},
		{MaxSlots: 16, MaxTasks: 0, MaxTasksPerSlot: 8, SlotBudget: 2000, MaxPriority: 12, MaxCost: 300, MaxDeadline: 900, MaxCompares: 40},
		{MaxSlots: 16, MaxTasks: 32, MaxTasksPerSlot: 0, SlotBudget: 2000, MaxPriority: 12, MaxCost: 300, MaxDeadline: 900, MaxCompares: 40},
		{MaxSlots: 16, MaxTasks: 32, MaxTasksPerSlot: 8, SlotBudget: 0, MaxPriority: 12, MaxCost: 300, MaxDeadline: 900, MaxCompares: 40},
		{MaxSlots: 16, MaxTasks: 32, MaxTasksPerSlot: 8, SlotBudget: 2000, MaxPriority: 12, MaxCost: 0, MaxDeadline: 900, MaxCompares: 40},
		{MaxSlots: 16, MaxTasks: 32, MaxTasksPerSlot: 8, SlotBudget: 2000, MaxPriority: 12, MaxCost: 300, MaxDeadline: 0, MaxCompares: 40},
		{MaxSlots: 16, MaxTasks: 32, MaxTasksPerSlot: 8, SlotBudget: 2000, MaxPriority: 12, MaxCost: 300, MaxDeadline: 900, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := w.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := w.Policy(); got != next {
		t.Fatalf("Policy = %+v, want the accepted bounds after every rejection", got)
	}
}

func TestAdmitPlacesTaskInSlot(t *testing.T) {
	w := impl.NewSchedulerSlotWindow(slotPolicy())
	task := scheduleTask(t, w, "job-1", "slot-a", 5, 100, 90)
	if task.TaskID != "job-1" || task.SlotID != "slot-a" || task.Priority != 5 {
		t.Fatalf("Admit = %+v, want job-1 in slot-a at level five", task)
	}
	if task.Cost != 100 || task.Filled != 0 || task.Deadline != 90 || task.Generation != 1 || task.Settled {
		t.Fatalf("Admit = %+v, want a fresh generation-one task at cost 100", task)
	}
	slot, ok := w.SlotInfo("slot-a")
	if !ok || slot.Tasks != 1 || slot.Reserved != 100 || slot.Settled != 0 || slot.Generation != 1 {
		t.Fatalf("SlotInfo = %+v/%v, want one reserved task", slot, ok)
	}
	if w.Pending() != 1 {
		t.Fatalf("Pending() = %d, want 1", w.Pending())
	}
	if budget := w.Budget(); budget.Limit != 1000 || budget.Used != 0 || budget.Remaining != 1000 || budget.Slots != 1 || budget.Tasks != 1 {
		t.Fatalf("Budget = %+v, want an untouched shared slot budget", budget)
	}
	if window := w.WindowInfo(); window.Generation != 1 || window.Slots != 1 || window.Tasks != 1 || window.Scheduled != 0 || window.Frozen {
		t.Fatalf("WindowInfo = %+v, want one live task in a clean window", window)
	}
	if stats := w.Stats(); stats.Admitted != 1 || stats.Slots != 1 || stats.Tasks != 1 {
		t.Fatalf("Stats = %+v, want one admitted task", stats)
	}
}

func TestAdmitRejectsDuplicateTaskAndBadRanges(t *testing.T) {
	w := impl.NewSchedulerSlotWindow(slotPolicy())
	scheduleTask(t, w, "job-1", "slot-a", 5, 100, 90)
	if _, err := w.Admit("job-1", "slot-b", 5, 40, 60); !errors.Is(err, impl.ErrTaskExists) {
		t.Fatalf("second scheduling of the same task = %v, want ErrTaskExists", err)
	}
	cases := []struct {
		taskID   string
		slotID   string
		priority int
		cost     int
		deadline int
		want     error
	}{
		{"", "slot-b", 5, 40, 60, impl.ErrInvalidArgument},
		{"job-2", "", 5, 40, 60, impl.ErrInvalidArgument},
		{"job-2", "slot-b", 11, 40, 60, impl.ErrPriorityRange},
		{"job-2", "slot-b", 5, 0, 60, impl.ErrInvalidArgument},
		{"job-2", "slot-b", 5, 201, 60, impl.ErrCostRange},
		{"job-2", "slot-b", 5, 40, 0, impl.ErrDeadlineRange},
		{"job-2", "slot-b", 5, 40, 601, impl.ErrDeadlineRange},
	}
	for i, c := range cases {
		if _, err := w.Admit(c.taskID, c.slotID, c.priority, c.cost, c.deadline); !errors.Is(err, c.want) {
			t.Fatalf("case %d: Admit(%q,%q,%d,%d,%d) = %v, want %v", i, c.taskID, c.slotID, c.priority, c.cost, c.deadline, err, c.want)
		}
	}
	if _, ok := w.TaskInfo("job-2"); ok {
		t.Fatalf("TaskInfo(job-2) reported a task after every rejection")
	}
	if stats := w.Stats(); stats.Rejected != 8 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want eight rejections and one admission", stats)
	}
}

func TestAdmitBatchFillsSlotAtomically(t *testing.T) {
	policy := slotPolicy()
	policy.MaxSlots = 4
	policy.MaxTasks = 8
	policy.MaxTasksPerSlot = 3
	w := impl.NewSchedulerSlotWindow(policy)
	batch, err := w.AdmitBatch("slot-a", []string{"job-1", "job-2", "job-3"}, 4, 50, 120)
	if err != nil {
		t.Fatalf("AdmitBatch: %v", err)
	}
	if len(batch) != 3 {
		t.Fatalf("AdmitBatch returned %d tasks, want 3", len(batch))
	}
	for i, task := range batch {
		if task.SlotID != "slot-a" || task.Priority != 4 || task.Cost != 50 || task.Generation != 1 {
			t.Fatalf("batch task %d = %+v, want a generation-one slot-a task", i, task)
		}
	}
	if _, err := w.AdmitBatch("slot-b", []string{"job-4", "job-5", "job-6"}, 4, 50, 120); err != nil {
		t.Fatalf("second AdmitBatch: %v", err)
	}
	if _, err := w.AdmitBatch("slot-c", []string{"job-7", "job-8", "job-9"}, 4, 50, 120); !errors.Is(err, impl.ErrTaskCap) {
		t.Fatalf("batch over the task ceiling = %v, want ErrTaskCap", err)
	}
	if _, ok := w.SlotInfo("slot-c"); ok {
		t.Fatalf("SlotInfo(slot-c) reported a slot after a rejected batch")
	}
	if _, err := w.AdmitBatch("slot-a", []string{"job-10"}, 4, 50, 120); !errors.Is(err, impl.ErrTaskCap) {
		t.Fatalf("batch over the per-slot ceiling = %v, want ErrTaskCap", err)
	}
	if _, err := w.AdmitBatch("slot-a", []string{"job-1"}, 4, 50, 120); !errors.Is(err, impl.ErrTaskExists) {
		t.Fatalf("batch with a live task = %v, want ErrTaskExists", err)
	}
	if _, err := w.AdmitBatch("slot-a", []string{"job-11", "job-11"}, 4, 50, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("batch with a repeated task = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.AdmitBatch("slot-a", nil, 4, 50, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty batch = %v, want ErrInvalidArgument", err)
	}
	if budget := w.Budget(); budget.Tasks != 6 || budget.Slots != 2 || budget.Used != 0 {
		t.Fatalf("Budget after rejected batches = %+v, want six tasks in two slots", budget)
	}
}

func TestReprioritizeMovesTaskWithinPolicy(t *testing.T) {
	w := impl.NewSchedulerSlotWindow(slotPolicy())
	scheduleTask(t, w, "job-1", "slot-a", 3, 100, 90)
	moved, err := w.Reprioritize("job-1", 9)
	if err != nil {
		t.Fatalf("Reprioritize: %v", err)
	}
	if moved.Priority != 9 || moved.Cost != 100 || moved.Deadline != 90 || moved.SlotID != "slot-a" {
		t.Fatalf("Reprioritize = %+v, want level nine with unchanged cost and deadline", moved)
	}
	if _, err := w.Reprioritize("job-1", 11); !errors.Is(err, impl.ErrPriorityRange) {
		t.Fatalf("level past the policy range = %v, want ErrPriorityRange", err)
	}
	if _, err := w.Reprioritize("ghost", 5); !errors.Is(err, impl.ErrTaskMissing) {
		t.Fatalf("reprioritising an unknown task = %v, want ErrTaskMissing", err)
	}
	current, ok := w.TaskInfo("job-1")
	if !ok || current.Priority != 9 || current.Filled != 0 {
		t.Fatalf("TaskInfo = %+v/%v, want the moved live task", current, ok)
	}
	if stats := w.Stats(); stats.Reprioritized != 1 || stats.Rejected != 2 {
		t.Fatalf("Stats = %+v, want one move and two rejections", stats)
	}
}

// Settlement scenarios charge scheduled cost to the shared budget, keep the
// per-task remainder and settle a slot in descending level.
func TestSettleChargesSlotBudget(t *testing.T) {
	w := impl.NewSchedulerSlotWindow(slotPolicy())
	scheduleTask(t, w, "job-1", "slot-a", 5, 100, 90)
	first, err := w.Settle("job-1", 40)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Consumed != 40 || first.Remaining != 60 || first.Task.Filled != 40 {
		t.Fatalf("Settle = %+v, want forty consumed and sixty left", first)
	}
	if first.Compared < 1 || first.Compared > 28 {
		t.Fatalf("Settle compared %d records, want 1..28", first.Compared)
	}
	if budget := w.Budget(); budget.Used != 40 || budget.Remaining != 960 {
		t.Fatalf("Budget = %+v, want forty used", budget)
	}
	usage, err := w.Usage("slot-a")
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	if usage.Tasks != 1 || usage.Reserved != 100 || usage.Settled != 40 || usage.Remaining != 60 {
		t.Fatalf("Usage = %+v, want forty of one hundred settled", usage)
	}
	second, err := w.Settle("job-1", 60)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || !second.Task.Settled || second.Task.Filled != 100 {
		t.Fatalf("second Settle = %+v, want the task settled", second)
	}
	if budget := w.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget = %+v, want one hundred used", budget)
	}
	if w.Pending() != 0 {
		t.Fatalf("Pending() = %d, want no unsettled task", w.Pending())
	}
	if stats := w.Stats(); stats.Settled != 1 || stats.Compared <= 0 {
		t.Fatalf("Stats = %+v, want one settled task and comparisons counted", stats)
	}
}

func TestSettleRejectsOverdraftAndReplay(t *testing.T) {
	w := impl.NewSchedulerSlotWindow(slotPolicy())
	scheduleTask(t, w, "job-1", "slot-a", 2, 50, 60)
	if _, err := w.Settle("job-1", 70); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the task cost = %v, want ErrOverdraft", err)
	}
	if _, err := w.Settle("ghost", 10); !errors.Is(err, impl.ErrTaskMissing) {
		t.Fatalf("settlement of an unknown task = %v, want ErrTaskMissing", err)
	}
	if _, err := w.Settle("job-1", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero settlement = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Settle("job-1", 50); err != nil {
		t.Fatalf("full settlement: %v", err)
	}
	if _, err := w.Settle("job-1", 10); !errors.Is(err, impl.ErrTaskSettled) {
		t.Fatalf("replayed settlement = %v, want ErrTaskSettled", err)
	}
	if budget := w.Budget(); budget.Used != 50 || budget.Remaining != 950 {
		t.Fatalf("Budget = %+v, want fifty used after rejected retries", budget)
	}

	tight := slotPolicy()
	tight.SlotBudget = 30
	g := impl.NewSchedulerSlotWindow(tight)
	scheduleTask(t, g, "job-1", "slot-a", 2, 50, 60)
	if _, err := g.Settle("job-1", 40); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("settlement over the shared budget = %v, want ErrBudgetExhausted", err)
	}
	if budget := g.Budget(); budget.Used != 0 || budget.Remaining != 30 {
		t.Fatalf("Budget after an over-budget settlement = %+v, want it untouched", budget)
	}
	if _, err := g.Settle("job-1", 30); err != nil {
		t.Fatalf("settlement fitting the budget: %v", err)
	}
	if _, err := g.Settle("job-1", 20); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("settlement past the drained budget = %v, want ErrBudgetExhausted", err)
	}
	if budget := g.Budget(); budget.Used != 30 || budget.Remaining != 0 {
		t.Fatalf("Budget = %+v, want thirty used", budget)
	}
}

func TestSettleBatchSettlesSlotInPriorityOrder(t *testing.T) {
	policy := slotPolicy()
	policy.MaxTasksPerSlot = 4
	w := impl.NewSchedulerSlotWindow(policy)
	scheduleTask(t, w, "job-low", "slot-p", 1, 40, 90)
	scheduleTask(t, w, "job-high", "slot-p", 9, 40, 90)
	scheduleTask(t, w, "job-mid", "slot-p", 5, 40, 90)
	views, err := w.SettleBatch("slot-p", 10)
	if err != nil {
		t.Fatalf("SettleBatch: %v", err)
	}
	if len(views) != 3 {
		t.Fatalf("SettleBatch returned %d settlements, want 3", len(views))
	}
	order := []string{views[0].Task.TaskID, views[1].Task.TaskID, views[2].Task.TaskID}
	if order[0] != "job-high" || order[1] != "job-mid" || order[2] != "job-low" {
		t.Fatalf("SettleBatch order = %v, want descending task level", order)
	}
	for i, view := range views {
		if view.Consumed != 10 || view.Remaining != 30 {
			t.Fatalf("settlement %d = %+v, want ten consumed and thirty left", i, view)
		}
	}
	if budget := w.Budget(); budget.Used != 30 || budget.Remaining != 970 {
		t.Fatalf("Budget = %+v, want thirty used", budget)
	}
	if _, err := w.SettleBatch("slot-p", 40); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("batch over the task remainder = %v, want ErrOverdraft", err)
	}
	if budget := w.Budget(); budget.Used != 30 {
		t.Fatalf("Budget after a rejected batch = %+v, want no partial charge", budget)
	}
	if _, err := w.SettleBatch("ghost", 10); !errors.Is(err, impl.ErrSlotMissing) {
		t.Fatalf("batch on an unknown slot = %v, want ErrSlotMissing", err)
	}
	if _, err := w.SettleBatch("slot-p", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero per-task settlement = %v, want ErrInvalidArgument", err)
	}
	final, err := w.SettleBatch("slot-p", 30)
	if err != nil {
		t.Fatalf("final SettleBatch: %v", err)
	}
	if len(final) != 3 || final[0].Remaining != 0 {
		t.Fatalf("final SettleBatch = %+v, want every task settled", final)
	}
	if budget := w.Budget(); budget.Used != 120 || budget.Remaining != 880 {
		t.Fatalf("Budget = %+v, want one hundred twenty used", budget)
	}
	if w.Pending() != 0 {
		t.Fatalf("Pending() = %d, want every task settled", w.Pending())
	}
	if stats := w.Stats(); stats.Settled != 3 {
		t.Fatalf("Stats = %+v, want three settled tasks", stats)
	}
}

func TestFreezeThawPausesScheduling(t *testing.T) {
	w := impl.NewSchedulerSlotWindow(slotPolicy())
	scheduleTask(t, w, "job-1", "slot-a", 5, 100, 90)
	frozen, err := w.FreezeState("maintenance")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "maintenance" || frozen.Generation != 1 || frozen.Tasks != 1 {
		t.Fatalf("FreezeState = %+v, want the live task kept under the frozen window", frozen)
	}
	if _, err := w.Admit("job-2", "slot-b", 5, 40, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.AdmitBatch("slot-b", []string{"job-2"}, 5, 40, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("batch admission on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.Settle("job-1", 10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("settlement on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.Reprioritize("job-1", 6); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("reprioritising on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.Expire(60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("window close on a frozen window = %v, want ErrFrozen", err)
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
	if _, err := w.Settle("job-1", 10); err != nil {
		t.Fatalf("settlement after thaw: %v", err)
	}
	fresh := scheduleTask(t, w, "job-2", "slot-b", 5, 40, 60)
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

// Window scenarios close a batch window, rotate a generation and resume from
// an opaque snapshot.
func TestExpireClosesWindowAndReleasesSlots(t *testing.T) {
	w := impl.NewSchedulerSlotWindow(slotPolicy())
	scheduleTask(t, w, "job-1", "slot-a", 3, 30, 40)
	scheduleTask(t, w, "job-2", "slot-a", 4, 40, 90)
	scheduleTask(t, w, "job-3", "slot-b", 2, 20, 30)
	view, err := w.Expire(60)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if view.Now != 60 || view.Tasks != 2 || view.Slots != 1 || view.Released != 50 || view.Generation != 1 {
		t.Fatalf("Expire = %+v, want two tasks released and slot-b closed", view)
	}
	if _, ok := w.TaskInfo("job-1"); ok {
		t.Fatalf("TaskInfo(job-1) still reports the closed task")
	}
	if _, ok := w.SlotInfo("slot-b"); ok {
		t.Fatalf("SlotInfo(slot-b) still reports the closed slot")
	}
	tasks := w.ListTasks("slot-a")
	if len(tasks) != 1 || tasks[0].TaskID != "job-2" {
		t.Fatalf("ListTasks(slot-a) = %+v, want job-2 inside its deadline", tasks)
	}
	if budget := w.Budget(); budget.Tasks != 1 || budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want the closed cost released", budget)
	}
	if window := w.WindowInfo(); window.Slots != 1 || window.Tasks != 1 {
		t.Fatalf("WindowInfo = %+v, want one slot and one task left", window)
	}
	if stats := w.Stats(); stats.Expired != 2 {
		t.Fatalf("Stats = %+v, want two closed tasks", stats)
	}
	second, err := w.Expire(100)
	if err != nil {
		t.Fatalf("second Expire: %v", err)
	}
	if second.Tasks != 1 || second.Slots != 1 || second.Released != 40 {
		t.Fatalf("second Expire = %+v, want the last task released", second)
	}
	if slots := w.ListSlots(); len(slots) != 0 {
		t.Fatalf("ListSlots = %+v, want every slot closed", slots)
	}
}

func TestRotateInvalidatesOldWindow(t *testing.T) {
	w := impl.NewSchedulerSlotWindow(slotPolicy())
	scheduleTask(t, w, "job-1", "slot-a", 5, 80, 120)
	scheduleTask(t, w, "job-2", "slot-b", 4, 50, 120)
	view, err := w.Rotate(120)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if view.Generation != 2 || view.Released != 2 || view.Budget != 1000 || view.Now != 120 {
		t.Fatalf("Rotate = %+v, want generation two and two retired tasks", view)
	}
	if w.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", w.Generation())
	}
	if _, err := w.Settle("job-1", 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of a retired task = %v, want ErrStaleGeneration", err)
	}
	if _, ok := w.TaskInfo("job-1"); ok {
		t.Fatalf("TaskInfo(job-1) still reports the retired task")
	}
	if slots := w.ListSlots(); len(slots) != 0 {
		t.Fatalf("ListSlots = %+v, want every slot retired", slots)
	}
	if budget := w.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1000 || budget.Tasks != 0 {
		t.Fatalf("Budget = %+v, want a clean generation-two budget", budget)
	}
	fresh := scheduleTask(t, w, "job-1", "slot-a", 5, 40, 90)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
	if stats := w.Stats(); stats.Rotated != 1 {
		t.Fatalf("Stats = %+v, want one rotation", stats)
	}
	if next, err := w.Rotate(300); err != nil || next.Generation != 3 {
		t.Fatalf("second Rotate = %+v/%v, want generation three", next, err)
	}
}

func TestSnapshotRestoreKeepsSlotState(t *testing.T) {
	w := impl.NewSchedulerSlotWindow(slotPolicy())
	scheduleTask(t, w, "job-1", "slot-a", 5, 100, 90)
	scheduleTask(t, w, "job-2", "slot-b", 2, 60, 120)
	if _, err := w.Settle("job-1", 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewSchedulerSlotWindow(impl.SlotPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if got := target.Policy(); got != w.Policy() {
		t.Fatalf("Policy after restore = %+v, want %+v", got, w.Policy())
	}
	if budget := target.Budget(); budget.Used != 40 || budget.Remaining != 960 || budget.Limit != 1000 || budget.Tasks != 2 {
		t.Fatalf("Budget after restore = %+v, want forty used over two tasks", budget)
	}
	restored, ok := target.TaskInfo("job-1")
	if !ok || restored.Filled != 40 || restored.Settled || restored.Priority != 5 || restored.Deadline != 90 {
		t.Fatalf("TaskInfo after restore = %+v/%v, want the partially settled task", restored, ok)
	}
	slot, ok := target.SlotInfo("slot-a")
	if !ok || slot.Tasks != 1 || slot.Reserved != 100 || slot.Settled != 40 {
		t.Fatalf("SlotInfo after restore = %+v/%v, want forty of one hundred settled", slot, ok)
	}
	usage, err := target.Usage("slot-b")
	if err != nil || usage.Remaining != 60 || usage.Settled != 0 {
		t.Fatalf("Usage(slot-b) after restore = %+v/%v, want the untouched sixty", usage, err)
	}
	if _, err := target.Settle("job-2", 60); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget after restoring the settlement = %+v, want one hundred used", budget)
	}
}

func TestSnapshotRestoreRejectsBadPayloadAtomically(t *testing.T) {
	w := impl.NewSchedulerSlotWindow(slotPolicy())
	scheduleTask(t, w, "job-1", "slot-a", 5, 100, 90)
	scheduleTask(t, w, "job-2", "slot-b", 2, 60, 120)
	if _, err := w.Settle("job-1", 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewSchedulerSlotWindow(slotPolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	payloads := [][]byte{nil, {}, []byte("not-a-scheduler-slot-window"), []byte("{")}
	for i, payload := range payloads {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 40 || budget.Tasks != 2 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous window", i, budget)
		}
		if restored, ok := target.TaskInfo("job-1"); !ok || restored.Filled != 40 {
			t.Fatalf("TaskInfo after rejected payload %d = %+v/%v, want the live task", i, restored, ok)
		}
	}
}

// Concurrency scenarios use distinct slots and distinct task identifiers; the
// same task is exercised only by the sequential admission tests.
func TestConcurrentDistinctSlotsScheduleIndependently(t *testing.T) {
	policy := slotPolicy()
	policy.MaxSlots = 8
	policy.MaxTasks = 8
	policy.MaxTasksPerSlot = 1
	w := impl.NewSchedulerSlotWindow(policy)
	const workers = 8
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = w.Admit(fmt.Sprintf("job-%02d", n), fmt.Sprintf("slot-%02d", n), 3, 10, 60)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if slots := w.ListSlots(); len(slots) != workers {
		t.Fatalf("ListSlots = %+v, want %d slots", slots, workers)
	}
	if budget := w.Budget(); budget.Tasks != workers || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want %d live tasks and no settlement", budget, workers)
	}

	var settleWG sync.WaitGroup
	settleErrs := make([]error, workers)
	for i := 0; i < workers; i++ {
		settleWG.Add(1)
		go func(n int) {
			defer settleWG.Done()
			_, settleErrs[n] = w.Settle(fmt.Sprintf("job-%02d", n), 10)
		}(i)
	}
	settleWG.Wait()
	for i, err := range settleErrs {
		if err != nil {
			t.Fatalf("settler %d: Settle: %v", i, err)
		}
	}
	if budget := w.Budget(); budget.Used != 80 || budget.Remaining != 920 {
		t.Fatalf("Budget = %+v, want eighty used", budget)
	}
	if stats := w.Stats(); stats.Settled != 8 || stats.Admitted != 8 {
		t.Fatalf("Stats = %+v, want eight admissions and eight settlements", stats)
	}
}

// Wide scale: admission and settlement must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideSchedulerSlotMeetsLatencyAndMemoryBudget(t *testing.T) {
	const maxCompare = 40
	const slots = 8
	for _, total := range []int{20000, 40000} {
		policy := impl.SlotPolicy{
			MaxSlots:        slots,
			MaxTasks:        total,
			MaxTasksPerSlot: total / slots,
			SlotBudget:      total * 4,
			MaxPriority:     10,
			MaxCost:         8,
			MaxDeadline:     1 << 30,
			MaxCompares:     maxCompare,
		}
		w := impl.NewSchedulerSlotWindow(policy)
		taskIDs := make([]string, 0, total)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			taskID := fmt.Sprintf("task-%07d", i)
			slotID := fmt.Sprintf("slot-%02d", i%slots)
			scheduleTask(t, w, taskID, slotID, i%10, 2, 1000)
			taskIDs = append(taskIDs, taskID)
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 88<<20 {
			t.Fatalf("%d tasks use %d bytes, want at most 88 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			start := time.Now()
			view, err := w.Settle(taskIDs[i%total], 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d tasks: Settle(%q): %v", total, taskIDs[i%total], err)
			}
			if view.Compared < 1 || view.Compared > maxCompare {
				t.Fatalf("%d tasks: Settle compared %d records, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 360*time.Microsecond {
			t.Fatalf("%d tasks p99 settle = %v, want at most 360us", total, p99)
		}
		if stats := w.Stats(); stats.Tasks != total || stats.Admitted != int64(total) {
			t.Fatalf("%d tasks: Stats = %+v, want every task counted", total, stats)
		}
	}
}
