package service

import (
	"fmt"
	"testing"

	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"techguild-backend/database/postgres"
	"techguild-backend/models"
)

// TMD-101: the party dashboard KPI `active_quests` must be the caller's count of
// in-progress quests, not a hardcoded 1.

func setupPartyDashboardTMD101DB(t *testing.T) {
	t.Helper()

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", uuid.NewString())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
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
		&models.QuestActivity{},
		&models.MilestoneAssignment{},
		&models.MilestoneAttachment{},
	); err != nil {
		t.Fatalf("auto-migrate test schema: %v", err)
	}

	previous := postgres.DB
	postgres.DB = db
	t.Cleanup(func() { postgres.DB = previous })
}

func seedPartyTMD101Quest(t *testing.T, freelancerID uuid.UUID, status models.QuestStatus) uuid.UUID {
	t.Helper()

	quest := &models.Quest{
		ID:                   uuid.New(),
		ClientID:             uuid.New(),
		Title:                "KPI quest",
		Category:             "testing",
		BudgetMinor:          1000000,
		TimelineDays:         7,
		RequiredMinRank:      string(models.RankF),
		Status:               status,
		AssignedFreelancerID: &freelancerID,
	}
	if err := postgres.DB.Create(quest).Error; err != nil {
		t.Fatalf("seed quest: %v", err)
	}
	return quest.ID
}

func TestPartyDashboard_ActiveQuestsKPI(t *testing.T) {
	for _, wantActive := range []int{0, 1, 3} {
		t.Run(fmt.Sprintf("%d active", wantActive), func(t *testing.T) {
			setupPartyDashboardTMD101DB(t)
			freelancerID := uuid.New()

			// The dashboard is opened on one quest. For 0 active quests that
			// shown quest is completed; otherwise it is in_progress and counts.
			shownStatus := models.QuestStatusInProgress
			if wantActive == 0 {
				shownStatus = models.QuestStatusCompleted
			}
			shownID := seedPartyTMD101Quest(t, freelancerID, shownStatus)

			remaining := wantActive
			if shownStatus == models.QuestStatusInProgress {
				remaining--
			}
			for i := 0; i < remaining; i++ {
				seedPartyTMD101Quest(t, freelancerID, models.QuestStatusInProgress)
			}

			svc := NewPartyTaskManagementService()
			dash, err := svc.GetDashboard(freelancerID.String(), shownID.String())
			if err != nil {
				t.Fatalf("GetDashboard: %v", err)
			}
			if dash.KPIs.ActiveQuests != wantActive {
				t.Fatalf("active_quests = %d, want %d", dash.KPIs.ActiveQuests, wantActive)
			}
		})
	}
}
