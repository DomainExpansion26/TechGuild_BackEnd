package service

import (
	"testing"

	"techguild-backend/database/postgres"
	"techguild-backend/models"
)

// PAY-001 regression: a confirmed payout reversal must write a compensating
// PaymentTransaction in the SAME transaction as the wallet re-credit, so the
// immutable ledger reconciles with the wallet after the debit is returned.
func TestCompensatePayoutDebit_WritesReversalLedgerEntry(t *testing.T) {
	setupPayoutReconciliationDB(t)

	userID, _ := seedWithdrawableUser(t, 10_000_000)
	payout := seedHeldPayout(t, userID, 5_000_000, 0)

	if err := compensatePayoutDebit(payout.ID, "provider declined"); err != nil {
		t.Fatalf("compensate payout: %v", err)
	}

	var ledger models.PaymentTransaction
	if err := postgres.DB.
		Where("reference = ? AND transaction_type = ?", payout.ID.String(), models.TxTypeAdjustment).
		First(&ledger).Error; err != nil {
		t.Fatalf("compensating ledger entry missing: %v", err)
	}
	if ledger.Amount != payout.Amount {
		t.Fatalf("ledger amount = %d, want %d returned to the wallet", ledger.Amount, payout.Amount)
	}
	if ledger.IdempotencyKey != "payout:"+payout.ID.String()+":reversal:ledger" {
		t.Fatalf("unexpected ledger idempotency key: %s", ledger.IdempotencyKey)
	}
}
