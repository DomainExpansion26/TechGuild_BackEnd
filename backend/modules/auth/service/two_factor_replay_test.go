package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
	"gorm.io/gorm"

	"techguild-backend/apperrors"
	"techguild-backend/models"
)

// currentTOTPCode returns the code the user's authenticator would show now.
func currentTOTPCode(t *testing.T, env *twoFactorTestEnv) string {
	t.Helper()
	record, err := env.svc.tfaRepo.GetByUserID(env.user.ID)
	if err != nil {
		t.Fatalf("load 2fa record: %v", err)
	}
	secret, err := env.svc.totp.DecryptSecret(record.SecretEncrypted)
	if err != nil {
		t.Fatalf("decrypt secret: %v", err)
	}
	code, err := totp.GenerateCode(secret, time.Now())
	if err != nil {
		t.Fatalf("generate totp code: %v", err)
	}
	return code
}

// AUTH-104: a TOTP code must be single-use inside its skew window.
func TestVerifyLogin_RejectsTOTPReplay(t *testing.T) {
	env := newTwoFactorTestEnv(t)
	ctx := context.Background()
	code := currentTOTPCode(t, env)

	res, refresh, err := env.svc.VerifyLogin(ctx, newTwoFactorTempToken(t, env.user.ID), code, "dev", "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("first TOTP login must succeed: %v", err)
	}
	if res == nil || res.AccessToken == "" || refresh == "" {
		t.Fatal("first login must issue tokens")
	}

	// Fresh temp token so replay rejection can only come from the TOTP record.
	_, _, err = env.svc.VerifyLogin(ctx, newTwoFactorTempToken(t, env.user.ID), code, "dev", "127.0.0.1", "ua")
	if err == nil {
		t.Fatal("replayed TOTP code must be rejected")
	}
	if n := countSessions(t, env.db, env.user.ID); n != 1 {
		t.Fatalf("replay must not mint a second session: got %d", n)
	}
}

// AUTH-104: the replay check fails closed when Redis is unavailable.
func TestConsumeTOTPCode_FailsClosedWhenRedisUnavailable(t *testing.T) {
	t.Run("nil client", func(t *testing.T) {
		env := newTwoFactorTestEnv(t)
		env.svc.redis = nil
		if err := env.svc.consumeTOTPCode(context.Background(), env.user.ID, "123456"); !errors.Is(err, apperrors.ErrServiceUnavailable) {
			t.Fatalf("nil redis must fail closed with ErrServiceUnavailable, got: %v", err)
		}
	})

	t.Run("server down", func(t *testing.T) {
		env := newTwoFactorTestEnv(t)
		env.mr.Close()
		if err := env.svc.consumeTOTPCode(context.Background(), env.user.ID, "123456"); !errors.Is(err, apperrors.ErrServiceUnavailable) {
			t.Fatalf("unreachable redis must fail closed with ErrServiceUnavailable, got: %v", err)
		}
	})
}

// AUTH-104: a failure in the last write of the enable-2FA transaction must roll
// back the recovery codes and the TFA status, leaving no half-enabled state.
func TestVerifySetup_RollsBackOnInjectedFailure(t *testing.T) {
	env := newTwoFactorTestEnv(t)
	ctx := context.Background()

	// Re-seed 2FA as a fresh pending setup with a known secret.
	expiresAt := time.Now().Add(5 * time.Minute)
	secret, _, err := env.svc.totp.GenerateSecret(env.user.Email)
	if err != nil {
		t.Fatalf("generate secret: %v", err)
	}
	encrypted, err := env.svc.totp.EncryptSecret(secret)
	if err != nil {
		t.Fatalf("encrypt secret: %v", err)
	}
	if err := env.db.Model(&models.UserTwoFactorAuthentication{}).Where("user_id = ?", env.user.ID).
		Updates(map[string]interface{}{
			"secret_encrypted":   encrypted,
			"status":             models.TwoFAStatusPending,
			"pending_expires_at": &expiresAt,
			"verified_at":        nil,
		}).Error; err != nil {
		t.Fatalf("seed pending setup: %v", err)
	}

	var codesBefore int64
	if err := env.db.Model(&models.UserRecoveryCode{}).Where("user_id = ?", env.user.ID).Count(&codesBefore).Error; err != nil {
		t.Fatalf("count recovery codes: %v", err)
	}

	// Force the final users-table write to fail so the transaction must roll back.
	env.db.Callback().Update().Before("gorm:update").Register("force_fail_two_factor_flag", func(tx *gorm.DB) {
		if tx.Statement != nil && tx.Statement.Table == "users" {
			tx.AddError(errors.New("forced two_factor_enabled failure"))
		}
	})

	code, err := totp.GenerateCode(secret, time.Now())
	if err != nil {
		t.Fatalf("generate totp code: %v", err)
	}

	if _, err := env.svc.VerifySetup(ctx, env.user.ID, code); err == nil {
		t.Fatal("VerifySetup must fail when a write in the transaction fails")
	}

	var record models.UserTwoFactorAuthentication
	if err := env.db.Where("user_id = ?", env.user.ID).First(&record).Error; err != nil {
		t.Fatalf("reload tfa record: %v", err)
	}
	if record.Status != models.TwoFAStatusPending {
		t.Fatalf("status = %q, want pending (setup must roll back)", record.Status)
	}
	if record.VerifiedAt != nil {
		t.Fatal("verified_at must roll back to nil")
	}
	var u models.User
	if err := env.db.Where("id = ?", env.user.ID).First(&u).Error; err != nil {
		t.Fatalf("reload user: %v", err)
	}
	if u.TwoFactorEnabled {
		t.Fatal("user.two_factor_enabled must roll back to false")
	}
	var codesAfter int64
	if err := env.db.Model(&models.UserRecoveryCode{}).Where("user_id = ?", env.user.ID).Count(&codesAfter).Error; err != nil {
		t.Fatalf("count recovery codes after: %v", err)
	}
	if codesAfter != codesBefore {
		t.Fatalf("recovery codes must roll back: before=%d after=%d", codesBefore, codesAfter)
	}
}
