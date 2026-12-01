package controller

import (
	"context"
	"errors"
	"techguild-backend/apperrors"
	paymentprovider "techguild-backend/integrations/paymentprovider"
	paymentsdto "techguild-backend/modules/payments/dto"
	paymentssvc "techguild-backend/modules/payments/service"

	"techguild-backend/config"
	"techguild-backend/utils"

	"github.com/danielgtaylor/huma/v2"
)

type MilestoneReleaseController struct {
	svc *paymentssvc.MilestoneReleaseService
}

func NewMilestoneReleaseController(cfg *config.Config, provider paymentprovider.PaymentProvider) *MilestoneReleaseController {
	return &MilestoneReleaseController{
		svc: paymentssvc.NewMilestoneReleaseService(cfg, provider),
	}
}

// ============================================================
// Submit for Release (freelancer)
// ============================================================

func (c *MilestoneReleaseController) SubmitForReleaseHandler(
	ctx context.Context,
	input *paymentsdto.SubmitForReleaseInput,
) (*paymentsdto.SubmitForReleaseOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	resp, err := c.svc.SubmitForRelease(userID, input.QuestID, input.MilestoneID, input.Body)
	if err != nil {
		return nil, mapReleaseError(err)
	}
	return &paymentsdto.SubmitForReleaseOutput{Body: *resp}, nil
}

// ============================================================
// Release Milestone (client)
// ============================================================

func (c *MilestoneReleaseController) ReleaseMilestoneHandler(
	ctx context.Context,
	input *paymentsdto.ReleaseMilestoneInput,
) (*paymentsdto.ReleaseMilestoneOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	resp, err := c.svc.ReleaseMilestone(userID, input.QuestID, input.MilestoneID, input.Body)
	if err != nil {
		return nil, mapReleaseError(err)
	}
	return &paymentsdto.ReleaseMilestoneOutput{Body: *resp}, nil
}

// ============================================================
// Error mapper
// ============================================================

func mapReleaseError(err error) error {
	switch {
	case errors.Is(err, apperrors.ErrRelQuestNotFound),
		errors.Is(err, apperrors.ErrRelMilestoneNotFound),
		errors.Is(err, apperrors.ErrRelPaymentNotFound):
		return huma.Error404NotFound(err.Error())

	case errors.Is(err, apperrors.ErrRelUnauthorized),
		errors.Is(err, apperrors.ErrRelNotAssignedFreelancer),
		errors.Is(err, apperrors.ErrRelNotQuestClient):
		return huma.Error403Forbidden(err.Error())

	case errors.Is(err, apperrors.ErrRelInvalidState):
		return huma.Error400BadRequest(err.Error())

	case errors.Is(err, apperrors.ErrRelAlreadyReleased):
		return huma.Error409Conflict(err.Error())

	case errors.Is(err, apperrors.ErrRelProviderFailed),
		errors.Is(err, apperrors.ErrProviderUnavailable):
		return huma.Error502BadGateway(err.Error())

	default:
		return huma.Error500InternalServerError(err.Error())
	}
}
