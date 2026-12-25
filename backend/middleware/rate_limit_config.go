package middleware

import "net/http"

func RateLimitRoutes() []RateLimitRoute {
	return []RateLimitRoute{

		// AUTH MODULE
		{
			Method:     http.MethodPost,
			Path:       "/auth/login",
			Capacity:   5,
			RefillRate: 0.1,
		},
		{
			Method:     http.MethodPost,
			Path:       "/auth/register",
			Capacity:   3,
			RefillRate: 0.05,
		},
		{
			Method:     http.MethodPost,
			Path:       "/auth/forgot-password",
			Capacity:   3,
			RefillRate: 0.05,
		},
		{
			Method:     http.MethodPost,
			Path:       "/auth/reset-password",
			Capacity:   3,
			RefillRate: 0.05,
		},
		{
			Method:     http.MethodPost,
			Path:       "/auth/resend-verification",
			Capacity:   3,
			RefillRate: 0.05,
		},
		{
			Method:     http.MethodPost,
			Path:       "/auth/refresh-token",
			Capacity:   10,
			RefillRate: 0.2,
		},
		{
			Method:     http.MethodPost,
			Path:       "/auth/change-password",
			Capacity:   3,
			RefillRate: 0.05,
		},

		{
			Method:     http.MethodPost,
			Path:       "/auth/logout",
			Capacity:   10,
			RefillRate: 0.2,
		},
		{
			Method:     http.MethodGet,
			Path:       "/auth/verify-email",
			Capacity:   5,
			RefillRate: 0.1,
		},
		{
			Method:     http.MethodPost,
			Path:       "/auth/account-type",
			Capacity:   5,
			RefillRate: 0.1,
		},

		// OAUTH MODULE
		{
			Method:     http.MethodGet,
			Path:       "/oauth/google/login",
			Capacity:   10,
			RefillRate: 0.2,
		},
		{
			Method:     http.MethodGet,
			Path:       "/oauth/google/callback",
			Capacity:   10,
			RefillRate: 0.2,
		},
		{
			Method:     http.MethodGet,
			Path:       "/oauth/github/login",
			Capacity:   10,
			RefillRate: 0.2,
		},
		{
			Method:     http.MethodGet,
			Path:       "/oauth/github/callback",
			Capacity:   10,
			RefillRate: 0.2,
		},

		// TWO FACTOR AUTHENTICATION
		{
			Method:     http.MethodPost,
			Path:       "/auth/2fa/setup",
			Capacity:   5,
			RefillRate: 0.1,
		},
		{
			Method:     http.MethodPost,
			Path:       "/auth/2fa/verify-setup",
			Capacity:   5,
			RefillRate: 0.1,
		},
		{
			Method:     http.MethodPost,
			Path:       "/auth/2fa/verify-login",
			Capacity:   5,
			RefillRate: 0.1,
		},
		{
			Method:     http.MethodPost,
			Path:       "/auth/2fa/verify-recovery-code",
			Capacity:   5,
			RefillRate: 0.05,
		},
		{
			Method:     http.MethodPost,
			Path:       "/auth/2fa/disable",
			Capacity:   5,
			RefillRate: 0.1,
		},
		{
			Method:     http.MethodPost,
			Path:       "/auth/2fa/recovery-codes/regenerate",
			Capacity:   3,
			RefillRate: 0.05,
		},

		// PAYMENT MODULE
		// Payment routes yahan add karenge.

		// KYC MODULE
		// KYC routes yahan add karenge.

		// PROFILE MODULE
		// Sensitive profile routes yahan add karenge.
	}
}
