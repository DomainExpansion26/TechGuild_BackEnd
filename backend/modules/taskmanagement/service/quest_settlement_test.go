package service

import (
	"fmt"
	"testing"

	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"techguild-backend/database/postgres"
	"techguild-backend/models"
	taskmanagementdto "techguild-backend/modules/taskmanagement/dto"
)

// PAY-004 regression: a refunded milestone must not block the released earnings
// of the other milestones, and a stale failed funding attempt must not count as
// unsettled on a milestone that was later released.

func setupQuestSettlementTestDB(t *testing.T) {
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
		&models.QuestReview{},
		&models.QuestActivity{},
		&models.Wallet{},
		&models.WalletTransaction{},
		&models.Payment{},
		&models.MilestonePayment{},
		&models.EscrowTransaction{},
	); err != nil {
		t.Fatalf("auto-migrate test schema: %v", err)
	}

	previous := postgres.DB
	postgres.DB = db
	t.Cleanup(func() { postgres.DB = previous })
}

func seedSettlementQuest(t *testing.T, clientID, freelancerID uuid.UUID) *models.Quest {
	t.Helper()

	quest := &models.Quest{
		ID:                   uuid.New(),
		ClientID:             clientID,
		AssignedFreelancerID: &freelancerID,
		Title:                "Settlement quest",
		Description:          "PAY-004 settlement test",
		Category:             "testing",
		BudgetMinor:          2_000_000,
		TimelineDays:         30,
		RequiredMinRank:      "bronze",
		Status:               models.QuestStatusInProgress,
	}
	if err := postgres.DB.Create(quest).Error; err != nil {
		t.Fatalf("seed quest: %v", err)
	}
	return quest
}

func seedSettlementWallet(t *testing.T, userID uuid.UUID, availableMinor, pendingMinor int64) {
	t.Helper()
	if err := postgres.DB.Create(&models.Wallet{
		UserID:                userID,
		AvailableBalanceMinor: availableMinor,
		PendingBalanceMinor:   pendingMinor,
		Currency:              "INR",
	}).Error; err != nil {
		t.Fatalf("seed wallet: %v", err)
	}
}

// createMilestoneWithPayment creates one milestone in the given state together
// with its payment, escrow and milestone payment rows.
func createMilestoneWithPayment(
	t *testing.T,
	quest *models.Quest,
	createdBy uuid.UUID,
	orderIndex int,
	milestoneStatus models.MilestoneStatus,
	mpStatus models.MilestonePaymentStatus,
	escrowStatus models.EscrowStatus,
	freelancerNetMinor int64,
	amountMinor int64,
) *models.QuestMilestone {
	t.Helper()

	ms := &models.QuestMilestone{
		ID:          uuid.New(),
		QuestID:     quest.ID,
		CreatedByID: createdBy,
		Title:       fmt.Sprintf("Milestone %d", orderIndex),
		AmountMinor: amountMinor,
		DueDays:     7,
		OrderIndex:  orderIndex,
		Status:      milestoneStatus,
	}
	if err := postgres.DB.Create(ms).Error; err != nil {
		t.Fatalf("seed milestone: %v", err)
	}

	payment := &models.Payment{
		ID:                 uuid.New(),
		UserID:             quest.ClientID,
		QuestID:            quest.ID,
		QuestMilestoneID:   ms.ID,
		Provider:           "mock",
		Amount:             amountMinor,
		Currency:           "INR",
		SettlementAmount:   amountMinor,
		SettlementCurrency: "INR",
		Status:             models.PaymentStatusCaptured,
		IdempotencyKey:     "pay-" + uuid.NewString(),
	}
	if err := postgres.DB.Create(payment).Error; err != nil {
		t.Fatalf("seed payment: %v", err)
	}

	escrow := &models.EscrowTransaction{
		ID:               uuid.New(),
		PaymentID:        payment.ID,
		QuestID:          quest.ID,
		QuestMilestoneID: ms.ID,
		Provider:         "mock",
		Amount:           amountMinor,
		Currency:         "INR",
		Status:           escrowStatus,
	}
	if err := postgres.DB.Create(escrow).Error; err != nil {
		t.Fatalf("seed escrow: %v", err)
	}

	mp := &models.MilestonePayment{
		ID:                   uuid.New(),
		QuestMilestoneID:     ms.ID,
		QuestID:              quest.ID,
		PaymentID:            payment.ID,
		EscrowTransactionID:  &escrow.ID,
		MilestoneAmountMinor: amountMinor,
		FreelancerNetMinor:   freelancerNetMinor,
		Currency:             "INR",
		Status:               mpStatus,
	}
	if err := postgres.DB.Create(mp).Error; err != nil {
		t.Fatalf("seed milestone payment: %v", err)
	}
	return ms
}

// createStaleFailedAttempt adds an old failed funding attempt (payment + escrow +
// milestone payment) for a milestone that later released successfully.
func createStaleFailedAttempt(t *testing.T, quest *models.Quest, createdBy, milestoneID uuid.UUID) {
	t.Helper()

	payment := &models.Payment{
		ID:                 uuid.New(),
		UserID:             quest.ClientID,
		QuestID:            quest.ID,
		QuestMilestoneID:   milestoneID,
		Provider:           "mock",
		Amount:             1_000_000,
		Currency:           "INR",
		SettlementAmount:   1_000_000,
		SettlementCurrency: "INR",
		Status:             models.PaymentStatusFailed,
		IdempotencyKey:     "stale-" + uuid.NewString(),
	}
	if err := postgres.DB.Create(payment).Error; err != nil {
		t.Fatalf("seed stale payment: %v", err)
	}
	if err := postgres.DB.Create(&models.EscrowTransaction{
		ID:               uuid.New(),
		PaymentID:        payment.ID,
		QuestID:          quest.ID,
		QuestMilestoneID: milestoneID,
		Provider:         "mock",
		Amount:           1_000_000,
		Currency:         "INR",
		Status:           models.EscrowStatusFailed,
	}).Error; err != nil {
		t.Fatalf("seed stale escrow: %v", err)
	}
	if err := postgres.DB.Create(&models.MilestonePayment{
		ID:                   uuid.New(),
		QuestMilestoneID:     milestoneID,
		QuestID:              quest.ID,
		PaymentID:            payment.ID,
		MilestoneAmountMinor: 1_000_000,
		Currency:             "INR",
		Status:               models.MilestonePaymentFailed,
	}).Error; err != nil {
		t.Fatalf("seed stale milestone payment: %v", err)
	}
	_ = createdBy
}

func TestApproveQuest_UnlocksReleasedMilestoneWhenAnotherIsRefunded(t *testing.T) {
	setupQuestSettlementTestDB(t)

	clientID, freelancerID := uuid.New(), uuid.New()
	quest := seedSettlementQuest(t, clientID, freelancerID)
	createMilestoneWithPayment(t, quest, clientID, 1,
		models.MilestoneStatusReleased, models.MilestonePaymentReleased, models.EscrowStatusReleased, 1_000_000, 1_000_000)
	createMilestoneWithPayment(t, quest, clientID, 2,
		models.MilestoneStatusRefunded, models.MilestonePaymentRefunded, models.EscrowStatusRefunded, 0, 1_000_000)
	seedSettlementWallet(t, freelancerID, 0, 1_000_000)

	svc := NewTaskManagementService()
	if _, err := svc.ApproveQuest(clientID.String(), quest.ID.String(),
		taskmanagementdto.ApproveQuestTMDRequestBody{Rating: 5, Feedback: "great work, thanks"}); err != nil {
		t.Fatalf("approve quest: %v", err)
	}

	var w models.Wallet
	if err := postgres.DB.Where("user_id = ?", freelancerID).First(&w).Error; err != nil {
		t.Fatalf("reload wallet: %v", err)
	}
	if w.PendingBalanceMinor != 0 {
		t.Fatalf("pending balance = %d, want 0 after unlock", w.PendingBalanceMinor)
	}
	if w.AvailableBalanceMinor != 1_000_000 {
		t.Fatalf("available balance = %d, want 1000000 (released milestone net)", w.AvailableBalanceMinor)
	}

	var reloaded models.Quest
	if err := postgres.DB.Where("id = ?", quest.ID).First(&reloaded).Error; err != nil {
		t.Fatalf("reload quest: %v", err)
	}
	if reloaded.Status != models.QuestStatusCompleted {
		t.Fatalf("quest status = %s, want completed", reloaded.Status)
	}
}

func TestApproveQuest_StaleFailedAttemptDoesNotBlockSettlement(t *testing.T) {
	setupQuestSettlementTestDB(t)

	clientID, freelancerID := uuid.New(), uuid.New()
	quest := seedSettlementQuest(t, clientID, freelancerID)
	ms := createMilestoneWithPayment(t, quest, clientID, 1,
		models.MilestoneStatusReleased, models.MilestonePaymentReleased, models.EscrowStatusReleased, 1_000_000, 1_000_000)
	createStaleFailedAttempt(t, quest, clientID, ms.ID)
	seedSettlementWallet(t, freelancerID, 0, 1_000_000)

	svc := NewTaskManagementService()
	if _, err := svc.ApproveQuest(clientID.String(), quest.ID.String(),
		taskmanagementdto.ApproveQuestTMDRequestBody{Rating: 5, Feedback: "great work, thanks"}); err != nil {
		t.Fatalf("a stale failed attempt must not block settlement: %v", err)
	}

	var w models.Wallet
	if err := postgres.DB.Where("user_id = ?", freelancerID).First(&w).Error; err != nil {
		t.Fatalf("reload wallet: %v", err)
	}
	if w.AvailableBalanceMinor != 1_000_000 {
		t.Fatalf("available balance = %d, want 1000000", w.AvailableBalanceMinor)
	}
}
