package task

// ticketWindow is the sliding replay window of one request key: a start, an
// exclusive end and the ticket identifiers already admitted at each position.
type ticketWindow struct {
	start    int64
	end      int64
	width    int
	occupied map[int64]string
}

// newTicketWindow builds a window that starts at position and spans width
// positions.
func newTicketWindow(position int64, width int) *ticketWindow {
	return &ticketWindow{
		start:    position,
		end:      position + int64(width),
		width:    width,
		occupied: make(map[int64]string),
	}
}

// slide moves the window start forward to one position and discards the
// positions that fall out of the window.
func (t *ticketWindow) slide(to int64) (int64, int64, error) {
	return 0, 0, errNotImplemented
}

// contains reports whether one position is inside the window.
func (t *ticketWindow) contains(position int64) (bool, error) {
	return false, errNotImplemented
}

// segmentCount reports how many window segments one admission must inspect.
func (t *ticketWindow) segmentCount() (int, error) {
	return 0, errNotImplemented
}

// replayFingerprint covers every occupied position of the window.
func (t *ticketWindow) replayFingerprint() uint64 {
	return 0
}

// gateSnapshotVersion is the only snapshot layout the gate accepts.
const gateSnapshotVersion = 2

// gateSnapshot is the unexported on-disk layout of one gate. It is never
// exposed through the public API.
type gateSnapshot struct {
	Version     uint64
	Generation  uint64
	Budget      int64
	Keys        []KeyView
	Tickets     []TicketView
	Settlements []SettleView
	Stats       GateStats
}

// encodeGateSnapshot serializes a gate snapshot into an opaque byte string.
func encodeGateSnapshot(snap gateSnapshot) ([]byte, error) {
	return nil, errNotImplemented
}

// decodeGateSnapshot validates and decodes one opaque gate snapshot.
func decodeGateSnapshot(data []byte) (gateSnapshot, error) {
	return gateSnapshot{}, errNotImplemented
}

// gateSnapshotChecksum covers the version, generation and every table row of
// a gate snapshot.
func gateSnapshotChecksum(snap gateSnapshot) uint64 {
	return 0
}
