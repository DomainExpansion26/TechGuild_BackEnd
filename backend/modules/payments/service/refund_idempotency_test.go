package service

import (
	"errors"
	"fmt"
	"testing"

	"techguild-backend/apperrors"

	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"techguild-backend/config"
	"techguild-backend/database/postgres"
	"techguild-backend/integrations/paymentprovider"
	"techguild-backend/models"
	paymentsdto "techguild-backend/modules/payments/dto"
)

// SEC-003 Part A regression: refund idempotency lookups must be scoped so a
// client presenting ANOTHER client's idempotency key on their own quest never
// receives that client's refund data (refund id, amount, and especially the
// private reason text); the owner replaying their own key must still get the
// idempotent response.

func setupRefundIdemTestDB(t *testing.T) {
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
		&models.User{},
		&models.Quest{},
		&models.QuestSkill{},
		&models.QuestMilestone{},
		&models.Task{},
		&models.Payment{},
		&models.MilestonePayment{},
		&models.EscrowTransaction{},
		&models.Refund{},
		&models.PaymentTransaction{},
	); err != nil {
		t.Fatalf("auto-migrate test schema: %v", err)
	}

	previous := postgres.DB
	postgres.DB = db
	t.Cleanup(func() { postgres.DB = previous })
}

func TestRequestRefund_OwnerReplayReturnsIdempotentResponse(t *testing.T) {
	setupRefundIdemTestDB(t)

	userA := uuid.New()
	questA, msA := seedFundingQuestWithMilestone(t, userA)
	paymentA, mpA := seedFundedPayment(t, questA, msA, "fund-key-A-1")

	refund := &models.Refund{
		ID:                 uuid.New(),
		PaymentID:          paymentA.ID,
		MilestonePaymentID: &mpA.ID,
		QuestID:            questA.ID,
		Provider:           "mock",
		Amount:             1000000,
		Currency:           "INR",
		Status:             models.RefundStatusCompleted,
		Reason:             "A PRIVATE REFUND REASON",
		IdempotencyKey:     "refund-shared-key-1",
	}
	if err := postgres.DB.Create(refund).Error; err != nil {
		t.Fatalf("seed refund: %v", err)
	}

	svc := NewRefundService(&config.Config{}, nil)

	resp, err := svc.RequestRefund(userA.String(), questA.ID.String(), msA.ID.String(),
		paymentsdto.RequestRefundBody{Reason: "owner replay", IdempotencyKey: "refund-shared-key-1"})
	if err != nil {
		t.Fatalf("owner replay must return the idempotent response, got error: %v", err)
	}
	if resp == nil || resp.RefundID != refund.ID.String() {
		t.Fatalf("owner replay must return the original refund, got %+v", resp)
	}
	if resp.Reason != "A PRIVATE REFUND REASON" {
		t.Fatalf("owner replay must return the original reason, got %q", resp.Reason)
	}
}

func TestRequestRefund_ForeignKeyReturnsNoOtherUsersData(t *testing.T) {
	setupRefundIdemTestDB(t)

	userA := uuid.New()
	questA, msA := seedFundingQuestWithMilestone(t, userA)
	paymentA, mpA := seedFundedPayment(t, questA, msA, "fund-key-A-1")

	refund := &models.Refund{
		ID:                 uuid.New(),
		PaymentID:          paymentA.ID,
		MilestonePaymentID: &mpA.ID,
		QuestID:            questA.ID,
		Provider:           "mock",
		Amount:             1000000,
		Currency:           "INR",
		Status:             models.RefundStatusCompleted,
		Reason:             "A PRIVATE REFUND REASON",
		IdempotencyKey:     "refund-shared-key-1",
	}
	if err := postgres.DB.Create(refund).Error; err != nil {
		t.Fatalf("seed refund: %v", err)
	}

	userB := uuid.New()
	questB, msB := seedFundingQuestWithMilestone(t, userB)
	// B has a fully-shaped (but provider-unreferenced) milestone so the
	// idempotent-response builder can complete — that is exactly the path that
	// must not hand out A's refund data.
	seedFundedPayment(t, questB, msB, "fund-key-B-1")

	svc := NewRefundService(&config.Config{}, nil)

	resp, err := svc.RequestRefund(userB.String(), questB.ID.String(), msB.ID.String(),
		paymentsdto.RequestRefundBody{Reason: "B tries key", IdempotencyKey: "refund-shared-key-1"})

	if resp != nil {
		if resp.RefundID == refund.ID.String() {
			t.Fatal("user B must not receive user A's refund id via a colliding idempotency key")
		}
		if resp.Reason == "A PRIVATE REFUND REASON" {
			t.Fatal("user B must not receive user A's refund reason via a colliding idempotency key")
		}
		t.Fatalf("user B presenting user A's key must be treated as a fresh request, got response: %+v", resp)
	}
	if err == nil {
		t.Fatal("user B presenting user A's key must not receive user A's refund data")
	}
	// Fresh-request behavior: B's seeded milestone has no provider references,
	// so the flow must fail like any fresh refund attempt — with no A data
	// anywhere in the error or response.
	if err.Error() != "escrow has no provider reference" {
		t.Fatalf("user B must get fresh-request behavior (escrow has no provider reference), got: %v", err)
	}
}

// SEC-003 Part A: idempotency_key is globally unique (uniq_refund_idem). When
// another client's flow actually reaches the refund-row insert with a
// colliding key, the service must return a safe conflict error — not a 500,
// and never any data belonging to the key's original owner.
func TestRequestRefund_ForeignKeyCollisionReturnsSafeConflict(t *testing.T) {
	setupRefundIdemTestDB(t)

	userA := uuid.New()
	questA, msA := seedFundingQuestWithMilestone(t, userA)
	paymentA, mpA := seedFundedPayment(t, questA, msA, "fund-key-A-1")
	if err := postgres.DB.Create(&models.Refund{
		ID:                 uuid.New(),
		PaymentID:          paymentA.ID,
		MilestonePaymentID: &mpA.ID,
		QuestID:            questA.ID,
		Provider:           "mock",
		Amount:             1000000,
		Currency:           "INR",
		Status:             models.RefundStatusCompleted,
		Reason:             "A PRIVATE REFUND REASON",
		IdempotencyKey:     "refund-shared-key-1",
	}).Error; err != nil {
		t.Fatalf("seed refund: %v", err)
	}

	userB := uuid.New()
	questB, msB := seedFundingQuestWithMilestone(t, userB)
	paymentB, _ := seedFundedPayment(t, questB, msB, "fund-key-B-1")

	// Make B's milestone refundable end-to-end: work_in_progress state,
	// provider references on the payment and escrow rows.
	if err := postgres.DB.Model(&models.QuestMilestone{}).
		Where("id = ?", msB.ID).
		Update("status", models.MilestoneStatusWorkInProgress).Error; err != nil {
		t.Fatalf("update milestone status: %v", err)
	}
	providerPaymentID := "pay_B_1"
	paymentB.ProviderPaymentID = &providerPaymentID
	if err := postgres.DB.Save(paymentB).Error; err != nil {
		t.Fatalf("update payment: %v", err)
	}
	if err := postgres.DB.Model(&models.EscrowTransaction{}).
		Where("quest_milestone_id = ?", msB.ID).
		Update("provider_escrow_id", "esc_B_1").Error; err != nil {
		t.Fatalf("update escrow: %v", err)
	}

	svc := NewRefundService(&config.Config{}, paymentprovider.NewMockPaymentProvider())

	resp, err := svc.RequestRefund(userB.String(), questB.ID.String(), msB.ID.String(),
		paymentsdto.RequestRefundBody{Reason: "B tries key", IdempotencyKey: "refund-shared-key-1"})

	if resp != nil {
		t.Fatalf("colliding key must not produce a response: %+v", resp)
	}
	if !errors.Is(err, apperrors.ErrIdempotencyKeyConflict) {
		t.Fatalf("colliding insert must return ErrIdempotencyKeyConflict, got: %v", err)
	}
}
