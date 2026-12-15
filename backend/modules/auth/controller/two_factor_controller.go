// controllers/two_factor_controller.go
package controller

import (
	"context"
	"errors"
	"net/http"
	"techguild-backend/apperrors"
	authdto "techguild-backend/modules/auth/dto"
	authsvc "techguild-backend/modules/auth/service"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"

	"techguild-backend/utils"
)

// ---------- Setup ----------

func Setup2FAHandler(ctx context.Context, input *authdto.Setup2FAInput) (*authdto.Setup2FAOutput, error) {
	userIDStr, _ := ctx.Value(utils.UserIDKey).(string)
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return nil, huma.Error401Unauthorized("invalid user")
	}

	res, err := authsvc.NewTwoFactorService().Setup(userID)
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}
	return &authdto.Setup2FAOutput{Body: *res}, nil
}

// ---------- VerifySetup ----------

func VerifySetup2FAHandler(ctx context.Context, input *authdto.VerifySetup2FAInput) (*authdto.VerifySetup2FAOutput, error) {
	userIDStr, _ := ctx.Value(utils.UserIDKey).(string)
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return nil, huma.Error401Unauthorized("invalid user")
	}

	res, err := authsvc.NewTwoFactorService().VerifySetup(ctx, userID, input.Body.Code)
	if err != nil {
		if errors.Is(err, apperrors.ErrRateLimited) ||
			errors.Is(err, apperrors.ErrTooManyFailedAttempts) {
			return nil, huma.Error429TooManyRequests(err.Error())
		}
		return nil, huma.Error400BadRequest(err.Error())
	}
	return &authdto.VerifySetup2FAOutput{Body: *res}, nil
}

// ---------- VerifyLogin ----------

func VerifyLogin2FAHandler(ctx context.Context, input *authdto.VerifyLogin2FAInput) (*authdto.VerifyLogin2FAOutput, error) {
	ip, ok := utils.GetClientIPFromContext(ctx)
	if !ok {
		return nil, huma.Error500InternalServerError("client IP unavailable")
	}

	res, refreshToken, err := authsvc.NewTwoFactorService().VerifyLogin(ctx, input.Body.TemporaryToken, input.Body.Code, input.UserAgent, ip, input.UserAgent)
	if err != nil {
		if errors.Is(err, apperrors.ErrRateLimited) ||
			errors.Is(err, apperrors.ErrTooManyFailedAttempts) {
			return nil, huma.Error429TooManyRequests(err.Error())
		}
		if errors.Is(err, apperrors.ErrServiceUnavailable) {
			// SEC-002: Redis unavailable must fail closed as 503, never as a bypass.
			return nil, huma.Error503ServiceUnavailable(err.Error())
		}
		return nil, huma.Error401Unauthorized(err.Error())
	}

	cookie := &http.Cookie{
		Name:     "refresh_token",
		Value:    refreshToken,
		Path:     "/",
		MaxAge:   int(utils.RefreshTokenTTL.Seconds()),
		Secure:   true,
		HttpOnly: true,
		SameSite: http.SameSiteNoneMode,
	}

	return &authdto.VerifyLogin2FAOutput{
		SetCookie: cookie.String(),
		Body:      *res,
	}, nil
}

// ---------- VerifyRecoveryCode ----------

func VerifyRecoveryCodeHandler(ctx context.Context, input *authdto.VerifyRecoveryCodeInput) (*authdto.VerifyRecoveryCodeOutput, error) {
	ip, ok := utils.GetClientIPFromContext(ctx)
	if !ok {
		return nil, huma.Error500InternalServerError("client IP unavailable")
	}

	res, refreshToken, err := authsvc.NewTwoFactorService().VerifyRecoveryCode(
		ctx,
		input.Body.TemporaryToken,
		input.Body.Code,
		input.UserAgent,
		ip,
		input.UserAgent,
	)
	if err != nil {
		if errors.Is(err, apperrors.ErrRateLimited) ||
			errors.Is(err, apperrors.ErrTooManyFailedAttempts) {
			return nil, huma.Error429TooManyRequests(err.Error())
		}
		if errors.Is(err, apperrors.ErrServiceUnavailable) {
			// SEC-002: Redis unavailable must fail closed as 503, never as a bypass.
			return nil, huma.Error503ServiceUnavailable(err.Error())
		}
		return nil, huma.Error401Unauthorized(err.Error())
	}

	cookie := &http.Cookie{
		Name:     "refresh_token",
		Value:    refreshToken,
		Path:     "/",
		MaxAge:   int(utils.RefreshTokenTTL.Seconds()),
		Secure:   true,
		HttpOnly: true,
		SameSite: http.SameSiteNoneMode,
	}

	return &authdto.VerifyRecoveryCodeOutput{
		SetCookie: cookie.String(),
		Body:      *res,
	}, nil
}

// ---------- Disable ----------

func Disable2FAHandler(ctx context.Context, input *authdto.Disable2FAInput) (*authdto.Disable2FAOutput, error) {
	userIDStr, _ := ctx.Value(utils.UserIDKey).(string)
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return nil, huma.Error401Unauthorized("invalid user")
	}

	if err := authsvc.NewTwoFactorService().Disable(ctx, userID, input.Body.Password, input.Body.Code); err != nil {
		if errors.Is(err, apperrors.ErrRateLimited) ||
			errors.Is(err, apperrors.ErrTooManyFailedAttempts) {
			return nil, huma.Error429TooManyRequests(err.Error())
		}
		return nil, huma.Error400BadRequest(err.Error())
	}

	return &authdto.Disable2FAOutput{
		Body: authdto.Message2FAResponse{Message: "2FA disabled"},
	}, nil
}

// ---------- RegenerateRecoveryCodes ----------

func RegenerateRecoveryCodesHandler(ctx context.Context, input *authdto.RegenerateRecoveryCodesInput) (*authdto.RegenerateRecoveryCodesOutput, error) {
	userIDStr, _ := ctx.Value(utils.UserIDKey).(string)
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return nil, huma.Error401Unauthorized("invalid user")
	}

	codes, err := authsvc.NewTwoFactorService().RegenerateRecoveryCodes(ctx, userID, input.Body.Password, input.Body.Code)
	if err != nil {
		if errors.Is(err, apperrors.ErrRateLimited) ||
			errors.Is(err, apperrors.ErrTooManyFailedAttempts) {
			return nil, huma.Error429TooManyRequests(err.Error())
		}
		return nil, huma.Error400BadRequest(err.Error())
	}

	return &authdto.RegenerateRecoveryCodesOutput{
		Body: authdto.RegenerateRecoveryCodesResponse{
			Message:       "Recovery codes regenerated",
			RecoveryCodes: codes,
		},
	}, nil
}
