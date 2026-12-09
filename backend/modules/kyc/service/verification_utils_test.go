package service

import (
	"strings"
	"testing"
)

// SEC-001 regression: legacy verification / password-reset tokens use
// PASSWORD_RESET_SECRET, read lazily with no fallback. Empty must panic; a configured
// secret must round-trip.

const kycTestJWTSecret = "unit-test-jwt-secret-0123456789abcdef0123456789abcdef"

func TestResetPasswordToken_RoundTripWithJWTSecret(t *testing.T) {
	t.Setenv("PASSWORD_RESET_SECRET", kycTestJWTSecret)

	token, err := GenerateResetPasswordToken("user-1")
	if err != nil {
		t.Fatalf("GenerateResetPasswordToken failed: %v", err)
	}

	claims, err := ValidateResetPasswordToken(token)
	if err != nil {
		t.Fatalf("ValidateResetPasswordToken failed: %v", err)
	}
	if got := claims["user_id"]; got != "user-1" {
		t.Fatalf("user_id claim = %v, want user-1", got)
	}
}

func TestGetVerificationSecret_EmptyJWTSecretPanics(t *testing.T) {
	t.Setenv("PASSWORD_RESET_SECRET", "")

	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("getVerificationSecret() must panic when PASSWORD_RESET_SECRET is missing or empty (no fallback secret)")
		}
		if msg, ok := r.(string); !ok || !strings.Contains(msg, "PASSWORD_RESET_SECRET") {
			t.Fatalf("panic must name PASSWORD_RESET_SECRET, got: %v", r)
		}
	}()

	_, _ = GenerateResetPasswordToken("user-1")
}
