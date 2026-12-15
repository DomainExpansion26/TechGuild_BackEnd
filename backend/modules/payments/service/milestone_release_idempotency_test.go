package service

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"techguild-backend/config"
	"techguild-backend/database/postgres"
	"techguild-backend/integrations/paymentprovider"
	"techguild-backend/models"
	paymentsdto "techguild-backend/modules/payments/dto"
)

// SEC-003 Part A regression (release path): the release idempotency lookup must
// be scoped to the quest milestone being released. A client presenting ANOTHER
// client's release idempotency key must NOT be told their own milestone was
// already released (which would silently skip the real release), while the owner
// replaying their own key must still get the idempotent response.

func setupReleaseIdemTestDB(t *testing.T) {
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
		&models.Wallet{},
		&models.WalletTransaction{},
		&models.QuestActivity{},
	); err != nil {
		t.Fatalf("auto-migrate test schema: %v", err)
	}

	previous := postgres.DB
	postgres.DB = db
	t.Cleanup(func() { postgres.DB = previous })
}

// seedReleasableQuest returns a quest the client can release: a milestone in
// submitted_for_release, a captured payment, a held escrow with a provider
// reference, and a funded milestone payment.
func seedReleasableQuest(t *testing.T, clientID uuid.UUID) (*models.Quest, *models.QuestMilestone, *models.EscrowTransaction) {
	t.Helper()

	quest, milestone := seedFundingQuestWithMilestone(t, clientID)
	freelancer := uuid.New()
	if err := postgres.DB.Model(&models.Quest{}).
		Where("id = ?", quest.ID).
		Update("assigned_freelancer_id", freelancer).Error; err != nil {
		t.Fatalf("assign freelancer: %v", err)
	}
	quest.AssignedFreelancerID = &freelancer

	if err := postgres.DB.Model(&models.QuestMilestone{}).
		Where("id = ?", milestone.ID).
		Update("status", models.MilestoneStatusSubmittedForRelease).Error; err != nil {
		t.Fatalf("submit milestone for release: %v", err)
	}
	milestone.Status = models.MilestoneStatusSubmittedForRelease

	payment, mp := seedFundedPayment(t, quest, milestone, "fund-"+uuid.NewString())
	providerPaymentID := "pay_" + uuid.NewString()
	payment.ProviderPaymentID = &providerPaymentID
	if err := postgres.DB.Save(payment).Error; err != nil {
		t.Fatalf("set provider payment id: %v", err)
	}

	var escrow models.EscrowTransaction
	if err := postgres.DB.Where("quest_milestone_id = ?", milestone.ID).First(&escrow).Error; err != nil {
		t.Fatalf("load escrow: %v", err)
	}
	providerEscrowID := "esc_" + uuid.NewString()
	escrow.ProviderEscrowID = &providerEscrowID
	if err := postgres.DB.Save(&escrow).Error; err != nil {
		t.Fatalf("set provider escrow id: %v", err)
	}

	_ = mp
	return quest, milestone, &escrow
}

func TestReleaseMilestone_ForeignKeyDoesNotReplay(t *testing.T) {
	setupReleaseIdemTestDB(t)

	// User A already released their milestone with a known key.
	userA := uuid.New()
	questA, msA, _ := seedReleasableQuest(t, userA)
	const sharedKey = "release-shared-key-1"
	if err := postgres.DB.Model(&models.EscrowTransaction{}).
		Where("quest_milestone_id = ?", msA.ID).
		Updates(map[string]interface{}{
			"status":                  models.EscrowStatusReleased,
			"release_idempotency_key": sharedKey,
		}).Error; err != nil {
		t.Fatalf("mark A released: %v", err)
	}
	_ = questA

	// User B (different quest, different milestone) presents A's key.
	userB := uuid.New()
	questB, msB, _ := seedReleasableQuest(t, userB)

	svc := NewMilestoneReleaseService(&config.Config{}, paymentprovider.NewMockPaymentProvider())

	resp, err := svc.ReleaseMilestone(userB.String(), questB.ID.String(), msB.ID.String(),
		paymentsdto.ReleaseMilestoneBody{IdempotencyKey: sharedKey})

	if err == nil && resp != nil && strings.Contains(resp.Message, "idempotent") {
		t.Fatalf("cross-quest idempotency key must not be treated as a replay of another milestone: %+v", resp)
	}

	// B's own escrow must never inherit A's release state.
	var escrowB models.EscrowTransaction
	if e := postgres.DB.Where("quest_milestone_id = ?", msB.ID).First(&escrowB).Error; e != nil {
		t.Fatalf("reload escrow B: %v", e)
	}
	if escrowB.Status == models.EscrowStatusReleased && escrowB.ReleaseIdempotencyKey != nil && *escrowB.ReleaseIdempotencyKey == sharedKey {
		t.Fatal("B's escrow must not be marked released with A's key")
	}
}

func TestReleaseMilestone_OwnerReplayReturnsIdempotentResponse(t *testing.T) {
	setupReleaseIdemTestDB(t)

	userA := uuid.New()
	questA, msA, _ := seedReleasableQuest(t, userA)
	const sharedKey = "release-owner-key-1"

	// Owner's milestone already has the release persisted on its own escrow
	// (e.g. the milestone status read was stale, but the release completed).
	if err := postgres.DB.Model(&models.EscrowTransaction{}).
		Where("quest_milestone_id = ?", msA.ID).
		Updates(map[string]interface{}{
			"status":                  models.EscrowStatusReleased,
			"release_idempotency_key": sharedKey,
		}).Error; err != nil {
		t.Fatalf("persist A release: %v", err)
	}

	svc := NewMilestoneReleaseService(&config.Config{}, paymentprovider.NewMockPaymentProvider())

	resp, err := svc.ReleaseMilestone(userA.String(), questA.ID.String(), msA.ID.String(),
		paymentsdto.ReleaseMilestoneBody{IdempotencyKey: sharedKey})
	if err != nil {
		t.Fatalf("owner replay must succeed as an idempotent response, got: %v", err)
	}
	if resp == nil || !strings.Contains(resp.Message, "idempotent") {
		t.Fatalf("owner replay must return the idempotent response, got: %+v", resp)
	}
}
