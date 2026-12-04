package service

import (
	"fmt"
	"testing"

	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"techguild-backend/database/postgres"
	"techguild-backend/models"
	questboarddto "techguild-backend/modules/questboard/dto"
)

// SEC-003 item 6: the quest list must not leak non-public quests to callers who
// do not own them. A freelancer passing ?status=draft (or any other non-public
// status) must get nothing; only public statuses (open, published) are
// reachable. The owning client still sees their own drafts.

func setupQuestListVisibilityTestDB(t *testing.T) {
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
		&models.Quest{},
		&models.QuestSkill{},
		&models.QuestMilestone{},
		&models.Task{},
		&models.QuestApplication{},
		&models.SavedQuest{},
	); err != nil {
		t.Fatalf("auto-migrate test schema: %v", err)
	}

	previous := postgres.DB
	postgres.DB = db
	t.Cleanup(func() { postgres.DB = previous })
}

func seedVisibleQuest(t *testing.T, clientID uuid.UUID, title string, status models.QuestStatus) *models.Quest {
	t.Helper()

	quest := &models.Quest{
		ID:              uuid.New(),
		ClientID:        clientID,
		Title:           title,
		Description:     "visibility fixture",
		Category:        "testing",
		BudgetMinor:     5000000,
		TimelineDays:    14,
		RequiredMinRank: string(models.RankF),
		Status:          status,
	}
	if err := postgres.DB.Create(quest).Error; err != nil {
		t.Fatalf("seed quest: %v", err)
	}
	return quest
}

func seedQuestListUsers(t *testing.T) (clientID, freelancerID uuid.UUID) {
	t.Helper()

	clientType := models.AccountTypeClient
	freelancerType := models.AccountTypeIndividual

	// models.User regenerates its primary key in BeforeCreate, so the ids are
	// read back from the created rows rather than assumed.
	client := &models.User{
		FirstName:   "Quest",
		LastName:    "Client",
		Email:       fmt.Sprintf("%s@example.com", uuid.NewString()),
		AccountType: &clientType,
		Status:      models.StatusActive,
	}
	if err := postgres.DB.Create(client).Error; err != nil {
		t.Fatalf("seed client: %v", err)
	}
	freelancer := &models.User{
		FirstName:   "Free",
		LastName:    "Lancer",
		Email:       fmt.Sprintf("%s@example.com", uuid.NewString()),
		AccountType: &freelancerType,
		Rank:        models.RankF,
		Status:      models.StatusActive,
	}
	if err := postgres.DB.Create(freelancer).Error; err != nil {
		t.Fatalf("seed freelancer: %v", err)
	}
	return client.ID, freelancer.ID
}

func TestListQuests_FreelancerAskingForDraftSeesNoDrafts(t *testing.T) {
	setupQuestListVisibilityTestDB(t)
	clientID, freelancerID := seedQuestListUsers(t)

	clientX, clientY := uuid.New(), uuid.New()
	draft := seedVisibleQuest(t, clientX, "Someone else's draft", models.QuestStatusDraft)
	seedVisibleQuest(t, clientY, "Someone else's cancelled quest", models.QuestStatusCancelled)
	seedVisibleQuest(t, clientY, "Someone else's in-progress quest", models.QuestStatusInProgress)

	svc := NewQuestService()

	res, err := svc.ListQuests(freelancerID.String(), questboarddto.ListQuestsInput{
		Status: string(models.QuestStatusDraft),
		Limit:  20,
	})
	if err != nil {
		t.Fatalf("ListQuests must not fail on a non-public status filter, got: %v", err)
	}
	for _, item := range res.Quests {
		if item.ID == draft.ID.String() {
			t.Fatal("a freelancer asking for ?status=draft must never receive another user's draft quest")
		}
	}
	if len(res.Quests) != 0 {
		t.Fatalf("a freelancer asking for ?status=draft must receive no quests, got %d", len(res.Quests))
	}
	_ = clientID
}

func TestListQuests_FreelancerAskingForCancelledSeesOnlyPublicStatuses(t *testing.T) {
	setupQuestListVisibilityTestDB(t)
	_, freelancerID := seedQuestListUsers(t)

	clientY := uuid.New()
	seedVisibleQuest(t, clientY, "Cancelled quest", models.QuestStatusCancelled)
	open := seedVisibleQuest(t, clientY, "Open quest", models.QuestStatusOpen)

	svc := NewQuestService()

	res, err := svc.ListQuests(freelancerID.String(), questboarddto.ListQuestsInput{
		Status: string(models.QuestStatusCancelled),
		Limit:  20,
	})
	if err != nil {
		t.Fatalf("ListQuests must not fail on a non-public status filter, got: %v", err)
	}
	for _, item := range res.Quests {
		if item.ID == open.ID.String() {
			t.Fatal("a non-public status filter must not silently fall back to unfiltered marketplace results")
		}
	}
	if len(res.Quests) != 0 {
		t.Fatalf("a freelancer asking for ?status=cancelled must receive no quests, got %d", len(res.Quests))
	}
}

func TestListQuests_FreelancerPublicStatusStillWorks(t *testing.T) {
	setupQuestListVisibilityTestDB(t)
	_, freelancerID := seedQuestListUsers(t)

	clientY := uuid.New()
	seedVisibleQuest(t, clientY, "Hidden draft", models.QuestStatusDraft)
	open := seedVisibleQuest(t, clientY, "Public open quest", models.QuestStatusOpen)

	svc := NewQuestService()

	res, err := svc.ListQuests(freelancerID.String(), questboarddto.ListQuestsInput{
		Status: string(models.QuestStatusOpen),
		Limit:  20,
	})
	if err != nil {
		t.Fatalf("ListQuests with a public status must work, got: %v", err)
	}
	if len(res.Quests) != 1 || res.Quests[0].ID != open.ID.String() {
		t.Fatalf("freelancer asking for ?status=open must see exactly the open quest, got %+v", res.Quests)
	}
}

func TestListQuests_FreelancerDefaultSeesOnlyPublicQuests(t *testing.T) {
	setupQuestListVisibilityTestDB(t)
	_, freelancerID := seedQuestListUsers(t)

	clientY := uuid.New()
	seedVisibleQuest(t, clientY, "Hidden draft", models.QuestStatusDraft)
	seedVisibleQuest(t, clientY, "Hidden cancelled", models.QuestStatusCancelled)
	open := seedVisibleQuest(t, clientY, "Public open quest", models.QuestStatusOpen)
	published := seedVisibleQuest(t, clientY, "Public published quest", models.QuestStatusPublished)

	svc := NewQuestService()

	res, err := svc.ListQuests(freelancerID.String(), questboarddto.ListQuestsInput{Limit: 20})
	if err != nil {
		t.Fatalf("ListQuests default must work, got: %v", err)
	}
	if len(res.Quests) != 2 {
		t.Fatalf("default marketplace list must show exactly the 2 public quests, got %d", len(res.Quests))
	}
	seen := map[string]bool{}
	for _, item := range res.Quests {
		seen[item.ID] = true
	}
	if !seen[open.ID.String()] || !seen[published.ID.String()] {
		t.Fatalf("both public quests must be visible, got %+v", res.Quests)
	}
}

func TestListQuests_OwnerStillSeesOwnDraft(t *testing.T) {
	setupQuestListVisibilityTestDB(t)
	clientID, _ := seedQuestListUsers(t)

	ownDraft := seedVisibleQuest(t, clientID, "My own draft", models.QuestStatusDraft)
	seedVisibleQuest(t, uuid.New(), "Another client's draft", models.QuestStatusDraft)

	svc := NewQuestService()

	res, err := svc.ListQuests(clientID.String(), questboarddto.ListQuestsInput{
		Status: string(models.QuestStatusDraft),
		Limit:  20,
	})
	if err != nil {
		t.Fatalf("owner listing own drafts must work, got: %v", err)
	}
	if len(res.Quests) != 1 || res.Quests[0].ID != ownDraft.ID.String() {
		t.Fatalf("owner must see exactly their own draft, got %+v", res.Quests)
	}
}
