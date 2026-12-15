package utils

import (
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// SEC-001 regression: JWT secrets are loaded lazily with no fallback. A missing
// or empty secret must panic, and tokens signed with the old hardcoded default
// must not validate.

const (
	testJWTSecretMaterial = "unit-test-jwt-secret-0123456789abcdef0123456789abcdef"
	legacyDefaultSecret   = "temporary-default-secret-for-test-environments"
)

func TestGetAccessSecret_MissingPanics(t *testing.T) {
	t.Setenv("JWT_ACCESS_SECRET", "")

	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("GetAccessSecret() must panic when JWT_ACCESS_SECRET is missing or empty (no fallback secret)")
		}
		if msg, ok := r.(string); !ok || !strings.Contains(msg, "JWT_ACCESS_SECRET") {
			t.Fatalf("panic must name JWT_ACCESS_SECRET, got: %v", r)
		}
	}()

	GetAccessSecret()
}

func TestGenerateRefreshToken_MissingSecretPanics(t *testing.T) {
	t.Setenv("JWT_REFRESH_SECRET", "")

	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("GenerateRefreshToken() must panic when JWT_REFRESH_SECRET is missing or empty")
		}
		if msg, ok := r.(string); !ok || !strings.Contains(msg, "JWT_REFRESH_SECRET") {
			t.Fatalf("panic must name JWT_REFRESH_SECRET, got: %v", r)
		}
	}()

	_, _ = GenerateRefreshToken("user-1")
}

func TestAccessTokenSignedWithConfiguredSecret(t *testing.T) {
	t.Setenv("JWT_ACCESS_SECRET", testJWTSecretMaterial)

	tokenStr, err := GenerateAccessToken("user-1", "session-1")
	if err != nil {
		t.Fatalf("GenerateAccessToken failed: %v", err)
	}

	parsed, err := jwt.Parse(tokenStr, func(*jwt.Token) (interface{}, error) {
		return GetAccessSecret(), nil
	})
	if err != nil || !parsed.Valid {
		t.Fatalf("token signed with JWT_ACCESS_SECRET must validate, got err=%v", err)
	}
}

func TestLegacyDefaultSecretIsRejected(t *testing.T) {
	t.Setenv("JWT_ACCESS_SECRET", testJWTSecretMaterial)
	t.Setenv("JWT_REFRESH_SECRET", testJWTSecretMaterial)

	claims := jwt.MapClaims{
		"user_id": "user-1",
		"type":    "refresh",
		"exp":     time.Now().Add(time.Hour).Unix(),
	}
	legacy, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(legacyDefaultSecret))
	if err != nil {
		t.Fatalf("failed to sign legacy token: %v", err)
	}

	if _, err := ValidateRefreshToken(legacy); err == nil {
		t.Fatal("token signed with the old hardcoded default secret must be rejected")
	}
}
