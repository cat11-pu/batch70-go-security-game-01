package task

// Admit places one marker ticket into the chapter window of its timeline cut.
// A marker that repeats a name already present in the same window is rejected
// without touching the window or the shared span.
func (m *ChapterMarkerWindow) Admit(windowID, name string, offset, span int) (MarkerTicket, error) {
	return MarkerTicket{}, errNotImplemented
}

// AdmitGroup places several named markers of one chapter cut into the same
// window as a single admission. The whole group is accepted or rejected
// without a partial reservation.
func (m *ChapterMarkerWindow) AdmitGroup(windowID, name string, count, offset, span int) ([]MarkerTicket, error) {
	return nil, errNotImplemented
}

// Settle consumes span from one live marker ticket and adds the same amount to
// the settled span of its window. A partially settled ticket keeps its
// remaining span.
func (m *ChapterMarkerWindow) Settle(ticketID string, amount int) (MarkerSettle, error) {
	return MarkerSettle{}, errNotImplemented
}

// Expire drops every marker whose span ended at or before the given frame and
// closes the windows left without live markers.
func (m *ChapterMarkerWindow) Expire(frame int) ExpireReport {
	return ExpireReport{}
}

// Rotate starts a new generation, drops every window and marker of the old
// generation and clears the settled spans.
func (m *ChapterMarkerWindow) Rotate(frame int) RotateReport {
	return RotateReport{}
}

// CloseWindow publishes the chapter of one window at the given frame. A window
// that still holds unsettled markers is not published.
func (m *ChapterMarkerWindow) CloseWindow(windowID string, frame int) (ChapterView, error) {
	return ChapterView{}, errNotImplemented
}

// WindowInfo returns the public view of one chapter window.
func (m *ChapterMarkerWindow) WindowInfo(windowID string) (ChapterWindowView, bool) {
	return ChapterWindowView{}, false
}

// ListWindows returns every chapter window ordered by window identifier.
func (m *ChapterMarkerWindow) ListWindows() []ChapterWindowView {
	return nil
}

// TicketInfo returns the public view of one marker ticket.
func (m *ChapterMarkerWindow) TicketInfo(ticketID string) (MarkerTicket, bool) {
	return MarkerTicket{}, false
}

// PendingMarkers returns the unsettled markers of one window ordered by offset
// and then by ticket identifier.
func (m *ChapterMarkerWindow) PendingMarkers(windowID string) ([]MarkerTicket, error) {
	return nil, errNotImplemented
}

// MarkerCount returns the number of live marker tickets in one window.
func (m *ChapterMarkerWindow) MarkerCount(windowID string) int {
	return 0
}

// ChapterInfo returns the published chapter at the given one-based sequence.
func (m *ChapterMarkerWindow) ChapterInfo(sequence int) (ChapterView, bool) {
	return ChapterView{}, false
}

// ListChapters returns every published chapter ordered by timeline start.
func (m *ChapterMarkerWindow) ListChapters() []ChapterView {
	return nil
}

// WindowSpan returns the start and end frame of one chapter window.
func (m *ChapterMarkerWindow) WindowSpan(windowID string) (int, int, bool) {
	return 0, 0, false
}
