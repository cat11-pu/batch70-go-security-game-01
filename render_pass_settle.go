package task

// settleEntry keeps one settlement of a render pass lease together with the
// credit it already returned.
type settleEntry struct {
	view     SettleView
	returned bool
}

// releaseCredit reports how much of the held credit goes back to the shared
// budget after the spent part has been used.
func releaseCredit(held, spent int64) int64 {
	return 0
}

// settleFingerprint covers every recorded settlement of the lease window.
func settleFingerprint(records map[string]SettleView) uint64 {
	return 0
}

// passSnapshotVersion is the only snapshot layout the lease accepts.
const passSnapshotVersion = 2

// passSnapshot is the unexported on-disk layout of one lease window. It is
// never exposed through the public API.
type passSnapshot struct {
	Version     uint64
	Generation  uint64
	Budget      int64
	Passes      []PassView
	Tickets     []TicketView
	Settlements []SettleView
	Stats       LeaseStats
}

// encodePassSnapshot serializes a pass snapshot into an opaque byte string.
func encodePassSnapshot(snap passSnapshot) ([]byte, error) {
	return nil, errNotImplemented
}

// decodePassSnapshot validates and decodes one opaque pass snapshot.
func decodePassSnapshot(data []byte) (passSnapshot, error) {
	return passSnapshot{}, errNotImplemented
}

// passSnapshotChecksum covers the version, generation and every table row of a
// pass snapshot.
func passSnapshotChecksum(snap passSnapshot) uint64 {
	return 0
}
