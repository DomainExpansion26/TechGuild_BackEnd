package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/pquerna/otp/totp"
	"github.com/redis/go-redis/v9"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"techguild-backend/apperrors"
	"techguild-backend/database/postgres"
	"techguild-backend/models"
	authrepo "techguild-backend/modules/auth/repository"
	"techguild-backend/utils"
)

// twoFactorTestEnv wires a TwoFactorService against an in-memory SQLite DB and
// a real miniredis instance, mirroring the setup used by the payments repo
// tests (postgres.DB swap) and the middleware auth-status tests.
type twoFactorTestEnv struct {
	db    *gorm.DB
	mr    *miniredis.Miniredis
	redis *redis.Client
	svc   *TwoFactorService
	user  *models.User
	codes []string // plaintext recovery codes, all unused
}

// sqliteTFARepo wraps the real TwoFactorRepository and only replaces
// MarkRecoveryCodeUsed, whose gorm.Expr("NOW()") default is Postgres-specific
// and has no SQLite equivalent. Everything else runs the production code.
type sqliteTFARepo struct {
	authrepo.TwoFactorRepository
	db *gorm.DB
}

func (r *sqliteTFARepo) MarkRecoveryCodeUsed(id uuid.UUID) error {
	res := r.db.Model(&models.UserRecoveryCode{}).
		Where("id = ? AND is_used = false", id).
		Updates(map[string]interface{}{
			"is_used": true,
			"used_at": time.Now(),
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected != 1 {
		return apperrors.ErrRecoveryCodeAlreadyUsed
	}
	return nil
}

// twoFactorTestEncryptionKey returns an explicit 32-byte AES-256 test key so
// tests never depend on a hardcoded fallback in production code (SEC-001).
func twoFactorTestEncryptionKey() []byte {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	return key
}

func newTwoFactorTestEnv(t *testing.T) *twoFactorTestEnv {
	t.Helper()

	// SEC-001: tests inject explicit test secrets; production code has no
	// fallback key.
	t.Setenv("TWO_FACTOR_TEMP_TOKEN_SECRET", "unit-test-temp-token-secret")
	t.Setenv("JWT_ACCESS_SECRET", "unit-test-jwt-secret-0123456789abcdef0123456789abcdef")
	t.Setenv("JWT_REFRESH_SECRET", "unit-test-jwt-secret-0123456789abcdef0123456789abcdef")

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", uuid.NewString())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite test database: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get underlying sql.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })

	if err := db.AutoMigrate(
		&models.User{},
		&models.UserSession{},
		&models.UserTwoFactorAuthentication{},
		&models.UserRecoveryCode{},
	); err != nil {
		t.Fatalf("auto-migrate test schema: %v", err)
	}

	prevDB := postgres.DB
	postgres.DB = db
	t.Cleanup(func() { postgres.DB = prevDB })

	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	svc := &TwoFactorService{
		userRepo: authrepo.NewUserRepository(),
		tfaRepo:  &sqliteTFARepo{TwoFactorRepository: authrepo.NewTwoFactorRepository(), db: db},
		totp:     utils.NewTOTPService("TechGuild", twoFactorTestEncryptionKey()),
		redis:    client,
	}

	user := &models.User{
		FirstName: "Two",
		LastName:  "Factor",
		Email:     fmt.Sprintf("%s@example.com", uuid.NewString()),
		Status:    models.StatusActive,
	}
	if err := db.Create(user).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}

	secret, _, err := svc.totp.GenerateSecret(user.Email)
	if err != nil {
		t.Fatalf("generate totp secret: %v", err)
	}
	encrypted, err := svc.totp.EncryptSecret(secret)
	if err != nil {
		t.Fatalf("encrypt totp secret: %v", err)
	}
	tfa := &models.UserTwoFactorAuthentication{
		UserID:          user.ID,
		SecretEncrypted: encrypted,
		Status:          models.TwoFAStatusEnabled,
	}
	if err := db.Create(tfa).Error; err != nil {
		t.Fatalf("seed 2fa record: %v", err)
	}

	plainCodes, hashes, err := svc.totp.GenerateRecoveryCodes(10)
	if err != nil {
		t.Fatalf("generate recovery codes: %v", err)
	}
	codes := make([]models.UserRecoveryCode, 0, len(hashes))
	for _, h := range hashes {
		codes = append(codes, models.UserRecoveryCode{UserID: user.ID, CodeHash: h})
	}
	if err := svc.tfaRepo.ReplaceRecoveryCodes(user.ID, codes); err != nil {
		t.Fatalf("seed recovery codes: %v", err)
	}

	return &twoFactorTestEnv{db: db, mr: mr, redis: client, svc: svc, user: user, codes: plainCodes}
}

func newTwoFactorTempToken(t *testing.T, userID uuid.UUID) string {
	t.Helper()
	token, err := utils.GenerateTemporary2FAToken(userID.String())
	if err != nil {
		t.Fatalf("generate temporary 2fa token: %v", err)
	}
	return token
}

func countSessions(t *testing.T, db *gorm.DB, userID uuid.UUID) int64 {
	t.Helper()
	var n int64
	if err := db.Model(&models.UserSession{}).Where("user_id = ?", userID).Count(&n).Error; err != nil {
		t.Fatalf("count sessions: %v", err)
	}
	return n
}

func usedJTICount(t *testing.T, env *twoFactorTestEnv) int {
	t.Helper()
	n := 0
	for _, k := range env.mr.Keys() {
		if strings.HasPrefix(k, "2fa_used_jti:") {
			n++
		}
	}
	return n
}

// SEC-002 regression: the same temporary 2FA token must be usable exactly once
// through the recovery-code path. Replaying it with a second, still-unused
// recovery code must be rejected instead of minting a second session.
func TestVerifyRecoveryCode_RejectsTempTokenReplay(t *testing.T) {
	env := newTwoFactorTestEnv(t)
	ctx := context.Background()
	token := newTwoFactorTempToken(t, env.user.ID)

	res1, refresh1, err := env.svc.VerifyRecoveryCode(ctx, token, env.codes[0], "dev", "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("first recovery-code login must succeed: %v", err)
	}
	if res1 == nil || res1.AccessToken == "" || refresh1 == "" {
		t.Fatal("first login must issue tokens")
	}

	// Replay the SAME temporary token with a different valid recovery code.
	if _, _, err := env.svc.VerifyRecoveryCode(ctx, token, env.codes[1], "dev", "127.0.0.1", "ua"); err == nil {
		t.Fatal("replayed temporary token must be rejected on the recovery-code path")
	}

	if n := countSessions(t, env.db, env.user.ID); n != 1 {
		t.Fatalf("replay must not create a second session: got %d sessions, want 1", n)
	}
}

// SEC-002 regression: concurrent replays of the same temporary token must let
// exactly one request through (atomic JTI consumption via Redis SetNX).
func TestVerifyRecoveryCode_ConcurrentReplayOnlyOneSucceeds(t *testing.T) {
	env := newTwoFactorTestEnv(t)
	ctx := context.Background()
	token := newTwoFactorTempToken(t, env.user.ID)

	const racers = 6
	var wg sync.WaitGroup
	start := make(chan struct{})
	errs := make([]error, racers)
	for i := 0; i < racers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, _, err := env.svc.VerifyRecoveryCode(ctx, token, env.codes[i], "dev", "127.0.0.1", "ua")
			errs[i] = err
		}(i)
	}
	close(start)
	wg.Wait()

	successes := 0
	for i, err := range errs {
		if err == nil {
			successes++
			continue
		}
		if errors.Is(err, apperrors.ErrTooManyFailedAttempts) {
			t.Fatalf("racer %d was blocked by the rate limiter before proving replay rejection: %v", i, err)
		}
	}
	if successes != 1 {
		t.Fatalf("concurrent replay of one temp token: got %d successes, want exactly 1 (errors: %v)", successes, errs)
	}
	if n := countSessions(t, env.db, env.user.ID); n != 1 {
		t.Fatalf("concurrent replay must create exactly 1 session: got %d", n)
	}
}

// SEC-002 regression: when Redis is unavailable the recovery-code path must
// fail closed with the 503 sentinel instead of skipping JTI consumption.
func TestVerifyRecoveryCode_RedisUnavailableFailsClosed(t *testing.T) {
	t.Run("nil redis client", func(t *testing.T) {
		env := newTwoFactorTestEnv(t)
		env.svc.redis = nil
		ctx := context.Background()
		token := newTwoFactorTempToken(t, env.user.ID)

		res, refresh, err := env.svc.VerifyRecoveryCode(ctx, token, env.codes[0], "dev", "127.0.0.1", "ua")
		if !errors.Is(err, apperrors.ErrServiceUnavailable) {
			t.Fatalf("nil redis must fail closed with ErrServiceUnavailable, got err=%v res=%v refresh=%q", err, res, refresh)
		}
		if n := countSessions(t, env.db, env.user.ID); n != 0 {
			t.Fatalf("nil redis must not issue a session: got %d sessions", n)
		}
	})

	t.Run("redis server down", func(t *testing.T) {
		env := newTwoFactorTestEnv(t)
		env.mr.Close() // client now gets connection errors on every op
		ctx := context.Background()
		token := newTwoFactorTempToken(t, env.user.ID)

		res, refresh, err := env.svc.VerifyRecoveryCode(ctx, token, env.codes[0], "dev", "127.0.0.1", "ua")
		if !errors.Is(err, apperrors.ErrServiceUnavailable) {
			t.Fatalf("unreachable redis must fail closed with ErrServiceUnavailable, got err=%v res=%v refresh=%q", err, res, refresh)
		}
		if n := countSessions(t, env.db, env.user.ID); n != 0 {
			t.Fatalf("unreachable redis must not issue a session: got %d sessions", n)
		}
	})
}

// SEC-002 regression: the TOTP login path must also fail closed when Redis is
// unavailable (its helpers previously failed open).
func TestVerifyLogin_RedisUnavailableFailsClosed(t *testing.T) {
	newCode := func(t *testing.T, env *twoFactorTestEnv) string {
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

	t.Run("nil redis client", func(t *testing.T) {
		env := newTwoFactorTestEnv(t)
		env.svc.redis = nil
		ctx := context.Background()
		token := newTwoFactorTempToken(t, env.user.ID)

		res, refresh, err := env.svc.VerifyLogin(ctx, token, newCode(t, env), "dev", "127.0.0.1", "ua")
		if !errors.Is(err, apperrors.ErrServiceUnavailable) {
			t.Fatalf("nil redis must fail closed with ErrServiceUnavailable, got err=%v res=%v refresh=%q", err, res, refresh)
		}
		if n := countSessions(t, env.db, env.user.ID); n != 0 {
			t.Fatalf("nil redis must not issue a session: got %d sessions", n)
		}
	})

	t.Run("redis server down", func(t *testing.T) {
		env := newTwoFactorTestEnv(t)
		env.mr.Close()
		ctx := context.Background()
		token := newTwoFactorTempToken(t, env.user.ID)

		res, refresh, err := env.svc.VerifyLogin(ctx, token, newCode(t, env), "dev", "127.0.0.1", "ua")
		if !errors.Is(err, apperrors.ErrServiceUnavailable) {
			t.Fatalf("unreachable redis must fail closed with ErrServiceUnavailable, got err=%v res=%v refresh=%q", err, res, refresh)
		}
		if n := countSessions(t, env.db, env.user.ID); n != 0 {
			t.Fatalf("unreachable redis must not issue a session: got %d sessions", n)
		}
	})
}

// SEC-002 companion check: a legitimate single-use recovery-code login must
// still work end-to-end after the fix, and must consume the JTI.
func TestVerifyRecoveryCode_ValidFlowStillWorks(t *testing.T) {
	env := newTwoFactorTestEnv(t)
	ctx := context.Background()
	token := newTwoFactorTempToken(t, env.user.ID)

	res, refresh, err := env.svc.VerifyRecoveryCode(ctx, token, env.codes[0], "dev", "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("valid recovery-code login must succeed: %v", err)
	}
	if res == nil || res.AccessToken == "" || refresh == "" {
		t.Fatal("valid recovery-code login must issue tokens")
	}
	if n := countSessions(t, env.db, env.user.ID); n != 1 {
		t.Fatalf("valid login must create exactly 1 session: got %d", n)
	}
	if got := usedJTICount(t, env); got != 1 {
		t.Fatalf("valid login must consume exactly 1 JTI in redis: got %d", got)
	}

	var code models.UserRecoveryCode
	if err := env.db.Where("user_id = ? AND is_used = ?", env.user.ID, true).First(&code).Error; err != nil {
		t.Fatalf("load used recovery code: %v", err)
	}
}
