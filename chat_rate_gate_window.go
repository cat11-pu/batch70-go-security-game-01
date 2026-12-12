package task

// Admit issues one speech ticket for a speaker inside a channel. The speech
// cost takes a slot in the channel sliding window and the ticket is rejected
// when the window, the speaker ceiling or the channel cooling state forbids it.
func (g *ChatRateGate) Admit(channelID, speakerID string, cost, now, deadline int) (SpeechTicket, error) {
	return SpeechTicket{}, errNotImplemented
}

// AdmitBurst issues several speech tickets for one speaker as a single
// admission. The whole burst is accepted or rejected without partial slots.
func (g *ChatRateGate) AdmitBurst(channelID, speakerID string, count, cost, now, deadline int) ([]SpeechTicket, error) {
	return nil, errNotImplemented
}

// Expire slides every channel window to the given frame and releases the slots
// of tickets whose deadline has been reached.
func (g *ChatRateGate) Expire(now int) ExpireView {
	return ExpireView{}
}

// Rotate starts a new generation, drops every ticket of the old generation and
// clears the shared rate budget.
func (g *ChatRateGate) Rotate(now int) RotateView {
	return RotateView{}
}

// ChannelInfo returns the public view of one chat channel.
func (g *ChatRateGate) ChannelInfo(channelID string) (ChannelView, bool) {
	return ChannelView{}, false
}

// ListChannels returns every live channel in identifier order.
func (g *ChatRateGate) ListChannels() []ChannelView {
	return nil
}

// SpeakerInfo returns the public view of one speaker inside a channel.
func (g *ChatRateGate) SpeakerInfo(channelID, speakerID string) (SpeakerView, bool) {
	return SpeakerView{}, false
}

// ListSpeakers returns every speaker of one channel in identifier order.
func (g *ChatRateGate) ListSpeakers(channelID string) ([]SpeakerView, error) {
	return nil, errNotImplemented
}

// TicketInfo returns the public view of one speech ticket.
func (g *ChatRateGate) TicketInfo(ticketID string) (SpeechTicket, bool) {
	return SpeechTicket{}, false
}

// RateWindow returns the sliding frequency window of one channel.
func (g *ChatRateGate) RateWindow(channelID string) (RateView, bool) {
	return RateView{}, false
}
