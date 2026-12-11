package service

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"techguild-backend/apperrors"
	"techguild-backend/config"
	"techguild-backend/database/postgres"
	"techguild-backend/integrations/paymentprovider"
	"techguild-backend/models"
	paymentssvc "techguild-backend/modules/payments/service"
	questboarddto "techguild-backend/modules/questboard/dto"
)

// QUEST-102: RejectQuest must refund every captured milestone (work_in_progress,
// submitted_for_release, funded), void a funding_pending checkout without a
// refund, and never cancel the quest while captured escrow is still held.

func setupQuestCancelTestDB(t *testing.T) {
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
		&models.Party{},
		&models.PartyMember{},
		&models.Quest{},
		&models.QuestSkill{},
		&models.QuestMilestone{},
		&models.Task{},
		&models.Payment{},
		&models.MilestonePayment{},
		&models.EscrowTransaction{},
		&models.PlatformFee{},
		&models.Refund{},
		&models.PaymentTransaction{},
		&models.QuestActivity{},
		&models.AuditLog{},
	); err != nil {
		t.Fatalf("auto-migrate test schema: %v", err)
	}

	previous := postgres.DB
	postgres.DB = db
	t.Cleanup(func() { postgres.DB = previous })
}

func seedCancelQuest(t *testing.T, clientID uuid.UUID) *models.Quest {
	t.Helper()
	quest := &models.Quest{
		ID:              uuid.New(),
		ClientID:        clientID,
		Title:           "Cancel fixture",
		Description:     "QUEST-102 cancel fixture",
		Category:        "testing",
		BudgetMinor:     3_000_000,
		TimelineDays:    14,
		RequiredMinRank: "bronze",
		Status:          models.QuestStatusInProgress,
	}
	if err := postgres.DB.Create(quest).Error; err != nil {
		t.Fatalf("seed quest: %v", err)
	}
	return quest
}

// seedCancelMilestone creates a milestone plus its payment/escrow/milestone_payment
// rows. captured=true models escrow-held money; captured=false models a
// funding_pending async checkout with nothing captured.
func seedCancelMilestone(
	t *testing.T,
	quest *models.Quest,
	createdBy uuid.UUID,
	order int,
	status models.MilestoneStatus,
	captured bool,
) *models.QuestMilestone {
	t.Helper()

	const milestoneMinor = 1_000_000
	const clientFeeMinor = 50_000
	const freelancerFeeMinor = 50_000

	ms := &models.QuestMilestone{
		ID:          uuid.New(),
		QuestID:     quest.ID,
		CreatedByID: createdBy,
		Title:       fmt.Sprintf("Milestone %d", order),
		AmountMinor: milestoneMinor,
		DueDays:     7,
		OrderIndex:  order,
		Status:      status,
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
		Amount:             milestoneMinor + clientFeeMinor,
		Currency:           "INR",
		SettlementAmount:   milestoneMinor + clientFeeMinor,
		SettlementCurrency: "INR",
		IdempotencyKey:     "pay-" + uuid.NewString(),
	}
	escrow := &models.EscrowTransaction{
		ID:                 uuid.New(),
		PaymentID:          payment.ID,
		QuestID:            quest.ID,
		QuestMilestoneID:   ms.ID,
		Provider:           "mock",
		Amount:             milestoneMinor,
		Currency:           "INR",
		SettlementAmount:   milestoneMinor,
		SettlementCurrency: "INR",
	}
	providerEscrowID := "esc_" + uuid.NewString()
	escrow.ProviderEscrowID = &providerEscrowID

	now := time.Now()
	if captured {
		providerPaymentID := "payref_" + uuid.NewString()
		payment.Status = models.PaymentStatusCaptured
		payment.ProviderPaymentID = &providerPaymentID
		payment.CapturedAt = &now
		escrow.Status = models.EscrowStatusHeld
		escrow.HeldAt = &now
	} else {
		providerOrderID := "order_" + uuid.NewString()
		payment.Status = models.PaymentStatusPending
		payment.ProviderOrderID = &providerOrderID
		escrow.Status = models.EscrowStatusPending
	}
	if err := postgres.DB.Create(payment).Error; err != nil {
		t.Fatalf("seed payment: %v", err)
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
		MilestoneAmountMinor: milestoneMinor,
		ClientFeeMinor:       clientFeeMinor,
		FreelancerFeeMinor:   freelancerFeeMinor,
		ClientChargedMinor:   milestoneMinor + clientFeeMinor,
		FreelancerNetMinor:   milestoneMinor - freelancerFeeMinor,
		PlatformTotalMinor:   clientFeeMinor + freelancerFeeMinor,
		Currency:             "INR",
		Status:               models.MilestonePaymentPending,
	}
	if captured {
		mp.Status = models.MilestonePaymentFunded
	}
	if err := postgres.DB.Create(mp).Error; err != nil {
		t.Fatalf("seed milestone payment: %v", err)
	}
	return ms
}

func reloadCancelMilestone(t *testing.T, id uuid.UUID) models.QuestMilestone {
	t.Helper()
	var ms models.QuestMilestone
	if err := postgres.DB.First(&ms, "id = ?", id).Error; err != nil {
		t.Fatalf("reload milestone: %v", err)
	}
	return ms
}

func countHeldEscrow(t *testing.T, questID uuid.UUID) int64 {
	t.Helper()
	var n int64
	if err := postgres.DB.Model(&models.EscrowTransaction{}).
		Where("quest_id = ? AND status = ?", questID, models.EscrowStatusHeld).
		Count(&n).Error; err != nil {
		t.Fatalf("count held escrow: %v", err)
	}
	return n
}

func TestRejectQuest_RefundsCapturedAndCancelsPendingFunding(t *testing.T) {
	setupQuestCancelTestDB(t)

	clientID := uuid.New()
	quest := seedCancelQuest(t, clientID)
	wip := seedCancelMilestone(t, quest, clientID, 1, models.MilestoneStatusWorkInProgress, true)
	funded := seedCancelMilestone(t, quest, clientID, 2, models.MilestoneStatusFunded, true)
	pending := seedCancelMilestone(t, quest, clientID, 3, models.MilestoneStatusFundingPending, false)

	svc := NewQuestServiceWithRefund(paymentssvc.NewRefundService(&config.Config{}, paymentprovider.NewMockPaymentProvider()))

	resp, err := svc.RejectQuest(clientID.String(), quest.ID.String(), questboarddto.RejectQuestBody{Reason: "client cancelled the quest"})
	if err != nil {
		t.Fatalf("RejectQuest: %v", err)
	}
	if resp.Status != string(models.QuestStatusCancelled) {
		t.Fatalf("response status = %q, want cancelled", resp.Status)
	}

	var questAfter models.Quest
	if err := postgres.DB.First(&questAfter, "id = ?", quest.ID).Error; err != nil {
		t.Fatalf("reload quest: %v", err)
	}
	if questAfter.Status != models.QuestStatusCancelled {
		t.Fatalf("quest status = %s, want cancelled", questAfter.Status)
	}

	// Captured milestones are refunded.
	for _, ms := range []*models.QuestMilestone{wip, funded} {
		if got := reloadCancelMilestone(t, ms.ID); got.Status != models.MilestoneStatusRefunded {
			t.Fatalf("milestone %s status = %s, want refunded", ms.ID, got.Status)
		}
	}

	// funding_pending is voided: nothing captured, so no refund — cancel intent.
	if got := reloadCancelMilestone(t, pending.ID); got.Status != models.MilestoneStatusCancelled {
		t.Fatalf("funding_pending milestone status = %s, want cancelled", got.Status)
	}
	var pendingPayment models.Payment
	if err := postgres.DB.First(&pendingPayment, "quest_milestone_id = ?", pending.ID).Error; err != nil {
		t.Fatalf("reload pending payment: %v", err)
	}
	if pendingPayment.Status != models.PaymentStatusCancelled {
		t.Fatalf("pending payment status = %s, want cancelled (late capture must be rejected)", pendingPayment.Status)
	}
	var pendingMP models.MilestonePayment
	if err := postgres.DB.First(&pendingMP, "quest_milestone_id = ?", pending.ID).Error; err != nil {
		t.Fatalf("reload pending milestone payment: %v", err)
	}
	if pendingMP.Status != models.MilestonePaymentFailed {
		t.Fatalf("pending milestone payment status = %s, want failed", pendingMP.Status)
	}

	// No captured escrow remains.
	if held := countHeldEscrow(t, quest.ID); held != 0 {
		t.Fatalf("held escrow after cancel = %d, want 0", held)
	}

	// Exactly one refund row per captured milestone; none for funding_pending.
	var refunds int64
	if err := postgres.DB.Model(&models.Refund{}).Where("quest_id = ?", quest.ID).Count(&refunds).Error; err != nil {
		t.Fatalf("count refunds: %v", err)
	}
	if refunds != 2 {
		t.Fatalf("refund rows = %d, want 2 (wip + funded only)", refunds)
	}
}

func TestRejectQuest_RefundFailureLeavesQuestRecoverable(t *testing.T) {
	setupQuestCancelTestDB(t)

	clientID := uuid.New()
	quest := seedCancelQuest(t, clientID)
	funded := seedCancelMilestone(t, quest, clientID, 1, models.MilestoneStatusFunded, true)

	// Sandbox provider forced to fail the refund (no real API call).
	svc := NewQuestServiceWithRefund(paymentssvc.NewRefundService(&config.Config{}, &paymentprovider.MockPaymentProvider{SimulateFailure: true}))

	if _, err := svc.RejectQuest(clientID.String(), quest.ID.String(), questboarddto.RejectQuestBody{Reason: "client cancelled the quest"}); err == nil {
		t.Fatal("RejectQuest must fail when a captured refund cannot be completed")
	}

	var questAfter models.Quest
	if err := postgres.DB.First(&questAfter, "id = ?", quest.ID).Error; err != nil {
		t.Fatalf("reload quest: %v", err)
	}
	if questAfter.Status != models.QuestStatusInProgress {
		t.Fatalf("quest status = %s, want in_progress (must stay recoverable)", questAfter.Status)
	}

	// The reservation was handed back: the milestone is refundable again.
	if got := reloadCancelMilestone(t, funded.ID); got.Status != models.MilestoneStatusFunded {
		t.Fatalf("milestone status = %s, want funded (refund reservation released)", got.Status)
	}
	if held := countHeldEscrow(t, quest.ID); held != 1 {
		t.Fatalf("held escrow = %d, want 1 (money not stranded in refund_pending)", held)
	}
}

func TestRejectQuest_BlocksCancelWhileCapturedEscrowHeld(t *testing.T) {
	setupQuestCancelTestDB(t)

	clientID := uuid.New()
	quest := seedCancelQuest(t, clientID)
	// A disputed milestone holds escrow but is not a refundable state, so the
	// loop cannot return its money — the quest must not be marked cancelled.
	seedCancelMilestone(t, quest, clientID, 1, models.MilestoneStatusDisputed, true)

	svc := NewQuestServiceWithRefund(paymentssvc.NewRefundService(&config.Config{}, paymentprovider.NewMockPaymentProvider()))

	_, err := svc.RejectQuest(clientID.String(), quest.ID.String(), questboarddto.RejectQuestBody{Reason: "client cancelled the quest"})
	if !errors.Is(err, apperrors.ErrQuestCancelEscrowStranded) {
		t.Fatalf("RejectQuest error = %v, want ErrQuestCancelEscrowStranded", err)
	}

	var questAfter models.Quest
	if err := postgres.DB.First(&questAfter, "id = ?", quest.ID).Error; err != nil {
		t.Fatalf("reload quest: %v", err)
	}
	if questAfter.Status != models.QuestStatusInProgress {
		t.Fatalf("quest status = %s, want in_progress (funds still held)", questAfter.Status)
	}
}
