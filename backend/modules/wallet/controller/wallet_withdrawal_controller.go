package controller

import (
	"context"
	"errors"
	"techguild-backend/apperrors"
	paymentprovider "techguild-backend/integrations/paymentprovider"
	walletdto "techguild-backend/modules/wallet/dto"
	walletsvc "techguild-backend/modules/wallet/service"

	"techguild-backend/config"
	"techguild-backend/utils"

	"github.com/danielgtaylor/huma/v2"
)

type WalletWithdrawalController struct {
	svc *walletsvc.WalletWithdrawalService
}

func NewWalletWithdrawalController(cfg *config.Config, provider paymentprovider.PaymentProvider) *WalletWithdrawalController {
	return &WalletWithdrawalController{
		svc: walletsvc.NewWalletWithdrawalService(cfg, provider),
	}
}

func (c *WalletWithdrawalController) RequestWithdrawalHandler(
	ctx context.Context,
	input *walletdto.RequestWithdrawalInput,
) (*walletdto.RequestWithdrawalOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}
	resp, err := c.svc.RequestWithdrawal(userID, input.Body)
	if err != nil {
		return nil, mapWithdrawalError(err)
	}
	return &walletdto.RequestWithdrawalOutput{Body: *resp}, nil
}

func (c *WalletWithdrawalController) ListWithdrawalsHandler(
	ctx context.Context,
	input *walletdto.ListWithdrawalsInput,
) (*walletdto.ListWithdrawalsOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}
	resp, err := c.svc.ListWithdrawals(userID, input.Limit, input.Offset)
	if err != nil {
		return nil, huma.Error500InternalServerError(err.Error())
	}
	return &walletdto.ListWithdrawalsOutput{Body: *resp}, nil
}

func (c *WalletWithdrawalController) GetWithdrawalHandler(
	ctx context.Context,
	input *walletdto.GetWithdrawalInput,
) (*walletdto.GetWithdrawalOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}
	resp, err := c.svc.GetWithdrawal(userID, input.PayoutID)
	if err != nil {
		return nil, mapWithdrawalError(err)
	}
	return &walletdto.GetWithdrawalOutput{Body: *resp}, nil
}

func mapWithdrawalError(err error) error {
	switch {
	case errors.Is(err, apperrors.ErrWDNotFound):
		return huma.Error404NotFound(err.Error())
	case errors.Is(err, apperrors.ErrWDWalletNotFound):
		return huma.Error404NotFound(err.Error())
	case errors.Is(err, apperrors.ErrWDInsufficient):
		return huma.Error400BadRequest(err.Error())
	case errors.Is(err, apperrors.ErrWDInvalidAmount):
		return huma.Error400BadRequest(err.Error())
	case errors.Is(err, apperrors.ErrWDPayoutMethodError):
		return huma.Error400BadRequest(err.Error())
	case errors.Is(err, apperrors.ErrWDProviderFailed):
		return huma.Error502BadGateway(err.Error())
	case errors.Is(err, apperrors.ErrWDReconciliationRequired):
		// PAY-001: the provider call ended with an unknown outcome. The withdrawal
		// is not failed — the debit is held until reconciliation resolves it.
		return huma.Error502BadGateway(err.Error())
	case errors.Is(err, apperrors.ErrWDDuplicate),
		errors.Is(err, apperrors.ErrIdempotencyKeyConflict):
		return huma.Error409Conflict(err.Error())
	default:
		return huma.Error500InternalServerError(err.Error())
	}
}
