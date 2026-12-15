package service

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"techguild-backend/models"
	authdto "techguild-backend/modules/auth/dto"
	authrepo "techguild-backend/modules/auth/repository"
	"techguild-backend/utils"
)

// seedActiveSession flips the seeded user to active and inserts one live
// refresh session, returning the raw refresh token.
func (e *authTestEnv) seedActiveSession(t *testing.T) string {
	t.Helper()

	if err := e.db.Model(&models.User{}).Where("id = ?", e.user.ID).
		Update("status", models.StatusActive).Error; err != nil {
		t.Fatalf("activate user: %v", err)
	}

	token, err := utils.GenerateRefreshToken(e.user.ID.String())
	if err != nil {
		t.Fatalf("generate refresh token: %v", err)
	}
	session := &models.UserSession{
		UserID:       e.user.ID,
		RefreshToken: utils.HashToken(token),
		ExpiresAt:    time.Now().Add(utils.RefreshTokenTTL),
	}
	if err := e.db.Create(session).Error; err != nil {
		t.Fatalf("seed session: %v", err)
	}
	return token
}

// AUTH-101: a deactivated account must not be able to rotate its refresh token
// into a fresh session.
func TestRefreshToken_RejectsInactiveUser(t *testing.T) {
	env := newAuthTestEnv(t)
	token := env.seedActiveSession(t)

	// Deactivate after the session was issued (e.g. admin suspension).
	if err := env.db.Model(&models.User{}).Where("id = ?", env.user.ID).
		Update("status", models.StatusDeactivated).Error; err != nil {
		t.Fatalf("deactivate user: %v", err)
	}

	before := env.sessionCount(t)
	if _, _, err := env.svc.RefreshToken(token, "dev", "127.0.0.1", "ua"); err == nil {
		t.Fatal("refresh for a deactivated user must be rejected")
	}
	if after := env.sessionCount(t); after != before {
		t.Fatalf("sessions after rejected refresh = %d, want %d (no new session)", after, before)
	}
}

// AUTH-101 regression guard: an active account still rotates normally.
func TestRefreshToken_ActiveUserSucceeds(t *testing.T) {
	env := newAuthTestEnv(t)
	token := env.seedActiveSession(t)

	before := env.sessionCount(t)
	res, newToken, err := env.svc.RefreshToken(token, "dev", "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("refresh for an active user must succeed: %v", err)
	}
	if res == nil || res.AccessToken == "" || newToken == "" {
		t.Fatal("active refresh must issue a new access token and refresh token")
	}
	if after := env.sessionCount(t); after != before+1 {
		t.Fatalf("sessions after refresh = %d, want %d (one new session)", after, before+1)
	}
}

// failingRevokeRepo runs the real DB transaction but swaps in a tx repo whose
// RevokeOtherSessions always fails, so the rollback of the password write is
// exercised end-to-end (not bypassed by a fake transaction).
type failingRevokeRepo struct {
	authrepo.UserRepository
}

func (r *failingRevokeRepo) WithTransaction(fn func(txRepo authrepo.UserRepository) error) error {
	return r.UserRepository.WithTransaction(func(txRepo authrepo.UserRepository) error {
		return fn(&failRevokeTxRepo{UserRepository: txRepo})
	})
}

type failRevokeTxRepo struct {
	authrepo.UserRepository
}

func (r *failRevokeTxRepo) RevokeOtherSessions(userID string, currentSessionID uuid.UUID) error {
	return errors.New("injected revoke failure")
}

// AUTH-101: if the session revoke fails, the password update must roll back —
// the new password must not be live while the old sessions are still valid.
func TestChangePassword_RollbackOnRevokeFailure(t *testing.T) {
	env := newAuthTestEnv(t)

	oldHash, err := utils.HashPassword("OldPassw0rd!")
	if err != nil {
		t.Fatalf("hash old password: %v", err)
	}
	if err := env.db.Model(&models.User{}).Where("id = ?", env.user.ID).
		Updates(map[string]interface{}{
			"password_hash": oldHash,
			"status":        models.StatusActive,
		}).Error; err != nil {
		t.Fatalf("seed password: %v", err)
	}

	current := &models.UserSession{
		UserID:       env.user.ID,
		RefreshToken: utils.HashToken("current-session"),
		ExpiresAt:    time.Now().Add(time.Hour),
	}
	other := &models.UserSession{
		UserID:       env.user.ID,
		RefreshToken: utils.HashToken("other-session"),
		ExpiresAt:    time.Now().Add(time.Hour),
	}
	if err := env.db.Create(current).Error; err != nil {
		t.Fatalf("seed current session: %v", err)
	}
	if err := env.db.Create(other).Error; err != nil {
		t.Fatalf("seed other session: %v", err)
	}

	env.svc.userRepo = &failingRevokeRepo{UserRepository: env.svc.userRepo}

	req := authdto.ChangePasswordRequest{
		OldPassword:     "OldPassw0rd!",
		NewPassword:     "NewPassw0rd!",
		ConfirmPassword: "NewPassw0rd!",
	}
	if err := env.svc.ChangePassword(env.user.ID.String(), current.ID.String(), req); err == nil {
		t.Fatal("ChangePassword must surface the injected revoke failure")
	}

	var user models.User
	if err := env.db.Where("id = ?", env.user.ID).First(&user).Error; err != nil {
		t.Fatalf("reload user: %v", err)
	}
	if !utils.CheckPassword("OldPassw0rd!", user.PasswordHash) {
		t.Fatal("old password must still be valid after a rolled-back ChangePassword")
	}
	if utils.CheckPassword("NewPassw0rd!", user.PasswordHash) {
		t.Fatal("new password must not be live after a rolled-back ChangePassword")
	}

	var otherReloaded models.UserSession
	if err := env.db.Where("id = ?", other.ID).First(&otherReloaded).Error; err != nil {
		t.Fatalf("reload other session: %v", err)
	}
	if otherReloaded.IsRevoked {
		t.Fatal("other sessions must remain active after a rolled-back ChangePassword")
	}
}
