package service

import (
	"testing"

	"techguild-backend/database/postgres"
	"techguild-backend/models"
)

// PAY-001 regression: the webhook reversal path writes the same compensating
// PaymentTransaction as the wallet sync/reconciliation path.
func TestPayoutFailedWebhookWritesReversalLedgerEntry(t *testing.T) {
	setupPayoutWebhookDB(t)

	const amountMinor int64 = 5_000_000
	payout := seedHeldRazorpayPayout(t, amountMinor, "pout_ledger_1")

	svc := NewWebhookService(nil, nil, nil)
	event := payoutEvent("payout.failed", "pout_ledger_1", payout.ID.String(), "beneficiary bank declined")
	if err := svc.handlePayoutFailed(event); err != nil {
		t.Fatalf("payout.failed webhook: %v", err)
	}

	var ledger models.PaymentTransaction
	if err := postgres.DB.
		Where("reference = ? AND transaction_type = ?", payout.ID.String(), models.TxTypeAdjustment).
		First(&ledger).Error; err != nil {
		t.Fatalf("compensating ledger entry missing: %v", err)
	}
	if ledger.Amount != payout.Amount {
		t.Fatalf("ledger amount = %d, want %d", ledger.Amount, payout.Amount)
	}
}
