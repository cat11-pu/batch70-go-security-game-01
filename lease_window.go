package task

// Admit issues a one-shot admission ticket for a fingerprint that is either the
// lease's primary certificate or the candidate of an active rotation window.
func (w *CertLeaseWindow) Admit(leaseID, fingerprint string) (TicketView, error) {
	return TicketView{}, errNotImplemented
}

// Rotate activates a rotation window for a candidate fingerprint. A lease may
// carry one active window, and the window targets exactly the next generation.
func (w *CertLeaseWindow) Rotate(leaseID, fingerprint string, overlap int) (WindowView, error) {
	return WindowView{}, errNotImplemented
}

// WindowOf returns the public view of one rotation window.
func (w *CertLeaseWindow) WindowOf(windowID string) (WindowView, bool) {
	return WindowView{}, false
}

// WindowsOf lists the rotation windows of one lease in activation order.
func (w *CertLeaseWindow) WindowsOf(leaseID string) []WindowView {
	return nil
}

// WindowCount reports how many rotation windows are active.
func (w *CertLeaseWindow) WindowCount() int {
	return 0
}

// BudgetOf reports the admission budget left on one lease.
func (w *CertLeaseWindow) BudgetOf(leaseID string) (BudgetView, bool) {
	return BudgetView{}, false
}
