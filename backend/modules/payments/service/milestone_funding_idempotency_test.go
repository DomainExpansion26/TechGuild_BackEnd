package service

import (
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"techguild-backend/apperrors"
	"techguild-backend/config"
	"techguild-backend/database/postgres"
	"techguild-backend/integrations/paymentprovider"
	"techguild-backend/models"
	paymentsdto "techguild-backend/modules/payments/dto"
)

// SEC-003 Part A regression: funding idempotency lookups must be scoped to the
// calling user. A client presenting ANOTHER client's idempotency key on their
// own quest must never receive that client's payment data (payment IDs,
// amounts, escrow/fee details); the owner replaying their own key must still
// get the idempotent response.

func setupFundingIdemTestDB(t *testing.T) {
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
		&models.PlatformFee{},
		&models.ClientPaymentMethod{},
		&models.PaymentTransaction{},
	); err != nil {
		t.Fatalf("auto-migrate test schema: %v", err)
	}

	previous := postgres.DB
	postgres.DB = db
	t.Cleanup(func() { postgres.DB = previous })
}

func seedFundingQuestWithMilestone(t *testing.T, clientID uuid.UUID) (*models.Quest, *models.QuestMilestone) {
	t.Helper()

	quest := &models.Quest{
		ID:              uuid.New(),
		ClientID:        clientID,
		Title:           "Idem quest",
		Description:     "SEC-003 test quest",
		Category:        "testing",
		BudgetMinor:     10000000,
		TimelineDays:    30,
		RequiredMinRank: "bronze",
		Status:          models.QuestStatusInProgress,
	}
	if err := postgres.DB.Create(quest).Error; err != nil {
		t.Fatalf("seed quest: %v", err)
	}
	milestone := &models.QuestMilestone{
		ID:          uuid.New(),
		QuestID:     quest.ID,
		CreatedByID: clientID,
		Title:       "Idem milestone",
		AmountMinor: 1000000,
		DueDays:     7,
		OrderIndex:  1,
		Status:      models.MilestoneStatusAgreed,
	}
	if err := postgres.DB.Create(milestone).Error; err != nil {
		t.Fatalf("seed milestone: %v", err)
	}
	return quest, milestone
}

func seedFundedPayment(t *testing.T, quest *models.Quest, milestone *models.QuestMilestone, key string) (*models.Payment, *models.MilestonePayment) {
	t.Helper()

	payment := &models.Payment{
		ID:                 uuid.New(),
		UserID:             quest.ClientID,
		QuestID:            quest.ID,
		QuestMilestoneID:   milestone.ID,
		Provider:           "mock",
		Amount:             1050000,
		Currency:           "INR",
		SettlementAmount:   1050000,
		SettlementCurrency: "INR",
		Status:             models.PaymentStatusCaptured,
		IdempotencyKey:     key,
	}
	if err := postgres.DB.Create(payment).Error; err != nil {
		t.Fatalf("seed payment: %v", err)
	}
	escrow := &models.EscrowTransaction{
		ID:               uuid.New(),
		PaymentID:        payment.ID,
		QuestID:          quest.ID,
		QuestMilestoneID: milestone.ID,
		Provider:         "mock",
		Amount:           1000000,
		Currency:         "INR",
		Status:           models.EscrowStatusHeld,
	}
	if err := postgres.DB.Create(escrow).Error; err != nil {
		t.Fatalf("seed escrow: %v", err)
	}
	mp := &models.MilestonePayment{
		ID:                   uuid.New(),
		QuestMilestoneID:     milestone.ID,
		QuestID:              quest.ID,
		PaymentID:            payment.ID,
		EscrowTransactionID:  &escrow.ID,
		MilestoneAmountMinor: 1000000,
		Currency:             "INR",
		Status:               models.MilestonePaymentFunded,
	}
	if err := postgres.DB.Create(mp).Error; err != nil {
		t.Fatalf("seed milestone payment: %v", err)
	}
	return payment, mp
}

func TestFundMilestone_OwnerReplayReturnsIdempotentResponse(t *testing.T) {
	setupFundingIdemTestDB(t)

	userA := uuid.New()
	questA, msA := seedFundingQuestWithMilestone(t, userA)
	paymentA, _ := seedFundedPayment(t, questA, msA, "fund-shared-key-1")

	svc := NewMilestoneFundingService(&config.Config{}, nil)

	resp, err := svc.FundMilestone(userA.String(), questA.ID.String(), msA.ID.String(),
		paymentsdto.FundMilestoneBody{IdempotencyKey: "fund-shared-key-1"})
	if err != nil {
		t.Fatalf("owner replay must return the idempotent response, got error: %v", err)
	}
	if resp == nil || resp.PaymentID != paymentA.ID.String() {
		t.Fatalf("owner replay must return the original payment, got %+v", resp)
	}
}

func TestFundMilestone_ForeignKeyReturnsNoOtherUsersData(t *testing.T) {
	setupFundingIdemTestDB(t)

	userA := uuid.New()
	questA, msA := seedFundingQuestWithMilestone(t, userA)
	paymentA, _ := seedFundedPayment(t, questA, msA, "fund-shared-key-1")

	userB := uuid.New()
	questB, msB := seedFundingQuestWithMilestone(t, userB)

	svc := NewMilestoneFundingService(&config.Config{}, nil)

	resp, err := svc.FundMilestone(userB.String(), questB.ID.String(), msB.ID.String(),
		paymentsdto.FundMilestoneBody{IdempotencyKey: "fund-shared-key-1"})

	if resp != nil {
		if resp.PaymentID == paymentA.ID.String() {
			t.Fatal("user B must not receive user A's payment id via a colliding idempotency key")
		}
		t.Fatalf("user B presenting user A's key must be treated as a fresh request, got response: %+v", resp)
	}
	if err == nil {
		t.Fatal("user B presenting user A's key must not receive user A's payment data")
	}
	// Fresh-request behavior: user B has no payment method, so the flow must
	// fail like any fresh funding attempt — with no A data anywhere.
	if !errors.Is(err, apperrors.ErrFundNoPaymentMethod) {
		t.Fatalf("user B must get fresh-request behavior (no payment method), got: %v", err)
	}
}

// SEC-003 Part A: idempotency_key is globally unique (uniq_payment_idem). When
// another client's flow actually reaches the insert with a colliding key, the
// service must return a safe conflict error — not a 500, and never any data
// belonging to the key's original owner.
func TestFundMilestone_ForeignKeyCollisionReturnsSafeConflict(t *testing.T) {
	setupFundingIdemTestDB(t)

	userA := uuid.New()
	questA, msA := seedFundingQuestWithMilestone(t, userA)
	seedFundedPayment(t, questA, msA, "fund-shared-key-1")

	userB := uuid.New()
	questB, msB := seedFundingQuestWithMilestone(t, userB)

	method := &models.ClientPaymentMethod{
		ID:                uuid.New(),
		UserID:            userB,
		PaymentCustomerID: uuid.New(),
		Provider:          "mock",
		ProviderMethodID:  "mock_pm_B",
		Type:              models.ClientPaymentMethodTypeCard,
		Status:            models.ClientPaymentMethodStatusActive,
	}
	if err := postgres.DB.Create(method).Error; err != nil {
		t.Fatalf("seed client payment method: %v", err)
	}

	svc := NewMilestoneFundingService(&config.Config{}, paymentprovider.NewMockPaymentProvider())

	resp, err := svc.FundMilestone(userB.String(), questB.ID.String(), msB.ID.String(),
		paymentsdto.FundMilestoneBody{IdempotencyKey: "fund-shared-key-1"})

	if resp != nil {
		t.Fatalf("colliding key must not produce a response: %+v", resp)
	}
	if !errors.Is(err, apperrors.ErrIdempotencyKeyConflict) {
		t.Fatalf("colliding insert must return ErrIdempotencyKeyConflict, got: %v", err)
	}
}
