package utils

import (
	"strings"
	"testing"
)

// SEC-001 regression: the 2FA encryption key and the temporary-token secret
// must be loaded lazily from the environment (after .env export at startup),
// must have no hardcoded/zero fallback, and tests must inject their own
// explicit test values via t.Setenv.

const testEncKeyB64 = "QUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUE=" // 32 bytes of 'A'

func TestTwoFAEncryptionKey_DecodesInjectedKey(t *testing.T) {
	t.Setenv("TWO_FACTOR_ENCRYPTION_KEY", testEncKeyB64)

	key := TwoFAEncryptionKey()
	if len(key) != 32 {
		t.Fatalf("TwoFAEncryptionKey() must decode to 32 bytes, got %d", len(key))
	}
	for _, b := range key {
		if b != 'A' {
			t.Fatalf("unexpected key content: %v", key)
		}
	}
}

func TestTwoFAEncryptionKey_MissingPanics(t *testing.T) {
	t.Setenv("TWO_FACTOR_ENCRYPTION_KEY", "")

	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("TwoFAEncryptionKey() must panic when the key is missing or empty (no zero-key fallback)")
		}
		msg, ok := r.(string)
		if !ok || !strings.Contains(msg, "TWO_FACTOR_ENCRYPTION_KEY") {
			t.Fatalf("panic must name TWO_FACTOR_ENCRYPTION_KEY, got: %v", r)
		}
	}()

	TwoFAEncryptionKey()
}

func TestTwoFAEncryptionKey_MalformedPanics(t *testing.T) {
	t.Setenv("TWO_FACTOR_ENCRYPTION_KEY", "!!!not-base64")

	defer func() {
		if r := recover(); r == nil {
			t.Fatal("TwoFAEncryptionKey() must panic on a malformed key")
		}
	}()

	TwoFAEncryptionKey()
}

func TestTemporary2FAToken_RoundTripWithInjectedSecret(t *testing.T) {
	t.Setenv("TWO_FACTOR_TEMP_TOKEN_SECRET", "unit-test-temp-token-secret")

	token, err := GenerateTemporary2FAToken("01940000-0000-7000-8000-000000000001")
	if err != nil {
		t.Fatalf("GenerateTemporary2FAToken: %v", err)
	}
	userID, jti, expiresAt, err := ValidateTemporary2FATokenWithJTI(token)
	if err != nil {
		t.Fatalf("ValidateTemporary2FATokenWithJTI: %v", err)
	}
	if userID.String() != "01940000-0000-7000-8000-000000000001" || jti == "" || expiresAt.IsZero() {
		t.Fatalf("unexpected claims: userID=%s jti=%q expiresAt=%v", userID, jti, expiresAt)
	}
}

func TestTemporary2FAToken_MissingSecretPanics(t *testing.T) {
	t.Setenv("TWO_FACTOR_TEMP_TOKEN_SECRET", "")

	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("token generation must panic when TWO_FACTOR_TEMP_TOKEN_SECRET is missing or empty (no empty-secret fallback)")
		}
		msg, ok := r.(string)
		if !ok || !strings.Contains(msg, "TWO_FACTOR_TEMP_TOKEN_SECRET") {
			t.Fatalf("panic must name TWO_FACTOR_TEMP_TOKEN_SECRET, got: %v", r)
		}
	}()

	_, _ = GenerateTemporary2FAToken("01940000-0000-7000-8000-000000000001")
}

func TestDecodeTwoFAEncryptionKey_RejectsWrongLength(t *testing.T) {
	if _, err := DecodeTwoFAEncryptionKey("QUJD"); err == nil {
		t.Fatal("DecodeTwoFAEncryptionKey must reject keys that do not decode to exactly 32 bytes")
	}
}
