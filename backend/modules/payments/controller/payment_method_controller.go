package controller

import (
	"context"
	"errors"
	"techguild-backend/apperrors"
	paymentsdto "techguild-backend/modules/payments/dto"
	paymentssvc "techguild-backend/modules/payments/service"

	"techguild-backend/utils"

	"github.com/danielgtaylor/huma/v2"
	"gorm.io/gorm"
)

type PaymentMethodController struct {
	svc *paymentssvc.PaymentMethodService
}

func NewPaymentMethodController(svc *paymentssvc.PaymentMethodService) *PaymentMethodController {
	return &PaymentMethodController{svc: svc}
}

// ---------- AddClientPaymentMethod ----------

func (c *PaymentMethodController) AddClientPaymentMethodHandler(ctx context.Context, input *paymentsdto.AddClientPaymentMethodInput) (*paymentsdto.AddClientPaymentMethodOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	resp, err := c.svc.AddClientPaymentMethod(userID, input.Body)
	if err != nil {
		return nil, mapPaymentMethodError(err)
	}

	return &paymentsdto.AddClientPaymentMethodOutput{Body: *resp}, nil
}

// ---------- ListClientPaymentMethods ----------

func (c *PaymentMethodController) ListClientPaymentMethodsHandler(ctx context.Context, input *paymentsdto.ListClientPaymentMethodsInput) (*paymentsdto.ListClientPaymentMethodsOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	resp, err := c.svc.ListClientPaymentMethods(userID)
	if err != nil {
		return nil, mapPaymentMethodError(err)
	}

	return &paymentsdto.ListClientPaymentMethodsOutput{Body: *resp}, nil
}

// ---------- SetPrimaryClientPaymentMethod ----------

func (c *PaymentMethodController) SetPrimaryClientPaymentMethodHandler(ctx context.Context, input *paymentsdto.SetPrimaryClientPaymentMethodInput) (*paymentsdto.SetPrimaryClientPaymentMethodOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	resp, err := c.svc.SetPrimaryClientPaymentMethod(userID, input.ID)
	if err != nil {
		return nil, mapPaymentMethodError(err)
	}

	return &paymentsdto.SetPrimaryClientPaymentMethodOutput{Body: *resp}, nil
}

// ---------- DeleteClientPaymentMethod ----------

func (c *PaymentMethodController) DeleteClientPaymentMethodHandler(ctx context.Context, input *paymentsdto.DeleteClientPaymentMethodInput) (*paymentsdto.DeleteClientPaymentMethodOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	if err := c.svc.DeleteClientPaymentMethod(userID, input.ID); err != nil {
		return nil, mapPaymentMethodError(err)
	}

	return &paymentsdto.DeleteClientPaymentMethodOutput{
		Body: paymentsdto.DeleteClientPaymentMethodResponse{
			Message: "payment method deleted successfully",
		},
	}, nil
}

// ---------- shared error mapper ----------

func mapPaymentMethodError(err error) error {
	switch {
	case errors.Is(err, apperrors.ErrPaymentMethodNotFound),
		errors.Is(err, gorm.ErrRecordNotFound):
		return huma.Error404NotFound("payment method not found")

	case errors.Is(err, apperrors.ErrPaymentMethodDuplicate):
		return huma.Error409Conflict(err.Error())

	case errors.Is(err, apperrors.ErrPaymentMethodForbidden):
		return huma.Error403Forbidden(err.Error())

	case errors.Is(err, apperrors.ErrPaymentProviderUnsupported):
		return huma.Error400BadRequest(err.Error())

	case errors.Is(err, apperrors.ErrPaymentProviderFailed):
		return huma.Error502BadGateway(err.Error())

	default:
		return huma.Error500InternalServerError(err.Error())
	}
}
