package task

import "sort"

// Touch records one access on a key at the given time and opens a tracking
// entry for a key seen for the first time. A cold key keeps its tier but its
// interval restarts.
func (g *TierDemotionGate) Touch(key string, at int64) (KeyView, error) {
	return KeyView{}, errNotImplemented
}

// Admit places one demotion ticket on a key after the cold window elapsed
// without an access. The requested bytes are reserved from the hot tier and
// become visible on the key.
func (g *TierDemotionGate) Admit(request DemotionRequest, at int64) (DemotionTicketView, error) {
	return DemotionTicketView{}, errNotImplemented
}

// AdmitBatch places several demotion requests as one admission. The whole batch
// is accepted or rejected without a partial reservation.
func (g *TierDemotionGate) AdmitBatch(requests []DemotionRequest, at int64) ([]DemotionTicketView, error) {
	return nil, errNotImplemented
}

// Settle moves the reserved bytes of one pending ticket from the hot tier to
// the cold tier. A key accessed after admission cannot be settled.
func (g *TierDemotionGate) Settle(ticketID string, at int64) (DemotionView, error) {
	return DemotionView{}, errNotImplemented
}

// Expire drops every pending ticket whose deadline elapsed at the given time
// and returns its reservation to the hot tier.
func (g *TierDemotionGate) Expire(at int64) DemotionExpireView {
	return DemotionExpireView{}
}

// Rotate starts a new generation, drops every key and voids every ticket of the
// old generation and clears the tier accounting.
func (g *TierDemotionGate) Rotate(at int64) DemotionRotateView {
	return DemotionRotateView{}
}

// Recall promotes one cold key back into the hot tier, charging its cold bytes
// to the hot capacity.
func (g *TierDemotionGate) Recall(key string, at int64) (KeyView, error) {
	return KeyView{}, errNotImplemented
}

// ReleaseTicket gives up one pending ticket without demoting the key and
// returns its reservation to the hot tier.
func (g *TierDemotionGate) ReleaseTicket(ticketID, reason string, at int64) (DemotionTicketView, error) {
	return DemotionTicketView{}, errNotImplemented
}

// KeyInfo returns the public view of one tracked key.
func (g *TierDemotionGate) KeyInfo(key string) (KeyView, bool) {
	return KeyView{}, false
}

// TicketInfo returns the public view of one demotion ticket.
func (g *TierDemotionGate) TicketInfo(ticketID string) (DemotionTicketView, bool) {
	return DemotionTicketView{}, false
}

// KeyTickets lists the tickets charged to one key in identifier order.
func (g *TierDemotionGate) KeyTickets(key string) []string {
	return nil
}

// ListKeys returns every tracked key in identifier order.
func (g *TierDemotionGate) ListKeys() []KeyView {
	return nil
}

// ListTickets returns every demotion ticket in identifier order.
func (g *TierDemotionGate) ListTickets() []DemotionTicketView {
	return nil
}

// IdleKeys returns the keys whose last access is at least minIdle before at, in
// identifier order.
func (g *TierDemotionGate) IdleKeys(minIdle int64, at int64) []string {
	return nil
}

// demotionSnapshotVersion is the only snapshot layout the gate accepts.
const demotionSnapshotVersion = 4

// demotionSnapshot is the unexported on-disk layout of one demotion gate. It is
// never exposed through the public API.
type demotionSnapshot struct {
	Version    uint64
	Generation uint64
	Frozen     bool
	Reason     string
	Hot        int64
	Cold       int64
	Reserved   int64
	Keys       []KeyView
	Tickets    []DemotionTicketView
	Stats      DemotionStats
}

// encodeDemotionSnapshot serializes a demotion gate snapshot into opaque bytes.
func encodeDemotionSnapshot(snap demotionSnapshot) ([]byte, error) {
	return nil, errNotImplemented
}

// decodeDemotionSnapshot validates and decodes one opaque demotion snapshot.
func decodeDemotionSnapshot(data []byte) (demotionSnapshot, error) {
	return demotionSnapshot{}, errNotImplemented
}

// sortedTicketIDs lists the tickets charged to one key in identifier order.
func sortedTicketIDs(entry *demotionKeyEntry) []string {
	ids := make([]string, 0, len(entry.tickets))
	for id := range entry.tickets {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}
