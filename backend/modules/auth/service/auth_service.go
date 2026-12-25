package service

import (
	"context"
	"errors"
	"log"
	"log/slog"
	"techguild-backend/apperrors"
	mailer "techguild-backend/integrations/mailer"
	authdto "techguild-backend/modules/auth/dto"
	authrepo "techguild-backend/modules/auth/repository"
	kycrepo "techguild-backend/modules/kyc/repository"
	kycsvc "techguild-backend/modules/kyc/service"
	"time"

	"gorm.io/gorm"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"techguild-backend/config"
	"techguild-backend/models"
	"techguild-backend/utils"
)

const dummyHash = "$2a$10$N9qo8uLOickgx2ZMRZoMy.MrqQKBrEmYq5YoZLxs6VJ1J7bDVU1Aa"

type AuthService struct {
	cfg              *config.Config
	userRepo         authrepo.UserRepository
	pendingRepo      *authrepo.PendingRegistrationRepository
	verificationRepo *kycrepo.VerificationRepository
	blacklistRepo    *authrepo.TokenBlacklistRepository
	tfaRepo          authrepo.TwoFactorRepository
}

func NewAuthService(redisClient *redis.Client, cfg *config.Config) *AuthService {
	return &AuthService{
		cfg:              cfg,
		userRepo:         authrepo.NewUserRepository(),
		pendingRepo:      authrepo.NewPendingRegistrationRepository(redisClient),
		verificationRepo: kycrepo.NewVerificationRepository(redisClient),
		blacklistRepo:    authrepo.NewTokenBlacklistRepository(redisClient),
		tfaRepo:          authrepo.NewTwoFactorRepository(),
	}
}

func (s *AuthService) Register(req authdto.RegisterRequest, ipAddress string) error {
	if err := s.checkRegisterRateLimit(ipAddress); err != nil {
		return err
	}

	req.Email = utils.NormalizeEmail(req.Email)
	req.FirstName = utils.NormalizeName(req.FirstName)
	req.LastName = utils.NormalizeName(req.LastName)

	existingUser, err := s.userRepo.GetUserByEmail(req.Email)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return errors.New("something went wrong while checking for existing user")
	}

	if existingUser != nil {
		return errors.New("email already exists")
	}

	hashedPassword, err := utils.HashPassword(req.Password)
	if err != nil {
		return err
	}

	pending := &authrepo.PendingRegistration{
		ID:           uuid.NewString(),
		FirstName:    req.FirstName,
		LastName:     req.LastName,
		Email:        req.Email,
		PasswordHash: hashedPassword,
	}

	token, err := kycsvc.GenerateVerificationToken(pending.ID)
	if err != nil {
		return err
	}
	pending.Token = token

	if err := s.pendingRepo.Save(pending); err != nil {
		return errors.New("something went wrong please try again later")
	}

	go s.sendWithRetry(pending.Email, token, pending.ID)

	return nil
}

func (s *AuthService) SendVerificationEmail(userID string, email string) error {

	token, err := kycsvc.GenerateVerificationToken(userID)
	if err != nil {
		return err
	}

	err = s.verificationRepo.SaveVerificationToken(userID, token)
	if err != nil {
		return err
	}

	go s.sendWithRetry(email, token, userID)

	// Send email asynchronously
	// go func(email, token string) {
	// 	log.Printf("Sending verification email to %s", email)

	// 	if err := mailer.SendVerificationEmail(email, token); err != nil {
	// 		log.Printf("Failed to send verification email to %s: %v", email, err)
	// 		return
	// 	}

	// 	log.Printf("Verification email sent successfully to %s", email)
	// }(email, token)

	return nil
}

func (s *AuthService) sendWithRetry(email, token, userID string) {
	const maxAttempts = 3
	backoff := 2 * time.Second

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		err := mailer.SendVerificationEmail(s.cfg, email, token)
		if err == nil {
			log.Printf("Verification email sent to %s (attempt %d)", email, attempt)
			return
		}

		log.Printf("Attempt %d failed to send verification email to %s: %v", attempt, email, err)

		if attempt < maxAttempts {
			time.Sleep(backoff)
			backoff *= 2 // Exponential backoff 2, 4s
		}
	}
	// Saare attempts fail — ab isse "silently lost" nahi hone denge
	// log.Printf("CRITICAL: verification email permanently failed for user_id=%s email=%s", userID, email)
	slog.Error("Verification email permanently failed", "user_id", userID, "email", utils.RedactSensitiveData(email))
	// TODO: yaha ek persistent failure record daalo (DB table ya monitoring alert)
}

func (s *AuthService) VerifyEmail(req authdto.VerifyEmailRequest, device, ipAddress, userAgent string) (*authdto.VerifyEmailResponse, string, error) {
	_, err := s.verificationRepo.GoConsumeVerificationToken(req.Token)
	if err == nil {
		return &authdto.VerifyEmailResponse{
			Message: "This verification link has already been used...",
		}, "", nil
	}

	pending, err := s.pendingRepo.GetByToken(req.Token)
	if err == nil {
		return s.verifyPendingRegistration(req.Token, pending, device, ipAddress, userAgent)
	}
	if !errors.Is(err, authrepo.ErrPendingRegistrationNotFound) {
		return nil, "", errors.New("invalid or expired verification link")
	}

	userID, err := s.verificationRepo.GetVerificationToken(req.Token)
	if err != nil {
		return nil, "", errors.New("invalid or expired verification link")
	}

	user, err := s.userRepo.GetUserByID(userID)
	if err != nil {
		return nil, "", errors.New("user not found")
	}

	requiresAccountType := user.AccountType == nil || *user.AccountType == ""

	// Already-verified email (including a link re-issued after verification):
	// consume the link, but issue no login tokens and award no points.
	if user.EmailVerified {
		_ = s.verificationRepo.SaveConsumedVerificationToken(req.Token, userID)
		_ = s.verificationRepo.DeleteVerificationToken(req.Token)
		return &authdto.VerifyEmailResponse{
			Message:             "Email already verified. Please login to continue.",
			RequiresAccountType: requiresAccountType,
		}, "", nil
	}

	// One transaction: flip email_verified only while still false and award +10
	// only on that unverified->verified transition. If the award fails the
	// transaction rolls the flag back and the token stays unconsumed (consumption
	// happens after the transaction commits), so the user can retry.
	transitioned := false
	err = s.userRepo.WithTransaction(func(txRepo authrepo.UserRepository) error {
		ok, err := txRepo.MarkEmailVerifiedIfUnverified(userID)
		if err != nil {
			return err
		}
		if !ok {
			return nil // verified concurrently by another request
		}
		transitioned = true
		if user.Status == models.StatusPendingVerification {
			if err := txRepo.UpdateUserStatus(userID, string(models.StatusActive)); err != nil {
				return err
			}
		}
		return txRepo.AddUserPoints(userID, 10)
	})
	if err != nil {
		return nil, "", err
	}

	// Consume the one-time link only after the transaction commits.
	_ = s.verificationRepo.SaveConsumedVerificationToken(req.Token, userID)
	_ = s.verificationRepo.DeleteVerificationToken(req.Token)

	if !transitioned {
		return &authdto.VerifyEmailResponse{
			Message:             "Email already verified. Please login to continue.",
			RequiresAccountType: requiresAccountType,
		}, "", nil
	}

	return s.issueVerificationSession(user.ID.String(), requiresAccountType, device, ipAddress, userAgent)
}

func (s *AuthService) issueVerificationSession(userID string, requiresAccountType bool, device, ipAddress, userAgent string) (*authdto.VerifyEmailResponse, string, error) {
	refreshToken, err := utils.GenerateRefreshToken(userID)
	if err != nil {
		return &authdto.VerifyEmailResponse{
			Message:             "Email verified successfully. Please login to continue.",
			RequiresAccountType: requiresAccountType,
		}, "", nil
	}

	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return &authdto.VerifyEmailResponse{
			Message:             "Email verified successfully. Please login to continue.",
			RequiresAccountType: requiresAccountType,
		}, "", nil
	}

	session := &models.UserSession{
		UserID:       userUUID,
		RefreshToken: refreshToken,
		Device:       device,
		IPAddress:    ipAddress,
		UserAgent:    userAgent,
		IsRevoked:    false,
		ExpiresAt:    time.Now().Add(utils.RefreshTokenTTL),
	}
	if err := s.userRepo.CreateSession(session); err != nil {
		return &authdto.VerifyEmailResponse{
			Message:             "Email verified successfully. Please login to continue.",
			RequiresAccountType: requiresAccountType,
		}, "", nil
	}

	accessToken, err := utils.GenerateAccessToken(userID, session.ID.String())
	if err != nil {
		return &authdto.VerifyEmailResponse{
			Message:             "Email verified successfully. Please login to continue.",
			RequiresAccountType: requiresAccountType,
		}, "", nil
	}

	return &authdto.VerifyEmailResponse{
		Message:             "Email verified successfully. Please select your account type to proceed.",
		AccessToken:         accessToken,
		ExpiresIn:           int(utils.AccessTokenTTL.Seconds()),
		RequiresAccountType: requiresAccountType,
	}, refreshToken, nil
}

func (s *AuthService) verifyPendingRegistration(token string, pending *authrepo.PendingRegistration, device, ipAddress, userAgent string) (*authdto.VerifyEmailResponse, string, error) {
	user := &models.User{
		FirstName:     pending.FirstName,
		LastName:      pending.LastName,
		Email:         pending.Email,
		PasswordHash:  pending.PasswordHash,
		Status:        models.StatusActive,
		EmailVerified: true,
	}

	err := s.userRepo.WithTransaction(func(txRepo authrepo.UserRepository) error {
		if err := txRepo.CreateUser(user); err != nil {
			return err
		}
		return txRepo.AddUserPoints(user.ID.String(), 10)
	})
	if err != nil {
		if errors.Is(err, gorm.ErrDuplicatedKey) || utils.IsDuplicateKeyError(err) {
			existingUser, getErr := s.userRepo.GetUserByEmail(pending.Email)
			if getErr == nil && existingUser.EmailVerified {
				_ = s.verificationRepo.SaveConsumedVerificationToken(token, existingUser.ID.String())
				_ = s.pendingRepo.Delete(token)
				return &authdto.VerifyEmailResponse{
					Message:             "Email already verified. Please login to continue.",
					RequiresAccountType: existingUser.AccountType == nil || *existingUser.AccountType == "",
				}, "", nil
			}
			if getErr == nil {
				return nil, "", errors.New("email already exists")
			}
		}
		return nil, "", err
	}

	userID := user.ID.String()
	_ = s.verificationRepo.SaveConsumedVerificationToken(token, userID)
	_ = s.pendingRepo.Delete(token)

	requiresAccountType := user.AccountType == nil || *user.AccountType == ""
	return s.issueVerificationSession(userID, requiresAccountType, device, ipAddress, userAgent)
}

func (s *AuthService) ResendVerificationEmail(req authdto.ResendVerificationRequest) error {
	req.Email = utils.NormalizeEmail(req.Email)

	// Rate limit: max 1 resend per 60s per email
	if s.verificationRepo.Redis != nil {
		cooldownKey := "resend_verify_cooldown:" + req.Email
		ctx := context.Background()
		exists, err := s.verificationRepo.Redis.Exists(ctx, cooldownKey).Result()
		if err == nil && exists > 0 {
			log.Printf("ResendVerification: rate-limited: %s", req.Email)
			return nil
		}
		_ = s.verificationRepo.Redis.Set(ctx, cooldownKey, "1", 60*time.Second).Err()
	}

	user, err := s.userRepo.GetUserByEmail(req.Email)
	if err == nil {
		if user.EmailVerified {
			log.Printf("ResendVerification: already verified: %s", req.Email)
			return nil
		}
		return s.SendVerificationEmail(user.ID.String(), user.Email)
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		log.Printf("ResendVerification: email lookup error: %s", req.Email)
		return nil
	}

	pending, err := s.pendingRepo.GetByEmail(req.Email)
	if err != nil {
		log.Printf("ResendVerification: email not found: %s", req.Email)
		return nil
	}

	token, err := kycsvc.GenerateVerificationToken(pending.ID)
	if err != nil {
		return err
	}
	pending.Token = token
	if err := s.pendingRepo.Save(pending); err != nil {
		return err
	}

	go s.sendWithRetry(pending.Email, token, pending.ID)

	return nil
}

// ---------- Login rate limiting (H1) ----------

const (
// loginMaxAttempts = 5
// loginAttemptWindow = 5 * time.Minute
)

const (
	registerMaxAttempts   = 5
	registerAttemptWindow = 5 * time.Minute
)

const (
	resetPasswordMaxAttempts = 5
	resetPasswordWindow      = 5 * time.Minute
)

func registerAttemptKey(ip string) string {
	return "register_attempts:" + ip
}

// checkRegisterRateLimit counts all registration requests from an IP.
func (s *AuthService) checkRegisterRateLimit(ip string) error {
	if s.verificationRepo.Redis == nil {
		return nil
	}

	ctx := context.Background()
	key := registerAttemptKey(ip)

	count, err := s.verificationRepo.Redis.Incr(ctx, key).Result()
	if err != nil {
		log.Printf("register rate limit error: %v", err)
		return nil // Fail open, same as existing login limiter.
	}

	if count == 1 {
		_ = s.verificationRepo.Redis.Expire(ctx, key, registerAttemptWindow).Err()
	}

	if count > registerMaxAttempts {
		return apperrors.ErrTooManyFailedAttempts
	}

	return nil
}

// func loginAttemptKey(email, ip string) string {
// 	return "login_attempts:" + email + ":" + ip
// }

// checkLoginRateLimit returns apperrors.ErrTooManyFailedAttempts when the user+IP pair has too many
// failed attempts. Fails open when Redis is unavailable (login continues).
// func (s *AuthService) checkLoginRateLimit(email, ip string) error {
// 	if s.verificationRepo.Redis == nil {
// 		return nil
// 	}
// 	key := loginAttemptKey(email, ip)
// 	count, err := s.verificationRepo.Redis.Get(context.Background(), key).Int()
// 	if err != nil {
// 		if err == redis.Nil {
// 			return nil
// 		}
// 		log.Printf("login rate limit check error: %v", err)
// 		return nil
// 	}
// 	if count >= loginMaxAttempts {
// 		return apperrors.ErrTooManyFailedAttempts
// 	}
// 	return nil
// }

// func (s *AuthService) recordFailedLogin(email, ip string) {
// 	if s.verificationRepo.Redis == nil {
// 		return
// 	}
// 	key := loginAttemptKey(email, ip)
// 	count, err := s.verificationRepo.Redis.Incr(context.Background(), key).Result()
// 	if err != nil {
// 		log.Printf("login rate limit incr error: %v", err)
// 		return
// 	}
// 	if count == 1 {
// 		_ = s.verificationRepo.Redis.Expire(context.Background(), key, loginAttemptWindow).Err()
// 	}
// }

// func (s *AuthService) clearFailedLogins(email, ip string) {
// 	if s.verificationRepo.Redis == nil {
// 		return
// 	}
// 	_ = s.verificationRepo.Redis.Del(context.Background(), loginAttemptKey(email, ip)).Err()
// }

func (s *AuthService) resendPendingVerificationIfPasswordMatches(email, password string) {
	pending, err := s.pendingRepo.GetByEmail(email)
	if err != nil {
		return
	}
	if !utils.CheckPassword(password, pending.PasswordHash) {
		return
	}
	_ = s.ResendVerificationEmail(authdto.ResendVerificationRequest{Email: email})
}

func (s *AuthService) Login(req authdto.LoginRequest, device, ipAddress, userAgent string) (*authdto.LoginResponse, string, error) {
	req.Email = utils.NormalizeEmail(req.Email)

	if err := s.checkAccountLockout(req.Email); err != nil {
		return nil, "", err
	}

	user, err := s.userRepo.GetUserByEmail(req.Email)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// Perform a dummy password check to mitigate timing attacks
			utils.CheckPassword(req.Password, dummyHash)
			s.resendPendingVerificationIfPasswordMatches(req.Email, req.Password)
			if err := s.recordFailedAccountLogin(req.Email); err != nil {
				return nil, "", err
			}
			return nil, "", errors.New("invalid email or password")
		}
		return nil, "", errors.New("something went wrong while logging in")
	}

	if !utils.CheckPassword(req.Password, user.PasswordHash) {
		if err := s.recordFailedAccountLogin(req.Email); err != nil {
			return nil, "", err
		}
		return nil, "", errors.New("invalid email or password")
	}

	if !user.EmailVerified {
		// M6: uniform message (no account-state enumeration); silently resend
		// verification email (existing 60s cooldown prevents spam)
		_ = s.ResendVerificationEmail(authdto.ResendVerificationRequest{Email: req.Email})
		if err := s.recordFailedAccountLogin(req.Email); err != nil {
			return nil, "", err
		}
		return nil, "", errors.New("invalid email or password")
	}

	if user.Status == models.StatusPendingDeletion || user.Status == models.StatusDeactivated {
		user.Status = models.StatusActive
		user.ScheduledDeletionDate = nil
		if err := s.userRepo.UpdateUser(user); err != nil {
			return nil, "", err
		}
	}

	if user.Status != models.StatusActive {
		if err := s.recordFailedAccountLogin(req.Email); err != nil {
			return nil, "", err
		}
		return nil, "", errors.New("invalid email or password")
	}

	requiresAccountType := user.AccountType == nil || *user.AccountType == ""

	if err := s.clearAccountLockout(req.Email); err != nil {
		return nil, "", err
	}

	// ---------- 2FA CHECK (new) ----------
	if user.TwoFactorEnabled {
		record, err := s.tfaRepo.GetByUserID(user.ID)
		if err != nil || record.Status != models.TwoFAStatusEnabled {
			return nil, "", errors.New("two-factor authentication configuration invalid")
		}
		tempToken, err := utils.GenerateTemporary2FAToken(user.ID.String())
		if err != nil {
			return nil, "", err
		}
		return &authdto.LoginResponse{
			Message:             "Two-factor authentication required",
			RequiresTwoFactor:   true,
			TemporaryToken:      tempToken,
			RequiresAccountType: requiresAccountType,
		}, "", nil
	}

	refreshToken, err := utils.GenerateRefreshToken(user.ID.String())
	if err != nil {
		return nil, "", err
	}

	session := &models.UserSession{
		UserID:       user.ID,
		RefreshToken: refreshToken,
		Device:       device,
		IPAddress:    ipAddress,
		UserAgent:    userAgent,
		IsRevoked:    false,
		ExpiresAt:    time.Now().Add(utils.RefreshTokenTTL),
	}

	err = s.userRepo.CreateSession(session)
	if err != nil {
		return nil, "", err
	}

	accessToken, err := utils.GenerateAccessToken(user.ID.String(), session.ID.String())
	if err != nil {
		return nil, "", err
	}

	return &authdto.LoginResponse{
		Message:             "Login successful",
		AccessToken:         accessToken,
		ExpiresIn:           int(utils.AccessTokenTTL.Seconds()),
		RequiresAccountType: requiresAccountType,
	}, refreshToken, nil
}

func (s *AuthService) Logout(refreshToken string) error {

	if refreshToken == "" {
		return errors.New("refresh token is missing")
	}
	return s.userRepo.RevokeSession(refreshToken)
}

func (s *AuthService) RefreshToken(oldToken string, device string, ipAddress string, userAgent string) (*authdto.RefreshResponse, string, error) {

	session, err := s.userRepo.GetSession(oldToken)
	if err != nil {
		return nil, "", errors.New("invalid refresh token")
	}

	if session.IsRevoked {
		_ = s.userRepo.RevokeAllSessions(session.UserID.String())
		return nil, "", errors.New("refresh token revoked")
	}

	if session.ExpiresAt.Before(time.Now()) {
		return nil, "", errors.New("refresh token expired")
	}

	claims, err := utils.ValidateRefreshToken(oldToken)
	if err != nil {
		return nil, "", errors.New("invalid refresh token")
	}

	userID, ok := claims["user_id"].(string)
	if !ok || userID != session.UserID.String() {
		// M8: claims user_id must match the session's owner — otherwise the
		// token belongs to a different account; revoke this session.
		_ = s.userRepo.RevokeSessionByID(session.ID)
		return nil, "", errors.New("invalid refresh token")
	}

	// AUTH-101: a still-valid refresh token must not resurrect a session for a
	// suspended / deactivated / deleted account. Same active-user rule as the
	// access-token middleware (SEC-004).
	user, err := s.userRepo.GetUserByID(userID)
	if err != nil {
		return nil, "", errors.New("invalid refresh token")
	}
	if user.Status != models.StatusActive {
		return nil, "", errors.New("account is not active")
	}

	newRefreshToken, err := utils.GenerateRefreshToken(userID)
	if err != nil {
		return nil, "", err
	}

	newSession := &models.UserSession{
		UserID:       session.UserID,
		RefreshToken: newRefreshToken,
		Device:       device,
		IPAddress:    ipAddress,
		UserAgent:    userAgent,
		IsRevoked:    false,
		ExpiresAt:    time.Now().Add(utils.RefreshTokenTTL),
	}
	if err := s.userRepo.WithTransaction(func(txRepo authrepo.UserRepository) error {
		if err := txRepo.RevokeSessionByID(session.ID); err != nil {
			return err
		}
		return txRepo.CreateSession(newSession)
	}); err != nil {
		return nil, "", err
	}

	newAccessToken, err := utils.GenerateAccessToken(userID, newSession.ID.String())
	if err != nil {
		return nil, "", err
	}

	// H4: mark the old session's access tokens as revoked immediately
	if s.verificationRepo.Redis != nil {
		_ = s.verificationRepo.Redis.Set(context.Background(), "session_revoked:"+session.ID.String(), "1", utils.AccessTokenTTL).Err()
	}

	return &authdto.RefreshResponse{
		AccessToken: newAccessToken,
		ExpiresIn:   int(utils.AccessTokenTTL.Seconds()),
	}, newRefreshToken, nil
}

func (s *AuthService) ForgotPassword(req authdto.ForgotPasswordRequest) error {
	req.Email = utils.NormalizeEmail(req.Email)

	// Rate limit: max 1 forgot-password request per 60s per email
	if s.verificationRepo.Redis == nil {
		return errors.New("service temporarily unavailable")
	}
	cooldownKey := "forgot_pwd_cooldown:" + req.Email
	ctx := context.Background()
	exists, err := s.verificationRepo.Redis.Exists(ctx, cooldownKey).Result()
	if err == nil && exists > 0 {
		log.Printf("ForgotPassword: rate-limited: %s", req.Email)
		return nil
	}
	_ = s.verificationRepo.Redis.Set(ctx, cooldownKey, "1", 60*time.Second).Err()

	user, err := s.userRepo.GetUserByEmail(req.Email)
	if err != nil {
		log.Printf("ForgotPassword: email not found: %s", req.Email)
		return nil
	}

	if !user.EmailVerified {
		log.Printf("ForgotPassword: email not verified: %s", req.Email)
		return nil
	}

	token, err := kycsvc.GenerateResetPasswordToken(user.ID.String())
	if err != nil {
		return err
	}

	// ✅ Store token in Redis — single-use enforcement.
	// TTL must match JWT expiry (30 min).
	resetKey := "password_reset:" + token
	if err := s.verificationRepo.Redis.Set(ctx, resetKey, user.ID.String(), 30*time.Minute).Err(); err != nil {
		log.Printf("ForgotPassword: failed to store reset token for user=%s: %v", user.ID.String(), err)
		return errors.New("failed to process request, please try again")
	}

	if err = mailer.SendResetPasswordEmail(s.cfg, req.Email, token); err != nil {
		log.Printf("ForgotPassword: failed to send email to %s: %v", req.Email, err)
		_ = s.verificationRepo.Redis.Del(ctx, resetKey).Err()
		return errors.New("failed to process request, please try again")
	}
	return nil
}

func resetPasswordAttemptKey(ip string) string {
	return "reset_password_attempts:" + ip
}

func (s *AuthService) checkResetPasswordRateLimit(ip string) error {
	if s.verificationRepo.Redis == nil {
		return nil
	}

	ctx := context.Background()
	key := resetPasswordAttemptKey(ip)

	count, err := s.verificationRepo.Redis.Incr(ctx, key).Result()
	if err != nil {
		log.Printf("reset password rate limit error: %v", err)
		return nil
	}

	if count == 1 {
		_ = s.verificationRepo.Redis.Expire(ctx, key, resetPasswordWindow).Err()
	}

	if count > resetPasswordMaxAttempts {
		return apperrors.ErrRateLimited
	}

	return nil
}

func (s *AuthService) ResetPassword(token string, req authdto.ResetPasswordRequest, ipAddress string) error {
	if err := s.checkResetPasswordRateLimit(ipAddress); err != nil {
		return err
	}

	// 1. JWT validity check (signature + expiry)
	claims, err := kycsvc.ValidateResetPasswordToken(token)
	if err != nil {
		return errors.New("invalid or expired reset link")
	}

	userID, ok := claims["user_id"].(string)
	if !ok || userID == "" {
		return errors.New("invalid reset token payload")
	}

	// 2. Single-use check — token must exist in Redis
	ctx := context.Background()
	resetKey := "password_reset:" + token
	storedUserID, err := s.verificationRepo.Redis.Get(ctx, resetKey).Result()
	if err != nil {
		// Token either never issued or already consumed
		return errors.New("invalid or already used reset link")
	}
	if storedUserID != userID {
		return errors.New("invalid reset link")
	}

	// 3. User must still exist (avoid silent no-op on deleted users)
	user, err := s.userRepo.GetUserByID(userID)
	if err != nil {
		return errors.New("invalid reset link")
	}

	// 4. New password must differ from current
	if utils.CheckPassword(req.NewPassword, user.PasswordHash) {
		return errors.New("new password must be different from current password")
	}

	// 5. Hash the new password
	hashedPassword, err := utils.HashPassword(req.NewPassword)
	if err != nil {
		return err
	}

	// 6. Consume the token FIRST — single-use enforcement before any state
	// change (if the Del fails, abort; the user can retry with a fresh link)
	if err := s.verificationRepo.Redis.Del(ctx, resetKey).Err(); err != nil {
		return errors.New("failed to process reset, please try again")
	}

	// 7. Update password + revoke all sessions atomically
	if err := s.userRepo.WithTransaction(func(txRepo authrepo.UserRepository) error {
		if err := txRepo.UpdatePassword(userID, hashedPassword); err != nil {
			return err
		}
		return txRepo.RevokeAllSessions(userID)
	}); err != nil {
		return err
	}

	// 8. H4: mark all access tokens issued before now as revoked
	_ = s.verificationRepo.Redis.Set(ctx, "user_revoked_before:"+userID, time.Now().Unix(), utils.AccessTokenTTL).Err()

	return nil
}

func (s *AuthService) ChangePassword(userID string, sessionID string, req authdto.ChangePasswordRequest) error {
	// 1. Confirm password must match new password
	if req.NewPassword != req.ConfirmPassword {
		return errors.New("new password and confirm password do not match")
	}

	user, err := s.userRepo.GetUserByID(userID)
	if err != nil {
		return errors.New("user not found")
	}

	if !utils.CheckPassword(req.OldPassword, user.PasswordHash) {
		return errors.New("old password is incorrect")
	}

	// New password must differ from old
	if req.OldPassword == req.NewPassword {
		return errors.New("new password must be different from old password")
	}

	hashedPassword, err := utils.HashPassword(req.NewPassword)
	if err != nil {
		return err
	}

	// Revoke all OTHER sessions — keep current session alive
	currentSessionUUID, err := uuid.Parse(sessionID)
	if err != nil {
		return errors.New("invalid session")
	}

	// AUTH-101: the password write and the session revoke share one
	// transaction, so a failed revoke cannot leave the new password live while
	// old sessions are still active.
	if err := s.userRepo.WithTransaction(func(txRepo authrepo.UserRepository) error {
		if err := txRepo.UpdatePassword(user.ID.String(), hashedPassword); err != nil {
			return err
		}
		return txRepo.RevokeOtherSessions(user.ID.String(), currentSessionUUID)
	}); err != nil {
		return err
	}

	return nil
}

func (s *AuthService) BlacklistAccessToken(accessToken string) error {
	claims, err := utils.ParseAccessTokenUnverifiedExpiry(accessToken)
	if err != nil {
		return err
	}

	if claims.ExpiresAt == nil {
		return nil
	}
	ttl := time.Until(claims.ExpiresAt.Time)
	if ttl <= 0 {
		return nil
	}
	return s.blacklistRepo.Blacklist(utils.HashToken(accessToken), ttl)
}

func (s *AuthService) SetAccountTypeAuthenticated(userID string, accountType models.AccountType) (*models.User, error) {
	validTypes := map[models.AccountType]bool{
		models.AccountTypeIndividual:  true,
		models.AccountTypeAgencyAdmin: true,
		models.AccountTypeClientAdmin: true,
	}
	if !validTypes[accountType] {
		return nil, errors.New("invalid account type")
	}

	err := s.userRepo.WithTransaction(func(txRepo authrepo.UserRepository) error {
		set, err := txRepo.SetAccountTypeIfUnset(userID, accountType)
		if err != nil {
			return err
		}
		if !set {
			// AUTH-102: account type is immutable once chosen.
			return apperrors.ErrAccountTypeAlreadySet
		}
		// ✅ +20 points for the first (and only) account-type selection
		if err := txRepo.AddUserPoints(userID, 20); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	return s.userRepo.GetUserByID(userID)
}
