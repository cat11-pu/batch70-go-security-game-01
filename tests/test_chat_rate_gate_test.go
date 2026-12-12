package task

import (
	"errors"
	"testing"

	impl "gsb/batch70-go-game-chat-rate-gate"
)

func chatPolicy() impl.ChatPolicy {
	return impl.ChatPolicy{
		MaxChannels:   8,
		MaxTickets:    16,
		MaxPerSpeaker: 2,
		WindowSpan:    60,
		MaxDeadline:   600,
		RateBudget:    1000,
		MaxCompares:   32,
	}
}

func speak(t *testing.T, g *impl.ChatRateGate, channelID, speakerID string, cost, now, deadline int) impl.SpeechTicket {
	t.Helper()
	ticket, err := g.Admit(channelID, speakerID, cost, now, deadline)
	if err != nil {
		t.Fatalf("Admit(%q,%q,%d,%d,%d): %v", channelID, speakerID, cost, now, deadline, err)
	}
	return ticket
}

// Admission scenarios: a speech ticket takes a slot in the channel window,
// repeated speaking is bounded per speaker and over-limit channels cool off.
func TestApplyPolicyAdoptsChatBounds(t *testing.T) {
	g := impl.NewChatRateGate(chatPolicy())
	next := impl.ChatPolicy{
		MaxChannels:   12,
		MaxTickets:    24,
		MaxPerSpeaker: 3,
		WindowSpan:    120,
		MaxDeadline:   900,
		RateBudget:    1500,
		MaxCompares:   48,
	}
	if err := g.ApplyPolicy(next); err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}
	if got := g.Policy(); got != next {
		t.Fatalf("Policy = %+v, want %+v", got, next)
	}
	if got := g.Generation(); got != 1 {
		t.Fatalf("Generation() = %d, want 1", got)
	}
	if channels := g.ListChannels(); len(channels) != 0 {
		t.Fatalf("ListChannels = %+v, want none", channels)
	}
}

func TestApplyPolicyRejectsInvalidPolicy(t *testing.T) {
	g := impl.NewChatRateGate(chatPolicy())
	cases := []impl.ChatPolicy{
		{MaxChannels: 0, MaxTickets: 16, MaxPerSpeaker: 2, WindowSpan: 60, MaxDeadline: 600, RateBudget: 1000, MaxCompares: 32},
		{MaxChannels: 8, MaxTickets: 0, MaxPerSpeaker: 2, WindowSpan: 60, MaxDeadline: 600, RateBudget: 1000, MaxCompares: 32},
		{MaxChannels: 8, MaxTickets: 16, MaxPerSpeaker: 0, WindowSpan: 60, MaxDeadline: 600, RateBudget: 1000, MaxCompares: 32},
		{MaxChannels: 8, MaxTickets: 16, MaxPerSpeaker: 2, WindowSpan: 0, MaxDeadline: 600, RateBudget: 1000, MaxCompares: 32},
		{MaxChannels: 8, MaxTickets: 16, MaxPerSpeaker: 2, WindowSpan: 60, MaxDeadline: 0, RateBudget: 1000, MaxCompares: 32},
		{MaxChannels: 8, MaxTickets: 16, MaxPerSpeaker: 2, WindowSpan: 60, MaxDeadline: 600, RateBudget: 0, MaxCompares: 32},
		{MaxChannels: 8, MaxTickets: 16, MaxPerSpeaker: 2, WindowSpan: 60, MaxDeadline: 600, RateBudget: 1000, MaxCompares: 0},
	}
	for i, policy := range cases {
		if err := g.ApplyPolicy(policy); !errors.Is(err, impl.ErrInvalidPolicy) {
			t.Fatalf("case %d: ApplyPolicy(%+v) = %v, want ErrInvalidPolicy", i, policy, err)
		}
	}
	if got := g.Policy(); got != chatPolicy() {
		t.Fatalf("Policy = %+v, want the original bounds after every rejection", got)
	}
}

func TestAdmitIssuesSpeechTicketIntoWindow(t *testing.T) {
	g := impl.NewChatRateGate(chatPolicy())
	ticket := speak(t, g, "lobby", "alice", 120, 10, 70)
	if ticket.TicketID != "lobby:alice#1" || ticket.ChannelID != "lobby" || ticket.SpeakerID != "alice" {
		t.Fatalf("Admit = %+v, want the first lobby ticket of alice", ticket)
	}
	if ticket.Cost != 120 || ticket.Consumed != 0 || ticket.AdmittedAt != 10 || ticket.Deadline != 70 || ticket.Settled {
		t.Fatalf("Admit = %+v, want a fresh ticket with the requested deadline", ticket)
	}
	if ticket.Generation != 1 {
		t.Fatalf("Admit generation = %d, want 1", ticket.Generation)
	}
	channel, ok := g.ChannelInfo("lobby")
	if !ok || channel.Speakers != 1 || channel.Tickets != 1 || channel.WindowUsed != 120 || channel.CoolOffUntil != 0 || channel.Frozen {
		t.Fatalf("ChannelInfo = %+v/%v, want one speaker and one hundred twenty used slots", channel, ok)
	}
	window, ok := g.RateWindow("lobby")
	if !ok || window.Slots != 1000 || window.Used != 120 || window.WindowSpan != 60 || window.Tickets != 1 {
		t.Fatalf("RateWindow = %+v/%v, want the occupied sliding window", window, ok)
	}
	if budget := g.Budget(); budget.Limit != 1000 || budget.Used != 0 || budget.Remaining != 1000 || budget.Tickets != 1 {
		t.Fatalf("Budget = %+v, want the untouched rate budget", budget)
	}
	if stats := g.Stats(); stats.Admitted != 1 || stats.Channels != 1 || stats.Speakers != 1 || stats.Tickets != 1 {
		t.Fatalf("Stats = %+v, want one admitted speech ticket", stats)
	}
}

func TestAdmitRejectsRateOverrunAndEntersCoolOff(t *testing.T) {
	g := impl.NewChatRateGate(chatPolicy())
	speak(t, g, "trade", "alice", 600, 10, 40)
	if _, err := g.Admit("trade", "bob", 600, 10, 40); !errors.Is(err, impl.ErrRateExceeded) {
		t.Fatalf("speech over the channel window = %v, want ErrRateExceeded", err)
	}
	cooling, ok := g.CoolOffInfo("trade")
	if !ok || !cooling.Active || cooling.Until != 70 || cooling.Tickets != 1 {
		t.Fatalf("CoolOffInfo = %+v/%v, want the channel cooling until frame 70", cooling, ok)
	}
	if _, err := g.Admit("trade", "bob", 10, 20, 50); !errors.Is(err, impl.ErrCoolOff) {
		t.Fatalf("speech during the cooling window = %v, want ErrCoolOff", err)
	}
	if _, err := g.Admit("trade", "bob", 10, 70, 100); err != nil {
		t.Fatalf("speech at the end of the cooling window: %v", err)
	}
	if stats := g.Stats(); stats.Rejected != 2 || stats.Admitted != 2 {
		t.Fatalf("Stats = %+v, want two rejections and two admissions", stats)
	}
}

func TestAdmitRejectsBadRangesAndSpeakerCeiling(t *testing.T) {
	g := impl.NewChatRateGate(chatPolicy())
	if _, err := g.Admit("", "alice", 10, 5, 40); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty channel identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Admit("lobby", "", 10, 5, 40); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty speaker identifier = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Admit("lobby", "alice", 0, 5, 40); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero speech cost = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Admit("lobby", "alice", 10, 5, 5); !errors.Is(err, impl.ErrWindowSpan) {
		t.Fatalf("deadline at the admission frame = %v, want ErrWindowSpan", err)
	}
	if _, err := g.Admit("lobby", "alice", 10, 5, 66); !errors.Is(err, impl.ErrWindowSpan) {
		t.Fatalf("deadline beyond the window span = %v, want ErrWindowSpan", err)
	}
	speak(t, g, "lobby", "alice", 10, 5, 40)
	speak(t, g, "lobby", "alice", 10, 6, 41)
	if _, err := g.Admit("lobby", "alice", 10, 7, 42); !errors.Is(err, impl.ErrSpeakerCap) {
		t.Fatalf("third ticket for one speaker = %v, want ErrSpeakerCap", err)
	}
	if speaker, ok := g.SpeakerInfo("lobby", "alice"); !ok || speaker.Tickets != 2 {
		t.Fatalf("SpeakerInfo = %+v/%v, want two live tickets", speaker, ok)
	}
	if stats := g.Stats(); stats.Rejected != 6 || stats.Admitted != 2 {
		t.Fatalf("Stats = %+v, want six rejections and two admissions", stats)
	}
}

func TestAdmitBurstHonoursSpeakerCeiling(t *testing.T) {
	g := impl.NewChatRateGate(chatPolicy())
	burst, err := g.AdmitBurst("raid", "leader", 2, 50, 10, 60)
	if err != nil {
		t.Fatalf("AdmitBurst: %v", err)
	}
	if len(burst) != 2 {
		t.Fatalf("AdmitBurst returned %d tickets, want 2", len(burst))
	}
	for i, ticket := range burst {
		if ticket.ChannelID != "raid" || ticket.SpeakerID != "leader" || ticket.Cost != 50 {
			t.Fatalf("burst ticket %d = %+v, want a raid ticket of the leader", i, ticket)
		}
	}
	if _, err := g.AdmitBurst("raid", "leader", 1, 50, 11, 61); !errors.Is(err, impl.ErrSpeakerCap) {
		t.Fatalf("burst over the speaker ceiling = %v, want ErrSpeakerCap", err)
	}
	if _, err := g.AdmitBurst("raid", "leader", 0, 50, 11, 61); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("empty burst = %v, want ErrInvalidArgument", err)
	}
	if channel, ok := g.ChannelInfo("raid"); !ok || channel.Tickets != 2 || channel.WindowUsed != 100 {
		t.Fatalf("ChannelInfo = %+v/%v, want two tickets and one hundred slots", channel, ok)
	}
	if stats := g.Stats(); stats.Admitted != 2 || stats.Rejected != 2 {
		t.Fatalf("Stats = %+v, want two admissions and two rejections", stats)
	}
}

// Settlement scenarios: partial settlement accumulates against the shared
// budget, and replays or overdrafts leave the window alone.
func TestSettleChargesSharedRateBudget(t *testing.T) {
	g := impl.NewChatRateGate(chatPolicy())
	ticket := speak(t, g, "help", "guide", 100, 5, 45)
	first, err := g.Settle(ticket.TicketID, 40)
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if first.Consumed != 40 || first.Remaining != 60 || first.Ticket.Settled {
		t.Fatalf("Settle = %+v, want forty consumed and sixty left", first)
	}
	if first.Compared < 1 || first.Compared > 32 {
		t.Fatalf("Settle compared %d records, want 1..32", first.Compared)
	}
	if budget := g.Budget(); budget.Used != 40 || budget.Remaining != 960 {
		t.Fatalf("Budget = %+v, want forty used", budget)
	}
	second, err := g.Settle(ticket.TicketID, 60)
	if err != nil {
		t.Fatalf("second Settle: %v", err)
	}
	if second.Remaining != 0 || !second.Ticket.Settled {
		t.Fatalf("second Settle = %+v, want the ticket settled", second)
	}
	if budget := g.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget = %+v, want one hundred used", budget)
	}
	if stats := g.Stats(); stats.Settled != 1 || stats.Compares <= 0 {
		t.Fatalf("Stats = %+v, want one settled ticket and positive comparisons", stats)
	}
}

func TestSettleRejectsOverdraftAndReplay(t *testing.T) {
	g := impl.NewChatRateGate(chatPolicy())
	ticket := speak(t, g, "help", "guide", 50, 5, 45)
	if _, err := g.Settle(ticket.TicketID, 70); !errors.Is(err, impl.ErrOverdraft) {
		t.Fatalf("settlement over the ticket cost = %v, want ErrOverdraft", err)
	}
	if _, err := g.Settle("help:ghost#1", 10); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("settlement of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	if _, err := g.Settle(ticket.TicketID, 0); !errors.Is(err, impl.ErrInvalidArgument) {
		t.Fatalf("zero settlement = %v, want ErrInvalidArgument", err)
	}
	if _, err := g.Settle(ticket.TicketID, 50); err != nil {
		t.Fatalf("full settlement: %v", err)
	}
	if _, err := g.Settle(ticket.TicketID, 10); !errors.Is(err, impl.ErrTicketSettled) {
		t.Fatalf("replayed settlement = %v, want ErrTicketSettled", err)
	}
	if budget := g.Budget(); budget.Used != 50 || budget.Remaining != 950 {
		t.Fatalf("Budget = %+v, want fifty used after the rejected retries", budget)
	}
}

// Expiry scenarios: sliding the window releases slots and a rotation drops
// every ticket of the previous generation.
func TestExpireReleasesWindowSlots(t *testing.T) {
	g := impl.NewChatRateGate(chatPolicy())
	short := speak(t, g, "world", "alice", 30, 5, 35)
	long := speak(t, g, "world", "bob", 70, 5, 90)
	view := g.Expire(60)
	if view.Now != 60 || view.Tickets != 1 || view.Channels != 1 || view.Released != 30 {
		t.Fatalf("Expire = %+v, want one ticket and thirty slots released", view)
	}
	if _, ok := g.TicketInfo(short.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the expired ticket", short.TicketID)
	}
	if _, ok := g.TicketInfo(long.TicketID); !ok {
		t.Fatalf("TicketInfo(%q) lost a ticket inside its deadline", long.TicketID)
	}
	if window, ok := g.RateWindow("world"); !ok || window.Used != 70 || window.Tickets != 1 {
		t.Fatalf("RateWindow = %+v/%v, want only the long ticket left", window, ok)
	}
	if stats := g.Stats(); stats.Expired != 1 {
		t.Fatalf("Stats = %+v, want one expired ticket", stats)
	}
}

func TestRotateDropsPreviousGenerationTickets(t *testing.T) {
	g := impl.NewChatRateGate(chatPolicy())
	ticket := speak(t, g, "world", "alice", 80, 5, 45)
	view := g.Rotate(60)
	if view.Generation != 2 || view.Released != 1 || view.Budget != 1000 {
		t.Fatalf("Rotate = %+v, want generation two with one released ticket", view)
	}
	if g.Generation() != 2 {
		t.Fatalf("Generation() = %d, want 2", g.Generation())
	}
	if _, err := g.Settle(ticket.TicketID, 10); !errors.Is(err, impl.ErrGenerationStale) {
		t.Fatalf("settlement of an old-generation ticket = %v, want ErrGenerationStale", err)
	}
	if budget := g.Budget(); budget.Generation != 2 || budget.Used != 0 || budget.Remaining != 1000 {
		t.Fatalf("Budget = %+v, want a clean generation two budget", budget)
	}
	fresh := speak(t, g, "world", "alice", 50, 61, 100)
	if fresh.Generation != 2 {
		t.Fatalf("Admit after rotation = %+v, want generation two", fresh)
	}
}

func TestFreezeThawMakesChannelReadOnly(t *testing.T) {
	g := impl.NewChatRateGate(chatPolicy())
	ticket := speak(t, g, "guild", "alice", 40, 5, 45)
	frozen, err := g.FreezeState("guild", "moderation")
	if err != nil {
		t.Fatalf("FreezeState: %v", err)
	}
	if !frozen.Frozen || frozen.Reason != "moderation" || frozen.ChannelID != "guild" || frozen.Tickets != 1 {
		t.Fatalf("FreezeState = %+v, want a frozen guild channel with one ticket", frozen)
	}
	if !g.Frozen("guild") {
		t.Fatal("Frozen(guild) = false after FreezeState")
	}
	if _, err := g.Admit("guild", "bob", 10, 6, 46); !errors.Is(err, impl.ErrChannelFrozen) {
		t.Fatalf("admission on a frozen channel = %v, want ErrChannelFrozen", err)
	}
	if _, err := g.Settle(ticket.TicketID, 10); !errors.Is(err, impl.ErrChannelFrozen) {
		t.Fatalf("settlement on a frozen channel = %v, want ErrChannelFrozen", err)
	}
	if _, err := g.FreezeState("guild", "again"); !errors.Is(err, impl.ErrChannelFrozen) {
		t.Fatalf("second freeze = %v, want ErrChannelFrozen", err)
	}
	if _, err := g.FreezeState("ghost", "moderation"); !errors.Is(err, impl.ErrChannelMissing) {
		t.Fatalf("freeze of an unknown channel = %v, want ErrChannelMissing", err)
	}
	thawed, err := g.ThawState("guild", "resume")
	if err != nil {
		t.Fatalf("ThawState: %v", err)
	}
	if thawed.Frozen || thawed.Reason != "resume" {
		t.Fatalf("ThawState = %+v, want a running channel", thawed)
	}
	if _, err := g.ThawState("guild", "resume"); !errors.Is(err, impl.ErrNotFrozen) {
		t.Fatalf("second thaw = %v, want ErrNotFrozen", err)
	}
	if stats := g.Stats(); stats.Frozen != 1 || stats.Thawed != 1 || stats.Admitted != 1 {
		t.Fatalf("Stats = %+v, want one freeze, one thaw and one admission", stats)
	}
}

func TestChannelAndSpeakerViewsTrackTickets(t *testing.T) {
	g := impl.NewChatRateGate(chatPolicy())
	first := speak(t, g, "party", "alice", 40, 5, 45)
	speak(t, g, "party", "bob", 60, 6, 46)
	channel, ok := g.ChannelInfo("party")
	if !ok || channel.Speakers != 2 || channel.Tickets != 2 || channel.WindowUsed != 100 {
		t.Fatalf("ChannelInfo = %+v/%v, want two speakers and one hundred slots", channel, ok)
	}
	alice, ok := g.SpeakerInfo("party", "alice")
	if !ok || alice.Tickets != 1 || alice.ChannelID != "party" || alice.Generation != 1 {
		t.Fatalf("SpeakerInfo = %+v/%v, want alice with one ticket", alice, ok)
	}
	speakers, err := g.ListSpeakers("party")
	if err != nil || len(speakers) != 2 || speakers[0].SpeakerID != "alice" || speakers[1].SpeakerID != "bob" {
		t.Fatalf("ListSpeakers = %+v/%v, want alice then bob", speakers, err)
	}
	if _, err := g.ListSpeakers("ghost"); !errors.Is(err, impl.ErrChannelMissing) {
		t.Fatalf("ListSpeakers on an unknown channel = %v, want ErrChannelMissing", err)
	}
	if stored, ok := g.TicketInfo(first.TicketID); !ok || stored.TicketID != first.TicketID {
		t.Fatalf("TicketInfo = %+v/%v, want the first ticket", stored, ok)
	}
	if channels := g.ListChannels(); len(channels) != 1 || channels[0].ChannelID != "party" {
		t.Fatalf("ListChannels = %+v, want the party channel", channels)
	}
	if stats := g.Stats(); stats.Channels != 1 || stats.Speakers != 2 || stats.Admitted != 2 {
		t.Fatalf("Stats = %+v, want one channel, two speakers and two admissions", stats)
	}
}

func TestCoolOffBlocksAdmissionUntilFrame(t *testing.T) {
	g := impl.NewChatRateGate(chatPolicy())
	ticket := speak(t, g, "world", "alice", 30, 5, 60)
	cooling, err := g.CoolOff("world", 90)
	if err != nil {
		t.Fatalf("CoolOff: %v", err)
	}
	if !cooling.Active || cooling.Until != 90 || cooling.ChannelID != "world" || cooling.Tickets != 1 {
		t.Fatalf("CoolOff = %+v, want the world channel cooling until 90", cooling)
	}
	if _, err := g.Settle(ticket.TicketID, 5); !errors.Is(err, impl.ErrCoolOff) {
		t.Fatalf("settlement inside the cooling window = %v, want ErrCoolOff", err)
	}
	if _, err := g.Admit("world", "bob", 10, 80, 120); !errors.Is(err, impl.ErrCoolOff) {
		t.Fatalf("admission inside the cooling window = %v, want ErrCoolOff", err)
	}
	g.Expire(90)
	after, ok := g.CoolOffInfo("world")
	if !ok || after.Active || after.Until != 0 {
		t.Fatalf("CoolOffInfo after expiry = %+v/%v, want no cooling window", after, ok)
	}
	speak(t, g, "world", "bob", 10, 91, 140)
	if stats := g.Stats(); stats.Rejected != 2 || stats.Admitted != 2 {
		t.Fatalf("Stats = %+v, want two rejections and two admissions", stats)
	}
}

func TestRenewAndReleaseTicketWindow(t *testing.T) {
	g := impl.NewChatRateGate(chatPolicy())
	ticket := speak(t, g, "world", "alice", 45, 5, 45)
	renewed, err := g.Renew(ticket.TicketID, 120)
	if err != nil {
		t.Fatalf("Renew: %v", err)
	}
	if renewed.Deadline != 120 || renewed.TicketID != ticket.TicketID {
		t.Fatalf("Renew = %+v, want the deadline moved to 120", renewed)
	}
	if _, err := g.Renew(ticket.TicketID, 601); !errors.Is(err, impl.ErrWindowSpan) {
		t.Fatalf("renewal far beyond the deadline = %v, want ErrWindowSpan", err)
	}
	if _, err := g.Renew("world:ghost#1", 120); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("renewal of an unknown ticket = %v, want ErrTicketMissing", err)
	}
	released, err := g.Release(ticket.TicketID)
	if err != nil {
		t.Fatalf("Release: %v", err)
	}
	if released.TicketID != ticket.TicketID || released.Cost != 45 {
		t.Fatalf("Release = %+v, want the released ticket", released)
	}
	if _, ok := g.TicketInfo(ticket.TicketID); ok {
		t.Fatalf("TicketInfo(%q) still reports the released ticket", ticket.TicketID)
	}
	if window, ok := g.RateWindow("world"); !ok || window.Used != 0 || window.Tickets != 0 {
		t.Fatalf("RateWindow = %+v/%v, want the released slots", window, ok)
	}
	if _, err := g.Release(ticket.TicketID); !errors.Is(err, impl.ErrTicketMissing) {
		t.Fatalf("repeated release = %v, want ErrTicketMissing", err)
	}
}

// Recovery scenarios: a snapshot resumes on another instance and a malformed
// payload leaves the previous windows untouched.
func TestSnapshotRestoreKeepsChannelWindows(t *testing.T) {
	policy := chatPolicy()
	policy.MaxPerSpeaker = 3
	g := impl.NewChatRateGate(policy)
	first := speak(t, g, "august", "alice", 100, 5, 45)
	speak(t, g, "august", "bob", 60, 6, 46)
	if _, err := g.Settle(first.TicketID, 40); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}

	target := impl.NewChatRateGate(impl.ChatPolicy{})
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if target.Generation() != 1 {
		t.Fatalf("restored generation = %d, want 1", target.Generation())
	}
	if budget := target.Budget(); budget.Used != 40 || budget.Remaining != 960 || budget.Limit != 1000 {
		t.Fatalf("Budget after restore = %+v, want forty used", budget)
	}
	channel, ok := target.ChannelInfo("august")
	if !ok || channel.Tickets != 2 || channel.WindowUsed != 160 || channel.Frozen {
		t.Fatalf("ChannelInfo after restore = %+v/%v, want both tickets and their slots", channel, ok)
	}
	if ticket, ok := target.TicketInfo(first.TicketID); !ok || ticket.Consumed != 40 || ticket.Settled {
		t.Fatalf("TicketInfo after restore = %+v/%v, want forty consumed and still live", ticket, ok)
	}
	if _, err := target.Settle("august:bob#1", 60); err != nil {
		t.Fatalf("Settle after restore: %v", err)
	}
	if budget := target.Budget(); budget.Used != 100 || budget.Remaining != 900 {
		t.Fatalf("Budget after restored settlement = %+v, want one hundred used", budget)
	}
}

func TestSnapshotRestoreRejectsBadPayloadAtomically(t *testing.T) {
	g := impl.NewChatRateGate(chatPolicy())
	ticket := speak(t, g, "august", "alice", 100, 5, 45)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	target := impl.NewChatRateGate(chatPolicy())
	if err := target.Restore(data); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for i, payload := range [][]byte{nil, {}, []byte("not-a-chat-gate"), []byte("{")} {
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
