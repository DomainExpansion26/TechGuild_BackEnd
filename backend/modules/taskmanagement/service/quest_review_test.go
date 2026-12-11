package service

import (
	"testing"

	"github.com/google/uuid"

	"techguild-backend/database/postgres"
	"techguild-backend/models"
	taskmanagementdto "techguild-backend/modules/taskmanagement/dto"
)

// QUEST-101: approve -> cancel -> re-approve must succeed. A quest keeps ONE
// review; the re-approve refreshes its content instead of hitting the unique
// index on quest_id (a plain INSERT aborted the whole approve transaction).
func TestApproveQuest_ReapproveAfterCancelUpsertsSingleReview(t *testing.T) {
	setupQuestSettlementTestDB(t)

	clientID, freelancerID := uuid.New(), uuid.New()
	quest := seedSettlementQuest(t, clientID, freelancerID)
	createMilestoneWithPayment(t, quest, clientID, 1,
		models.MilestoneStatusReleased, models.MilestonePaymentReleased, models.EscrowStatusReleased, 1_000_000, 1_000_000)
	seedSettlementWallet(t, freelancerID, 0, 1_000_000)

	svc := NewTaskManagementService()

	if _, err := svc.ApproveQuest(clientID.String(), quest.ID.String(),
		taskmanagementdto.ApproveQuestTMDRequestBody{Rating: 5, Feedback: "first review, great work"}); err != nil {
		t.Fatalf("first approve: %v", err)
	}

	if _, err := svc.CancelQuestApproval(clientID.String(), quest.ID.String(), "reopening to re-review the work"); err != nil {
		t.Fatalf("cancel approval: %v", err)
	}

	// Regression: a second INSERT would violate UNIQUE(quest_id) and roll the
	// whole approve transaction back.
	if _, err := svc.ApproveQuest(clientID.String(), quest.ID.String(),
		taskmanagementdto.ApproveQuestTMDRequestBody{Rating: 3, Feedback: "second review after reopen"}); err != nil {
		t.Fatalf("re-approve after cancel: %v", err)
	}

	var reviews []models.QuestReview
	if err := postgres.DB.Where("quest_id = ?", quest.ID).Find(&reviews).Error; err != nil {
		t.Fatalf("load reviews: %v", err)
	}
	if len(reviews) != 1 {
		t.Fatalf("review rows = %d, want exactly 1 (one review per quest)", len(reviews))
	}
	if reviews[0].Rating != 3 || reviews[0].Feedback != "second review after reopen" {
		t.Fatalf("review content = (rating %d, feedback %q), want (3, %q)",
			reviews[0].Rating, reviews[0].Feedback, "second review after reopen")
	}

	// The second approve's status flip must have committed too.
	var reloaded models.Quest
	if err := postgres.DB.Where("id = ?", quest.ID).First(&reloaded).Error; err != nil {
		t.Fatalf("reload quest: %v", err)
	}
	if reloaded.Status != models.QuestStatusCompleted {
		t.Fatalf("quest status = %s, want completed", reloaded.Status)
	}
}
