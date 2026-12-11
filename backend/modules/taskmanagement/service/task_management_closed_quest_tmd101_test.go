package service

import (
	"errors"
	"testing"

	"github.com/google/uuid"

	"techguild-backend/apperrors"
	"techguild-backend/database/postgres"
	"techguild-backend/models"
	taskmanagementdto "techguild-backend/modules/taskmanagement/dto"
)

// TMD-101: a completed/cancelled ("closed") quest is terminal — its tasks must
// not be created or edited by anyone. The guard lives in authorizeTaskWrite so
// both CreateMilestoneTask and UpdateTaskStatus inherit it.

// seedTMD101Fixture creates a quest with the given status plus one milestone
// (work-in-progress) and one task, owned by a client.
func seedTMD101Fixture(t *testing.T, status models.QuestStatus) (clientID, msID, taskID uuid.UUID) {
	t.Helper()

	clientID = uuid.New()
	quest := &models.Quest{
		ID:              uuid.New(),
		ClientID:        clientID,
		Title:           "TMD-101 quest",
		Description:     "fixture",
		Category:        "testing",
		BudgetMinor:     5000000,
		TimelineDays:    14,
		RequiredMinRank: string(models.RankF),
		Status:          status,
	}
	if err := postgres.DB.Create(quest).Error; err != nil {
		t.Fatalf("seed quest: %v", err)
	}

	milestone := &models.QuestMilestone{
		ID:          uuid.New(),
		QuestID:     quest.ID,
		CreatedByID: clientID,
		Title:       "TMD-101 milestone",
		AmountMinor: 1000000,
		DueDays:     7,
		OrderIndex:  1,
		Status:      models.MilestoneStatusWorkInProgress,
	}
	if err := postgres.DB.Create(milestone).Error; err != nil {
		t.Fatalf("seed milestone: %v", err)
	}

	task := &models.Task{
		MilestoneID: milestone.ID,
		QuestID:     quest.ID,
		Title:       "TMD-101 task",
		Status:      models.TaskStatusToDo,
	}
	if err := postgres.DB.Create(task).Error; err != nil {
		t.Fatalf("seed task: %v", err)
	}

	return clientID, milestone.ID, task.ID
}

func TestCreateMilestoneTask_RejectsClosedQuest(t *testing.T) {
	for _, status := range []models.QuestStatus{models.QuestStatusCompleted, models.QuestStatusCancelled} {
		t.Run(string(status), func(t *testing.T) {
			setupTaskAssigneeTestDB(t)
			clientID, msID, _ := seedTMD101Fixture(t, status)

			svc := NewTaskManagementService()
			_, err := svc.CreateMilestoneTask(clientID.String(), msID.String(), taskmanagementdto.CreateMilestoneTaskRequestBody{
				Title: "must not be created",
			})
			if !errors.Is(err, apperrors.ErrQuestAlreadyFinished) {
				t.Fatalf("creating a task on a %s quest must be rejected with ErrQuestAlreadyFinished, got: %v", status, err)
			}
		})
	}
}

func TestUpdateTaskStatus_RejectsClosedQuest(t *testing.T) {
	for _, status := range []models.QuestStatus{models.QuestStatusCompleted, models.QuestStatusCancelled} {
		t.Run(string(status), func(t *testing.T) {
			setupTaskAssigneeTestDB(t)
			clientID, _, taskID := seedTMD101Fixture(t, status)

			svc := NewTaskManagementService()
			_, err := svc.UpdateTaskStatus(clientID.String(), taskID.String(), string(models.TaskStatusCompleted))
			if !errors.Is(err, apperrors.ErrQuestAlreadyFinished) {
				t.Fatalf("updating a task on a %s quest must be rejected with ErrQuestAlreadyFinished, got: %v", status, err)
			}
		})
	}
}

func TestAuthorizeTaskWrite_RejectsClosedQuest(t *testing.T) {
	svc := &taskManagementService{} // guard runs before any repo access
	quest := &models.Quest{ID: uuid.New(), ClientID: uuid.New(), Status: models.QuestStatusCompleted}
	milestone := &models.QuestMilestone{ID: uuid.New()}

	if err := svc.authorizeTaskWrite(quest, milestone, quest.ClientID); !errors.Is(err, apperrors.ErrQuestAlreadyFinished) {
		t.Fatalf("authorizeTaskWrite on a closed quest must return ErrQuestAlreadyFinished, got: %v", err)
	}
}

func TestTaskWrites_StillAllowedOnActiveQuest(t *testing.T) {
	setupTaskAssigneeTestDB(t)
	clientID, msID, taskID := seedTMD101Fixture(t, models.QuestStatusInProgress)
	svc := NewTaskManagementService()

	created, err := svc.CreateMilestoneTask(clientID.String(), msID.String(), taskmanagementdto.CreateMilestoneTaskRequestBody{
		Title: "active quest task",
	})
	if err != nil {
		t.Fatalf("creating a task on an in_progress quest must succeed, got: %v", err)
	}
	if created == nil || created.ID == "" {
		t.Fatal("create on an active quest must return the new task")
	}

	updated, err := svc.UpdateTaskStatus(clientID.String(), taskID.String(), string(models.TaskStatusInProgress))
	if err != nil {
		t.Fatalf("updating a task on an in_progress quest must succeed, got: %v", err)
	}
	if updated == nil || updated.Status != string(models.TaskStatusInProgress) {
		t.Fatalf("update on an active quest must return the new status, got: %+v", updated)
	}
}
