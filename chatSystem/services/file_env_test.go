package services

import (
	"testing"

	"techguild-chat/config"
	"techguild-chat/utils"
)

func TestIsDevelopmentAppEnv_ReleaseOverridesEmptyAndDev(t *testing.T) {
	t.Setenv("GIN_MODE", "release")

	if isDevelopmentAppEnv("") {
		t.Fatal("expected empty APP_ENV with GIN_MODE=release not to be development")
	}
	if isDevelopmentAppEnv("development") {
		t.Fatal("expected APP_ENV=development with GIN_MODE=release not to be development")
	}

	scanner := newVirusScanner(&config.Config{AppEnv: ""})
	if _, ok := scanner.(*utils.UnavailableVirusScanner); !ok {
		t.Fatalf("expected UnavailableVirusScanner when APP_ENV empty and GIN_MODE=release, got %T", scanner)
	}
}

func TestIsDevelopmentAppEnv_EmptyAlwaysFailClosed(t *testing.T) {
	t.Setenv("GIN_MODE", "debug")

	if isDevelopmentAppEnv("") {
		t.Fatal("expected empty APP_ENV to fail closed in file service")
	}
	if !isDevelopmentAppEnv("development") {
		t.Fatal("expected APP_ENV=development in debug mode to be development")
	}
}
