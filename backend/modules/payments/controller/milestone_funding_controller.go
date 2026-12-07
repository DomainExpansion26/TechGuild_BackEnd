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

type MilestoneFundingController struct {
	svc *paymentssvc.MilestoneFundingService
}

func NewMilestoneFundingController(cfg *config.Config, provider paymentprovider.PaymentProvider) *MilestoneFundingController {
	return &MilestoneFundingController{
		svc: paymentssvc.NewMilestoneFundingService(cfg, provider),
	}
}

func (c *MilestoneFundingController) FundMilestoneHandler(
	ctx context.Context,
	input *paymentsdto.FundMilestoneInput,
) (*paymentsdto.FundMilestoneOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	resp, err := c.svc.FundMilestone(userID, input.QuestID, input.MilestoneID, input.Body)
	if err != nil {
		return nil, mapFundingError(err)
	}

	populateMinorTwins(resp)
	return &paymentsdto.FundMilestoneOutput{Body: *resp}, nil
}

func (c *MilestoneFundingController) ConfirmFundingHandler(
	ctx context.Context,
	input *paymentsdto.ConfirmFundingInput,
) (*paymentsdto.ConfirmFundingOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	resp, err := c.svc.ConfirmFunding(userID, input.QuestID, input.MilestoneID, input.Body)
	if err != nil {
		return nil, mapFundingError(err)
	}

	populateMinorTwins(resp)
	return &paymentsdto.ConfirmFundingOutput{Body: *resp}, nil
}

func (c *MilestoneFundingController) GetMilestonePaymentHandler(
	ctx context.Context,
	input *paymentsdto.GetMilestonePaymentInput,
) (*paymentsdto.GetMilestonePaymentOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	resp, err := c.svc.GetMilestonePayment(userID, input.QuestID, input.MilestoneID)
	if err != nil {
		return nil, mapFundingError(err)
	}

	return &paymentsdto.GetMilestonePaymentOutput{Body: *resp}, nil
}

// populateMinorTwins fills the minor-unit twins of the rupee amounts on
// FundMilestoneResponse. The funding service populates the rupee fields for
// every variant (mock and Razorpay), so the paise values are derived here with
// the same conversion the service uses in the opposite direction. The three
// minor fields that the service already sets (milestone amount, client fee,
// client charged) are left untouched.
func populateMinorTwins(resp *paymentsdto.FundMilestoneResponse) {
	resp.FreelancerFeeMinor = utils.RupeesToPaise(resp.FreelancerFee)
	resp.FreelancerNetMinor = utils.RupeesToPaise(resp.FreelancerNet)
	resp.PlatformTotalMinor = utils.RupeesToPaise(resp.PlatformTotal)
}

func mapFundingError(err error) error {
	switch {
	case errors.Is(err, apperrors.ErrFundQuestNotFound),
		errors.Is(err, apperrors.ErrFundMilestoneNotFound),
		errors.Is(err, apperrors.ErrFundPaymentNotFound):
		return huma.Error404NotFound(err.Error())

	case errors.Is(err, apperrors.ErrFundUnauthorized):
		return huma.Error403Forbidden(err.Error())

	case errors.Is(err, apperrors.ErrFundMilestoneNotAgreed),
		errors.Is(err, apperrors.ErrFundQuestNotInProgress),
		errors.Is(err, apperrors.ErrFundNoPaymentMethod),
		errors.Is(err, apperrors.ErrFundNotPending),
		errors.Is(err, apperrors.ErrFundPaymentMismatch),
		errors.Is(err, apperrors.ErrFundOrderMismatch):
		return huma.Error400BadRequest(err.Error())

	case errors.Is(err, apperrors.ErrFundInvalidSignature):
		return huma.Error401Unauthorized(err.Error())

	case errors.Is(err, apperrors.ErrFundAlreadyFunded),
		errors.Is(err, apperrors.ErrIdempotencyKeyConflict):
		return huma.Error409Conflict(err.Error())

	case errors.Is(err, apperrors.ErrFundProviderFailed),
		errors.Is(err, apperrors.ErrFundProviderVerifyFailed),
		errors.Is(err, apperrors.ErrProviderUnavailable):
		return huma.Error502BadGateway(err.Error())

	default:
		return huma.Error500InternalServerError(err.Error())
	}
}

func NewMilestoneFundingControllerFromService(svc *paymentssvc.MilestoneFundingService) *MilestoneFundingController {
	return &MilestoneFundingController{svc: svc}
}
