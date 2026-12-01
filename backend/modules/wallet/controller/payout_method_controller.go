package controller

import (
	"context"
	"errors"
	"techguild-backend/apperrors"
	walletdto "techguild-backend/modules/wallet/dto"
	walletsvc "techguild-backend/modules/wallet/service"

	"techguild-backend/utils"

	"github.com/danielgtaylor/huma/v2"
	"gorm.io/gorm"
)

type PayoutMethodController struct {
	svc *walletsvc.PayoutMethodService
}

func NewPayoutMethodController(svc *walletsvc.PayoutMethodService) *PayoutMethodController {
	return &PayoutMethodController{svc: svc}
}

// ---------- AddPayoutMethod ----------

func (c *PayoutMethodController) AddPayoutMethodHandler(ctx context.Context, input *walletdto.AddPayoutMethodInput) (*walletdto.AddPayoutMethodOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	resp, err := c.svc.AddPayoutMethod(userID, input.Body)
	if err != nil {
		return nil, mapPayoutMethodError(err)
	}

	return &walletdto.AddPayoutMethodOutput{Body: *resp}, nil
}

// ---------- ListPayoutMethods ----------

func (c *PayoutMethodController) ListPayoutMethodsHandler(ctx context.Context, input *walletdto.ListPayoutMethodsInput) (*walletdto.ListPayoutMethodsOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	resp, err := c.svc.ListPayoutMethods(userID)
	if err != nil {
		return nil, mapPayoutMethodError(err)
	}

	return &walletdto.ListPayoutMethodsOutput{Body: *resp}, nil
}

// ---------- SetPrimaryPayoutMethod ----------

func (c *PayoutMethodController) SetPrimaryPayoutMethodHandler(ctx context.Context, input *walletdto.SetPrimaryPayoutMethodInput) (*walletdto.SetPrimaryPayoutMethodOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	resp, err := c.svc.SetPrimaryPayoutMethod(userID, input.ID)
	if err != nil {
		return nil, mapPayoutMethodError(err)
	}

	return &walletdto.SetPrimaryPayoutMethodOutput{Body: *resp}, nil
}

// ---------- DeletePayoutMethod ----------

func (c *PayoutMethodController) DeletePayoutMethodHandler(ctx context.Context, input *walletdto.DeletePayoutMethodInput) (*walletdto.DeletePayoutMethodOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	if err := c.svc.DeletePayoutMethod(userID, input.ID); err != nil {
		return nil, mapPayoutMethodError(err)
	}

	return &walletdto.DeletePayoutMethodOutput{
		Body: walletdto.DeletePayoutMethodResponse{
			Message: "payout method deleted successfully",
		},
	}, nil
}

// ---------- shared error mapper ----------

func mapPayoutMethodError(err error) error {
	switch {
	case errors.Is(err, apperrors.ErrPayoutMethodNotFound),
		errors.Is(err, gorm.ErrRecordNotFound):
		return huma.Error404NotFound("payout method not found")

	case errors.Is(err, apperrors.ErrPayoutMethodDuplicate):
		return huma.Error409Conflict(err.Error())

	case errors.Is(err, apperrors.ErrPayoutValidation):
		return huma.Error400BadRequest(err.Error())

	case errors.Is(err, apperrors.ErrPayoutNotVerified):
		return huma.Error400BadRequest(err.Error())

	case errors.Is(err, apperrors.ErrPaymentProviderUnsupported):
		return huma.Error400BadRequest(err.Error())

	case errors.Is(err, apperrors.ErrPaymentProviderFailed):
		return huma.Error502BadGateway(err.Error())

	default:
		return huma.Error500InternalServerError(err.Error())
	}
}
