package controller

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"techguild-backend/apperrors"
	authdto "techguild-backend/modules/auth/dto"
	authsvc "techguild-backend/modules/auth/service"

	"techguild-backend/config"
	"techguild-backend/database/postgres"
	"techguild-backend/models"
	"techguild-backend/utils"

	"github.com/danielgtaylor/huma/v2"
)

type AuthController struct {
	cfg *config.Config
}

func NewAuthController(cfg *config.Config) *AuthController {
	return &AuthController{cfg: cfg}
}

// ---------- Register ----------

func (c *AuthController) RegisterHandler(ctx context.Context, input *authdto.RegisterInput) (*authdto.RegisterOutput, error) {
	authService := authsvc.NewAuthService(postgres.RedisDB, c.cfg)

	ip, ok := utils.GetClientIPFromContext(ctx)
	if !ok {
		return nil, huma.Error500InternalServerError("client ip unavailable")
	}

	if err := authService.Register(input.Body, ip); err != nil {
		if errors.Is(err, apperrors.ErrTooManyFailedAttempts) {
			return nil, huma.Error429TooManyRequests(err.Error())
		}
		return nil, huma.Error400BadRequest(err.Error())
	}

	out := &authdto.RegisterOutput{}
	out.Body.Message = "Registration successful. Please check your email to verify your account."
	return out, nil
}

// ---------- Login ----------

func (c *AuthController) LoginHandler(ctx context.Context, input *authdto.LoginInput) (*authdto.LoginOutput, error) {
	authService := authsvc.NewAuthService(postgres.RedisDB, c.cfg)

	// ip := utils.GetClientIP(input.ForwardedFor)
	ip, ok := utils.GetClientIPFromContext(ctx)
	if !ok {
		return nil, huma.Error500InternalServerError("client ip unavailable")
	}

	device := input.UserAgent
	res, refreshToken, err := authService.Login(input.Body, device, ip, input.UserAgent)
	if err != nil {
		if errors.Is(err, apperrors.ErrRateLimited) ||
			errors.Is(err, apperrors.ErrTooManyFailedAttempts) {
			return nil, huma.Error429TooManyRequests(err.Error())
		}
		return nil, huma.Error401Unauthorized(err.Error())
	}

	// 2FA required no cookie, no final token yet
	if res.RequiresTwoFactor {
		return &authdto.LoginOutput{Body: *res}, nil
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

	return &authdto.LoginOutput{
		SetCookie: cookie.String(),
		Body:      *res,
	}, nil
}

// ---------- VerifyEmail ----------

func (c *AuthController) VerifyEmailHandler(ctx context.Context, input *authdto.VerifyEmailInput) (*authdto.VerifyEmailOutput, error) {
	authService := authsvc.NewAuthService(postgres.RedisDB, c.cfg)

	ip, ok := utils.GetClientIPFromContext(ctx)
	if !ok {
		return nil, huma.Error500InternalServerError("client ip unavailable")
	}

	res, refreshToken, err := authService.VerifyEmail(
		authdto.VerifyEmailRequest{Token: input.Token},
		input.UserAgent,
		ip,
		input.UserAgent,
	)
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	out := &authdto.VerifyEmailOutput{Body: *res}

	// ✅ Cookie set karo (agar refresh token mila)
	if refreshToken != "" {
		cookie := &http.Cookie{
			Name:     "refresh_token",
			Value:    refreshToken,
			Path:     "/",
			MaxAge:   int(utils.RefreshTokenTTL.Seconds()),
			Secure:   true,
			HttpOnly: true,
			SameSite: http.SameSiteNoneMode,
		}
		out.SetCookie = cookie.String()
	}

	return out, nil
}

// ---------- ResendVerificationEmail ----------

func (c *AuthController) ResendVerificationEmailHandler(ctx context.Context, input *authdto.ResendVerificationInput) (*authdto.ResendVerificationOutput, error) {
	authService := authsvc.NewAuthService(postgres.RedisDB, c.cfg)

	if err := authService.ResendVerificationEmail(input.Body); err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	// Generic message — don't reveal whether email exists / is verified.
	return &authdto.ResendVerificationOutput{
		Body: authdto.ResendVerificationResponse{
			Message: "If an account exists with this email and is not verified, a verification link has been sent.",
		},
	}, nil
}

// ---------- Logout ----------

func (c *AuthController) LogoutHandler(ctx context.Context, input *authdto.LogoutInput) (*authdto.LogoutOutput, error) {
	token := input.RefreshTokenCookie
	if token == "" {
		token = input.Body.RefreshToken
	}

	authService := authsvc.NewAuthService(postgres.RedisDB, c.cfg)

	if err := authService.Logout(token); err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	if len(input.Authorization) > 7 && strings.EqualFold(input.Authorization[:7], "Bearer ") {
		if accessToken := strings.TrimSpace(input.Authorization[7:]); accessToken != "" {
			_ = authService.BlacklistAccessToken(accessToken)
		}
	}

	clearCookie := &http.Cookie{
		Name:     "refresh_token",
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		Secure:   true,
		HttpOnly: true,
		SameSite: http.SameSiteNoneMode,
	}

	return &authdto.LogoutOutput{
		SetCookie: clearCookie.String(),
		Body:      authdto.LogoutResponse{Message: "Logout successful"},
	}, nil
}

// ---------- RefreshToken ----------

func (c *AuthController) RefreshTokenHandler(ctx context.Context, input *authdto.RefreshTokenInput) (*authdto.RefreshTokenOutput, error) {
	oldToken := input.RefreshTokenCookie
	if oldToken == "" {
		oldToken = input.Body.RefreshToken
	}

	if oldToken == "" {
		return nil, huma.Error401Unauthorized("refresh token missing")
	}

	authService := authsvc.NewAuthService(postgres.RedisDB, c.cfg)

	ip, ok := utils.GetClientIPFromContext(ctx)
	if !ok {
		return nil, huma.Error500InternalServerError("client ip unavailable")
	}

	res, newRefreshToken, err := authService.RefreshToken(oldToken, input.UserAgent, ip, input.UserAgent)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	cookie := &http.Cookie{
		Name:     "refresh_token",
		Value:    newRefreshToken,
		Path:     "/",
		MaxAge:   int(utils.RefreshTokenTTL.Seconds()),
		Secure:   true,
		HttpOnly: true,
		SameSite: http.SameSiteNoneMode,
	}

	return &authdto.RefreshTokenOutput{
		SetCookie: cookie.String(),
		Body:      *res,
	}, nil
}

// ---------- ResetPassword ----------

func (c *AuthController) ResetPasswordHandler(ctx context.Context, input *authdto.ResetPasswordInput) (*authdto.ResetPasswordOutput, error) {
	ip, ok := utils.GetClientIPFromContext(ctx)
	if !ok {
		return nil, huma.Error500InternalServerError("client ip unavailable")
	}

	authService := authsvc.NewAuthService(postgres.RedisDB, c.cfg)

	// Token URL query se, password body se
	if err := authService.ResetPassword(input.Token, input.Body, ip); err != nil {
		if errors.Is(err, apperrors.ErrRateLimited) {
			return nil, huma.Error429TooManyRequests(err.Error())
		}
		return nil, huma.Error400BadRequest(err.Error())
	}

	return &authdto.ResetPasswordOutput{
		Body: authdto.ResetPasswordResponse{Message: "Password reset successfully"},
	}, nil
}

// ---------- ForgotPassword ----------

func (c *AuthController) ForgotPasswordHandler(ctx context.Context, input *authdto.ForgotPasswordInput) (*authdto.ForgotPasswordOutput, error) {
	authService := authsvc.NewAuthService(postgres.RedisDB, c.cfg)

	if err := authService.ForgotPassword(input.Body); err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	return &authdto.ForgotPasswordOutput{
		Body: authdto.ForgotPasswordResponse{
			Message: "If an account exists with this email, a password reset link has been sent.",
		},
	}, nil
}

// ---------- ChangePassword (protected) ----------

func (c *AuthController) ChangePasswordHandler(ctx context.Context, input *authdto.ChangePasswordInput) (*authdto.ChangePasswordOutput, error) {
	userID, _ := ctx.Value(utils.UserIDKey).(string)
	sessionID, _ := ctx.Value(utils.SessionIDKey).(string)

	authService := authsvc.NewAuthService(postgres.RedisDB, c.cfg)

	if err := authService.ChangePassword(userID, sessionID, input.Body); err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	return &authdto.ChangePasswordOutput{
		Body: authdto.ChangePasswordResponse{Message: "Password changed successfully"},
	}, nil
}

// for oauth
func (c *AuthController) SetAccountTypeAuthenticatedHandler(ctx context.Context, input *authdto.SetAccountTypeAuthInput) (*authdto.SetAccountTypeAuthOutput, error) {
	userID, _ := ctx.Value(utils.UserIDKey).(string)

	authService := authsvc.NewAuthService(postgres.RedisDB, c.cfg)

	user, err := authService.SetAccountTypeAuthenticated(userID, models.AccountType(input.Body.AccountType))
	if err != nil {
		return nil, huma.Error400BadRequest(err.Error())
	}

	out := &authdto.SetAccountTypeAuthOutput{}
	out.Body.Message = "Account type set successfully"
	out.Body.UserID = user.ID.String()
	out.Body.Email = user.Email
	if user.AccountType != nil {
		out.Body.AccountType = string(*user.AccountType)
	}
	out.Body.Rank = user.Rank
	return out, nil
}
