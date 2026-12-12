package task

// leaseSnapshotVersion is the only snapshot layout the lease window accepts.
const leaseSnapshotVersion = 3

// leaseSnapshot is the unexported on-disk layout of one lease window. It is
// never exposed through the public API.
type leaseSnapshot struct {
	Version     uint64
	Generation  uint64
	Budget      int64
	Sessions    []SessionView
	Tickets     []TicketView
	Settlements []SettleView
	Stats       LeaseStats
}

// encodeLeaseSnapshot serializes a lease snapshot into an opaque byte string.
func encodeLeaseSnapshot(snap leaseSnapshot) ([]byte, error) {
	return nil, errNotImplemented
}

// decodeLeaseSnapshot validates and decodes one opaque lease snapshot.
func decodeLeaseSnapshot(data []byte) (leaseSnapshot, error) {
	return leaseSnapshot{}, errNotImplemented
}

// leaseSnapshotChecksum covers the version, generation and every table row of
// a lease snapshot.
func leaseSnapshotChecksum(snap leaseSnapshot) uint64 {
	return 0
}
