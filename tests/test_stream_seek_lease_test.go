package task

import (
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	impl "gsb/batch70-go-game-stream-seek-lease"
)

func seekPolicy() impl.SessionPolicy {
	return impl.SessionPolicy{
		MaxSessions:          6,
		MaxTicketsPerSession: 10,
		LeaseTTL:             90,
		MaxCredit:            4800,
		MaxCompare:           128,
	}
}

func admitSession(t *testing.T, w *impl.StreamSeekLease, sessionID, decoderID string, credit, at int64) impl.SessionView {
	t.Helper()
	view, err := w.Admit(sessionID, decoderID, credit, at)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d): %v", sessionID, decoderID, credit, at, err)
	}
	return view
}

func issueSeek(t *testing.T, w *impl.StreamSeekLease, sessionID, ticketID string, offset, credit, at int64) impl.TicketView {
	t.Helper()
	view, err := w.IssueTicket(sessionID, ticketID, offset, credit, at)
	if err != nil {
		t.Fatalf("IssueTicket(%q,%q,%d,%d,%d): %v", sessionID, ticketID, offset, credit, at, err)
	}
	return view
}

// Policy scenarios: replacement bounds and rejection of unusable bounds.
func TestApplyPolicyReplacesLeaseBoundsAndRejectsInvalid(t *testing.T) {
	w := impl.NewStreamSeekLease(seekPolicy())
	next := impl.SessionPolicy{
		MaxSessions:          9,
		MaxTicketsPerSession: 14,
		LeaseTTL:             120,
		MaxCredit:            6400,
		MaxCompare:           160,
	}
	if err := w.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy(next) = %v, want nil", err)
	}
	if got := w.Policy(); got != next {
		t.Fatalf("Policy() = %+v, want %+v", got, next)
	}
	invalid := []impl.SessionPolicy{
		{MaxSessions: 0, MaxTicketsPerSession: 10, LeaseTTL: 90, MaxCredit: 4800, MaxCompare: 128},
		{MaxSessions: 6, MaxTicketsPerSession: 0, LeaseTTL: 90, MaxCredit: 4800, MaxCompare: 128},
		{MaxSessions: 6, MaxTicketsPerSession: 10, LeaseTTL: 0, MaxCredit: 4800, MaxCompare: 128},
		{MaxSessions: 6, MaxTicketsPerSession: 10, LeaseTTL: 90, MaxCredit: 0, MaxCompare: 128},
		{MaxSessions: 6, MaxTicketsPerSession: 10, LeaseTTL: 90, MaxCredit: 4800, MaxCompare: 0},
	}
	for i, policy := range invalid {
		if err := w.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidSeekPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidSeekPolicy", i, policy, err)
		}
	}
	if got := w.Policy(); got != next {
		t.Fatalf("Policy() after rejected bounds = %+v, want %+v", got, next)
	}
}

// Admission scenarios: one decoder per session, duplicate rejection and the
// session ceiling.
func TestAdmitGrantsDecoderToSession(t *testing.T) {
	w := impl.NewStreamSeekLease(seekPolicy())
	session := admitSession(t, w, "session-a", "decoder-1", 240, 1000)
	if session.SessionID != "session-a" || session.DecoderID != "decoder-1" || session.State != impl.SessionActive || session.Generation != 1 {
		t.Fatalf("Admit = %+v, want an active first lease at generation one", session)
	}
	if session.ExpiresAt != 1090 || session.Remaining != 240 || session.Tickets != 0 || session.Renewals != 0 || session.SettledCredit != 0 {
		t.Fatalf("Admit = %+v, want the policy TTL and the initial credit", session)
	}
	if budget := w.Budget(); budget.Capacity != 4800 || budget.Used != 240 || budget.Remaining != 4560 || budget.Tickets != 0 || budget.Generation != 1 {
		t.Fatalf("Budget = %+v, want the initial credit charged", budget)
	}
	usage, err := w.Usage("session-a")
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	if usage.DecoderID != "decoder-1" || usage.Credit != 240 || usage.Remaining != 240 || usage.State != impl.SessionActive {
		t.Fatalf("Usage = %+v, want the whole lease held by the session", usage)
	}
	if sessions := w.Sessions(); len(sessions) != 1 || sessions[0] != "session-a" {
		t.Fatalf("Sessions = %+v, want the one admitted session", sessions)
	}
	if stats := w.Stats(); stats.Sessions != 1 || stats.Active != 1 || stats.Renewals != 0 {
		t.Fatalf("Stats = %+v, want one active lease", stats)
	}
}

func TestAdmitRejectsDuplicateDecodersAndOverCap(t *testing.T) {
	policy := seekPolicy()
	policy.MaxSessions = 2
	w := impl.NewStreamSeekLease(policy)
	admitSession(t, w, "session-a", "decoder-1", 10, 1000)
	admitSession(t, w, "session-b", "decoder-2", 10, 1000)
	if _, err := w.Admit("session-a", "decoder-2", 10, 1000); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("second lease for one session = %v, want ErrSessionExists", err)
	}
	if _, err := w.Admit("session-c", "decoder-1", 10, 1000); !errors.Is(err, impl.ErrSessionCap) {
		t.Fatalf("third session lease = %v, want ErrSessionCap", err)
	}
	if _, err := w.Admit("session-c", "decoder-1", 0, 1000); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero credit = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.Admit("session-c", "", 10, 1000); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty decoder = %v, want ErrInvalidArgument", err)
	}
	if session, ok := w.Session("session-a"); !ok || session.DecoderID != "decoder-1" {
		t.Fatalf("Session(session-a) = %+v/%v, want the original decoder", session, ok)
	}
	if stats := w.Stats(); stats.Rejects != 4 || stats.Sessions != 2 {
		t.Fatalf("Stats = %+v, want four rejections and two leases", stats)
	}
}

// Renewal scenarios: seek activity on the same decoder and rejection for a
// foreign decoder or a frozen session.
func TestRenewExtendsLeaseAndChargesCredit(t *testing.T) {
	w := impl.NewStreamSeekLease(seekPolicy())
	admitSession(t, w, "session-a", "decoder-1", 120, 1000)
	renewed, err := w.Renew("session-a", "decoder-1", 40, 1010)
	if err != nil {
		t.Fatalf("Renew: %v", err)
	}
	if renewed.DecoderID != "decoder-1" || renewed.ExpiresAt != 1100 || renewed.Remaining != 160 || renewed.Renewals != 1 {
		t.Fatalf("Renew = %+v, want the lease extended by one TTL and forty credit", renewed)
	}
	if budget := w.Budget(); budget.Used != 160 || budget.Remaining != 4640 {
		t.Fatalf("Budget = %+v, want the renewal charged", budget)
	}
	usage, err := w.Usage("session-a")
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	if usage.Credit != 160 || usage.Remaining != 160 {
		t.Fatalf("Usage = %+v, want the renewed credit", usage)
	}
	if _, err := w.Renew("session-a", "decoder-1", 0, 1010); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero-credit renewal = %v, want ErrInvalidArgument", err)
	}
	if stats := w.Stats(); stats.Renewals != 1 || stats.Rejects != 1 {
		t.Fatalf("Stats = %+v, want one renewal and one rejection", stats)
	}
}

func TestRenewRejectsForeignDecoderAndFrozenSession(t *testing.T) {
	w := impl.NewStreamSeekLease(seekPolicy())
	admitSession(t, w, "session-a", "decoder-1", 120, 1000)
	if _, err := w.Renew("session-a", "decoder-2", 40, 1010); !errors.Is(err, impl.ErrDecoderMismatch) {
		t.Fatalf("renewal on a foreign decoder = %v, want ErrDecoderMismatch", err)
	}
	if _, err := w.FreezeState("session-a"); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if _, err := w.Renew("session-a", "decoder-1", 40, 1020); !errors.Is(err, impl.ErrSessionFrozen) {
		t.Fatalf("renewal on a frozen lease = %v, want ErrSessionFrozen", err)
	}
	if _, err := w.IssueTicket("session-a", "seek-01", 500, 10, 1020); !errors.Is(err, impl.ErrSessionFrozen) {
		t.Fatalf("seek on a frozen lease = %v, want ErrSessionFrozen", err)
	}
	if budget := w.Budget(); budget.Used != 120 {
		t.Fatalf("Budget = %+v, want only the initial credit after rejected renewals", budget)
	}
}

// Ticket scenarios: a seek request against the current decoder, the occupied
// offset map, and credit returned on void.
func TestIssueTicketAndVoidReturnCredit(t *testing.T) {
	w := impl.NewStreamSeekLease(seekPolicy())
	admitSession(t, w, "session-a", "decoder-1", 120, 1000)
	ticket := issueSeek(t, w, "session-a", "seek-01", 3000, 35, 1010)
	if ticket.SessionID != "session-a" || ticket.DecoderID != "decoder-1" || ticket.Offset != 3000 || ticket.Credit != 35 || ticket.State != impl.TicketIssued || ticket.Generation != 1 || ticket.SettledAt != 0 {
		t.Fatalf("IssueTicket = %+v, want a live ticket on the current decoder", ticket)
	}
	if tickets := w.Tickets("session-a"); len(tickets) != 1 || tickets[0] != "seek-01" {
		t.Fatalf("Tickets = %+v, want the issued ticket", tickets)
	}
	if session, ok := w.Session("session-a"); !ok || session.Remaining != 155 || session.Tickets != 1 {
		t.Fatalf("Session = %+v/%v, want the ticket credit held by the lease", session, ok)
	}
	if budget := w.Budget(); budget.Used != 155 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the ticket credit charged", budget)
	}
	window, ok := w.SeekWindow("session-a")
	if !ok || window.Start != 3000 || window.End != 3001 || window.Slots != 1 || window.Tickets != 1 || window.Generation != 1 {
		t.Fatalf("SeekWindow = %+v/%v, want the single seek offset", window, ok)
	}
	issueSeek(t, w, "session-a", "seek-02", 4096, 20, 1015)
	window, ok = w.SeekWindow("session-a")
	if !ok || window.Start != 3000 || window.End != 4097 || window.Slots != 2 {
		t.Fatalf("SeekWindow = %+v/%v, want both seek offsets", window, ok)
	}
	voided, err := w.VoidTicket("seek-01", 1020)
	if err != nil {
		t.Fatalf("VoidTicket: %v", err)
	}
	if voided.State != impl.TicketVoided || voided.SettledAt != 1020 {
		t.Fatalf("VoidTicket = %+v, want a voided ticket", voided)
	}
	if session, ok := w.Session("session-a"); !ok || session.Remaining != 140 || session.Tickets != 1 {
		t.Fatalf("Session after void = %+v/%v, want the ticket credit returned", session, ok)
	}
	window, ok = w.SeekWindow("session-a")
	if !ok || window.Start != 4096 || window.End != 4097 || window.Slots != 1 {
		t.Fatalf("SeekWindow after void = %+v/%v, want only the later offset", window, ok)
	}
	if _, err := w.VoidTicket("seek-01", 1020); !errors.Is(err, impl.ErrTicketVoided) {
		t.Fatalf("second void = %v, want ErrTicketVoided", err)
	}
	if _, err := w.VoidTicket("ghost", 1020); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("void of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if _, err := w.IssueTicket("session-a", "seek-01", 7000, 10, 1020); !errors.Is(err, impl.ErrTicketExists) {
		t.Fatalf("reissue of a ticket identifier = %v, want ErrTicketExists", err)
	}
	if stats := w.Stats(); stats.Issued != 2 || stats.Voided != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats = %+v, want two issued and one voided ticket", stats)
	}
}

func TestIssueTicketRejectsDuplicateOffsetAndStaleSession(t *testing.T) {
	w := impl.NewStreamSeekLease(seekPolicy())
	admitSession(t, w, "session-a", "decoder-1", 120, 1000)
	issueSeek(t, w, "session-a", "seek-01", 100, 10, 1010)
	if _, err := w.IssueTicket("session-a", "seek-02", 100, 10, 1011); !errors.Is(err, impl.ErrOffsetOccupied) {
		t.Fatalf("second ticket on one offset = %v, want ErrOffsetOccupied", err)
	}
	if _, err := w.IssueTicket("session-a", "seek-03", 200, 0, 1011); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero-credit ticket = %v, want ErrInvalidArgument", err)
	}
	if _, err := w.IssueTicket("session-a", "seek-04", -1, 10, 1011); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("negative offset = %v, want ErrInvalidArgument", err)
	}
	if err := w.Rotate(2); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if _, err := w.IssueTicket("session-a", "seek-05", 300, 10, 1020); !errors.Is(err, impl.ErrSessionMissing) {
		t.Fatalf("ticket after rotation = %v, want ErrSessionMissing", err)
	}
	if stats := w.Stats(); stats.Issued != 1 {
		t.Fatalf("Stats = %+v, want only the first ticket issued", stats)
	}
}

// Settlement scenarios: releasing the whole lease at expiry and clearing the
// decoder.
func TestSettleReleasesCreditAndClearsDecoder(t *testing.T) {
	w := impl.NewStreamSeekLease(seekPolicy())
	admitSession(t, w, "session-a", "decoder-1", 240, 1000)
	issueSeek(t, w, "session-a", "seek-01", 3000, 30, 1010)
	settled, err := w.Settle("session-a", 1100)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if settled.SessionID != "session-a" || settled.DecoderID != "decoder-1" || settled.Credit != 270 || !settled.Released || settled.Remaining != 0 || settled.At != 1100 {
		t.Fatalf("Settle = %+v, want the whole lease released", settled)
	}
	if session, ok := w.Session("session-a"); !ok || session.State != impl.SessionExpired || session.DecoderID != "" || session.Remaining != 0 || session.SettledCredit != 270 {
		t.Fatalf("Session = %+v/%v, want the decoder cleared after settlement", session, ok)
	}
	if budget := w.Budget(); budget.Used != 0 || budget.Remaining != 4800 || budget.Tickets != 0 {
		t.Fatalf("Budget = %+v, want the credit returned", budget)
	}
	if record, ok := w.Settlement("session-a"); !ok || record.Credit != 270 {
		t.Fatalf("Settlement = %+v/%v, want the recorded settlement", record, ok)
	}
	if records := w.Settlements(); len(records) != 1 || records[0] != "session-a" {
		t.Fatalf("Settlements = %+v, want one recorded settlement", records)
	}
	if ticket, ok := w.Ticket("seek-01"); !ok || ticket.State != impl.TicketSettled {
		t.Fatalf("Ticket = %+v/%v, want the ticket settled with the lease", ticket, ok)
	}
	if _, err := w.Settle("session-a", 1110); !errors.Is(err, impl.ErrSessionExpired) {
		t.Fatalf("second settlement = %v, want ErrSessionExpired", err)
	}
	if stats := w.Stats(); stats.Settled != 1 || stats.SettledCredit != 270 {
		t.Fatalf("Stats = %+v, want one settlement with two hundred seventy credit", stats)
	}
}

func TestSettleRejectsEarlyAndUnknownSession(t *testing.T) {
	w := impl.NewStreamSeekLease(seekPolicy())
	if _, err := w.Settle("ghost", 1100); !errors.Is(err, impl.ErrSessionMissing) {
		t.Fatalf("settlement of an unknown session = %v, want ErrSessionMissing", err)
	}
	if _, err := w.Settle("", 1100); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("settlement of an empty session = %v, want ErrInvalidArgument", err)
	}
	admitSession(t, w, "session-a", "decoder-1", 240, 1000)
	if _, err := w.Settle("session-a", 1000); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("settlement before the expiry = %v, want ErrInvalidArgument", err)
	}
	if session, ok := w.Session("session-a"); !ok || session.State != impl.SessionActive || session.Remaining != 240 {
		t.Fatalf("Session = %+v/%v, want the lease still active", session, ok)
	}
	if budget := w.Budget(); budget.Used != 240 {
		t.Fatalf("Budget = %+v, want nothing released by rejected settlement", budget)
	}
}

// Expiry scenarios: reclaiming leases at TTL while frozen sessions keep theirs.
func TestExpireReclaimsTimedOutSessions(t *testing.T) {
	w := impl.NewStreamSeekLease(seekPolicy())
	admitSession(t, w, "short", "decoder-1", 25, 1000)
	admitSession(t, w, "long", "decoder-2", 45, 1020)
	if _, err := w.FreezeState("long"); err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	reclaimed, err := w.Expire(1090)
	if err != nil {
		t.Fatalf("Expire: %v", err)
	}
	if len(reclaimed) != 1 || reclaimed[0] != "short" {
		t.Fatalf("Expire = %+v, want only the short lease reclaimed", reclaimed)
	}
	if _, ok := w.Session("short"); ok {
		t.Fatal("Session still reports the expired lease")
	}
	if session, ok := w.Session("long"); !ok || session.State != impl.SessionFrozen {
		t.Fatalf("Session(long) = %+v/%v, want the frozen lease kept", session, ok)
	}
	if budget := w.Budget(); budget.Used != 45 || budget.Remaining != 4755 {
		t.Fatalf("Budget = %+v, want the expired credit released", budget)
	}
	if _, err := w.ThawState("long"); err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	reclaimed, err = w.Expire(1110)
	if err != nil {
		t.Fatalf("Expire after thaw: %v", err)
	}
	if len(reclaimed) != 1 || reclaimed[0] != "long" {
		t.Fatalf("Expire after thaw = %+v, want the lease reclaimed", reclaimed)
	}
	if stats := w.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Expired != 2 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and two expiries", stats)
	}
}

// Recovery scenarios: freezing locks the decoder, and a snapshot resumes on
// another instance.
func TestFreezeThawLocksDecoder(t *testing.T) {
	w := impl.NewStreamSeekLease(seekPolicy())
	admitSession(t, w, "session-a", "decoder-1", 120, 1000)
	frozen, err := w.FreezeState("session-a")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if frozen.State != impl.SessionFrozen || frozen.DecoderID != "decoder-1" || frozen.ExpiresAt != 1090 || frozen.Remaining != 120 {
		t.Fatalf("FreezeState = %+v, want the current decoder locked", frozen)
	}
	if _, err := w.Admit("session-a", "decoder-2", 10, 1010); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("admission on a frozen session = %v, want ErrSessionExists", err)
	}
	if _, err := w.FreezeState("session-a"); !errors.Is(err, impl.ErrSessionFrozen) {
		t.Fatalf("second freeze = %v, want ErrSessionFrozen", err)
	}
	thawed, err := w.ThawState("session-a")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.State != impl.SessionActive || thawed.DecoderID != "decoder-1" || thawed.ExpiresAt != 1090 {
		t.Fatalf("ThawState = %+v, want the same decoder restored", thawed)
	}
	if _, err := w.ThawState("session-a"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := w.Stats(); stats.Frozen != 1 || stats.Thawed != 1 {
		t.Fatalf("Stats = %+v, want one freeze and one thaw", stats)
	}
}

func TestRotateAdvancesGenerationAndDropsSessions(t *testing.T) {
	w := impl.NewStreamSeekLease(seekPolicy())
	admitSession(t, w, "session-a", "decoder-1", 120, 1000)
	issueSeek(t, w, "session-a", "seek-01", 3000, 30, 1010)
	if err := w.Rotate(2); err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if w.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", w.Generation())
	}
	if _, ok := w.Session("session-a"); ok {
		t.Fatal("Session still reports a lease of the old generation")
	}
	if _, ok := w.Ticket("seek-01"); ok {
		t.Fatal("Ticket still reports a ticket of the old generation")
	}
	if record, ok := w.Settlement("session-a"); ok {
		t.Fatalf("Settlement = %+v/%v, want no settlement across the rotation", record, ok)
	}
	fresh := admitSession(t, w, "session-a", "decoder-2", 55, 1100)
	if fresh.Generation != 2 || fresh.DecoderID != "decoder-2" || fresh.ExpiresAt != 1190 {
		t.Fatalf("Admit after rotation = %+v, want a fresh lease at generation two", fresh)
	}
	if budget := w.Budget(); budget.Generation != 2 || budget.Used != 55 || budget.Remaining != 4745 {
		t.Fatalf("Budget = %+v, want a clean generation two budget", budget)
	}
	replacement := seekPolicy()
	replacement.MaxSessions = 4
	replacement.LeaseTTL = 45
	if err := w.ApplyPolicy(replacement); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if current := w.Policy(); current.MaxSessions != 4 || current.LeaseTTL != 45 || current.MaxCredit != 4800 {
		t.Fatalf("Policy = %+v, want the replacement bounds", current)
	}
}

func TestSnapshotRestoreKeepsSessionsAndBudget(t *testing.T) {
	w := impl.NewStreamSeekLease(seekPolicy())
	admitSession(t, w, "session-a", "decoder-1", 240, 1000)
	issueSeek(t, w, "session-a", "seek-01", 3000, 30, 1010)
	admitSession(t, w, "session-b", "decoder-2", 45, 1020)
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewStreamSeekLease(impl.SessionPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 {
		t.Fatalf("Generation() = %d, want 1", target.Generation())
	}
	if budget := target.Budget(); budget.Used != 315 || budget.Remaining != 4485 || budget.Tickets != 1 {
		t.Fatalf("Budget after restore = %+v, want both leases and the ticket", budget)
	}
	session, ok := target.Session("session-a")
	if !ok || session.DecoderID != "decoder-1" || session.Remaining != 270 || session.Tickets != 1 || session.ExpiresAt != 1090 {
		t.Fatalf("Session after restore = %+v/%v, want the renewed lease state", session, ok)
	}
	if ticket, ok := target.Ticket("seek-01"); !ok || ticket.State != impl.TicketIssued || ticket.Credit != 30 {
		t.Fatalf("Ticket after restore = %+v/%v, want the live ticket", ticket, ok)
	}
	if usage, err := target.Usage("session-a"); err != nil {
		t.Fatalf("Usage after restore: %v", err)
	} else if usage.Credit != 270 || usage.Tickets != 1 {
		t.Fatalf("Usage after restore = %+v, want the restored usage", usage)
	}
	settled, err := target.Settle("session-a", 1200)
	if err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if settled.Credit != 270 {
		t.Fatalf("Settle after restore = %+v, want the restored credit released", settled)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-stream-seek-lease"), []byte("{")} {
		if err := target.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(payload %d) = %v, want ErrBadSnapshot", i, err)
		}
		if session, ok := target.Session("session-b"); !ok || session.Remaining != 45 {
			t.Fatalf("Session after rejected payload %d = %+v/%v, want the previous lease", i, session, ok)
		}
	}
}

// Concurrency scenarios use different sessions; the same session is exercised
// only by sequential settlement tests.
func TestConcurrentDistinctSessionsSeekIndependently(t *testing.T) {
	w := impl.NewStreamSeekLease(seekPolicy())
	const sessions = 8
	var wg sync.WaitGroup
	admitErrs := make([]error, sessions)
	for i := 0; i < sessions; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, admitErrs[n] = w.Admit(fmt.Sprintf("session-%02d", n), fmt.Sprintf("decoder-%02d", n), 10, 1000)
		}(i)
	}
	wg.Wait()
	for i, err := range admitErrs {
		if err != nil {
			t.Fatalf("session %d: Admit: %v", i, err)
		}
	}
	issueErrs := make([]error, sessions)
	for i := 0; i < sessions; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, issueErrs[n] = w.IssueTicket(fmt.Sprintf("session-%02d", n), fmt.Sprintf("seek-%02d", n), int64(1000+n), 2, 1010)
		}(i)
	}
	wg.Wait()
	for i, err := range issueErrs {
		if err != nil {
			t.Fatalf("session %d: IssueTicket: %v", i, err)
		}
	}
	settleErrs := make([]error, sessions)
	for i := 0; i < sessions; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, settleErrs[n] = w.Settle(fmt.Sprintf("session-%02d", n), 1200)
		}(i)
	}
	wg.Wait()
	for i, err := range settleErrs {
		if err != nil {
			t.Fatalf("session %d: Settle: %v", i, err)
		}
	}
	if budget := w.Budget(); budget.Used != 0 || budget.Remaining != 4800 {
		t.Fatalf("Budget = %+v, want every lease released", budget)
	}
	if stats := w.Stats(); stats.Settled != sessions || stats.SettledCredit != 96 {
		t.Fatalf("Stats = %+v, want eight settlements with ninety-six credit", stats)
	}
	if records := w.Settlements(); len(records) != sessions {
		t.Fatalf("Settlements = %+v, want one record per session", records)
	}
}

// Wide scale: seek renewal must stay inside the p99, memory and comparison
// budgets at both target sizes.
func TestWideSeekLeasesMeetP99(t *testing.T) {
	const maxCompare = 128
	const sessions = 64
	for _, total := range []int{50000, 90000} {
		perSession := total / sessions
		policy := impl.SessionPolicy{
			MaxSessions:          sessions,
			MaxTicketsPerSession: perSession + 10,
			LeaseTTL:             1 << 30,
			MaxCredit:            int64(total) * 4,
			MaxCompare:           maxCompare,
		}
		w := impl.NewStreamSeekLease(policy)
		for i := 0; i < sessions; i++ {
			if _, err := w.Admit(fmt.Sprintf("session-%02d", i), fmt.Sprintf("decoder-%02d", i), 1, 1000); err != nil {
				t.Fatalf("%d tickets: Admit(%d): %v", total, i, err)
			}
		}

		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for i := 0; i < total; i++ {
			sessionID := fmt.Sprintf("session-%02d", i%sessions)
			ticketID := fmt.Sprintf("seek-%06d", i)
			if _, err := w.IssueTicket(sessionID, ticketID, int64(4096+i), 2, 1010); err != nil {
				t.Fatalf("%d tickets: IssueTicket(%q,%q): %v", total, sessionID, ticketID, err)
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
			sessionID := fmt.Sprintf("session-%02d", i%sessions)
			decoderID := fmt.Sprintf("decoder-%02d", i%sessions)
			start := time.Now()
			view, err := w.Renew(sessionID, decoderID, 1, int64(2000+i))
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("%d tickets: Renew(%q,%q): %v", total, sessionID, decoderID, err)
			}
			if view.Renewals < 1 || view.DecoderID != decoderID {
				t.Fatalf("%d tickets: Renew = %+v, want a renewal on the same decoder", total, view)
			}
			durations = append(durations, elapsed)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 := durations[len(durations)*99/100-1]
		if p99 > 420*time.Microsecond {
			t.Fatalf("%d tickets p99 renew = %v, want at most 420us", total, p99)
		}
		if stats := w.Stats(); stats.Tickets != total || stats.Renewals != probes {
			t.Fatalf("%d tickets: Stats = %+v, want every ticket and renewal counted", total, stats)
		}
	}
}
