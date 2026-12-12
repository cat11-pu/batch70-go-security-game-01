package task

// Admit admits one weather switch into the window of its zone and reserves its
// transition weight. A switch that names a different target weather while the
// window already holds one is rejected without touching the window.
func (w *WeatherTransitionWindow) Admit(zoneID, weatherID string, weight float64) (SwitchTicket, error) {
	return SwitchTicket{}, errNotImplemented
}

// Settle folds the reserved weight of one ticket into the transition progress
// of its zone. Reaching the weight limit locks the target weather.
func (w *WeatherTransitionWindow) Settle(ticketID string) (TransitionReceipt, error) {
	return TransitionReceipt{}, errNotImplemented
}

// Expire drops the pending tickets that fell out of the configured window at
// the supplied frame and locks the windows whose transition has started.
func (w *WeatherTransitionWindow) Expire(now uint64) (TransitionReport, error) {
	return TransitionReport{}, errNotImplemented
}

// Rotate advances the window to a newer generation and flushes every zone and
// ticket of the previous one.
func (w *WeatherTransitionWindow) Rotate(generation uint64) (TransitionReport, error) {
	return TransitionReport{}, errNotImplemented
}

// Compact folds locked and empty zone windows out of the registry and reports
// how many it dropped.
func (w *WeatherTransitionWindow) Compact(now uint64) (TransitionReport, error) {
	return TransitionReport{}, errNotImplemented
}
