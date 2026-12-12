package task

// Settle consumes speech volume from one live ticket and charges the same
// amount to the shared rate budget. A partially settled ticket keeps its
// remaining speech volume until the window slides, and a channel inside its
// cooling window rejects settlement together with admission.
func (g *ChatRateGate) Settle(ticketID string, amount int) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// Release returns the unsettled speech volume of one live ticket to its
// channel window.
func (g *ChatRateGate) Release(ticketID string) (SpeechTicket, error) {
	return SpeechTicket{}, errNotImplemented
}

// Renew moves the deadline of a live ticket forward inside the policy window.
func (g *ChatRateGate) Renew(ticketID string, deadline int) (SpeechTicket, error) {
	return SpeechTicket{}, errNotImplemented
}

// CoolOff puts one channel into a cooling window until the supplied frame.
func (g *ChatRateGate) CoolOff(channelID string, until int) (CoolOffView, error) {
	return CoolOffView{}, errNotImplemented
}

// CoolOffInfo returns the cooling state of one channel.
func (g *ChatRateGate) CoolOffInfo(channelID string) (CoolOffView, bool) {
	return CoolOffView{}, false
}

// CompareCount returns the number of ticket records compared so far.
func (g *ChatRateGate) CompareCount() int64 {
	return 0
}
