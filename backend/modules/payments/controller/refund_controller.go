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

type RefundController struct {
	svc *paymentssvc.RefundService
}

func NewRefundController(cfg *config.Config, provider paymentprovider.PaymentProvider) *RefundController {
	return &RefundController{
		svc: paymentssvc.NewRefundService(cfg, provider),
	}
}

func (c *RefundController) RequestRefundHandler(
	ctx context.Context,
	input *paymentsdto.RequestRefundInput,
) (*paymentsdto.RequestRefundOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	resp, err := c.svc.RequestRefund(userID, input.QuestID, input.MilestoneID, input.Body)
	if err != nil {
		return nil, mapRefundError(err)
	}
	return &paymentsdto.RequestRefundOutput{Body: *resp}, nil
}

func (c *RefundController) GetRefundHandler(
	ctx context.Context,
	input *paymentsdto.GetRefundInput,
) (*paymentsdto.GetRefundOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	resp, err := c.svc.GetRefund(userID, input.QuestID, input.MilestoneID)
	if err != nil {
		return nil, mapRefundError(err)
	}
	return &paymentsdto.GetRefundOutput{Body: *resp}, nil
}

func mapRefundError(err error) error {
	switch {
	case errors.Is(err, apperrors.ErrRefQuestNotFound),
		errors.Is(err, apperrors.ErrRefMilestoneNotFound),
		errors.Is(err, apperrors.ErrRefPaymentNotFound),
		errors.Is(err, apperrors.ErrRefEscrowNotFound),
		errors.Is(err, apperrors.ErrRefNotFound):
		return huma.Error404NotFound(err.Error())

	case errors.Is(err, apperrors.ErrRefUnauthorized):
		return huma.Error403Forbidden(err.Error())

	case errors.Is(err, apperrors.ErrRefInvalidState),
		errors.Is(err, apperrors.ErrRefReasonRequired),
		errors.Is(err, apperrors.ErrRefEscrowNotHeld):
		return huma.Error400BadRequest(err.Error())

	case errors.Is(err, apperrors.ErrRefAlreadyRefunded),
		errors.Is(err, apperrors.ErrRefStateRace),
		errors.Is(err, apperrors.ErrIdempotencyKeyConflict):
		return huma.Error409Conflict(err.Error())

	case errors.Is(err, apperrors.ErrRefProviderFailed),
		errors.Is(err, apperrors.ErrProviderUnavailable):
		return huma.Error502BadGateway(err.Error())

	default:
		return huma.Error500InternalServerError(err.Error())
	}
}
