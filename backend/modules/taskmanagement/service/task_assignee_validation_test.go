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
	"techguild-backend/database/postgres"
	"techguild-backend/models"
	taskmanagementdto "techguild-backend/modules/taskmanagement/dto"
)

// SEC-003 item 7: a task's assignee must be the quest's assigned freelancer or
// an active member of the quest's accepted party. Any other user ID — however
// well-formed as a UUID — must be rejected with ErrTMDInvalidAssignee.

func setupTaskAssigneeTestDB(t *testing.T) {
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
	); err != nil {
		t.Fatalf("auto-migrate test schema: %v", err)
	}

	previous := postgres.DB
	postgres.DB = db
	t.Cleanup(func() { postgres.DB = previous })
}

// persistedAssigneeID re-reads the created task row so assertions target the
// stored assignee, not the response DTO (which carries the assignee's name).
func persistedAssigneeID(t *testing.T, taskID string) uuid.UUID {
	t.Helper()

	id, err := uuid.Parse(taskID)
	if err != nil {
		t.Fatalf("parse created task id %q: %v", taskID, err)
	}
	var task models.Task
	if err := postgres.DB.Where("id = ?", id).First(&task).Error; err != nil {
		t.Fatalf("re-read created task: %v", err)
	}
	if task.AssigneeID == nil {
		return uuid.Nil
	}
	return *task.AssigneeID
}

type taskAssigneeFixture struct {
	clientID uuid.UUID
	questID  uuid.UUID
	msID     uuid.UUID
}

func seedTaskAssigneeFixture(t *testing.T, assignedFreelancer *uuid.UUID, acceptedParty *uuid.UUID) taskAssigneeFixture {
	t.Helper()

	clientID := uuid.New()
	quest := &models.Quest{
		ID:                   uuid.New(),
		ClientID:             clientID,
		Title:                "Assignee validation quest",
		Description:          "fixture",
		Category:             "testing",
		BudgetMinor:          5000000,
		TimelineDays:         14,
		RequiredMinRank:      string(models.RankF),
		Status:               models.QuestStatusInProgress,
		AssignedFreelancerID: assignedFreelancer,
		AcceptedPartyID:      acceptedParty,
	}
	if err := postgres.DB.Create(quest).Error; err != nil {
		t.Fatalf("seed quest: %v", err)
	}

	milestone := &models.QuestMilestone{
		ID:          uuid.New(),
		QuestID:     quest.ID,
		CreatedByID: clientID,
		Title:       "Assignee milestone",
		AmountMinor: 1000000,
		DueDays:     7,
		OrderIndex:  1,
		Status:      models.MilestoneStatusWorkInProgress,
	}
	if err := postgres.DB.Create(milestone).Error; err != nil {
		t.Fatalf("seed milestone: %v", err)
	}

	return taskAssigneeFixture{clientID: clientID, questID: quest.ID, msID: milestone.ID}
}

func seedPartyWithMember(t *testing.T, memberStatus models.PartyMemberStatus) (partyID, memberID uuid.UUID) {
	t.Helper()

	partyID, memberID = uuid.New(), uuid.New()
	leaderID := uuid.New()
	party := &models.Party{
		ID:       partyID,
		Name:     "Assignee Party",
		Slug:     "assignee-" + partyID.String()[:8],
		LeaderID: leaderID,
	}
	if err := postgres.DB.Create(party).Error; err != nil {
		t.Fatalf("seed party: %v", err)
	}
	now := time.Now()
	member := &models.PartyMember{
		PartyID:  partyID,
		UserID:   memberID,
		Role:     models.PartyRoleMember,
		Status:   memberStatus,
		JoinedAt: &now,
	}
	if err := postgres.DB.Create(member).Error; err != nil {
		t.Fatalf("seed party member: %v", err)
	}
	return partyID, memberID
}

func TestCreateMilestoneTask_RejectsArbitraryAssignee(t *testing.T) {
	setupTaskAssigneeTestDB(t)
	f := seedTaskAssigneeFixture(t, nil, nil)

	stranger := uuid.NewString()
	svc := NewTaskManagementService()

	_, err := svc.CreateMilestoneTask(f.clientID.String(), f.msID.String(), taskmanagementdto.CreateMilestoneTaskRequestBody{
		Title:      "Arbitrary assignee",
		AssigneeID: &stranger,
	})
	if !errors.Is(err, apperrors.ErrTMDInvalidAssignee) {
		t.Fatalf("an arbitrary user id must be rejected with ErrTMDInvalidAssignee, got: %v", err)
	}
}

func TestCreateMilestoneTask_AcceptsAssignedFreelancer(t *testing.T) {
	setupTaskAssigneeTestDB(t)

	freelancerID := uuid.New()
	f := seedTaskAssigneeFixture(t, &freelancerID, nil)

	stranger := freelancerID.String()
	svc := NewTaskManagementService()

	task, err := svc.CreateMilestoneTask(f.clientID.String(), f.msID.String(), taskmanagementdto.CreateMilestoneTaskRequestBody{
		Title:      "Assigned freelancer",
		AssigneeID: &stranger,
	})
	if err != nil {
		t.Fatalf("the quest's assigned freelancer must be an accepted assignee, got: %v", err)
	}
	if got := persistedAssigneeID(t, task.ID); got != freelancerID {
		t.Fatalf("task must carry the assigned freelancer, got %s", got)
	}
}

func TestCreateMilestoneTask_AcceptsActivePartyMember(t *testing.T) {
	setupTaskAssigneeTestDB(t)

	partyID, memberID := seedPartyWithMember(t, models.MemberActive)
	f := seedTaskAssigneeFixture(t, nil, &partyID)

	assignee := memberID.String()
	svc := NewTaskManagementService()

	task, err := svc.CreateMilestoneTask(f.clientID.String(), f.msID.String(), taskmanagementdto.CreateMilestoneTaskRequestBody{
		Title:      "Active party member",
		AssigneeID: &assignee,
	})
	if err != nil {
		t.Fatalf("an active party member must be an accepted assignee, got: %v", err)
	}
	if got := persistedAssigneeID(t, task.ID); got != memberID {
		t.Fatalf("task must carry the party member, got %s", got)
	}
}

func TestCreateMilestoneTask_RejectsNonMemberOfAcceptedParty(t *testing.T) {
	setupTaskAssigneeTestDB(t)

	partyID, _ := seedPartyWithMember(t, models.MemberActive)
	f := seedTaskAssigneeFixture(t, nil, &partyID)

	outsider := uuid.NewString()
	svc := NewTaskManagementService()

	_, err := svc.CreateMilestoneTask(f.clientID.String(), f.msID.String(), taskmanagementdto.CreateMilestoneTaskRequestBody{
		Title:      "Not in the party",
		AssigneeID: &outsider,
	})
	if !errors.Is(err, apperrors.ErrTMDInvalidAssignee) {
		t.Fatalf("a non-member of the accepted party must be rejected, got: %v", err)
	}
}

func TestCreateMilestoneTask_RejectsInactivePartyMember(t *testing.T) {
	setupTaskAssigneeTestDB(t)

	partyID, memberID := seedPartyWithMember(t, models.MemberRemoved)
	f := seedTaskAssigneeFixture(t, nil, &partyID)

	assignee := memberID.String()
	svc := NewTaskManagementService()

	_, err := svc.CreateMilestoneTask(f.clientID.String(), f.msID.String(), taskmanagementdto.CreateMilestoneTaskRequestBody{
		Title:      "Removed party member",
		AssigneeID: &assignee,
	})
	if !errors.Is(err, apperrors.ErrTMDInvalidAssignee) {
		t.Fatalf("a non-active party member must be rejected, got: %v", err)
	}
}

func TestCreateMilestoneTask_DefaultsToAssignedFreelancer(t *testing.T) {
	setupTaskAssigneeTestDB(t)

	freelancerID := uuid.New()
	f := seedTaskAssigneeFixture(t, &freelancerID, nil)

	svc := NewTaskManagementService()

	task, err := svc.CreateMilestoneTask(f.clientID.String(), f.msID.String(), taskmanagementdto.CreateMilestoneTaskRequestBody{
		Title: "No explicit assignee",
	})
	if err != nil {
		t.Fatalf("omitting assignee_id must still default to the assigned freelancer, got: %v", err)
	}
	if got := persistedAssigneeID(t, task.ID); got != freelancerID {
		t.Fatalf("task must default to the assigned freelancer, got %s", got)
	}
}
