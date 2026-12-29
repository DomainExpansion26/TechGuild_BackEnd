package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestValidateRequiredSecrets(t *testing.T) {
	complete := &Config{
		AppEnv:                       "production",
		JWTAccessSecret:              "jwt-secret",
		CentrifugoTokenHMACSecretKey: "hmac-secret",
		CentrifugoAPIKey:             "api-key",
		CentrifugoProxySecret:        "proxy-secret",
		ClamAVAddr:                   "clamav:3310",
		R2AccountID:                  "acct123",
		R2AccessKeyID:                "r2-key",
		R2AccessKeySecret:            "r2-secret",
		R2BucketName:                 "techguild-chat-files",
		R2PublicURL:                  "https://storage.example.com",
	}

	if err := validateRequiredSecrets(complete, ""); err != nil {
		t.Fatalf("complete production config should pass: %v", err)
	}
	completeS3 := *complete
	completeS3.R2AccountID = ""
	completeS3.R2Region = "ap-south-1"
	if err := validateRequiredSecrets(&completeS3, ""); err != nil {
		t.Fatalf("complete AWS S3 production config should pass: %v", err)
	}
	if err := validateRequiredSecrets(&Config{AppEnv: "development"}, ""); err != nil {
		t.Fatalf("development config should not require secrets: %v", err)
	}

	missingClamAV := *complete
	missingClamAV.ClamAVAddr = ""
	if err := validateRequiredSecrets(&missingClamAV, ""); err == nil {
		t.Fatal("expected production config without CLAMAV_ADDR to fail")
	}

	missingStorage := *complete
	missingStorage.R2AccountID = ""
	missingStorage.R2Region = "auto"
	missingStorage.R2Endpoint = ""
	if err := validateRequiredSecrets(&missingStorage, ""); err == nil {
		t.Fatal("expected production config without R2/S3 endpoint to fail")
	}

	missingBucket := *complete
	missingBucket.R2BucketName = ""
	if err := validateRequiredSecrets(&missingBucket, ""); err == nil {
		t.Fatal("expected production config without R2_BUCKET_NAME to fail")
	}

	missingPublicURL := *complete
	missingPublicURL.R2PublicURL = ""
	if err := validateRequiredSecrets(&missingPublicURL, ""); err == nil {
		t.Fatal("expected production config without R2_PUBLIC_URL to fail")
	}

	missing := &Config{AppEnv: "production"}
	if err := validateRequiredSecrets(missing, ""); err == nil {
		t.Fatal("expected production config without secrets to fail")
	}

	staging := &Config{
		AppEnv:          "staging",
		JWTAccessSecret: "jwt-secret",
	}
	if err := validateRequiredSecrets(staging, ""); err == nil {
		t.Fatal("expected non-development config with missing Centrifugo secrets to fail")
	}

	devRelease := &Config{AppEnv: "development"}
	if err := validateRequiredSecrets(devRelease, "release"); err == nil {
		t.Fatal("expected GIN_MODE=release to require secrets")
	}
}

func TestLoadConfig_EnvDiscovery(t *testing.T) {
	tmpDir := t.TempDir()
	envPath := filepath.Join(tmpDir, ".env")
	if err := os.WriteFile(envPath, []byte("APP_NAME=test-chat\nPORT=9090\n"), 0600); err != nil {
		t.Fatalf("write temp .env: %v", err)
	}
	subDir := filepath.Join(tmpDir, "nested")
	if err := os.Mkdir(subDir, 0755); err != nil {
		t.Fatalf("mkdir nested: %v", err)
	}
	t.Chdir(subDir)
	t.Setenv("APP_NAME", "")
	t.Setenv("PORT", "")
	t.Setenv("APP_ENV", "development")

	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}

	if cfg.EnvFilePath == "" {
		t.Fatal("expected temp .env file to be discovered and loaded, but EnvFilePath is empty")
	}
	if cfg.AppName != "test-chat" || cfg.Port != "9090" {
		t.Fatalf("unexpected loaded values: app=%q port=%q", cfg.AppName, cfg.Port)
	}
}
