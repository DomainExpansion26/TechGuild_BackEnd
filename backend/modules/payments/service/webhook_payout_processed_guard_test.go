package service

import (
	"testing"

	"techguild-backend/database/postgres"
	"techguild-backend/models"
)

// PAY-003 regression: a late `payout.processed` must never move a terminal
// payout back to paid. The success handler now takes the same row lock as the
// reversal path; on a single-writer SQLite harness the observable contract is
// that a failed/reversed payout is left untouched.
func TestPayoutProcessedWebhookDoesNotResurrectTerminalPayout(t *testing.T) {
	setupPayoutWebhookDB(t)

	const amountMinor int64 = 5000000
	payout := seedHeldRazorpayPayout(t, amountMinor, "pout_terminal_1")

	if err := postgres.DB.Model(&models.Payout{}).
		Where("id = ?", payout.ID).
		Update("status", models.PayoutStatusFailed).Error; err != nil {
		t.Fatalf("move payout to failed: %v", err)
	}

	svc := NewWebhookService(nil, nil, nil)
	event := payoutEvent("payout.processed", "pout_terminal_1", payout.ID.String(), "")
	if err := svc.handlePayoutProcessed(event); err != nil {
		t.Fatalf("payout.processed webhook: %v", err)
	}

	var reloaded models.Payout
	if err := postgres.DB.Where("id = ?", payout.ID).First(&reloaded).Error; err != nil {
		t.Fatalf("reload payout: %v", err)
	}
	if reloaded.Status != models.PayoutStatusFailed {
		t.Fatalf("terminal payout resurrected by payout.processed: status = %s", reloaded.Status)
	}
}

// A payout still in flight (pending/processing/reconciliation_required) is
// settled by payout.processed.
func TestPayoutProcessedWebhookSettlesPendingPayout(t *testing.T) {
	setupPayoutWebhookDB(t)

	const amountMinor int64 = 5000000
	payout := seedHeldRazorpayPayout(t, amountMinor, "pout_pending_1")
	if err := postgres.DB.Model(&models.Payout{}).
		Where("id = ?", payout.ID).
		Update("status", models.PayoutStatusProcessing).Error; err != nil {
		t.Fatalf("move payout to processing: %v", err)
	}

	svc := NewWebhookService(nil, nil, nil)
	event := payoutEvent("payout.processed", "pout_pending_1", payout.ID.String(), "")
	if err := svc.handlePayoutProcessed(event); err != nil {
		t.Fatalf("payout.processed webhook: %v", err)
	}

	var reloaded models.Payout
	if err := postgres.DB.Where("id = ?", payout.ID).First(&reloaded).Error; err != nil {
		t.Fatalf("reload payout: %v", err)
	}
	if reloaded.Status != models.PayoutStatusPaid {
		t.Fatalf("in-flight payout must settle to paid, status = %s", reloaded.Status)
	}
}
