package task

// Expire hands back every control lease whose expiry ended at or before the
// supplied moment and frees the seats they held.
func (w *VehicleControlLease) Expire(at int64) (ControlReport, error) {
	return ControlReport{}, errNotImplemented
}

// Rotate advances the control table to a newer generation and flushes every
// seat and lease of the previous one.
func (w *VehicleControlLease) Rotate(generation uint64) (ControlReport, error) {
	return ControlReport{}, errNotImplemented
}

// LeaseInfo returns the public view of one control lease.
func (w *VehicleControlLease) LeaseInfo(leaseID string) (ControlLease, bool) {
	return ControlLease{}, false
}

// LeasesFor returns every lease of one vehicle in issue order.
func (w *VehicleControlLease) LeasesFor(vehicleID string) ([]ControlLease, error) {
	return nil, errNotImplemented
}

// CompareBudget reports the lease records compared by the latest claim check
// and the configured ceiling.
func (w *VehicleControlLease) CompareBudget() (int64, int64) {
	return 0, 0
}

// CaptureState serializes seats, leases, expiries and counters into an opaque
// payload. The encoding is not part of the API contract.
func (w *VehicleControlLease) CaptureState() ([]byte, error) {
	return nil, errNotImplemented
}

// RestoreState replaces the whole control table with an opaque payload after
// validating it completely. A malformed payload leaves the table untouched.
func (w *VehicleControlLease) RestoreState(payload []byte) error {
	return errNotImplemented
}
