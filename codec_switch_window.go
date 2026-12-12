package task

// keyframeWindow is the sliding keyframe window of one stream: an inclusive
// start, an exclusive end and the switch requests admitted at each frame.
type keyframeWindow struct {
	start    int64
	end      int64
	span     int
	occupied map[int64]string
}

// newKeyframeWindow builds a window that starts at frame and spans span
// frames.
func newKeyframeWindow(frame int64, span int) *keyframeWindow {
	return &keyframeWindow{
		start:    frame,
		end:      frame + int64(span),
		span:     span,
		occupied: make(map[int64]string),
	}
}

// advance moves the window start forward to one frame and discards the frames
// that fall out of the window.
func (w *keyframeWindow) advance(to int64) (int64, int64, error) {
	return 0, 0, errNotImplemented
}

// contains reports whether one frame is inside the window.
func (w *keyframeWindow) contains(frame int64) (bool, error) {
	return false, errNotImplemented
}

// spanCount reports how many window segments one switch decision must inspect.
func (w *keyframeWindow) spanCount() (int, error) {
	return 0, errNotImplemented
}

// windowFingerprint covers every occupied frame of the window.
func (w *keyframeWindow) windowFingerprint() uint64 {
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
	Streams     []StreamView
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

// gateSnapshotChecksum covers the version, generation and every table row of a
// gate snapshot.
func gateSnapshotChecksum(snap gateSnapshot) uint64 {
	return 0
}
