package task

// Admit aligns one subtitle segment to its timeline window and issues the
// matching sync ticket. A segment identifier must not already hold a live
// ticket in the same window and generation.
func (s *SubtitleSyncWindow) Admit(segmentID, windowID string, start, end int) (SyncTicket, error) {
	return SyncTicket{}, errNotImplemented
}

// AdmitBatch aligns several segments of one timeline window as a single batch.
// The batch is tiled across the supplied span and reserved as a whole.
func (s *SubtitleSyncWindow) AdmitBatch(windowID string, count, start, span int) ([]SyncTicket, error) {
	return nil, errNotImplemented
}

// AlignTo nudges the drift of one live ticket inside the policy tolerance. A
// drift beyond the tolerance is refused and has to be re-anchored instead.
func (s *SubtitleSyncWindow) AlignTo(ticketID string, drift int) (AlignReport, error) {
	return AlignReport{}, errNotImplemented
}

// Reanchor moves one subtitle segment to the given timeline anchor and clears
// its accumulated drift.
func (s *SubtitleSyncWindow) Reanchor(segmentID string, anchor int) (AlignReport, error) {
	return AlignReport{}, errNotImplemented
}

// SegmentInfo returns the public view of one subtitle segment.
func (s *SubtitleSyncWindow) SegmentInfo(segmentID string) (SegmentView, bool) {
	return SegmentView{}, false
}

// ListSegments returns every subtitle segment ordered by segment identifier.
func (s *SubtitleSyncWindow) ListSegments() []SegmentView {
	return nil
}
