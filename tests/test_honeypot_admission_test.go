package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-security-honeypot-admission"
)

func honeypotPolicy() impl.HoneypotPolicy {
	return impl.HoneypotPolicy{
		MaxHoneypots:           8,
		MaxSessions:            16,
		MaxSessionsPerHoneypot: 2,
		TrapBudget:             1000,
		MaxPriority:            10,
		MaxSessionBudget:       200,
		MaxDeadline:            600,
		MaxCompares:            24,
	}
}

func startSession(t *testing.T, g *impl.HoneypotAdmissionGate, honeypotID, sessionID string, priority, budget, deadline int) impl.SessionView {
	t.Helper()
	session, err := g.Admit(honeypotID, sessionID, priority, budget, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d,%d): %v", honeypotID, sessionID, priority, budget, deadline, err)
	}
	return session
}

// Admission scenarios: policy replacement, one session per honeypot key,
// grouped admission and the per-honeypot ceiling.
func TestApplyPolicySwapsHoneypotBounds(t *testing.T) {
	g := impl.NewHoneypotAdmissionGate(honeypotPolicy())
	next := impl.HoneypotPolicy{
		MaxHoneypots:           12,
		MaxSessions:            24,
		MaxSessionsPerHoneypot: 4,
		TrapBudget:             1500,
		MaxPriority:            12,
		MaxSessionBudget:       300,
		MaxDeadline:            900,
		MaxCompares:            32,
	}
	if err := g.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := g.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
}

func TestApplyPolicyRejectsBadHoneypotBounds(t *testing.T) {
	g := impl.NewHoneypotAdmissionGate(honeypotPolicy())
	cases := []impl.HoneypotPolicy{
		{MaxHoneypots: 0, MaxSessions: 16, MaxSessionsPerHoneypot: 2, TrapBudget: 1000, MaxPriority: 10, MaxSessionBudget: 200, MaxDeadline: 600, MaxCompares: 24},
		{MaxHoneypots: 8, MaxSessions: 0, MaxSessionsPerHoneypot: 2, TrapBudget: 1000, MaxPriority: 10, MaxSessionBudget: 200, MaxDeadline: 600, MaxCompares: 24},
		{MaxHoneypots: 8, MaxSessions: 16, MaxSessionsPerHoneypot: 0, TrapBudget: 1000, MaxPriority: 10, MaxSessionBudget: 200, MaxDeadline: 600, MaxCompares: 24},
		{MaxHoneypots: 8, MaxSessions: 16, MaxSessionsPerHoneypot: 2, TrapBudget: 0, MaxPriority: 10, MaxSessionBudget: 200, MaxDeadline: 600, MaxCompares: 24},
		{MaxHoneypots: 8, MaxSessions: 16, MaxSessionsPerHoneypot: 2, TrapBudget: 1000, MaxPriority: 10, MaxSessionBudget: 200, MaxDeadline: 600, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := g.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := g.Policy(); got != honeypotPolicy() {
		t.Fatalf("Policy = %+v, want the original bounds after every rejection", got)
	}
}

func TestAdmitStartsTrapSession(t *testing.T) {
	g := impl.NewHoneypotAdmissionGate(honeypotPolicy())
	session := startSession(t, g, "hp-alpha", "sess-1", 5, 120, 90)
	if session.SessionID != "sess-1" || session.HoneypotID != "hp-alpha" || session.Priority != 5 {
		t.Fatalf("Admit = %+v, want sess-1 under hp-alpha at priority five", session)
	}
	if session.Budget != 120 || session.Observed != 0 || session.Deadline != 90 || session.Generation != 1 || session.Exhausted {
		t.Fatalf("Admit = %+v, want a fresh generation-one session at budget 120", session)
	}
	honeypot, ok := g.HoneypotInfo("hp-alpha")
	if !ok || honeypot.Sessions != 1 || honeypot.Reserved != 120 || honeypot.Observed != 0 || honeypot.Generation != 1 {
		t.Fatalf("HoneypotInfo = %+v/%v, want one reserved session", honeypot, ok)
	}
	if budget := g.Budget(); budget.Limit != 1000 || budget.Used != 0 || budget.Remaining != 1000 || budget.Honeypots != 1 || budget.Sessions != 1 {
		t.Fatalf("Budget = %+v, want an untouched shared trap budget", budget)
	}
	if window := g.WindowInfo(); window.Generation != 1 || window.Honeypots != 1 || window.Sessions != 1 || window.Admitted != 1 || window.Frozen {
		t.Fatalf("WindowInfo = %+v, want one live session in a clean window", window)
	}
	if stats := g.Stats(); stats.Admitted != 1 || stats.Honeypots != 1 || stats.Sessions != 1 {
		t.Fatalf("Stats = %+v, want one admitted session", stats)
	}
}

func TestAdmitRejectsDuplicateAndBadRanges(t *testing.T) {
	g := impl.NewHoneypotAdmissionGate(honeypotPolicy())
	startSession(t, g, "hp-alpha", "sess-1", 5, 100, 90)
	if _, err := g.Admit("hp-beta", "sess-1", 5, 40, 60); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("second admission of the same session = %v, want ErrSessionExists", err)
	}
	cases := []struct {
		honeypotID string
		sessionID  string
		priority   int
		budget     int
		deadline   int
		want       error
	}{
		{"", "sess-2", 5, 40, 60, impl.ErrInvalidArgument},
		{"hp-beta", "", 5, 40, 60, impl.ErrInvalidArgument},
		{"hp-beta", "sess-2", 11, 40, 60, impl.ErrPriorityRange},
		{"hp-beta", "sess-2", 5, 0, 60, impl.ErrSessionBudgetRange},
		{"hp-beta", "sess-2", 5, 201, 60, impl.ErrSessionBudgetRange},
		{"hp-beta", "sess-2", 5, 40, 0, impl.ErrDeadlineRange},
		{"hp-beta", "sess-2", 5, 40, 601, impl.ErrDeadlineRange},
	}
	for i, c := range cases {
		if _, err := g.Admit(c.honeypotID, c.sessionID, c.priority, c.budget, c.deadline); !errors.Is(err, c.want) {
			t.Fatalf("case %d: Admit(%q,%q,%d,%d,%d) = %v, want %v", i, c.honeypotID, c.sessionID, c.priority, c.budget, c.deadline, err, c.want)
		}
	}
	if _, ok := g.HoneypotInfo("hp-beta"); ok {
		t.Fatalf("HoneypotInfo(hp-beta) reported a honeypot after every rejection")
	}
	if stats := g.Stats(); stats.Rejected != 8 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want eight rejections and one admission", stats)
	}
}

func TestAdmitGroupKeepsHoneypotCeiling(t *testing.T) {
	policy := honeypotPolicy()
	policy.MaxHoneypots = 4
	policy.MaxSessions = 8
	policy.MaxSessionsPerHoneypot = 3
	g := impl.NewHoneypotAdmissionGate(policy)
	group, err := g.AdmitGroup("hp-alpha", []string{"s-1", "s-2", "s-3"}, 4, 50, 120)
	if err != nil {
		t.Fatalf("AdmitGroup: %v", err)
	}
	if len(group) != 3 {
		t.Fatalf("AdmitGroup returned %d sessions, want 3", len(group))
	}
	for i, session := range group {
		if session.HoneypotID != "hp-alpha" || session.Priority != 4 || session.Budget != 50 || session.Generation != 1 {
			t.Fatalf("group session %d = %+v, want a generation-one hp-alpha session", i, session)
		}
	}
	if _, err := g.AdmitGroup("hp-beta", []string{"s-4", "s-5", "s-6"}, 4, 50, 120); err != nil {
		t.Fatalf("second AdmitGroup: %v", err)
	}
	if _, err := g.AdmitGroup("hp-gamma", []string{"s-7", "s-8", "s-9"}, 4, 50, 120); !errors.Is(err, impl.ErrSessionCap) {
		t.Fatalf("group over the session ceiling = %v, want ErrSessionCap", err)
	}
	if _, err := g.AdmitGroup("hp-alpha", []string{"s-10"}, 4, 50, 120); !errors.Is(err, impl.ErrSessionCap) {
		t.Fatalf("group over the per-honeypot ceiling = %v, want ErrSessionCap", err)
	}
	if _, err := g.AdmitGroup("hp-alpha", []string{"s-10", "s-10"}, 4, 50, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("group with a repeated session = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.AdmitGroup("hp-alpha", nil, 4, 50, 120); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty group = %v, want ErrInvalidArgument", err)
	}
	if budget := g.Budget(); budget.Sessions != 6 || budget.Honeypots != 2 || budget.Used != 0 {
		t.Fatalf("Budget after rejected groups = %+v, want six sessions under two honeypots", budget)
	}
}

// Settlement scenarios charge observed interaction to the shared trap budget
// and keep the per-session remainder.
func TestSettleChargesTrapBudget(t *testing.T) {
	g := impl.NewHoneypotAdmissionGate(honeypotPolicy())
	session := startSession(t, g, "hp-alpha", "sess-1", 5, 100, 90)
	first, err := g.Settle(session.SessionID, 40)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Consumed != 40 || first.Remaining != 60 || first.Session.Observed != 40 || first.Session.Exhausted {
		t.Fatalf("Settle = %+v, want forty observed and sixty left", first)
	}
	if first.Compared < 1 || first.Compared > 24 {
		t.Fatalf("Settle compared %d records, want 1..24", first.Compared)
	}
	if budget := g.Budget(); budget.Used != 40 || budget.Remaining != 960 {
		t.Fatalf("Budget = %+v, want forty used", budget)
	}
	usage, err := g.Usage("hp-alpha")
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	if usage.Sessions != 1 || usage.Reserved != 100 || usage.Observed != 40 || usage.Remaining != 60 {
		t.Fatalf("Usage = %+v, want forty of one hundred observed", usage)
	}
	second, err := g.Settle(session.SessionID, 60)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || !second.Session.Exhausted || second.Session.Observed != 100 {
		t.Fatalf("second Settle = %+v, want the session exhausted", second)
	}
	if budget := g.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget = %+v, want one hundred used", budget)
	}
	if stats := g.Stats(); stats.Settled != 1 || stats.Compared <= 0 {
		t.Fatalf("Stats = %+v, want one exhausted session and comparisons counted", stats)
	}
}

func TestSettleRejectsOverdraftAndReplay(t *testing.T) {
	g := impl.NewHoneypotAdmissionGate(honeypotPolicy())
	session := startSession(t, g, "hp-alpha", "sess-1", 2, 50, 60)
	if _, err := g.Settle(session.SessionID, 70); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the session budget = %v, want ErrOverdraft", err)
	}
	if _, err := g.Settle("ghost-1", 10); !errors.Is(err, impl.ErrSessionMissing) {
		t.Fatalf("settlement of an unknown session = %v, want ErrSessionMissing", err)
	}
	if _, err := g.Settle(session.SessionID, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero settlement = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Settle(session.SessionID, 50); err != nil {
		t.Fatalf("full settlement: %v", err)
	}
	if _, err := g.Settle(session.SessionID, 10); !errors.Is(err, impl.ErrSessionExhausted) {
		t.Fatalf("replayed settlement = %v, want ErrSessionExhausted", err)
	}
	if budget := g.Budget(); budget.Used != 50 || budget.Remaining != 950 {
		t.Fatalf("Budget = %+v, want fifty used after rejected retries", budget)
	}

	tight := honeypotPolicy()
	tight.TrapBudget = 30
	h := impl.NewHoneypotAdmissionGate(tight)
	limited := startSession(t, h, "hp-alpha", "sess-1", 2, 50, 60)
	if _, err := h.Settle(limited.SessionID, 40); !errors.Is(err, impl.ErrTrapBudgetExhausted) {
		t.Fatalf("settlement over the shared budget = %v, want ErrTrapBudgetExhausted", err)
	}
	if budget := h.Budget(); budget.Used != 0 || budget.Remaining != 30 {
		t.Fatalf("Budget after an over-budget settlement = %+v, want it untouched", budget)
	}
	if _, err := h.Settle(limited.SessionID, 30); err != nil {
		t.Fatalf("settlement fitting the budget: %v", err)
	}
	if _, err := h.Settle(limited.SessionID, 20); !errors.Is(err, impl.ErrTrapBudgetExhausted) {
		t.Fatalf("settlement past the drained budget = %v, want ErrTrapBudgetExhausted", err)
	}
	if budget := h.Budget(); budget.Used != 30 || budget.Remaining != 0 {
		t.Fatalf("Budget = %+v, want thirty used", budget)
	}
}

func TestRenewSessionMovesDeadline(t *testing.T) {
	g := impl.NewHoneypotAdmissionGate(honeypotPolicy())
	session := startSession(t, g, "hp-alpha", "sess-1", 3, 45, 60)
	renewed, err := g.RenewSession(session.SessionID, 120)
	if err != nil {
		t.Fatalf("RenewSession: %v", err)
	}
	if renewed.Deadline != 120 || renewed.SessionID != session.SessionID || renewed.Budget != 45 {
		t.Fatalf("RenewSession = %+v, want the deadline moved to 120", renewed)
	}
	if _, err := g.RenewSession(session.SessionID, 30); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("renewal to an earlier deadline = %v, want ErrDeadlineRange", err)
	}
	if _, err := g.RenewSession(session.SessionID, 601); !errors.Is(err, impl.ErrDeadlineRange) {
		t.Fatalf("renewal past the policy window = %v, want ErrDeadlineRange", err)
	}
	if _, err := g.RenewSession("ghost-1", 120); !errors.Is(err, impl.ErrSessionMissing) {
		t.Fatalf("renewal of an unknown session = %v, want ErrSessionMissing", err)
	}
	if budget := g.Budget(); budget.Used != 0 || budget.Sessions != 1 {
		t.Fatalf("Budget after renewal = %+v, want the session untouched", budget)
	}
	if stats := g.Stats(); stats.Renewed != 1 || stats.Rejected != 3 {
		t.Fatalf("Stats = %+v, want one renewal and three rejections", stats)
	}
}

// Expiry scenarios disconnect sessions at the deadline and drop empty
// honeypots.
func TestExpireDisconnectsAtDeadline(t *testing.T) {
	g := impl.NewHoneypotAdmissionGate(honeypotPolicy())
	startSession(t, g, "hp-alpha", "s-1", 3, 30, 40)
	startSession(t, g, "hp-alpha", "s-2", 4, 40, 90)
	startSession(t, g, "hp-beta", "s-3", 2, 20, 30)
	view, err := g.Expire(60)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if view.Now != 60 || view.Sessions != 2 || view.Honeypots != 1 || view.Released != 50 || view.Generation != 1 {
		t.Fatalf("Expire = %+v, want two sessions released and hp-beta disconnected", view)
	}
	if _, ok := g.SessionInfo("s-1"); ok {
		t.Fatalf("SessionInfo(s-1) still reports the disconnected session")
	}
	if _, ok := g.HoneypotInfo("hp-beta"); ok {
		t.Fatalf("HoneypotInfo(hp-beta) still reports the disconnected honeypot")
	}
	if honeypots := g.ListHoneypots(); len(honeypots) != 1 || honeypots[0].HoneypotID != "hp-alpha" {
		t.Fatalf("ListHoneypots = %+v, want hp-alpha with a live session", honeypots)
	}
	if budget := g.Budget(); budget.Sessions != 1 || budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want the disconnected budget returned", budget)
	}
	if window := g.WindowInfo(); window.Sessions != 1 || window.Honeypots != 1 {
		t.Fatalf("WindowInfo = %+v, want one session and one honeypot left", window)
	}
	if stats := g.Stats(); stats.Expired != 2 {
		t.Fatalf("Stats = %+v, want two disconnected sessions", stats)
	}
	second, err := g.Expire(100)
	if err != nil {
		t.Fatalf("second Expire: %v", err)
	}
	if second.Sessions != 1 || second.Honeypots != 1 || second.Released != 40 {
		t.Fatalf("second Expire = %+v, want the last session released", second)
	}
	if honeypots := g.ListHoneypots(); len(honeypots) != 0 {
		t.Fatalf("ListHoneypots = %+v, want every honeypot disconnected", honeypots)
	}
}

func TestRotateInvalidatesOldSessions(t *testing.T) {
	g := impl.NewHoneypotAdmissionGate(honeypotPolicy())
	startSession(t, g, "hp-alpha", "s-1", 5, 80, 120)
	startSession(t, g, "hp-beta", "s-2", 4, 50, 120)
	view, err := g.Rotate(120)
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if view.Generation != 2 || view.Released != 2 || view.Budget != 1000 || view.Now != 120 {
		t.Fatalf("Rotate = %+v, want generation two and two disconnected sessions", view)
	}
	if g.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", g.Generation())
	}
	if _, err := g.Settle("s-1", 10); !errors.Is(err, impl.ErrStaleGeneration) {
		t.Fatalf("settlement of a stale session = %v, want ErrStaleGeneration", err)
	}
	if _, ok := g.SessionInfo("s-1"); ok {
		t.Fatalf("SessionInfo(s-1) still reports the stale session")
	}
	if honeypots := g.ListHoneypots(); len(honeypots) != 0 {
		t.Fatalf("ListHoneypots = %+v, want every honeypot dropped", honeypots)
	}
	if budget := g.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1000 || budget.Sessions != 0 {
		t.Fatalf("Budget = %+v, want a clean generation-two budget", budget)
	}
	fresh := startSession(t, g, "hp-alpha", "s-1", 5, 40, 90)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
	if stats := g.Stats(); stats.Rotated != 1 {
		t.Fatalf("Stats = %+v, want one rotation", stats)
	}
	if next, err := g.Rotate(300); err != nil || next.Generation != 3 {
		t.Fatalf("second Rotate = %+v/%v, want generation three", next, err)
	}
}

func TestFreezeThawPausesTrapGate(t *testing.T) {
	g := impl.NewHoneypotAdmissionGate(honeypotPolicy())
	startSession(t, g, "hp-alpha", "s-1", 5, 100, 90)
	frozen, err := g.FreezeState("incident-drill")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "incident-drill" || frozen.Generation != 1 || frozen.Sessions != 1 {
		t.Fatalf("FreezeState = %+v, want one live session under the frozen gate", frozen)
	}
	if _, err := g.Admit("hp-beta", "s-2", 5, 40, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("admission on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.AdmitGroup("hp-beta", []string{"s-2"}, 5, 40, 60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("group admission on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.Settle("s-1", 10); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("settlement on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.RenewSession("s-1", 120); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("renewal on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.Expire(60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("expiry on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.Rotate(60); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("rotation on a frozen gate = %v, want ErrFrozen", err)
	}
	if _, err := g.FreezeState("again"); !errors.Is(err, impl.ErrFrozen) {
		t.Fatalf("second freeze = %v, want ErrFrozen", err)
	}
	thawed, err := g.ThawState("resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" || thawed.Generation != 1 {
		t.Fatalf("ThawState = %+v, want a running gate at generation one", thawed)
	}
	if _, err := g.Settle("s-1", 10); err != nil {
		t.Fatalf("settlement after thaw: %v", err)
	}
	fresh := startSession(t, g, "hp-beta", "s-2", 5, 40, 60)
	if fresh.Generation != 1 {
		t.Fatalf("Admit after thaw = %+v, want generation one", fresh)
	}
	if _, err := g.ThawState("resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := g.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 2 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and two admissions", stats)
	}
}

// Recovery scenarios resume an opaque snapshot on another instance and reject
// malformed payloads atomically.
func TestSnapshotRestoreKeepsTrapState(t *testing.T) {
	policy := honeypotPolicy()
	policy.MaxSessionsPerHoneypot = 2
	g := impl.NewHoneypotAdmissionGate(policy)
	startSession(t, g, "hp-alpha", "s-1", 5, 100, 90)
	startSession(t, g, "hp-beta", "s-2", 2, 60, 120)
	if _, err := g.Settle("s-1", 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewHoneypotAdmissionGate(impl.HoneypotPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 || target.Frozen() {
		t.Fatalf("restored generation/frozen = %d/%v, want 1/false", target.Generation(), target.Frozen())
	}
	if got := target.Policy(); got != policy {
		t.Fatalf("Policy after restore = %+v, want %+v", got, policy)
	}
	if budget := target.Budget(); budget.Used != 40 || budget.Remaining != 960 || budget.Limit != 1000 || budget.Sessions != 2 {
		t.Fatalf("Budget after restore = %+v, want forty used over two sessions", budget)
	}
	restored, ok := target.SessionInfo("s-1")
	if !ok || restored.Observed != 40 || restored.Exhausted || restored.Priority != 5 || restored.Deadline != 90 {
		t.Fatalf("SessionInfo after restore = %+v/%v, want the partially observed session", restored, ok)
	}
	honeypot, ok := target.HoneypotInfo("hp-alpha")
	if !ok || honeypot.Sessions != 1 || honeypot.Reserved != 100 || honeypot.Observed != 40 {
		t.Fatalf("HoneypotInfo after restore = %+v/%v, want forty of one hundred observed", honeypot, ok)
	}
	usage, err := target.Usage("hp-beta")
	if err != nil || usage.Remaining != 60 || usage.Observed != 0 {
		t.Fatalf("Usage(hp-beta) after restore = %+v/%v, want the untouched sixty", usage, err)
	}
	if _, err := target.Settle("s-2", 60); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget after restoring the settlement = %+v, want one hundred used", budget)
	}
}

func TestSnapshotRestoreRejectsBadPayloadAtomically(t *testing.T) {
	g := impl.NewHoneypotAdmissionGate(honeypotPolicy())
	startSession(t, g, "hp-alpha", "s-1", 5, 100, 90)
	startSession(t, g, "hp-beta", "s-2", 2, 60, 120)
	if _, err := g.Settle("s-1", 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewHoneypotAdmissionGate(honeypotPolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	payloads := [][]byte{nil, {}, []byte("not-a-honeypot-gate"), []byte("{")}
	for i, payload := range payloads {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if budget := target.Budget(); budget.Used != 40 || budget.Sessions != 2 {
			t.Fatalf("Budget after rejected payload %d = %+v, want the previous window", i, budget)
		}
		if restored, ok := target.SessionInfo("s-1"); !ok || restored.Observed != 40 {
			t.Fatalf("SessionInfo after rejected payload %d = %+v/%v, want the live session", i, restored, ok)
		}
	}
}

// Concurrency scenarios use distinct honeypot keys and distinct session
// identifiers; the same key is exercised only by the sequential tests.
func TestConcurrentDistinctHoneypotsAdmitIndependently(t *testing.T) {
	policy := honeypotPolicy()
	policy.MaxHoneypots = 8
	policy.MaxSessions = 8
	policy.MaxSessionsPerHoneypot = 1
	g := impl.NewHoneypotAdmissionGate(policy)
	const workers = 8
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, errs[n] = g.Admit(fmt.Sprintf("hp-%02d", n), fmt.Sprintf("sess-%02d", n), 3, 10, 60)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("writer %d: Admit: %v", i, err)
		}
	}
	if honeypots := g.ListHoneypots(); len(honeypots) != workers {
		t.Fatalf("ListHoneypots = %+v, want %d honeypots", honeypots, workers)
	}
	if budget := g.Budget(); budget.Sessions != workers || budget.Used != 0 {
		t.Fatalf("Budget = %+v, want %d live sessions and no settlement", budget, workers)
	}

	var settleWG sync.WaitGroup
	settleErrs := make([]error, workers)
	for i := 0; i < workers; i++ {
		settleWG.Add(1)
		go func(n int) {
			defer settleWG.Done()
			_, settleErrs[n] = g.Settle(fmt.Sprintf("sess-%02d", n), 10)
		}(i)
	}
	settleWG.Wait()
	for i, err := range settleErrs {
		if err != nil {
			t.Fatalf("settler %d: Settle: %v", i, err)
		}
	}
	if budget := g.Budget(); budget.Used != 80 || budget.Remaining != 920 {
		t.Fatalf("Budget = %+v, want eighty used", budget)
	}
	if stats := g.Stats(); stats.Settled != 8 || stats.Admitted != 8 {
		t.Fatalf("Stats = %+v, want eight admissions and eight settlements", stats)
	}
}

// Wide scale: admission and settlement must stay inside the p99, memory and
// comparison budgets at both target sizes.
func TestWideTrapGateMeetsLatencyAndMemoryBudget(t *testing.T) {
	const maxCompare = 24
	for _, total := range []int{30000, 60000} {
		policy := impl.HoneypotPolicy{
			MaxHoneypots:           total,
			MaxSessions:            total,
			MaxSessionsPerHoneypot: 1,
			TrapBudget:             total * 4,
			MaxPriority:            10,
			MaxSessionBudget:       2,
			MaxDeadline:            1 << 30,
			MaxCompares:            maxCompare,
		}
		g := impl.NewHoneypotAdmissionGate(policy)
		sessionIDs := make([]string, 0, total)

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			honeypotID := fmt.Sprintf("hp-%07d", i)
			sessionID := fmt.Sprintf("sess-%07d", i)
			startSession(t, g, honeypotID, sessionID, i%10, 2, 1000)
			sessionIDs = append(sessionIDs, sessionID)
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 72<<20 {
			t.Fatalf("%d sessions use %d bytes, want at most 72 MiB", total, used)
		}

		const probes = 2000
		durations := make([]time.Duration, 0, probes)
		for i := 0; i < probes; i++ {
			start := time.Now()
			view, err := g.Settle(sessionIDs[i%total], 1)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d sessions: Settle(%q): %v", total, sessionIDs[i%total], err)
			}
			if view.Compared < 1 || view.Compared > maxCompare {
				t.Fatalf("%d sessions: Settle compared %d records, want 1..%d", total, view.Compared, maxCompare)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 320*time.Microsecond {
			t.Fatalf("%d sessions p99 settle = %v, want at most 320us", total, p99)
		}
		if stats := g.Stats(); stats.Sessions != total || stats.Admitted != int64(total) {
			t.Fatalf("%d sessions: Stats = %+v, want every session counted", total, stats)
		}
	}
}
