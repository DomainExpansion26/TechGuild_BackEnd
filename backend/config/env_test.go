package config

import (
	"path/filepath"
	"strings"
	"testing"
)

// SEC-001 regression: production startup must fail closed when required
// secrets are missing or empty. Production is signalled by APP_ENV=production
// or GIN_MODE=release. Tests inject their own explicit test values; no
// hardcoded fallback may exist in production code.

const testTwoFAEncryptionKeyB64 = "QUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUFBQUE=" // 32 bytes of 'A'

func setProductionSecretsAbsent(t *testing.T) {
	t.Helper()
	t.Setenv("KYC_IP_HASH_PEPPER", "test-pepper") // satisfy the separate pepper check
	t.Setenv("TWO_FACTOR_ENCRYPTION_KEY", "")
	t.Setenv("TWO_FACTOR_TEMP_TOKEN_SECRET", "")
	t.Setenv("HASH_SALT", "")
}

func TestLoadConfig_ProductionMissingSecretsFailsClosed(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	t.Setenv("GIN_MODE", "")
	setProductionSecretsAbsent(t)

	_, err := LoadConfig()
	if err == nil {
		t.Fatal("LoadConfig must fail in production when TWO_FACTOR_ENCRYPTION_KEY, TWO_FACTOR_TEMP_TOKEN_SECRET or HASH_SALT are missing or empty")
	}
	for _, name := range []string{"TWO_FACTOR_ENCRYPTION_KEY", "TWO_FACTOR_TEMP_TOKEN_SECRET", "HASH_SALT"} {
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

func TestLoadConfig_ProductionMalformedEncryptionKeyFailsClosed(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	t.Setenv("GIN_MODE", "")
	t.Setenv("KYC_IP_HASH_PEPPER", "test-pepper")
	t.Setenv("TWO_FACTOR_ENCRYPTION_KEY", "not-valid-base64!!!")
	t.Setenv("TWO_FACTOR_TEMP_TOKEN_SECRET", "some-temp-secret")
	t.Setenv("HASH_SALT", "some-salt")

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
	t.Setenv("KYC_IP_HASH_PEPPER", "test-pepper")
	t.Setenv("TWO_FACTOR_ENCRYPTION_KEY", testTwoFAEncryptionKeyB64)
	t.Setenv("TWO_FACTOR_TEMP_TOKEN_SECRET", "test-temp-token-secret")
	t.Setenv("HASH_SALT", "test-hash-salt")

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
