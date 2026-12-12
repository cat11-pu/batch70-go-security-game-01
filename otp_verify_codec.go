package task

// otpSnapshot is the internal payload written by Snapshot. The encoding stays
// opaque: callers receive bytes and never the structure below.
type otpSnapshot struct {
	Policy     OtpPolicy
	Generation uint64
	Frozen     bool
	Now        int
	Steps      []otpSnapshotStep
	Tickets    []TicketView
	Used       int
	Stats      OtpStats
}

// otpSnapshotStep keeps the subjects of one time step in the opaque payload.
type otpSnapshotStep struct {
	View     StepView
	Subjects map[string]string
}

// Snapshot exports steps, tickets, generation, frozen state and the attempt
// budget as an opaque byte string. The encoding is not part of the API
// contract.
func (w *OtpVerifyWindow) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole window with an opaque snapshot after validating
// the complete payload. A malformed payload leaves the window untouched.
func (w *OtpVerifyWindow) Restore(data []byte) error {
	return errNotImplemented
}
