package service

import (
	"errors"
	"fmt"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"techguild-backend/apperrors"
	"techguild-backend/config"
	"techguild-backend/database/postgres"
	"techguild-backend/models"
	authdto "techguild-backend/modules/auth/dto"
	authrepo "techguild-backend/modules/auth/repository"
)

type authTestEnv struct {
	db   *gorm.DB
	svc  *AuthService
	user *models.User
}

func newAuthTestEnv(t *testing.T) *authTestEnv {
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

	if err := db.AutoMigrate(&models.User{}, &models.UserSession{}); err != nil {
		t.Fatalf("auto-migrate test schema: %v", err)
	}

	prevDB := postgres.DB
	postgres.DB = db
	t.Cleanup(func() { postgres.DB = prevDB })

	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	svc := NewAuthService(client, &config.Config{})

	user := &models.User{
		FirstName:     "Auth",
		LastName:      "Test",
		Email:         fmt.Sprintf("%s@example.com", uuid.NewString()),
		Status:        models.StatusPendingVerification,
		EmailVerified: false,
	}
	if err := db.Create(user).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}

	return &authTestEnv{db: db, svc: svc, user: user}
}

func (e *authTestEnv) reloadUser(t *testing.T) models.User {
	t.Helper()
	var u models.User
	if err := e.db.Where("id = ?", e.user.ID).First(&u).Error; err != nil {
		t.Fatalf("reload user: %v", err)
	}
	return u
}

func (e *authTestEnv) sessionCount(t *testing.T) int64 {
	t.Helper()
	var n int64
	if err := e.db.Model(&models.UserSession{}).Where("user_id = ?", e.user.ID).Count(&n).Error; err != nil {
		t.Fatalf("count sessions: %v", err)
	}
	return n
}

// AUTH-102: a second SetAccountTypeAuthenticated must be rejected and must not
// re-award the +20 points.
func TestSetAccountTypeAuthenticated_AwardsPointsOnce(t *testing.T) {
	env := newAuthTestEnv(t)
	userID := env.user.ID.String()

	user, err := env.svc.SetAccountTypeAuthenticated(userID, models.AccountTypeIndividual)
	if err != nil {
		t.Fatalf("first set must succeed: %v", err)
	}
	if user.AccountType == nil || *user.AccountType != models.AccountTypeIndividual {
		t.Fatalf("account type = %v, want individual", user.AccountType)
	}

	if _, err := env.svc.SetAccountTypeAuthenticated(userID, models.AccountTypeIndividual); !errors.Is(err, apperrors.ErrAccountTypeAlreadySet) {
		t.Fatalf("second set (same type) must be rejected, got: %v", err)
	}
	if _, err := env.svc.SetAccountTypeAuthenticated(userID, models.AccountTypeClientAdmin); !errors.Is(err, apperrors.ErrAccountTypeAlreadySet) {
		t.Fatalf("second set (other type) must be rejected, got: %v", err)
	}

	got := env.reloadUser(t)
	if got.Points != 20 {
		t.Fatalf("points = %d, want 20 (must not farm on repeated calls)", got.Points)
	}
	if got.AccountType == nil || *got.AccountType != models.AccountTypeIndividual {
		t.Fatalf("account type changed after a rejected call: %v", got.AccountType)
	}
}

// AUTH-102: replaying the verification token must not award a second time, not
// create a second session, and not issue new login tokens.
func TestVerifyEmail_ReplayAwardsOnceAndIssuesNoNewSession(t *testing.T) {
	env := newAuthTestEnv(t)
	userID := env.user.ID.String()
	token := "verify-" + uuid.NewString()
	if err := env.svc.verificationRepo.SaveVerificationToken(userID, token); err != nil {
		t.Fatalf("seed verification token: %v", err)
	}

	req := authdto.VerifyEmailRequest{Token: token}
	resp1, refresh1, err := env.svc.VerifyEmail(req, "dev", "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("first verification must succeed: %v", err)
	}
	if resp1.AccessToken == "" || refresh1 == "" {
		t.Fatal("first verification must issue tokens")
	}

	afterFirst := env.reloadUser(t)
	if !afterFirst.EmailVerified {
		t.Fatal("email must be verified after first call")
	}
	if afterFirst.Points != 10 {
		t.Fatalf("points after first verify = %d, want 10", afterFirst.Points)
	}

	resp2, refresh2, err := env.svc.VerifyEmail(req, "dev", "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("replay must be handled gracefully, got: %v", err)
	}
	if resp2.AccessToken != "" || refresh2 != "" {
		t.Fatal("replayed token must not issue login tokens")
	}

	if got := env.reloadUser(t); got.Points != 10 {
		t.Fatalf("points after replay = %d, want 10", got.Points)
	}
	if n := env.sessionCount(t); n != 1 {
		t.Fatalf("sessions after replay = %d, want 1", n)
	}
}

// AUTH-102: a valid link for an already-verified email must not issue tokens or
// award points.
func TestVerifyEmail_AlreadyVerifiedIssuesNoTokens(t *testing.T) {
	env := newAuthTestEnv(t)
	userID := env.user.ID.String()
	if err := env.db.Model(&models.User{}).Where("id = ?", env.user.ID).Update("email_verified", true).Error; err != nil {
		t.Fatalf("mark verified: %v", err)
	}
	token := "verify-" + uuid.NewString()
	if err := env.svc.verificationRepo.SaveVerificationToken(userID, token); err != nil {
		t.Fatalf("seed verification token: %v", err)
	}

	resp, refresh, err := env.svc.VerifyEmail(authdto.VerifyEmailRequest{Token: token}, "dev", "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("already-verified verify must not error: %v", err)
	}
	if resp.AccessToken != "" || refresh != "" {
		t.Fatal("already-verified email must not receive login tokens")
	}
	if n := env.sessionCount(t); n != 0 {
		t.Fatalf("already-verified email must not create a session, got %d", n)
	}
	if got := env.reloadUser(t); got.Points != 0 {
		t.Fatalf("already-verified email must not award points, got %d", got.Points)
	}
}

// AUTH-102: if the +10 award fails, the email_verified flip is rolled back and
// the verification token is left unconsumed so the user can retry.
func TestVerifyEmail_FailedPointAwardRollsBackTokenConsumption(t *testing.T) {
	env := newAuthTestEnv(t)
	userID := env.user.ID.String()
	token := "verify-" + uuid.NewString()
	if err := env.svc.verificationRepo.SaveVerificationToken(userID, token); err != nil {
		t.Fatalf("seed verification token: %v", err)
	}
	env.svc.userRepo = &failingPointsUserRepo{UserRepository: env.svc.userRepo}

	if _, _, err := env.svc.VerifyEmail(authdto.VerifyEmailRequest{Token: token}, "dev", "127.0.0.1", "ua"); err == nil {
		t.Fatal("verification must fail when the point award fails")
	}

	if got := env.reloadUser(t); got.EmailVerified {
		t.Fatal("email_verified must roll back when the award fails")
	}
	if env.sessionCount(t) != 0 {
		t.Fatal("no session must be created when the award fails")
	}

	consumed, err := env.svc.verificationRepo.GetVerificationToken(token)
	if err != nil || consumed != userID {
		t.Fatalf("verification token must remain unconsumed after rollback, got user=%q err=%v", consumed, err)
	}
}

// failingPointsUserRepo injects a failing AddUserPoints into the transaction
// repo so the rollback path can be exercised.
type failingPointsUserRepo struct {
	authrepo.UserRepository
}

func (r *failingPointsUserRepo) WithTransaction(fn func(txRepo authrepo.UserRepository) error) error {
	return r.UserRepository.WithTransaction(func(txRepo authrepo.UserRepository) error {
		return fn(&failingPointsTxRepo{UserRepository: txRepo})
	})
}

type failingPointsTxRepo struct {
	authrepo.UserRepository
}

func (r *failingPointsTxRepo) AddUserPoints(userID string, points int) error {
	return errors.New("forced point award failure")
}
