package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-infra-alert-dedup-window"
)

func alertPolicy() impl.AlertPolicy {
	return impl.AlertPolicy{
		MaxGroups:    8,
		MaxAlerts:    32,
		MaxPerGroup:  4,
		NotifyBudget: 2000,
		MaxSeverity:  5,
		MaxCost:      100,
		MaxSilence:   600,
		MaxCompares:  20,
	}
}

func raiseAlert(t *testing.T, w *impl.AlertDedupWindow, alertID, groupID string, severity, cost, silence, now int) impl.AlertView {
	t.Helper()
	alert, err := w.Admit(alertID, groupID, severity, cost, silence, now)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d,%d,%d): %v", alertID, groupID, severity, cost, silence, now, err)
	}
	return alert
}

// Admission scenarios cover policy replacement, one alert per silent source,
// silence extension and label capacity.
func TestApplyPolicyReplacesAndRejectsBounds(t *testing.T) {
	w := impl.NewAlertDedupWindow(alertPolicy())
	next := impl.AlertPolicy{
		MaxGroups:    16,
		MaxAlerts:    64,
		MaxPerGroup:  8,
		NotifyBudget: 4000,
		MaxSeverity:  10,
		MaxCost:      200,
		MaxSilence:   900,
		MaxCompares:  40,
	}
	if err := w.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := w.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
	cases := []impl.AlertPolicy{
		{MaxGroups: 0, MaxAlerts: 64, MaxPerGroup: 8, NotifyBudget: 4000, MaxSeverity: 10, MaxCost: 200, MaxSilence: 900, MaxCompares: 40},
		{MaxGroups: 16, MaxAlerts: 0, MaxPerGroup: 8, NotifyBudget: 4000, MaxSeverity: 10, MaxCost: 200, MaxSilence: 900, MaxCompares: 40},
		{MaxGroups: 16, MaxAlerts: 64, MaxPerGroup: 0, NotifyBudget: 4000, MaxSeverity: 10, MaxCost: 200, MaxSilence: 900, MaxCompares: 40},
		{MaxGroups: 16, MaxAlerts: 64, MaxPerGroup: 8, NotifyBudget: 0, MaxSeverity: 10, MaxCost: 200, MaxSilence: 900, MaxCompares: 40},
		{MaxGroups: 16, MaxAlerts: 64, MaxPerGroup: 8, NotifyBudget: 4000, MaxSeverity: 0, MaxCost: 200, MaxSilence: 900, MaxCompares: 40},
		{MaxGroups: 16, MaxAlerts: 64, MaxPerGroup: 8, NotifyBudget: 4000, MaxSeverity: 10, MaxCost: 0, MaxSilence: 900, MaxCompares: 40},
		{MaxGroups: 16, MaxAlerts: 64, MaxPerGroup: 8, NotifyBudget: 4000, MaxSeverity: 10, MaxCost: 200, MaxSilence: 0, MaxCompares: 40},
		{MaxGroups: 16, MaxAlerts: 64, MaxPerGroup: 8, NotifyBudget: 4000, MaxSeverity: 10, MaxCost: 200, MaxSilence: 900, MaxCompares: 0},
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

func TestAdmitAggregatesAlertUnderGroup(t *testing.T) {
	w := impl.NewAlertDedupWindow(alertPolicy())
	alert := raiseAlert(t, w, "alert-1", "group-a", 3, 30, 120, 10)
	if alert.AlertID != "alert-1" || alert.GroupID != "group-a" || alert.Severity != 3 {
		t.Fatalf("Admit = %+v, want alert-1 under group-a at severity three", alert)
	}
	if alert.Cost != 30 || alert.Consumed != 0 || alert.SilenceUntil != 130 || alert.Generation != 1 || alert.Notified || alert.Acknowledged {
		t.Fatalf("Admit = %+v, want a fresh generation-one alert silent until 130", alert)
	}
	group, ok := w.GroupInfo("group-a")
	if !ok || group.Alerts != 1 || group.Reserved != 30 || group.Settled != 0 || group.Silenced != 130 || group.Notified != 0 {
		t.Fatalf("GroupInfo = %+v/%v, want one reserved alert", group, ok)
	}
	if pending := w.Pending(); pending != 1 {
		t.Fatalf("Pending() = %d, want 1", pending)
	}
	if budget := w.Budget(); budget.Limit != 2000 || budget.Used != 0 || budget.Remaining != 2000 || budget.Groups != 1 || budget.Alerts != 1 {
		t.Fatalf("Budget = %+v, want an untouched notification budget", budget)
	}
	if stats := w.Stats(); stats.Admitted != 1 || stats.Groups != 1 || stats.Alerts != 1 {
		t.Fatalf("Stats = %+v, want one admitted alert", stats)
	}
}

func TestAdmitRejectsDuplicateSourceAndReusedIdentifier(t *testing.T) {
	w := impl.NewAlertDedupWindow(alertPolicy())
	raiseAlert(t, w, "alert-1", "group-a", 3, 30, 120, 10)
	if _, err := w.Admit("alert-2", "group-a", 4, 40, 60, 20); !errors.Is(err, impl.ErrDuplicateAlert) {
		t.Fatalf("second alert from the same source = %v, want ErrDuplicateAlert", err)
	}
	kept, ok := w.AlertInfo("alert-1")
	if !ok || kept.Severity != 3 || kept.Cost != 30 || kept.SilenceUntil != 130 {
		t.Fatalf("AlertInfo = %+v/%v, want the first alert untouched", kept, ok)
	}
	if _, err := w.Admit("alert-1", "group-b", 2, 20, 60, 20); !errors.Is(err, impl.ErrAlertExists) {
		t.Fatalf("reused alert identifier = %v, want ErrAlertExists", err)
	}
	fresh := raiseAlert(t, w, "alert-3", "group-b", 2, 20, 60, 20)
	if fresh.GroupID != "group-b" || fresh.SilenceUntil != 80 {
		t.Fatalf("Admit on another group = %+v, want alert-3 silent until 80", fresh)
	}
	if stats := w.Stats(); stats.Rejected != 2 || stats.Admitted != 2 {
		t.Fatalf("Stats = %+v, want two rejections and two admissions", stats)
	}
}

func TestAdmitRejectsBadSeverityCostAndSilence(t *testing.T) {
	w := impl.NewAlertDedupWindow(alertPolicy())
	cases := []struct {
		alertID  string
		groupID  string
		severity int
		cost     int
		silence  int
		now      int
		want     error
	}{
		{"", "group-b", 3, 10, 60, 10, impl.ErrInvalidArgument},
		{"alert-2", "", 3, 10, 60, 10, impl.ErrInvalidArgument},
		{"alert-2", "group-b", 0, 10, 60, 10, impl.ErrSeverityRange},
		{"alert-2", "group-b", 6, 10, 60, 10, impl.ErrSeverityRange},
		{"alert-2", "group-b", 3, 0, 60, 10, impl.ErrInvalidArgument},
		{"alert-2", "group-b", 3, 101, 60, 10, impl.ErrCostRange},
		{"alert-2", "group-b", 3, 10, 0, 10, impl.ErrInvalidArgument},
		{"alert-2", "group-b", 3, 10, 601, 10, impl.ErrSilenceRange},
		{"alert-2", "group-b", 3, 10, 60, -1, impl.ErrInvalidArgument},
	}
	for i, c := range cases {
		if _, err := w.Admit(c.alertID, c.groupID, c.severity, c.cost, c.silence, c.now); !errors.Is(err, c.want) {
			t.Fatalf("case %d: Admit(%q,%q,%d,%d,%d,%d) = %v, want %v", i, c.alertID, c.groupID, c.severity, c.cost, c.silence, c.now, err, c.want)
		}
	}
	if _, ok := w.AlertInfo("alert-2"); ok {
		t.Fatalf("AlertInfo(alert-2) reported an alert after every rejection")
	}
	if stats := w.Stats(); stats.Rejected != 9 || stats.Admitted != 0 {
		t.Fatalf("Stats = %+v, want nine rejections and no admission", stats)
	}
}

func TestAdmitAcceptsSourceAfterSilenceExpires(t *testing.T) {
	w := impl.NewAlertDedupWindow(alertPolicy())
	raiseAlert(t, w, "alert-1", "group-a", 3, 10, 100, 10)
	second := raiseAlert(t, w, "alert-2", "group-a", 4, 20, 50, 110)
	if second.SilenceUntil != 160 || second.Generation != 1 {
		t.Fatalf("Admit after the silence deadline = %+v, want silent until 160", second)
	}
	if _, err := w.Admit("alert-3", "group-a", 2, 10, 50, 120); !errors.Is(err, impl.ErrDuplicateAlert) {
		t.Fatalf("alert inside the extended silence = %v, want ErrDuplicateAlert", err)
	}
	group, ok := w.GroupInfo("group-a")
	if !ok || group.Alerts != 2 || group.Silenced != 160 {
		t.Fatalf("GroupInfo = %+v/%v, want two alerts silent until 160", group, ok)
	}
}

func TestSilenceExtendsAndRejectsBackwardsDeadline(t *testing.T) {
	w := impl.NewAlertDedupWindow(alertPolicy())
	raiseAlert(t, w, "alert-1", "group-a", 3, 10, 100, 10)
	group, err := w.Silence("group-a", 300)
	if err != nil {
		t.Fatalf("Silence: %v", err)
	}
	if group.GroupID != "group-a" || group.Silenced != 300 || group.Alerts != 1 || group.Generation != 1 {
		t.Fatalf("Silence = %+v, want the group silent until 300", group)
	}
	if _, err := w.Admit("alert-2", "group-a", 3, 10, 60, 200); !errors.Is(err, impl.ErrDuplicateAlert) {
		t.Fatalf("alert inside the extended silence = %v, want ErrDuplicateAlert", err)
	}
	if _, err := w.Silence("group-a", 200); !errors.Is(err, impl.ErrSilenceRange) {
		t.Fatalf("backwards silence = %v, want ErrSilenceRange", err)
	}
	if _, err := w.Silence("ghost", 300); !errors.Is(err, impl.ErrGroupMissing) {
		t.Fatalf("silence on an unknown group = %v, want ErrGroupMissing", err)
	}
	if _, err := w.Silence("group-a", 601); !errors.Is(err, impl.ErrSilenceRange) {
		t.Fatalf("silence past the policy horizon = %v, want ErrSilenceRange", err)
	}
	fresh := raiseAlert(t, w, "alert-2", "group-a", 3, 10, 60, 301)
	if fresh.SilenceUntil != 361 {
		t.Fatalf("Admit after silence = %+v, want silent until 361", fresh)
	}
	if stats := w.Stats(); stats.Silenced != 1 || stats.Rejected != 3 {
		t.Fatalf("Stats = %+v, want one silence extension and three rejections", stats)
	}
}

// Settlement scenarios charge notification cost to the shared budget, keep the
// per-alert remainder and settle a group in descending severity.
func TestSettleChargesNotificationBudget(t *testing.T) {
	w := impl.NewAlertDedupWindow(alertPolicy())
	raiseAlert(t, w, "alert-1", "group-a", 4, 100, 200, 10)
	first, err := w.Settle("alert-1", 40)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Consumed != 40 || first.Remaining != 60 || first.Alert.Consumed != 40 || !first.Alert.Notified {
		t.Fatalf("Settle = %+v, want forty consumed and sixty left", first)
	}
	if first.Compared < 1 || first.Compared > 20 {
		t.Fatalf("Settle compared %d records, want 1..20", first.Compared)
	}
	if budget := w.Budget(); budget.Used != 40 || budget.Remaining != 1960 || budget.Alerts != 1 {
		t.Fatalf("Budget = %+v, want forty used", budget)
	}
	group, ok := w.GroupInfo("group-a")
	if !ok || group.Notified != 1 || group.Settled != 40 || group.Reserved != 100 {
		t.Fatalf("GroupInfo = %+v/%v, want forty of one hundred settled", group, ok)
	}
	second, err := w.Settle("alert-1", 60)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || !second.Alert.Notified || second.Alert.Consumed != 100 {
		t.Fatalf("second Settle = %+v, want the alert settled", second)
	}
	if budget := w.Budget(); budget.Used != 100 || budget.Remaining != 1900 {
		t.Fatalf("Budget = %+v, want one hundred used", budget)
	}
	if pending := w.Pending(); pending != 0 {
		t.Fatalf("Pending() = %d, want no unsettled alert", pending)
	}
	if stats := w.Stats(); stats.Settled != 1 || stats.Compared <= 0 {
		t.Fatalf("Stats = %+v, want one settled alert and comparisons counted", stats)
	}
}

func TestSettleRejectsOverdraftReplayAndDrainedBudget(t *testing.T) {
	tight := alertPolicy()
	tight.NotifyBudget = 30
	w := impl.NewAlertDedupWindow(tight)
	raiseAlert(t, w, "alert-1", "group-a", 4, 50, 60, 10)
	if _, err := w.Settle("alert-1", 60); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the alert cost = %v, want ErrOverdraft", err)
	}
	if _, err := w.Settle("alert-1", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero settlement = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Settle("ghost", 10); !errors.Is(err, impl.ErrAlertMissing) {
		t.Fatalf("settlement of an unknown alert = %v, want ErrAlertMissing", err)
	}
	if _, err := w.Settle("alert-1", 40); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("settlement over the shared budget = %v, want ErrBudgetExhausted", err)
	}
	if budget := w.Budget(); budget.Used != 0 || budget.Remaining != 30 {
		t.Fatalf("Budget after rejected settlements = %+v, want it untouched", budget)
	}
	if _, err := w.Settle("alert-1", 30); err != nil {
		t.Fatalf("settlement fitting the budget: %v", err)
	}
	if _, err := w.Settle("alert-1", 10); !errors.Is(err, impl.ErrBudgetExhausted) {
		t.Fatalf("settlement past the drained budget = %v, want ErrBudgetExhausted", err)
	}
	if budget := w.Budget(); budget.Used != 30 || budget.Remaining != 0 {
		t.Fatalf("Budget = %+v, want thirty used", budget)
	}

	full := impl.NewAlertDedupWindow(alertPolicy())
	raiseAlert(t, full, "alert-9", "group-z", 4, 50, 60, 10)
	if _, err := full.Settle("alert-9", 50); err != nil {
		t.Fatalf("full settlement: %v", err)
	}
	if _, err := full.Settle("alert-9", 1); !errors.Is(err, impl.ErrAlertSettled) {
		t.Fatalf("replayed settlement = %v, want ErrAlertSettled", err)
	}
}

func TestSettleBatchSettlesGroupBySeverity(t *testing.T) {
	w := impl.NewAlertDedupWindow(alertPolicy())
	raiseAlert(t, w, "alert-low", "group-a", 1, 40, 300, 10)
	raiseAlert(t, w, "alert-high", "group-a", 5, 40, 300, 10)
	raiseAlert(t, w, "alert-mid", "group-a", 3, 40, 300, 10)
	views, err := w.SettleBatch("group-a", 10)
	if err != nil {
		t.Fatalf("SettleBatch: %v", err)
	}
	if len(views) != 3 {
		t.Fatalf("SettleBatch returned %d settlements, want 3", len(views))
	}
	order := []string{views[0].Alert.AlertID, views[1].Alert.AlertID, views[2].Alert.AlertID}
	if order[0] != "alert-high" || order[1] != "alert-mid" || order[2] != "alert-low" {
		t.Fatalf("SettleBatch order = %v, want descending severity", order)
	}
	for i, view := range views {
		if view.Consumed != 10 || view.Remaining != 30 {
			t.Fatalf("settlement %d = %+v, want ten consumed and thirty left", i, view)
		}
	}
	if budget := w.Budget(); budget.Used != 30 || budget.Remaining != 1970 {
		t.Fatalf("Budget = %+v, want thirty used", budget)
	}
	if _, err := w.SettleBatch("group-a", 40); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("batch over the alert remainder = %v, want ErrOverdraft", err)
	}
	if budget := w.Budget(); budget.Used != 30 {
		t.Fatalf("Budget after a rejected batch = %+v, want no partial charge", budget)
	}
	if _, err := w.SettleBatch("ghost", 10); !errors.Is(err, impl.ErrGroupMissing) {
		t.Fatalf("batch on an unknown group = %v, want ErrGroupMissing", err)
	}
	if _, err := w.SettleBatch("group-a", 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero per-alert settlement = %v, want ErrInvalidArgument", err)
	}
	final, err := w.SettleBatch("group-a", 30)
	if err != nil {
		t.Fatalf("final SettleBatch: %v", err)
	}
	if len(final) != 3 || final[0].Remaining != 0 {
		t.Fatalf("final SettleBatch = %+v, want every alert settled", final)
	}
	if budget := w.Budget(); budget.Used != 120 || budget.Remaining != 1880 {
		t.Fatalf("Budget = %+v, want one hundred twenty used", budget)
	}
	if pending := w.Pending(); pending != 0 {
		t.Fatalf("Pending() = %d, want every alert settled", pending)
	}
	if stats := w.Stats(); stats.Settled != 3 {
		t.Fatalf("Stats = %+v, want three settled alerts", stats)
	}
}

func TestAcknowledgeStopsSettlementAndRecovery(t *testing.T) {
	w := impl.NewAlertDedupWindow(alertPolicy())
	raiseAlert(t, w, "alert-1", "group-a", 4, 50, 300, 10)
	acked, err := w.Acknowledge("alert-1")
	if err != nil {
		t.Fatalf("Acknowledge: %v", err)
	}
	if !acked.Acknowledged || acked.Consumed != 0 || acked.Generation != 1 {
		t.Fatalf("Acknowledge = %+v, want the untouched alert marked handled", acked)
	}
	if _, err := w.Settle("alert-1", 10); !errors.Is(err, impl.ErrAlertAcked) {
		t.Fatalf("settlement of an acknowledged alert = %v, want ErrAlertAcked", err)
	}
	if _, err := w.Acknowledge("alert-1"); !errors.Is(err, impl.ErrAlertAcked) {
		t.Fatalf("second acknowledgement = %v, want ErrAlertAcked", err)
	}
	if _, err := w.Acknowledge("ghost"); !errors.Is(err, impl.ErrAlertMissing) {
		t.Fatalf("acknowledgement of an unknown alert = %v, want ErrAlertMissing", err)
	}
	view, err := w.Expire(400)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if view.Alerts != 1 || view.Groups != 1 || view.Recovered != 0 || view.Released != 50 {
		t.Fatalf("Expire = %+v, want the acknowledged alert closed without recovery", view)
	}
	if _, ok := w.GroupInfo("group-a"); ok {
		t.Fatalf("GroupInfo(group-a) still reports the empty group")
	}

	notified := impl.NewAlertDedupWindow(alertPolicy())
	raiseAlert(t, notified, "alert-2", "group-b", 4, 50, 300, 10)
	if _, err := notified.Settle("alert-2", 20); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if _, err := notified.Acknowledge("alert-2"); err != nil {
		t.Fatalf("Acknowledge: %v", err)
	}
	second, err := notified.Expire(400)
	if err != nil {
		t.Fatalf("second Expire: %v", err)
	}
	if second.Recovered != 0 || second.Released != 50 {
		t.Fatalf("second Expire = %+v, want no recovery for the acknowledged alert", second)
	}
	if budget := notified.Budget(); budget.Used != 20 {
		t.Fatalf("Budget = %+v, want the settled twenty kept", budget)
	}
	if stats := notified.Stats(); stats.Acknowledged != 1 || stats.Recovered != 0 {
		t.Fatalf("Stats = %+v, want one acknowledgement and no recovery", stats)
	}
}

func TestFreezeThawStopsAlertChanges(t *testing.T) {
	w := impl.NewAlertDedupWindow(alertPolicy())
	raiseAlert(t, w, "alert-1", "group-a", 4, 40, 90, 10)
	frozen, err := w.FreezeState("war-room")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "war-room" || frozen.Generation != 1 || frozen.Alerts != 1 {
		t.Fatalf("FreezeState = %+v, want the live alert kept under the frozen window", frozen)
	}
	if _, err := w.Admit("alert-2", "group-b", 2, 10, 60, 10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.Settle("alert-1", 10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("settlement on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.SettleBatch("group-a", 10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("batch settlement on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.Silence("group-a", 200); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("silence on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.Acknowledge("alert-1"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("acknowledgement on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.Expire(90); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("expiry on a frozen window = %v, want ErrFrozen", err)
	}
	if _, err := w.Rotate(90); !errors.Is(err, impl.ErrFrozen) {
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
	if _, err := w.Settle("alert-1", 10); err != nil {
		t.Fatalf("settlement after thaw: %v", err)
	}
	fresh := raiseAlert(t, w, "alert-2", "group-b", 2, 10, 60, 10)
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

// Window scenarios close due alerts, rotate a generation and resume from an
// opaque snapshot.
func TestExpireClosesDueAlertsAndEmitsRecovery(t *testing.T) {
	w := impl.NewAlertDedupWindow(alertPolicy())
	raiseAlert(t, w, "alert-1", "group-a", 2, 20, 40, 0)
	raiseAlert(t, w, "alert-2", "group-a", 4, 40, 90, 0)
	raiseAlert(t, w, "alert-3", "group-b", 3, 30, 30, 0)
	if _, err := w.Settle("alert-2", 10); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	view, err := w.Expire(60)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if view.Now != 60 || view.Alerts != 2 || view.Groups != 1 || view.Recovered != 1 || view.Released != 50 || view.Generation != 1 {
		t.Fatalf("Expire = %+v, want two alerts released and one recovery", view)
	}
	if _, ok := w.AlertInfo("alert-1"); ok {
		t.Fatalf("AlertInfo(alert-1) still reports the closed alert")
	}
	if _, ok := w.GroupInfo("group-b"); ok {
		t.Fatalf("GroupInfo(group-b) still reports the closed group")
	}
	alerts := w.ListAlerts("group-a")
	if len(alerts) != 1 || alerts[0].AlertID != "alert-2" {
		t.Fatalf("ListAlerts(group-a) = %+v, want alert-2 inside its silence", alerts)
	}
	if budget := w.Budget(); budget.Alerts != 1 || budget.Used != 10 || budget.Remaining != 1990 {
		t.Fatalf("Budget = %+v, want the closed cost released and the settlement kept", budget)
	}
	second, err := w.Expire(100)
	if err != nil {
		t.Fatalf("second Expire: %v", err)
	}
	if second.Alerts != 1 || second.Groups != 1 || second.Recovered != 1 || second.Released != 40 {
		t.Fatalf("second Expire = %+v, want the last alert released with its recovery", second)
	}
	if groups := w.ListGroups(); len(groups) != 0 {
		t.Fatalf("ListGroups = %+v, want every group closed", groups)
	}
	if stats := w.Stats(); stats.Expired != 3 || stats.Recovered != 2 {
		t.Fatalf("Stats = %+v, want three expired alerts and two recoveries", stats)
	}
}

func TestRotateAdvancesGeneration(t *testing.T) {
	w := impl.NewAlertDedupWindow(alertPolicy())
	raiseAlert(t, w, "alert-1", "group-a", 4, 80, 120, 10)
	raiseAlert(t, w, "alert-2", "group-b", 2, 50, 120, 10)
	view, err := w.Rotate(120)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if view.Generation != 2 || view.Released != 2 || view.Budget != 2000 || view.Now != 120 {
		t.Fatalf("Rotate = %+v, want generation two and two retired alerts", view)
	}
	if got := w.Generation(); got != 2 {
		t.Fatalf("Generation() = %d, want 2", got)
	}
	if _, err := w.Settle("alert-1", 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of a retired alert = %v, want ErrStaleGeneration", err)
	}
	if _, ok := w.AlertInfo("alert-1"); ok {
		t.Fatalf("AlertInfo(alert-1) still reports the retired alert")
	}
	if groups := w.ListGroups(); len(groups) != 0 {
		t.Fatalf("ListGroups = %+v, want every group retired", groups)
	}
	if budget := w.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 2000 || budget.Alerts != 0 {
		t.Fatalf("Budget = %+v, want a clean generation-two budget", budget)
	}
	fresh := raiseAlert(t, w, "alert-1", "group-a", 4, 40, 90, 10)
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

func TestSnapshotRestoreKeepsAlertState(t *testing.T) {
	w := impl.NewAlertDedupWindow(alertPolicy())
	raiseAlert(t, w, "alert-1", "group-a", 4, 100, 90, 10)
	raiseAlert(t, w, "alert-2", "group-b", 2, 60, 120, 10)
	if _, err := w.Settle("alert-1", 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewAlertDedupWindow(impl.AlertPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if got := target.Policy(); got != w.Policy() {
		t.Fatalf("Policy after restore = %+v, want %+v", got, w.Policy())
	}
	if budget := target.Budget(); budget.Used != 40 || budget.Remaining != 1960 || budget.Limit != 2000 || budget.Alerts != 2 {
		t.Fatalf("Budget after restore = %+v, want forty used over two alerts", budget)
	}
	restored, ok := target.AlertInfo("alert-1")
	if !ok || restored.Consumed != 40 || !restored.Notified || restored.Severity != 4 || restored.SilenceUntil != 100 {
		t.Fatalf("AlertInfo after restore = %+v/%v, want the partially notified alert", restored, ok)
	}
	group, ok := target.GroupInfo("group-a")
	if !ok || group.Alerts != 1 || group.Reserved != 100 || group.Settled != 40 || group.Notified != 1 {
		t.Fatalf("GroupInfo after restore = %+v/%v, want forty of one hundred settled", group, ok)
	}
	alerts := target.ListAlerts("group-a")
	if len(alerts) != 1 || alerts[0].AlertID != "alert-1" {
		t.Fatalf("ListAlerts after restore = %+v, want alert-1", alerts)
	}
	if _, err := target.Settle("alert-2", 60); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Remaining != 1900 {
		t.Fatalf("Budget after restoring the settlement = %+v, want one hundred used", budget)
	}
}

func TestSnapshotRestoreRejectsBadPayloadAtomically(t *testing.T) {
	w := impl.NewAlertDedupWindow(alertPolicy())
	raiseAlert(t, w, "alert-1", "group-a", 4, 100, 90, 10)
	raiseAlert(t, w, "alert-2", "group-b", 2, 60, 120, 10)
	if _, err := w.Settle("alert-1", 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewAlertDedupWindow(alertPolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	payloads := [][]byte{nil, {}, []byte("not-an-alert-dedup-window"), []byte("{")}
	for i, payload := range payloads {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 40 || budget.Alerts != 2 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous window", i, budget)
		}
		if restored, ok := target.AlertInfo("alert-1"); !ok || restored.Consumed != 40 {
			t.Fatalf("AlertInfo after rejected payload %d = %+v/%v, want the live alert", i, restored, ok)
		}
	}
}

// Concurrency scenarios use distinct groups and distinct alert identifiers;
// the same source is exercised only by the sequential admission tests.
func TestConcurrentDistinctGroupsAggregateIndependently(t *testing.T) {
	policy := alertPolicy()
	policy.MaxGroups = 8
	policy.MaxAlerts = 8
	policy.MaxPerGroup = 1
	policy.NotifyBudget = 1000
	policy.MaxCost = 10
	policy.MaxCompares = 8
	w := impl.NewAlertDedupWindow(policy)
	const workers = 8
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = w.Admit(fmt.Sprintf("alert-%02d", n), fmt.Sprintf("group-%02d", n), 3, 10, 60, n+1)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if groups := w.ListGroups(); len(groups) != workers {
		t.Fatalf("ListGroups = %+v, want %d groups", groups, workers)
	}
	if budget := w.Budget(); budget.Alerts != workers || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want %d live alerts and no settlement", budget, workers)
	}

	var settleWG sync.WaitGroup
	settleErrs := make([]error, workers)
	for i := 0; i < workers; i++ {
		settleWG.Add(1)
		go func(n int) {
			defer settleWG.Done()
			_, settleErrs[n] = w.Settle(fmt.Sprintf("alert-%02d", n), 10)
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
func TestWideAlertDedupMeetsLatencyAndMemoryBudget(t *testing.T) {
	const maxCompare = 28
	const groups = 24
	for _, total := range []int{30000, 60000} {
		policy := impl.AlertPolicy{
			MaxGroups:    groups,
			MaxAlerts:    total,
			MaxPerGroup:  total / groups,
			NotifyBudget: total * 2,
			MaxSeverity:  5,
			MaxCost:      8,
			MaxSilence:   1 << 30,
			MaxCompares:  maxCompare,
		}
		w := impl.NewAlertDedupWindow(policy)
		alertIDs := make([]string, 0, total)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			alertID := fmt.Sprintf("alert-%07d", i)
			raiseAlert(t, w, alertID, fmt.Sprintf("group-%02d", i%groups), i%5+1, 2, 1, i/groups+1)
			alertIDs = append(alertIDs, alertID)
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 60<<20 {
			t.Fatalf("%d alerts use %d bytes, want at most 60 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			start := time.Now()
			view, err := w.Settle(alertIDs[i%total], 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d alerts: Settle(%q): %v", total, alertIDs[i%total], err)
			}
			if view.Compared < 1 || view.Compared > maxCompare {
				t.Fatalf("%d alerts: Settle compared %d records, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 210*time.Microsecond {
			t.Fatalf("%d alerts p99 settle = %v, want at most 210us", total, p99)
		}
		if stats := w.Stats(); stats.Alerts != total || stats.Admitted != int64(total) {
			t.Fatalf("%d alerts: Stats = %+v, want every alert counted", total, stats)
		}
	}
}
