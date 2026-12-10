package service

import (
	"fmt"
	"testing"

	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"techguild-backend/database/postgres"
	"techguild-backend/models"
	authdto "techguild-backend/modules/auth/dto"
)

type oauthTestEnv struct {
	db  *gorm.DB
	svc *OAuthService
}

func newOAuthTestEnv(t *testing.T) *oauthTestEnv {
	t.Helper()

	t.Setenv("JWT_ACCESS_SECRET", "unit-test-jwt-secret-0123456789abcdef0123456789abcdef")
	t.Setenv("JWT_REFRESH_SECRET", "unit-test-jwt-secret-0123456789abcdef0123456789abcdef")

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", uuid.NewString())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatalf("open sqlite test database: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get underlying sql.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })

	if err := db.AutoMigrate(&models.User{}, &models.UserSession{}, &models.IndividualProfile{}); err != nil {
		t.Fatalf("auto-migrate test schema: %v", err)
	}

	prevDB := postgres.DB
	postgres.DB = db
	t.Cleanup(func() { postgres.DB = prevDB })

	return &oauthTestEnv{db: db, svc: NewOAuthService(nil)}
}

func (e *oauthTestEnv) profileCount(t *testing.T) int64 {
	t.Helper()
	var n int64
	if err := e.db.Model(&models.IndividualProfile{}).Count(&n).Error; err != nil {
		t.Fatalf("count individual profiles: %v", err)
	}
	return n
}

// AUTH-103: OAuth signup must not fabricate an IndividualProfile before the
// user picks an account type.
func TestGoogleLogin_NoProfileCreatedAtSignup(t *testing.T) {
	env := newOAuthTestEnv(t)

	resp, refresh, err := env.svc.GoogleLogin(authdto.GoogleLoginRequest{
		GoogleID: "google-subject-happy",
		Email:    fmt.Sprintf("%s@example.com", uuid.NewString()),
		FullName: "New User",
	}, "dev", "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("new-user google login must succeed: %v", err)
	}
	if resp == nil || resp.AccessToken == "" || refresh == "" {
		t.Fatal("happy path must issue access + refresh tokens")
	}
	if !resp.RequiresAccountType {
		t.Fatal("new OAuth user must be prompted for an account type")
	}
	if n := env.profileCount(t); n != 0 {
		t.Fatalf("individual profiles after OAuth signup = %d, want 0", n)
	}
}

func TestGitHubLogin_NoProfileCreatedAtSignup(t *testing.T) {
	env := newOAuthTestEnv(t)

	resp, refresh, err := env.svc.GitHubLogin(authdto.GitHubLoginRequest{
		GitHubID: "github-subject-happy",
		Email:    fmt.Sprintf("%s@example.com", uuid.NewString()),
		FullName: "New User",
		Avatar:   "https://example.com/a.png",
	}, "dev", "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("new-user github login must succeed: %v", err)
	}
	if resp == nil || resp.AccessToken == "" || refresh == "" {
		t.Fatal("happy path must issue access + refresh tokens")
	}
	if n := env.profileCount(t); n != 0 {
		t.Fatalf("individual profiles after OAuth signup = %d, want 0", n)
	}
}

// AUTH-103: an already-linked account must reject a different subject/provider
// and must never be rebound.
func TestGoogleLogin_RejectsMismatchedIdentity(t *testing.T) {
	env := newOAuthTestEnv(t)

	email := fmt.Sprintf("%s@example.com", uuid.NewString())
	existing := &models.User{
		Email:         email,
		FirstName:     "Existing",
		Status:        models.StatusActive,
		EmailVerified: true,
		OAuthProvider: stringPtr("google"),
		OAuthID:       stringPtr("google-subject-original"),
	}
	if err := env.db.Create(existing).Error; err != nil {
		t.Fatalf("seed existing oauth user: %v", err)
	}

	// Same provider, different subject.
	if _, _, err := env.svc.GoogleLogin(authdto.GoogleLoginRequest{
		GoogleID: "google-subject-different",
		Email:    email,
		FullName: "Existing",
	}, "dev", "127.0.0.1", "ua"); err == nil {
		t.Fatal("a different OAuth subject must be rejected")
	}

	// Different provider entirely (github identity presented as google).
	ghEmail := fmt.Sprintf("%s@example.com", uuid.NewString())
	ghUser := &models.User{
		Email:         ghEmail,
		FirstName:     "Github",
		Status:        models.StatusActive,
		EmailVerified: true,
		OAuthProvider: stringPtr("github"),
		OAuthID:       stringPtr("github-subject-1"),
	}
	if err := env.db.Create(ghUser).Error; err != nil {
		t.Fatalf("seed github oauth user: %v", err)
	}
	if _, _, err := env.svc.GoogleLogin(authdto.GoogleLoginRequest{
		GoogleID: "github-subject-1",
		Email:    ghEmail,
		FullName: "Github",
	}, "dev", "127.0.0.1", "ua"); err == nil {
		t.Fatal("a different OAuth provider must be rejected")
	}

	// Stored identity must be untouched.
	var reloaded models.User
	if err := env.db.Where("id = ?", existing.ID).First(&reloaded).Error; err != nil {
		t.Fatalf("reload existing user: %v", err)
	}
	if reloaded.OAuthID == nil || *reloaded.OAuthID != "google-subject-original" {
		t.Fatalf("stored OAuth subject was overwritten: %v", reloaded.OAuthID)
	}
	if reloaded.OAuthProvider == nil || *reloaded.OAuthProvider != "google" {
		t.Fatalf("stored OAuth provider was overwritten: %v", reloaded.OAuthProvider)
	}
}
