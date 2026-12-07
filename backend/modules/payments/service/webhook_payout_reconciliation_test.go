package service

import (
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"techguild-backend/database/postgres"
	"techguild-backend/integrations/paymentprovider"
	"techguild-backend/models"
)

// PAY-001 (d): a payout parked in reconciliation_required — the provider call
// timed out, so we hold no provider payout id — must still be resolved by the
// payout.failed / payout.reversed webhook, and the debit must be returned
// exactly once no matter how many events arrive.

func setupPayoutWebhookDB(t *testing.T) {
	t.Helper()

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", uuid.NewString())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatalf("open sqlite test database: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get underlying sql.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })

	if err := db.AutoMigrate(
		&models.Wallet{},
		&models.WalletTransaction{},
		&models.Payout{},
		&models.PaymentTransaction{},
		&models.PayoutMethod{},
		&models.User{},
	); err != nil {
		t.Fatalf("auto-migrate test schema: %v", err)
	}

	previous := postgres.DB
	postgres.DB = db
	t.Cleanup(func() { postgres.DB = previous })
}

// seedHeldRazorpayPayout emulates a withdrawal whose create call timed out:
// the debit is committed, the payout is parked, and (when providerPayoutID is
// empty) we never learned the provider's payout id.
func seedHeldRazorpayPayout(t *testing.T, amountMinor int64, providerPayoutID string) *models.Payout {
	t.Helper()

	userID := uuid.New()
	wallet := &models.Wallet{
		UserID:                userID,
		AvailableBalanceMinor: 0, // amountMinor debited and still reserved
		TotalWithdrawnMinor:   amountMinor,
		Currency:              "INR",
	}
	if err := postgres.DB.Create(wallet).Error; err != nil {
		t.Fatalf("seed wallet: %v", err)
	}

	payout := &models.Payout{
		UserID:             userID,
		Source:             models.PayoutSourceWalletWithdrawal,
		PayoutMethodID:     uuid.New(),
		Provider:           "razorpay",
		Amount:             amountMinor,
		Currency:           "INR",
		SettlementAmount:   amountMinor,
		SettlementCurrency: "INR",
		Status:             models.PayoutStatusReconciliationRequired,
		FailureReason:      "razorpay: payout outcome unknown after the request was sent: transport error",
		IdempotencyKey:     "wd-webhook-" + uuid.NewString(),
		CreatedAt:          time.Now().Add(-20 * time.Minute),
	}
	if providerPayoutID != "" {
		payout.ProviderPayoutID = &providerPayoutID
	}
	if err := postgres.DB.Create(payout).Error; err != nil {
		t.Fatalf("seed held payout: %v", err)
	}
	return payout
}

func payoutEvent(eventType, providerPayoutID, referenceID, failureReason string) *paymentprovider.WebhookEvent {
	entity := map[string]any{"id": providerPayoutID, "status": "failed"}
	if referenceID != "" {
		entity["reference_id"] = referenceID
	}
	if failureReason != "" {
		entity["failure_reason"] = failureReason
	}
	return &paymentprovider.WebhookEvent{
		Provider:  "razorpay",
		EventType: eventType,
		Raw: map[string]any{
			"payload": map[string]any{
				"payout": map[string]any{"entity": entity},
			},
		},
	}
}

func walletForUser(t *testing.T, userID uuid.UUID) models.Wallet {
	t.Helper()
	var w models.Wallet
	if err := postgres.DB.Where("user_id = ?", userID).First(&w).Error; err != nil {
		t.Fatalf("load wallet: %v", err)
	}
	return w
}

func reversalCount(t *testing.T, userID uuid.UUID) int64 {
	t.Helper()
	var n int64
	if err := postgres.DB.Model(&models.WalletTransaction{}).
		Where("user_id = ? AND type = ?", userID, models.WalletTxTypeWithdrawalFailed).
		Count(&n).Error; err != nil {
		t.Fatalf("count reversal entries: %v", err)
	}
	return n
}

func TestPayoutFailedWebhookCompensatesReconciliationRequiredOnce(t *testing.T) {
	setupPayoutWebhookDB(t)

	const amountMinor int64 = 5000000
	payout := seedHeldRazorpayPayout(t, amountMinor, "pout_timeout_1")

	svc := NewWebhookService(nil, nil, nil)
	event := payoutEvent("payout.failed", "pout_timeout_1", payout.ID.String(), "beneficiary bank declined")

	if err := svc.handlePayoutFailed(event); err != nil {
		t.Fatalf("payout.failed webhook: %v", err)
	}

	wallet := walletForUser(t, payout.UserID)
	if wallet.AvailableBalanceMinor != amountMinor {
		t.Fatalf("available balance = %d, want %d returned once", wallet.AvailableBalanceMinor, amountMinor)
	}

	// Duplicate delivery and a reversed event afterwards must not credit again.
	if err := svc.handlePayoutFailed(event); err != nil {
		t.Fatalf("duplicate payout.failed webhook: %v", err)
	}
	reversed := payoutEvent("payout.reversed", "pout_timeout_1", payout.ID.String(), "")
	if err := svc.handlePayoutReversed(reversed); err != nil {
		t.Fatalf("payout.reversed webhook: %v", err)
	}

	if w := walletForUser(t, payout.UserID); w.AvailableBalanceMinor != amountMinor {
		t.Fatalf("duplicate webhooks double-credited the wallet: available=%d want %d",
			w.AvailableBalanceMinor, amountMinor)
	}
	if n := reversalCount(t, payout.UserID); n != 1 {
		t.Fatalf("reversal entries = %d, want exactly 1", n)
	}

	var got models.Payout
	if err := postgres.DB.Where("id = ?", payout.ID).First(&got).Error; err != nil {
		t.Fatalf("reload payout: %v", err)
	}
	if got.Status != models.PayoutStatusFailed {
		t.Fatalf("payout status = %s, want failed", got.Status)
	}
}

// The real timeout case: we never received the provider payout id, so the event
// can only be matched through the reference_id we sent (our own payout id).
func TestPayoutFailedWebhookResolvesHeldPayoutByReference(t *testing.T) {
	setupPayoutWebhookDB(t)

	const amountMinor int64 = 5000000
	payout := seedHeldRazorpayPayout(t, amountMinor, "")

	svc := NewWebhookService(nil, nil, nil)
	event := payoutEvent("payout.failed", "pout_unknown_to_us", payout.ID.String(), "account closed")

	if err := svc.handlePayoutFailed(event); err != nil {
		t.Fatalf("payout.failed webhook: %v", err)
	}

	wallet := walletForUser(t, payout.UserID)
	if wallet.AvailableBalanceMinor != amountMinor {
		t.Fatalf("available balance = %d, want %d returned", wallet.AvailableBalanceMinor, amountMinor)
	}
	if n := reversalCount(t, payout.UserID); n != 1 {
		t.Fatalf("reversal entries = %d, want 1", n)
	}
}

// A processed event for a payout parked in reconciliation_required must mark it
// paid (the provider did pay) — never compensate.
func TestPayoutProcessedWebhookSettlesReconciliationRequiredPayout(t *testing.T) {
	setupPayoutWebhookDB(t)

	const amountMinor int64 = 5000000
	payout := seedHeldRazorpayPayout(t, amountMinor, "")

	svc := NewWebhookService(nil, nil, nil)
	event := payoutEvent("payout.processed", "pout_processed_9", payout.ID.String(), "")

	if err := svc.handlePayoutProcessed(event); err != nil {
		t.Fatalf("payout.processed webhook: %v", err)
	}

	var got models.Payout
	if err := postgres.DB.Where("id = ?", payout.ID).First(&got).Error; err != nil {
		t.Fatalf("reload payout: %v", err)
	}
	if got.Status != models.PayoutStatusPaid {
		t.Fatalf("payout status = %s, want paid", got.Status)
	}
	if got.ProviderPayoutID == nil || *got.ProviderPayoutID != "pout_processed_9" {
		t.Fatalf("provider payout id = %v, want pout_processed_9", got.ProviderPayoutID)
	}
	if w := walletForUser(t, payout.UserID); w.AvailableBalanceMinor != 0 {
		t.Fatalf("paid payout must stay debited, available=%d", w.AvailableBalanceMinor)
	}
	if n := reversalCount(t, payout.UserID); n != 0 {
		t.Fatalf("paid payout must not be compensated, reversal entries = %d", n)
	}
}
