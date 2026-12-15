package config

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// SEC-001 regression: production startup must fail closed when required
// secrets are missing, empty, still hold a CHANGE_ME placeholder, or are too
// weak/incorrectly sized. Tests inject their own explicit values; no hardcoded
// fallback may exist in production code.

const (
	testTwoFAEncryptionKeyB64 = "QUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUE=" // 32 bytes of 'A'
	testJWTSecretMaterial     = "unit-test-jwt-secret-0123456789abcdef0123456789abcdef"
	testBankDetailsKey        = "0123456789abcdef0123456789abcdef" // exactly 32 bytes
)

func requiredProductionSecrets() []string {
	return []string{
		"JWT_ACCESS_SECRET",
		"JWT_REFRESH_SECRET",
		"PASSWORD_RESET_SECRET",
		"TWO_FACTOR_ENCRYPTION_KEY",
		"TWO_FACTOR_TEMP_TOKEN_SECRET",
		"HASH_SALT",
		"BANK_DETAILS_ENCRYPTION_KEY",
	}
}

func setProductionSecretsAbsent(t *testing.T) {
	t.Helper()
	t.Setenv("KYC_IP_HASH_PEPPER", "test-pepper") // satisfy the separate pepper check
	for _, key := range requiredProductionSecrets() {
		t.Setenv(key, "")
	}
}

func setValidProductionSecrets(t *testing.T) {
	t.Helper()
	t.Setenv("KYC_IP_HASH_PEPPER", "test-pepper")
	t.Setenv("JWT_ACCESS_SECRET", testJWTSecretMaterial)
	t.Setenv("JWT_REFRESH_SECRET", testJWTSecretMaterial)
	t.Setenv("PASSWORD_RESET_SECRET", testJWTSecretMaterial)
	t.Setenv("TWO_FACTOR_ENCRYPTION_KEY", testTwoFAEncryptionKeyB64)
	t.Setenv("TWO_FACTOR_TEMP_TOKEN_SECRET", "test-temp-token-secret")
	t.Setenv("HASH_SALT", "test-hash-salt")
	t.Setenv("BANK_DETAILS_ENCRYPTION_KEY", testBankDetailsKey)
}

func TestLoadConfig_ProductionMissingSecretsFailsClosed(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	t.Setenv("GIN_MODE", "")
	setProductionSecretsAbsent(t)

	_, err := LoadConfig()
	if err == nil {
		t.Fatal("LoadConfig must fail in production when required secrets are missing or empty")
	}
	for _, name := range requiredProductionSecrets() {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("startup error %q must name %s", err.Error(), name)
		}
	}
}

func TestLoadConfig_GinModeReleaseMissingSecretsFailsClosed(t *testing.T) {
	t.Setenv("APP_ENV", "")
	t.Setenv("GIN_MODE", "release")
	setProductionSecretsAbsent(t)

	_, err := LoadConfig()
	if err == nil {
		t.Fatal("LoadConfig must fail when GIN_MODE=release and required secrets are missing or empty")
	}
}

func TestLoadConfig_ProductionPlaceholderSecretsFailClosed(t *testing.T) {
	for _, key := range requiredProductionSecrets() {
		t.Run(key, func(t *testing.T) {
			t.Setenv("APP_ENV", "production")
			t.Setenv("GIN_MODE", "")
			setValidProductionSecrets(t)
			t.Setenv(key, "CHANGE_ME_PLACEHOLDER")

			_, err := LoadConfig()
			if err == nil {
				t.Fatalf("LoadConfig must fail when %s still holds a CHANGE_ME placeholder", key)
			}
			if !strings.Contains(err.Error(), key) {
				t.Errorf("startup error %q must name %s", err.Error(), key)
			}
		})
	}
}

func TestLoadConfig_ProductionShortJWTSecretsFailClosed(t *testing.T) {
	for _, key := range []string{"JWT_ACCESS_SECRET", "JWT_REFRESH_SECRET", "PASSWORD_RESET_SECRET"} {
		t.Run(key, func(t *testing.T) {
			t.Setenv("APP_ENV", "production")
			t.Setenv("GIN_MODE", "")
			setValidProductionSecrets(t)
			t.Setenv(key, strings.Repeat("a", 31))

			_, err := LoadConfig()
			if err == nil {
				t.Fatalf("LoadConfig must fail when %s is shorter than 32 bytes", key)
			}
			if !strings.Contains(err.Error(), key) {
				t.Errorf("startup error %q must name %s", err.Error(), key)
			}
		})
	}
}

func TestLoadConfig_ProductionWrongLengthBankKeyFailsClosed(t *testing.T) {
	for _, size := range []int{31, 33} {
		t.Run(fmt.Sprintf("%d-bytes", size), func(t *testing.T) {
			t.Setenv("APP_ENV", "production")
			t.Setenv("GIN_MODE", "")
			setValidProductionSecrets(t)
			t.Setenv("BANK_DETAILS_ENCRYPTION_KEY", strings.Repeat("k", size))

			_, err := LoadConfig()
			if err == nil {
				t.Fatalf("LoadConfig must fail when BANK_DETAILS_ENCRYPTION_KEY is %d bytes", size)
			}
			if !strings.Contains(err.Error(), "BANK_DETAILS_ENCRYPTION_KEY") {
				t.Errorf("startup error %q must name BANK_DETAILS_ENCRYPTION_KEY", err.Error())
			}
		})
	}
}

func TestLoadConfig_ProductionMalformedEncryptionKeyFailsClosed(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	t.Setenv("GIN_MODE", "")
	setValidProductionSecrets(t)
	t.Setenv("TWO_FACTOR_ENCRYPTION_KEY", "not-valid-base64!!!")

	_, err := LoadConfig()
	if err == nil {
		t.Fatal("LoadConfig must fail in production when TWO_FACTOR_ENCRYPTION_KEY is not valid base64 for a 32-byte AES-256 key")
	}
	if !strings.Contains(err.Error(), "TWO_FACTOR_ENCRYPTION_KEY") {
		t.Errorf("startup error %q must name TWO_FACTOR_ENCRYPTION_KEY", err.Error())
	}
}

func TestLoadConfig_NonProductionMissingSecretsStillStarts(t *testing.T) {
	t.Setenv("APP_ENV", "development")
	t.Setenv("GIN_MODE", "")
	setProductionSecretsAbsent(t)

	if _, err := LoadConfig(); err != nil {
		t.Fatalf("non-production startup must not be blocked by secret validation, got: %v", err)
	}
}

func TestLoadConfig_ProductionValidSecretsStarts(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	t.Setenv("GIN_MODE", "")
	setValidProductionSecrets(t)

	if _, err := LoadConfig(); err != nil {
		t.Fatalf("production startup with all secrets set must succeed, got: %v", err)
	}
}

func TestFindEnvFile_FromMultipleWorkingDirs(t *testing.T) {
	backendDir, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("resolve backend dir: %v", err)
	}
	want := filepath.Join(backendDir, ".env")
	if !isRegularFile(want) {
		t.Skip("backend/.env not present in workspace")
	}

	dirs := []string{
		backendDir,
		filepath.Join(backendDir, "cmd", "server"),
		filepath.Dir(backendDir),
		filepath.Dir(filepath.Dir(backendDir)),
	}
	for _, dir := range dirs {
		t.Run(dir, func(t *testing.T) {
			t.Chdir(dir)
			got := FindEnvFile()
			if got != want {
				t.Fatalf("FindEnvFile() from %q = %q, want %q", dir, got, want)
			}
		})
	}
}
