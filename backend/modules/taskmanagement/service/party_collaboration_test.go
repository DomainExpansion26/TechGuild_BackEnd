package service

import (
	"errors"
	"techguild-backend/apperrors"
	taskmanagementdto "techguild-backend/modules/taskmanagement/dto"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"techguild-backend/models"
)

func ptrUUID(id uuid.UUID) *uuid.UUID { return &id }

func TestRoleForQuest(t *testing.T) {
	clientID := uuid.New()
	leadID := uuid.New()
	memberID := uuid.New()
	outsiderID := uuid.New()
	pendingID := uuid.New()
	partyID := uuid.New()

	quest := &models.Quest{
		ClientID:             clientID,
		AssignedFreelancerID: ptrUUID(leadID),
		AcceptedPartyID:      ptrUUID(partyID),
	}

	lookup := func(_ uuid.UUID, userID uuid.UUID) (*models.PartyMember, error) {
		switch userID {
		case memberID:
			return &models.PartyMember{UserID: memberID, Status: models.MemberActive}, nil
		case leadID:
			return &models.PartyMember{UserID: leadID, Status: models.MemberActive, Role: models.PartyRoleLeader}, nil
		case pendingID:
			return &models.PartyMember{UserID: pendingID, Status: models.MemberPending}, nil
		default:
			return nil, gorm.ErrRecordNotFound
		}
	}

	tests := []struct {
		name    string
		quest   *models.Quest
		userID  uuid.UUID
		want    string
		wantErr error
	}{
		{"client is rejected", quest, clientID, "", apperrors.ErrPartyTMDForbidden},
		{"assigned freelancer is team lead", quest, leadID, taskmanagementdto.PartyTMDRoleTeamLead, nil},
		{"active party member", quest, memberID, taskmanagementdto.PartyTMDRoleTeamMember, nil},
		{"outsider", quest, outsiderID, "", apperrors.ErrPartyTMDForbidden},
		{
			"non-active member is rejected",
			&models.Quest{ClientID: clientID, AcceptedPartyID: ptrUUID(partyID)},
			pendingID, "", apperrors.ErrPartyTMDForbidden,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := roleForQuest(tc.quest, tc.userID, lookup)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if got != tc.want {
				t.Fatalf("role = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestBannerStage(t *testing.T) {
	milestoneID := uuid.New()

	tests := []struct {
		name        string
		milestones  []models.QuestMilestone
		assignments []models.MilestoneAssignment
		want        string
	}{
		{"no milestones", nil, nil, taskmanagementdto.PartyTMDStageInitial},
		{
			"draft milestone",
			[]models.QuestMilestone{{ID: milestoneID, Status: models.MilestoneStatusDraft}},
			nil,
			taskmanagementdto.PartyTMDStageMilestonesCreated,
		},
		{
			"awaiting client approval",
			[]models.QuestMilestone{{ID: milestoneID, Status: models.MilestoneStatusAwaitingClientReview}},
			nil,
			taskmanagementdto.PartyTMDStageAwaitingClient,
		},
		{
			"agreed and unassigned",
			[]models.QuestMilestone{{ID: milestoneID, Status: models.MilestoneStatusAgreed}},
			nil,
			taskmanagementdto.PartyTMDStageApprovedAssignTeam,
		},
		{
			"agreed and assigned",
			[]models.QuestMilestone{{ID: milestoneID, Status: models.MilestoneStatusAgreed}},
			[]models.MilestoneAssignment{{MilestoneID: milestoneID}},
			taskmanagementdto.PartyTMDStageInProgress,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := bannerStage(tc.milestones, tc.assignments); got != tc.want {
				t.Fatalf("stage = %q, want %q", got, tc.want)
			}
		})
	}
}
