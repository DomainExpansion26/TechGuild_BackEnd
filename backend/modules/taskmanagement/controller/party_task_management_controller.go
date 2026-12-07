package controller

import (
	"context"
	taskmanagementdto "techguild-backend/modules/taskmanagement/dto"
	taskmanagementsvc "techguild-backend/modules/taskmanagement/service"

	"github.com/danielgtaylor/huma/v2"

	"techguild-backend/utils"
)

func partyTMDService() taskmanagementsvc.PartyTaskManagementService {
	return taskmanagementsvc.NewPartyTaskManagementService()
}

// GetPartyTMDDashboardHandler powers the freelancer/party dashboard hero banner.
func GetPartyTMDDashboardHandler(ctx context.Context, input *taskmanagementdto.PartyTMDDashboardInput) (*taskmanagementdto.PartyTMDDashboardOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}
	res, err := partyTMDService().GetDashboard(userID, input.QuestID)
	if err != nil {
		return nil, utils.MapPartyTMDError(err)
	}
	return &taskmanagementdto.PartyTMDDashboardOutput{Body: *res}, nil
}

// GetPartyTMDActiveQuestsHandler lists the caller's in-progress quests.
func GetPartyTMDActiveQuestsHandler(ctx context.Context, _ *taskmanagementdto.PartyTMDActiveQuestsInput) (*taskmanagementdto.PartyTMDActiveQuestsOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}
	res, err := partyTMDService().GetActiveQuests(userID)
	if err != nil {
		return nil, utils.MapPartyTMDError(err)
	}
	return &taskmanagementdto.PartyTMDActiveQuestsOutput{Body: *res}, nil
}

// GetPartyTMDMembersHandler powers the members/assignment panel.
func GetPartyTMDMembersHandler(ctx context.Context, input *taskmanagementdto.PartyTMDMembersInput) (*taskmanagementdto.PartyTMDMembersOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}
	res, err := partyTMDService().GetMembersOverview(userID, input.QuestID)
	if err != nil {
		return nil, utils.MapPartyTMDError(err)
	}
	return &taskmanagementdto.PartyTMDMembersOutput{Body: *res}, nil
}

// AssignMilestoneHandler assigns one or more party members to a milestone (lead only).
func AssignMilestoneHandler(ctx context.Context, input *taskmanagementdto.AssignMilestoneInput) (*taskmanagementdto.AssignMilestoneOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}
	res, err := partyTMDService().AssignMilestone(userID, input.MilestoneID, input.Body)
	if err != nil {
		return nil, utils.MapPartyTMDError(err)
	}
	return &taskmanagementdto.AssignMilestoneOutput{Body: *res}, nil
}

// ListMilestoneAssignmentsHandler returns the current assignees of a milestone.
func ListMilestoneAssignmentsHandler(ctx context.Context, input *taskmanagementdto.ListMilestoneAssignmentsInput) (*taskmanagementdto.ListMilestoneAssignmentsOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}
	res, err := partyTMDService().ListAssignments(userID, input.MilestoneID)
	if err != nil {
		return nil, utils.MapPartyTMDError(err)
	}
	return &taskmanagementdto.ListMilestoneAssignmentsOutput{Body: *res}, nil
}
