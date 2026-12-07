package routes

import (
	"techguild-backend/middleware"
	authctl "techguild-backend/modules/auth/controller"
	authdto "techguild-backend/modules/auth/dto"

	"github.com/danielgtaylor/huma/v2"
)

// ---------- Huma routes (naye, migrated handlers) ----------

func RegisterAuthRoutes(api huma.API, c *authctl.AuthController) {

	// Public routes
	huma.Register(api, huma.Operation{
		OperationID: "register",
		Method:      "POST",
		Path:        "/auth/register",
		Tags:        []string{"Common / Authentication"},
		Summary:     "[Common] Register a new user",
		Security:    []map[string][]string{},
		RequestBody: &huma.RequestBody{
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: authdto.RegisterRequest{
						FirstName: "Aarav",
						LastName:  "Sharma",
						Email:     "aaravsharma@gmail.com",
						Password:  "Aarav@2026",
					},
				},
			},
		},
	}, c.RegisterHandler)

	huma.Register(api, huma.Operation{
		OperationID: "login",
		Method:      "POST",
		Path:        "/auth/login",
		Tags:        []string{"Common / Authentication"},
		Summary:     "[Common] User Login",
		Security:    []map[string][]string{},
		RequestBody: &huma.RequestBody{
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: authdto.LoginRequest{
						Email:    "aaravsharma@gmail.com",
						Password: "Aarav@2026",
					},
				},
			},
		},
	}, c.LoginHandler)

	huma.Register(api, huma.Operation{
		OperationID: "logout",
		Method:      "POST",
		Path:        "/auth/logout",
		Tags:        []string{"Common / Authentication"},
		Summary:     "[Common] Logout user",
		Security:    []map[string][]string{},
		RequestBody: &huma.RequestBody{
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: authdto.LogoutRequest{
						RefreshToken: "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U",
					},
				},
			},
		},
	}, c.LogoutHandler)

	huma.Register(api, huma.Operation{
		OperationID: "refresh-token",
		Method:      "POST",
		Path:        "/auth/refresh-token",
		Tags:        []string{"Common / Authentication"},
		Summary:     "[Common] Refresh access token",
		Security:    []map[string][]string{},
		RequestBody: &huma.RequestBody{
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: authdto.RefreshRequest{
						RefreshToken: "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U",
					},
				},
			},
		},
	}, c.RefreshTokenHandler)

	huma.Register(api, huma.Operation{
		OperationID: "verify-email",
		Method:      "GET",
		Path:        "/auth/verify-email",
		Tags:        []string{"Common / Authentication"},
		Summary:     "[Common] Verify email",
		Security:    []map[string][]string{},
	}, c.VerifyEmailHandler)

	huma.Register(api, huma.Operation{
		OperationID: "resend-verification",
		Method:      "POST",
		Path:        "/auth/resend-verification",
		Tags:        []string{"Common / Authentication"},
		Summary:     "[Common] Resend verification email",
		Security:    []map[string][]string{},
		RequestBody: &huma.RequestBody{
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: authdto.ResendVerificationRequest{
						Email: "aaravsharma@gmail.com",
					},
				},
			},
		},
	}, c.ResendVerificationEmailHandler)

	huma.Register(api, huma.Operation{
		OperationID: "forgot-password",
		Method:      "POST",
		Path:        "/auth/forgot-password",
		Tags:        []string{"Common / Authentication"},
		Summary:     "[Common] Forgot password",
		Security:    []map[string][]string{},
		RequestBody: &huma.RequestBody{
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: authdto.ForgotPasswordRequest{
						Email: "aaravsharma@gmail.com",
					},
				},
			},
		},
	}, c.ForgotPasswordHandler)

	huma.Register(api, huma.Operation{
		OperationID: "reset-password",
		Method:      "POST",
		Path:        "/auth/reset-password",
		Tags:        []string{"Common / Authentication"},
		Summary:     "[Common] Reset password",
		Description: "Completes a password reset. A valid reset token is ALSO required as the ?token=<reset token> query parameter (in addition to this JSON body).",
		Security:    []map[string][]string{},
		RequestBody: &huma.RequestBody{
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: authdto.ResetPasswordRequest{
						NewPassword: "Mumbai@2026x",
					},
				},
			},
		},
	}, c.ResetPasswordHandler)

	// Protected routes
	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "change-password",
		Method:      "POST",
		Path:        "/auth/change-password",
		Tags:        []string{"Common / Authentication"},
		Summary:     "[Common] Change password",
		Middlewares: huma.Middlewares{middleware.AuthMiddlewareHuma(api)},
		RequestBody: &huma.RequestBody{
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: authdto.ChangePasswordRequest{
						OldPassword:     "Aarav@2026",
						NewPassword:     "Pune@2026x",
						ConfirmPassword: "Pune@2026x",
					},
				},
			},
		},
	}, c.ChangePasswordHandler)

	// ---------- for oauth ----------
	huma.Register(api, huma.Operation{
		Security:    []map[string][]string{{"BearerAuth": {}}},
		OperationID: "set-account-type-authenticated",
		Method:      "POST",
		Path:        "/auth/account-type",
		Tags:        []string{"Common / Authentication"},
		Summary:     "[Common] Set account type for an already-logged-in user (e.g. OAuth signup)",
		Middlewares: huma.Middlewares{middleware.AuthMiddlewareHuma(api)},
		RequestBody: &huma.RequestBody{
			Content: map[string]*huma.MediaType{
				"application/json": {
					Example: authdto.SetAccountTypeAuthRequest{AccountType: "individual"},
				},
			},
		},
	}, c.SetAccountTypeAuthenticatedHandler)
}
