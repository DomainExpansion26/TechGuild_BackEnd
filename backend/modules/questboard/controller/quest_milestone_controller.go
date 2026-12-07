package controller

import (
	"context"
	"errors"
	"techguild-backend/apperrors"
	questboarddto "techguild-backend/modules/questboard/dto"
	questboardsvc "techguild-backend/modules/questboard/service"

	"techguild-backend/config"
	"techguild-backend/utils"

	"github.com/danielgtaylor/huma/v2"
)

type QuestMilestoneController struct {
	svc questboardsvc.QuestMilestoneService
}

func NewQuestMilestoneController(cfg *config.Config) *QuestMilestoneController {
	return &QuestMilestoneController{
		svc: questboardsvc.NewQuestMilestoneService(cfg),
	}
}

// ============================================================
// 1. CREATE MILESTONE (freelancer)
// ============================================================

func (c *QuestMilestoneController) CreateMilestoneHandler(
	ctx context.Context,
	input *questboarddto.CreateMilestoneInput,
) (*questboarddto.CreateQuestMilestoneOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	resp, err := c.svc.CreateMilestone(userID, input.QuestID, input.Body)
	if err != nil {
		return nil, mapQuestMilestoneError(err)
	}

	return &questboarddto.CreateQuestMilestoneOutput{
		Status: 201,
		Body:   *resp,
	}, nil
}

// ============================================================
// 2. UPDATE MILESTONE (freelancer)
// ============================================================

func (c *QuestMilestoneController) UpdateMilestoneHandler(
	ctx context.Context,
	input *questboarddto.UpdateQuestMilestoneInput,
) (*questboarddto.UpdateQuestMilestoneOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	resp, err := c.svc.UpdateMilestone(userID, input.QuestID, input.MilestoneID, input.Body)
	if err != nil {
		return nil, mapQuestMilestoneError(err)
	}

	return &questboarddto.UpdateQuestMilestoneOutput{Body: *resp}, nil
}

// ============================================================
// 3. DELETE MILESTONE (freelancer)
// ============================================================

func (c *QuestMilestoneController) DeleteMilestoneHandler(
	ctx context.Context,
	input *questboarddto.DeleteQuestMilestoneInput,
) (*questboarddto.DeleteQuestMilestoneOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	if err := c.svc.DeleteMilestone(userID, input.QuestID, input.MilestoneID); err != nil {
		return nil, mapQuestMilestoneError(err)
	}

	return &questboarddto.DeleteQuestMilestoneOutput{
		Body: questboarddto.DeleteQuestMilestoneResponse{
			Message:     "Milestone deleted successfully",
			MilestoneID: input.MilestoneID,
		},
	}, nil
}

// ============================================================
// 4. SEND FOR REVIEW (freelancer)
// ============================================================

func (c *QuestMilestoneController) SendForReviewHandler(
	ctx context.Context,
	input *questboarddto.SendForReviewInput,
) (*questboarddto.SendForReviewOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	resp, err := c.svc.SendForReview(userID, input.QuestID, input.MilestoneID, input.Body)
	if err != nil {
		return nil, mapQuestMilestoneError(err)
	}

	return &questboarddto.SendForReviewOutput{Body: *resp}, nil
}

// ============================================================
// 5. RESUBMIT AFTER REVISION (freelancer)
// ============================================================

func (c *QuestMilestoneController) ResubmitHandler(
	ctx context.Context,
	input *questboarddto.SendForReviewInput,
) (*questboarddto.SendForReviewOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	resp, err := c.svc.ResubmitAfterRevision(userID, input.QuestID, input.MilestoneID, input.Body)
	if err != nil {
		return nil, mapQuestMilestoneError(err)
	}

	return &questboarddto.SendForReviewOutput{Body: *resp}, nil
}

// ============================================================
// 6. APPROVE MILESTONE (client)
// ============================================================

func (c *QuestMilestoneController) ApproveMilestoneHandler(
	ctx context.Context,
	input *questboarddto.ApproveMilestoneInput,
) (*questboarddto.ApproveMilestoneOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	resp, err := c.svc.ApproveMilestone(userID, input.QuestID, input.MilestoneID, input.Body)
	if err != nil {
		return nil, mapQuestMilestoneError(err)
	}

	return &questboarddto.ApproveMilestoneOutput{Body: *resp}, nil
}

// ============================================================
// 7. REQUEST REVISION (client)
// ============================================================

func (c *QuestMilestoneController) RequestRevisionHandler(
	ctx context.Context,
	input *questboarddto.RequestMilestoneRevisionInput,
) (*questboarddto.RequestMilestoneRevisionOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	resp, err := c.svc.RequestRevision(userID, input.QuestID, input.MilestoneID, input.Body)
	if err != nil {
		return nil, mapQuestMilestoneError(err)
	}

	return &questboarddto.RequestMilestoneRevisionOutput{Body: *resp}, nil
}

// ============================================================
// 7b. CANCEL MILESTONE APPROVAL (client, pre-funding)
// ============================================================

func (c *QuestMilestoneController) CancelMilestoneApprovalHandler(
	ctx context.Context,
	input *questboarddto.CancelMilestoneApprovalInput,
) (*questboarddto.CancelMilestoneApprovalOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	resp, err := c.svc.CancelApproval(userID, input.QuestID, input.MilestoneID, input.Body)
	if err != nil {
		return nil, mapQuestMilestoneError(err)
	}

	return &questboarddto.CancelMilestoneApprovalOutput{Body: *resp}, nil
}

// ============================================================
// 8. GET MILESTONE (shared)
// ============================================================

func (c *QuestMilestoneController) GetMilestoneHandler(
	ctx context.Context,
	input *questboarddto.GetQuestMilestoneInput,
) (*questboarddto.GetQuestMilestoneOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	resp, err := c.svc.GetMilestone(userID, input.QuestID, input.MilestoneID)
	if err != nil {
		return nil, mapQuestMilestoneError(err)
	}

	return &questboarddto.GetQuestMilestoneOutput{Body: *resp}, nil
}

// ============================================================
// 9. LIST MILESTONES (shared)
// ============================================================

func (c *QuestMilestoneController) ListMilestonesHandler(
	ctx context.Context,
	input *questboarddto.ListQuestMilestonesInput,
) (*questboarddto.ListQuestMilestonesOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	resp, err := c.svc.ListMilestones(userID, input.QuestID)
	if err != nil {
		return nil, mapQuestMilestoneError(err)
	}

	return &questboarddto.ListQuestMilestonesOutput{Body: *resp}, nil
}

// ============================================================
// 10. GET REVISIONS (shared)
// ============================================================

func (c *QuestMilestoneController) GetRevisionsHandler(
	ctx context.Context,
	input *questboarddto.GetMilestoneRevisionsInput,
) (*questboarddto.GetMilestoneRevisionsOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	resp, err := c.svc.GetRevisions(userID, input.QuestID, input.MilestoneID)
	if err != nil {
		return nil, mapQuestMilestoneError(err)
	}

	return &questboarddto.GetMilestoneRevisionsOutput{Body: *resp}, nil
}

// ============================================================
// Error mapper
// ============================================================

func mapQuestMilestoneError(err error) error {
	switch {
	case errors.Is(err, apperrors.ErrQMSQuestNotFound),
		errors.Is(err, apperrors.ErrQMSMilestoneNotFound),
		errors.Is(err, apperrors.ErrMilestoneNotFound):
		return huma.Error404NotFound(err.Error())

	case errors.Is(err, apperrors.ErrQMSUnauthorized),
		errors.Is(err, apperrors.ErrQMSNotAssignedFreelancer),
		errors.Is(err, apperrors.ErrQMSNotQuestClient):
		return huma.Error403Forbidden(err.Error())

	case errors.Is(err, apperrors.ErrQMSCancelApprovalConflict):
		return huma.Error409Conflict(err.Error())

	case errors.Is(err, apperrors.ErrQMSInvalidState),
		errors.Is(err, apperrors.ErrQMSInvalidAttachment),
		errors.Is(err, apperrors.ErrQMSCannotDelete),
		errors.Is(err, apperrors.ErrQMSCannotEdit),
		errors.Is(err, apperrors.ErrQMSQuestNotInProgress),
		errors.Is(err, apperrors.ErrQMSAmountRequired),
		errors.Is(err, apperrors.ErrQMSTitleRequired),
		errors.Is(err, apperrors.ErrQMSRevisionNoteRequired),
		errors.Is(err, apperrors.ErrQMSInvalidDateRange),
		errors.Is(err, apperrors.ErrQMSInvalidAssignee),
		errors.Is(err, apperrors.ErrQMSInvalidTaskStatus),
		errors.Is(err, apperrors.ErrTaskNotFound),
		errors.Is(err, apperrors.ErrMilestoneBudgetExceeded),
		errors.Is(err, apperrors.ErrInvalidUserID):
		return huma.Error400BadRequest(err.Error())

	default:
		return huma.Error500InternalServerError(err.Error())
	}
}

// ============================================================
// 11. SUBMIT ROADMAP (freelancer)
// ============================================================
func (c *QuestMilestoneController) SubmitRoadmapHandler(
	ctx context.Context,
	input *questboarddto.SubmitRoadmapInput,
) (*questboarddto.SubmitRoadmapOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	count, err := c.svc.SubmitRoadmap(userID, input.ID, input.Body)
	if err != nil {
		return nil, mapQuestMilestoneError(err)
	}

	return &questboarddto.SubmitRoadmapOutput{
		Body: questboarddto.RoadmapActionResponse{
			Message:                "Roadmap submitted for review successfully",
			UpdatedMilestonesCount: int(count),
		},
	}, nil
}

// ============================================================
// 12. APPROVE ROADMAP (client)
// ============================================================
func (c *QuestMilestoneController) ApproveRoadmapHandler(
	ctx context.Context,
	input *questboarddto.ApproveRoadmapInput,
) (*questboarddto.ApproveRoadmapOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	count, err := c.svc.ApproveRoadmap(userID, input.ID, input.Body)
	if err != nil {
		return nil, mapQuestMilestoneError(err)
	}

	return &questboarddto.ApproveRoadmapOutput{
		Body: questboarddto.RoadmapActionResponse{
			Message:                "Roadmap approved successfully",
			UpdatedMilestonesCount: int(count),
		},
	}, nil
}
