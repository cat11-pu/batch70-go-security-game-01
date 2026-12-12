package task

// Admit hands one tail lease to a reader for a log file on the current
// generation. The read span stays inside the policy range and a lease
// identifier may appear only once per generation.
func (s *LogTailLease) Admit(fileID, leaseID string, span, expiresAt int) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// AdmitGroup hands several tail leases for one log file as a single
// admission. Every lease is granted or none is, and the per-file ceiling
// counts the whole group.
func (s *LogTailLease) AdmitGroup(fileID string, leaseIDs []string, span, expiresAt int) ([]LeaseView, error) {
	return nil, errNotImplemented
}

// RenewLease moves the expiry of one live lease forward inside the policy
// window while keeping its span, cursor and consumed bytes.
func (s *LogTailLease) RenewLease(leaseID string, expiresAt int) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// ReleaseLease drops one live lease and the file handle it holds, returning
// the unread part of its span.
func (s *LogTailLease) ReleaseLease(leaseID string) (LeaseView, error) {
	return LeaseView{}, errNotImplemented
}

// Expire drops every lease whose expiry is at or before the given point,
// releases its file handle and reports the unread span.
func (s *LogTailLease) Expire(now int) ExpireView {
	return ExpireView{}
}

// Rotate starts a new generation, drops every lease of the old generation,
// releases all handles it held and clears the shared read budget.
func (s *LogTailLease) Rotate(now int) RotateView {
	return RotateView{}
}

// LeaseInfo returns the public view of one tail lease.
func (s *LogTailLease) LeaseInfo(leaseID string) (LeaseView, bool) {
	return LeaseView{}, false
}

// FileInfo returns the public view of one tailed log file.
func (s *LogTailLease) FileInfo(fileID string) (FileView, bool) {
	return FileView{}, false
}

// ListFiles returns every tailed log file in identifier order.
func (s *LogTailLease) ListFiles() []FileView {
	return nil
}

// ListLeases returns every live lease of one log file in identifier order.
func (s *LogTailLease) ListLeases(fileID string) []LeaseView {
	return nil
}

// Handles reports how many log files currently hold at least one live lease.
func (s *LogTailLease) Handles() int {
	return 0
}

// TailSummary reports the aggregate state of the current generation.
func (s *LogTailLease) TailSummary() TailView {
	return TailView{}
}
