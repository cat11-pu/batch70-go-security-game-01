package task

// Settle consumes filled bytes from one live lease and charges the same amount
// to the shared fill budget. A partially settled lease keeps its remaining
// reservation and a receipt is recorded for every settlement chunk.
func (f *CacheFillLease) Settle(leaseID string, bytes int) (SettleView, error) {
	return SettleView{}, errNotImplemented
}

// SettleBatch settles several fill chunks against one lease as a single
// settlement. The whole batch is accepted or rejected without a partial
// charge and without a partial receipt.
func (f *CacheFillLease) SettleBatch(leaseID string, amounts []int) ([]SettleView, error) {
	return nil, errNotImplemented
}

// Expire drops every lease whose deadline is at or before the given point and
// returns its unsettled reservation to the current generation.
func (f *CacheFillLease) Expire(now int) ExpireView {
	return ExpireView{}
}

// Rotate starts a new generation, retires every live lease of the old
// generation and clears the shared fill budget.
func (f *CacheFillLease) Rotate(now int) RotateView {
	return RotateView{}
}

// ReceiptInfo returns the public view of one settlement receipt.
func (f *CacheFillLease) ReceiptInfo(receiptID string) (ReceiptView, bool) {
	return ReceiptView{}, false
}

// ListReceipts returns the receipts recorded against one lease in settlement
// order.
func (f *CacheFillLease) ListReceipts(leaseID string) []ReceiptView {
	return nil
}
