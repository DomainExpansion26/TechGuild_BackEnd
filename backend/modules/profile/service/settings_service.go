package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"techguild-backend/apperrors"
	appcloudinary "techguild-backend/integrations/cloudinary"
	mailer "techguild-backend/integrations/mailer"
	authrepo "techguild-backend/modules/auth/repository"
	kycsvc "techguild-backend/modules/kyc/service"
	profiledto "techguild-backend/modules/profile/dto"
	"time"

	"techguild-backend/database/postgres"
	"techguild-backend/models"
	"techguild-backend/utils"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

// revokeSessionsInRedis marks sessions as revoked so middleware rejects their
// access tokens immediately. Key/value/TTL match auth_service.go.
func revokeSessionsInRedis(ids []uuid.UUID) {
	if postgres.RedisDB == nil {
		return
	}
	for _, id := range ids {
		if err := postgres.RedisDB.Set(context.Background(), "session_revoked:"+id.String(), "1", utils.AccessTokenTTL).Err(); err != nil {
			log.Printf("profile: failed to set session_revoked for session=%s: %v", id, err)
		}
	}
}

// revokeUserInRedis invalidates every access token issued before now for the
// user. middleware/auth.go compares this timestamp against claims.IssuedAt.
func revokeUserInRedis(userID string) {
	if postgres.RedisDB == nil {
		return
	}
	if err := postgres.RedisDB.Set(context.Background(), "user_revoked_before:"+userID, time.Now().Unix(), utils.AccessTokenTTL).Err(); err != nil {
		log.Printf("profile: failed to set user_revoked_before for user=%s: %v", userID, err)
	}
}

func (s *ProfileService) UpdateAccountSettings(userID string, req profiledto.UpdateAccountRequest, currentSessionID uuid.UUID) error {
	user, err := s.userRepo.GetUserByID(userID)
	if err != nil {
		return apperrors.ErrUserNotFound
	}

	if req.NewPassword == "" {
		return s.userRepo.UpdateUser(user)
	}

	if user.PasswordHash == "" {
		return apperrors.ErrPasswordNotSet
	}
	if !utils.CheckPassword(req.Password, user.PasswordHash) {
		return apperrors.ErrInvalidPassword
	}
	// bcrypt silently truncates at 72 bytes; Huma's maxLength counts runes, so
	// enforce the byte limit here as well.
	if len(req.NewPassword) > 72 || len(req.ConfirmPassword) > 72 {
		return fmt.Errorf("%w: password must be at most 72 bytes", apperrors.ErrValidation)
	}
	if req.NewPassword != req.ConfirmPassword {
		return fmt.Errorf("%w: new password and confirm password do not match", apperrors.ErrValidation)
	}
	if req.Password == req.NewPassword {
		return fmt.Errorf("%w: new password must be different from current password", apperrors.ErrValidation)
	}
	hashed, err := utils.HashPassword(req.NewPassword)
	if err != nil {
		log.Printf("UpdateAccountSettings: failed to hash password user=%s: %v", userID, err)
		return apperrors.ErrInternal
	}
	user.PasswordHash = hashed

	// Same convention as ChangePassword: the current session survives, every
	// other session is revoked in the DB and marked in Redis immediately.
	var revoked []uuid.UUID
	if err := s.userRepo.WithTransaction(func(txRepo authrepo.UserRepository) error {
		sessions, err := txRepo.GetSessionsByUserID(userID)
		if err != nil {
			return err
		}
		for _, session := range sessions {
			if session.ID != currentSessionID {
				revoked = append(revoked, session.ID)
			}
		}
		if err := txRepo.UpdateUser(user); err != nil {
			return err
		}
		return txRepo.RevokeOtherSessions(userID, currentSessionID)
	}); err != nil {
		log.Printf("UpdateAccountSettings: transaction failed user=%s: %v", userID, err)
		return apperrors.ErrInternal
	}

	revokeSessionsInRedis(revoked)
	return nil
}

func defaultNotificationSettings() profiledto.GetNotificationsResponse {
	enabled := profiledto.NotificationPreference{Email: true, Push: true}
	return profiledto.GetNotificationsResponse{
		NewProjectInvites:   enabled,
		ProposalAccepted:    enabled,
		ProjectMilestones:   enabled,
		ContractSigned:      enabled,
		NewMessages:         enabled,
		MessageMentions:     enabled,
		PaymentReceived:     enabled,
		InvoiceReminders:    enabled,
		PayoutStatusUpdates: enabled,
		NewReviewReceived:   enabled,
		TrustPointsUpdates:  enabled,
		ProductUpdatesTips:  enabled,
		WeeklyDigest:        enabled,
	}
}

func loadNotificationSettings(raw datatypes.JSON) profiledto.GetNotificationsResponse {
	settings := defaultNotificationSettings()
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &settings); err != nil {
			log.Printf("loadNotificationSettings: unmarshal failed: %v", err)
		}
	}
	return settings
}

func mergeNotificationPreference(dst *profiledto.NotificationPreference, patch *profiledto.NotificationPreferencePatch) {
	if patch == nil {
		return
	}
	if patch.Email != nil {
		dst.Email = *patch.Email
	}
	if patch.Push != nil {
		dst.Push = *patch.Push
	}
}

func (s *ProfileService) GetNotifications(userID string) (*profiledto.GetNotificationsResponse, error) {
	user, err := s.userRepo.GetUserByID(userID)
	if err != nil {
		return nil, apperrors.ErrUserNotFound
	}

	settings := loadNotificationSettings(user.NotificationPreferences)
	return &settings, nil
}

func (s *ProfileService) UpdateNotifications(userID string, req profiledto.UpdateNotificationsRequest) error {
	user, err := s.userRepo.GetUserByID(userID)
	if err != nil {
		return apperrors.ErrUserNotFound
	}

	settings := loadNotificationSettings(user.NotificationPreferences)
	mergeNotificationPreference(&settings.NewProjectInvites, req.NewProjectInvites)
	mergeNotificationPreference(&settings.ProposalAccepted, req.ProposalAccepted)
	mergeNotificationPreference(&settings.ProjectMilestones, req.ProjectMilestones)
	mergeNotificationPreference(&settings.ContractSigned, req.ContractSigned)
	mergeNotificationPreference(&settings.NewMessages, req.NewMessages)
	mergeNotificationPreference(&settings.MessageMentions, req.MessageMentions)
	mergeNotificationPreference(&settings.PaymentReceived, req.PaymentReceived)
	mergeNotificationPreference(&settings.InvoiceReminders, req.InvoiceReminders)
	mergeNotificationPreference(&settings.PayoutStatusUpdates, req.PayoutStatusUpdates)
	mergeNotificationPreference(&settings.NewReviewReceived, req.NewReviewReceived)
	mergeNotificationPreference(&settings.TrustPointsUpdates, req.TrustPointsUpdates)
	mergeNotificationPreference(&settings.ProductUpdatesTips, req.ProductUpdatesTips)
	mergeNotificationPreference(&settings.WeeklyDigest, req.WeeklyDigest)

	b, err := json.Marshal(settings)
	if err != nil {
		log.Printf("UpdateNotifications: marshal failed user=%s: %v", userID, err)
		return apperrors.ErrInternal
	}
	user.NotificationPreferences = datatypes.JSON(b)

	return s.userRepo.UpdateUser(user)
}

func defaultPrivacySettings() profiledto.GetPrivacySettingsResponse {
	return profiledto.GetPrivacySettingsResponse{
		ProfileVisibility:           "public",
		ShowEarnings:                true,
		ShowReviewCount:             true,
		ShowCompanyDetails:          true,
		ShowProjectHistory:          true,
		FinancialDataVisibility:     true,
		ShowOnlineStatus:            true,
		AppearInSearch:              true,
		AnalyticsUsageData:          true,
		PersonalisedRecommendations: true,
	}
}

func loadPrivacySettings(raw datatypes.JSON) profiledto.GetPrivacySettingsResponse {
	settings := defaultPrivacySettings()
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &settings); err != nil {
			log.Printf("loadPrivacySettings: unmarshal failed: %v", err)
		}
	}
	if settings.ProfileVisibility != "public" && settings.ProfileVisibility != "private" {
		settings.ProfileVisibility = "public"
	}
	return settings
}

func mergeOptionalBool(dst *bool, src *bool) {
	if src != nil {
		*dst = *src
	}
}

func (s *ProfileService) UpdatePrivacySettings(userID string, req profiledto.UpdatePrivacyRequest) error {
	user, err := s.userRepo.GetUserByID(userID)
	if err != nil {
		return apperrors.ErrUserNotFound
	}

	if user.AccountType == nil {
		return apperrors.ErrAccountTypeNotSet
	}

	if req.ProfileVisibility != "" && req.ProfileVisibility != "public" && req.ProfileVisibility != "private" {
		return fmt.Errorf("%w: profile_visibility must be public or private", apperrors.ErrValidation)
	}

	settings := loadPrivacySettings(user.PrivacySettings)

	if req.ProfileVisibility != "" {
		switch *user.AccountType {
		case models.AccountTypeIndividual:
			profile, err := s.userRepo.GetIndividualProfileByUserID(userID)
			if err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return apperrors.ErrProfileNotFound
				}
				log.Printf("UpdatePrivacySettings: failed to fetch individual profile for user=%s: %v", userID, err)
				return apperrors.ErrInternal
			}
			profile.ProfileVisibility = req.ProfileVisibility
			if err := s.userRepo.UpdateIndividualProfile(profile); err != nil {
				log.Printf("UpdatePrivacySettings: failed to save individual profile for user=%s: %v", userID, err)
				return apperrors.ErrInternal
			}

		case models.AccountTypeAgencyAdmin:
			profile, err := s.userRepo.GetAgencyProfileByUserID(userID)
			if err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return apperrors.ErrProfileNotFound
				}
				log.Printf("UpdatePrivacySettings: failed to fetch agency profile for user=%s: %v", userID, err)
				return apperrors.ErrInternal
			}
			profile.ProfileVisibility = req.ProfileVisibility
			if err := s.userRepo.UpdateAgencyProfile(profile); err != nil {
				log.Printf("UpdatePrivacySettings: failed to save agency profile for user=%s: %v", userID, err)
				return apperrors.ErrInternal
			}

		case models.AccountTypeClientAdmin:
			profile, err := s.userRepo.GetClientProfileByUserID(userID)
			if err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return apperrors.ErrProfileNotFound
				}
				log.Printf("UpdatePrivacySettings: failed to fetch client profile for user=%s: %v", userID, err)
				return apperrors.ErrInternal
			}
			profile.ProfileVisibility = req.ProfileVisibility
			if err := s.userRepo.UpdateClientProfile(profile); err != nil {
				log.Printf("UpdatePrivacySettings: failed to save client profile for user=%s: %v", userID, err)
				return apperrors.ErrInternal
			}

		default:
			return apperrors.ErrInvalidAccountType
		}
		settings.ProfileVisibility = req.ProfileVisibility
	}

	mergeOptionalBool(&settings.ShowEarnings, req.ShowEarnings)
	mergeOptionalBool(&settings.ShowReviewCount, req.ShowReviewCount)
	mergeOptionalBool(&settings.ShowCompanyDetails, req.ShowCompanyDetails)
	mergeOptionalBool(&settings.ShowProjectHistory, req.ShowProjectHistory)
	mergeOptionalBool(&settings.FinancialDataVisibility, req.FinancialDataVisibility)
	mergeOptionalBool(&settings.ShowOnlineStatus, req.ShowOnlineStatus)
	mergeOptionalBool(&settings.AppearInSearch, req.AppearInSearch)
	mergeOptionalBool(&settings.AnalyticsUsageData, req.AnalyticsUsageData)
	mergeOptionalBool(&settings.PersonalisedRecommendations, req.PersonalisedRecommendations)

	b, err := json.Marshal(settings)
	if err != nil {
		log.Printf("UpdatePrivacySettings: marshal failed user=%s: %v", userID, err)
		return apperrors.ErrInternal
	}
	user.PrivacySettings = datatypes.JSON(b)
	return s.userRepo.UpdateUser(user)
}

func (s *ProfileService) GetAccountSettings(userID string) (*profiledto.GetAccountSettingsResponse, error) {
	user, err := s.userRepo.GetUserByID(userID)
	if err != nil {
		return nil, apperrors.ErrUserNotFound
	}

	return &profiledto.GetAccountSettingsResponse{
		Email:         user.Email,
		EmailVerified: user.EmailVerified,
		HasPassword:   user.PasswordHash != "",
	}, nil
}

func (s *ProfileService) GetPrivacySettings(userID string) (*profiledto.GetPrivacySettingsResponse, error) {
	user, err := s.userRepo.GetUserByID(userID)
	if err != nil {
		return nil, apperrors.ErrUserNotFound
	}

	if user.AccountType == nil {
		return nil, apperrors.ErrAccountTypeNotSet
	}

	var visibility string

	switch *user.AccountType {
	case models.AccountTypeIndividual:
		profile, err := s.userRepo.GetIndividualProfileByUserID(userID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, apperrors.ErrProfileNotFound
			}
			log.Printf("GetPrivacySettings: failed to fetch individual profile for user=%s: %v", userID, err)
			return nil, apperrors.ErrInternal
		}
		visibility = profile.ProfileVisibility

	case models.AccountTypeAgencyAdmin:
		profile, err := s.userRepo.GetAgencyProfileByUserID(userID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, apperrors.ErrProfileNotFound
			}
			log.Printf("GetPrivacySettings: failed to fetch agency profile for user=%s: %v", userID, err)
			return nil, apperrors.ErrInternal
		}
		visibility = profile.ProfileVisibility

	case models.AccountTypeClientAdmin:
		profile, err := s.userRepo.GetClientProfileByUserID(userID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, apperrors.ErrProfileNotFound
			}
			log.Printf("GetPrivacySettings: failed to fetch client profile for user=%s: %v", userID, err)
			return nil, apperrors.ErrInternal
		}
		visibility = profile.ProfileVisibility

	default:
		return nil, apperrors.ErrInvalidAccountType
	}
	settings := loadPrivacySettings(user.PrivacySettings)
	if visibility != "" {
		settings.ProfileVisibility = visibility
	}
	return &settings, nil
}

func (s *ProfileService) ExportAccountData(userID string) (*profiledto.PrivacyExportResponse, error) {
	user, err := s.userRepo.GetUserByID(userID)
	if err != nil {
		return nil, apperrors.ErrUserNotFound
	}

	var accountType interface{}
	if user.AccountType != nil {
		accountType = string(*user.AccountType)
	}

	notificationSettings := loadNotificationSettings(user.NotificationPreferences)
	privacySettings := loadPrivacySettings(user.PrivacySettings)

	userMap := map[string]interface{}{
		"id":                       user.ID.String(),
		"first_name":               user.FirstName,
		"last_name":                user.LastName,
		"email":                    user.Email,
		"email_verified":           user.EmailVerified,
		"account_type":             accountType,
		"status":                   string(user.Status),
		"points":                   user.Points,
		"rank":                     user.Rank,
		"two_factor_enabled":       user.TwoFactorEnabled,
		"notification_preferences": notificationSettings,
		"privacy_settings":         privacySettings,
		"created_at":               user.CreatedAt,
		"updated_at":               user.UpdatedAt,
	}

	var profileMap map[string]interface{}
	if user.AccountType != nil {
		var profileData interface{}
		switch *user.AccountType {
		case models.AccountTypeIndividual:
			profile, err := s.userRepo.GetIndividualProfileByUserID(userID)
			if err == nil {
				profileData = profile
			} else if !errors.Is(err, gorm.ErrRecordNotFound) {
				log.Printf("ExportAccountData: failed to fetch individual profile for user=%s: %v", userID, err)
				return nil, apperrors.ErrInternal
			}
		case models.AccountTypeAgencyAdmin:
			profile, err := s.userRepo.GetAgencyProfileByUserID(userID)
			if err == nil {
				profileData = profile
			} else if !errors.Is(err, gorm.ErrRecordNotFound) {
				log.Printf("ExportAccountData: failed to fetch agency profile for user=%s: %v", userID, err)
				return nil, apperrors.ErrInternal
			}
		case models.AccountTypeClientAdmin:
			profile, err := s.userRepo.GetClientProfileByUserID(userID)
			if err == nil {
				profileData = profile
			} else if !errors.Is(err, gorm.ErrRecordNotFound) {
				log.Printf("ExportAccountData: failed to fetch client profile for user=%s: %v", userID, err)
				return nil, apperrors.ErrInternal
			}
		}
		if profileData != nil {
			raw, err := json.Marshal(profileData)
			if err != nil {
				log.Printf("ExportAccountData: failed to marshal profile for user=%s: %v", userID, err)
				return nil, apperrors.ErrInternal
			}
			if err := json.Unmarshal(raw, &profileMap); err != nil {
				log.Printf("ExportAccountData: failed to decode profile for user=%s: %v", userID, err)
				return nil, apperrors.ErrInternal
			}
		}
	}

	return &profiledto.PrivacyExportResponse{
		Message:     "Data export generated successfully",
		ExportedAt:  time.Now().UTC().Format(time.RFC3339),
		User:        userMap,
		Profile:     profileMap,
		Preferences: map[string]interface{}{"notifications": notificationSettings, "privacy": privacySettings},
	}, nil
}

const (
	emailChangeTokenTTL      = 30 * time.Minute
	emailChangeMaxAttempts   = 5
	emailChangeAttemptWindow = 5 * time.Minute
)

type emailChangeTokenPayload struct {
	UserID   string `json:"user_id"`
	OldEmail string `json:"old_email"`
	NewEmail string `json:"new_email"`
}

func emailChangeTokenKey(token string) string {
	return "email_change:" + token
}

func emailChangeUserKey(userID string) string {
	return "email_change:user:" + userID
}

func checkEmailChangeRateLimit(userID, ipAddress string) error {
	if postgres.RedisDB == nil {
		return nil
	}
	key := "email_change_attempts:" + userID + ":" + ipAddress
	count, err := postgres.RedisDB.Incr(context.Background(), key).Result()
	if err != nil {
		log.Printf("email change rate limit error: %v", err)
		return nil
	}
	if count == 1 {
		_ = postgres.RedisDB.Expire(context.Background(), key, emailChangeAttemptWindow).Err()
	}
	if count > emailChangeMaxAttempts {
		return apperrors.ErrRateLimited
	}
	return nil
}

func (s *ProfileService) sendEmailChangeVerification(email, token string) {
	if s.cfg == nil {
		return
	}
	if err := mailer.SendEmailChangeVerificationEmail(s.cfg, email, token); err != nil {
		log.Printf("RequestEmailChange: failed to send verification email to %s: %v", utils.RedactSensitiveData(email), err)
	}
}

func (s *ProfileService) RequestEmailChange(userID string, req profiledto.RequestEmailChangeRequest, ipAddress ...string) error {
	ip := ""
	if len(ipAddress) > 0 {
		ip = ipAddress[0]
	}
	if err := checkEmailChangeRateLimit(userID, ip); err != nil {
		return err
	}

	oldEmail := utils.NormalizeEmail(req.OldEmail)
	newEmail := utils.NormalizeEmail(req.NewEmail)
	if oldEmail == "" || newEmail == "" {
		return fmt.Errorf("%w: old_email and new_email are required", apperrors.ErrValidation)
	}

	user, err := s.userRepo.GetUserByID(userID)
	if err != nil {
		return apperrors.ErrUserNotFound
	}

	if utils.NormalizeEmail(user.Email) != oldEmail {
		return fmt.Errorf("%w: old email does not match current email", apperrors.ErrValidation)
	}
	if newEmail == oldEmail {
		return fmt.Errorf("%w: new email must be different from current email", apperrors.ErrValidation)
	}

	existing, err := s.userRepo.GetUserByEmail(newEmail)
	if err == nil && existing != nil {
		return fmt.Errorf("%w: email already exists", apperrors.ErrValidation)
	}
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		log.Printf("RequestEmailChange: failed to check existing email: %v", err)
		return apperrors.ErrInternal
	}

	if postgres.RedisDB == nil {
		log.Printf("RequestEmailChange: redis unavailable")
		return apperrors.ErrInternal
	}

	token, err := kycsvc.GenerateVerificationToken(userID)
	if err != nil {
		log.Printf("RequestEmailChange: failed to generate token: %v", err)
		return apperrors.ErrInternal
	}

	payload, err := json.Marshal(emailChangeTokenPayload{
		UserID:   userID,
		OldEmail: oldEmail,
		NewEmail: newEmail,
	})
	if err != nil {
		log.Printf("RequestEmailChange: failed to marshal token payload: %v", err)
		return apperrors.ErrInternal
	}

	ctx := context.Background()
	pipe := postgres.RedisDB.TxPipeline()
	oldToken, _ := postgres.RedisDB.Get(ctx, emailChangeUserKey(userID)).Result()
	if oldToken != "" {
		pipe.Del(ctx, emailChangeTokenKey(oldToken))
	}
	pipe.Set(ctx, emailChangeTokenKey(token), payload, emailChangeTokenTTL)
	pipe.Set(ctx, emailChangeUserKey(userID), token, emailChangeTokenTTL)
	if _, err := pipe.Exec(ctx); err != nil {
		log.Printf("RequestEmailChange: failed to store token: %v", err)
		return apperrors.ErrInternal
	}

	go s.sendEmailChangeVerification(newEmail, token)
	return nil
}

func (s *ProfileService) VerifyEmailChange(token string) error {
	token = strings.TrimSpace(token)
	if token == "" {
		return fmt.Errorf("%w: invalid or expired verification link", apperrors.ErrValidation)
	}
	if postgres.RedisDB == nil {
		log.Printf("VerifyEmailChange: redis unavailable")
		return apperrors.ErrInternal
	}

	ctx := context.Background()
	raw, err := postgres.RedisDB.Get(ctx, emailChangeTokenKey(token)).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return fmt.Errorf("%w: invalid or expired verification link", apperrors.ErrValidation)
		}
		log.Printf("VerifyEmailChange: failed to read token: %v", err)
		return apperrors.ErrInternal
	}

	var payload emailChangeTokenPayload
	if err := json.Unmarshal([]byte(raw), &payload); err != nil || payload.UserID == "" || payload.NewEmail == "" {
		_ = postgres.RedisDB.Del(ctx, emailChangeTokenKey(token)).Err()
		return fmt.Errorf("%w: invalid or expired verification link", apperrors.ErrValidation)
	}

	newEmail := utils.NormalizeEmail(payload.NewEmail)
	user, err := s.userRepo.GetUserByID(payload.UserID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("%w: invalid or expired verification link", apperrors.ErrValidation)
		}
		log.Printf("VerifyEmailChange: failed to load user=%s: %v", payload.UserID, err)
		return apperrors.ErrInternal
	}

	existing, err := s.userRepo.GetUserByEmail(newEmail)
	if err == nil && existing != nil && existing.ID != user.ID {
		return fmt.Errorf("%w: email already exists", apperrors.ErrValidation)
	}
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		log.Printf("VerifyEmailChange: failed to check existing email: %v", err)
		return apperrors.ErrInternal
	}

	user.Email = newEmail
	user.EmailVerified = true
	if err := s.userRepo.UpdateUser(user); err != nil {
		if utils.IsDuplicateKeyError(err) || errors.Is(err, gorm.ErrDuplicatedKey) {
			return fmt.Errorf("%w: email already exists", apperrors.ErrValidation)
		}
		log.Printf("VerifyEmailChange: failed to update user=%s: %v", payload.UserID, err)
		return apperrors.ErrInternal
	}

	pipe := postgres.RedisDB.TxPipeline()
	pipe.Del(ctx, emailChangeTokenKey(token))
	if currentToken, err := postgres.RedisDB.Get(ctx, emailChangeUserKey(payload.UserID)).Result(); err == nil && currentToken == token {
		pipe.Del(ctx, emailChangeUserKey(payload.UserID))
	}
	if _, err := pipe.Exec(ctx); err != nil {
		log.Printf("VerifyEmailChange: failed to delete token key: %v", err)
	}
	return nil
}

func (s *ProfileService) DeactivateAccount(userID string, req profiledto.DeactivateAccountRequest) error {
	if !req.Confirmation {
		return fmt.Errorf("%w: confirmation must be true", apperrors.ErrValidation)
	}

	user, err := s.userRepo.GetUserByID(userID)
	if err != nil {
		return apperrors.ErrUserNotFound
	}

	if err := requireReauthForSensitiveAction(user, req.Password); err != nil {
		return err
	}

	user.Status = models.StatusDeactivated
	deletionDate := time.Now().Add(30 * 24 * time.Hour)
	user.ScheduledDeletionDate = &deletionDate

	if err := s.userRepo.WithTransaction(func(txRepo authrepo.UserRepository) error {
		if err := txRepo.UpdateUser(user); err != nil {
			return err
		}
		return txRepo.RevokeAllSessions(userID)
	}); err != nil {
		log.Printf("DeactivateAccount: transaction failed user=%s: %v", userID, err)
		return apperrors.ErrInternal
	}

	revokeUserInRedis(userID)
	return nil
}

func (s *ProfileService) GetSessions(
	userID string,
	currentSessionID uuid.UUID,
) (*profiledto.GetSessionsResponse, error) {

	_, err := s.userRepo.GetUserByID(userID)
	if err != nil {
		return nil, apperrors.ErrUserNotFound
	}

	sessions, err := s.userRepo.GetSessionsByUserID(userID)
	if err != nil {
		log.Printf(
			"GetSessions: failed to fetch sessions for user=%s: %v",
			userID,
			err,
		)
		return nil, apperrors.ErrInternal
	}

	response := &profiledto.GetSessionsResponse{
		Sessions: make([]profiledto.SessionResponse, 0, len(sessions)),
	}

	for _, session := range sessions {
		response.Sessions = append(response.Sessions, profiledto.SessionResponse{
			ID:           session.ID.String(),
			Device:       session.Device,
			IPAddress:    session.IPAddress,
			UserAgent:    session.UserAgent,
			LastActiveAt: session.UpdatedAt,
			CreatedAt:    session.CreatedAt,
			IsCurrent:    session.ID == currentSessionID,
		})
	}

	return response, nil
}

func (s *ProfileService) RevokeSession(userID string, currentSessionID uuid.UUID, sessionID string) error {
	_, err := s.userRepo.GetUserByID(userID)
	if err != nil {
		return apperrors.ErrUserNotFound
	}

	sessionUUID, err := uuid.Parse(sessionID)
	if err != nil {
		return apperrors.ErrValidation
	}

	if sessionUUID == currentSessionID {
		return fmt.Errorf("%w: cannot revoke your current session, sign out instead", apperrors.ErrForbidden)
	}

	session, err := s.userRepo.GetSessionByID(sessionUUID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return apperrors.ErrSessionNotFound
		}

		return apperrors.ErrInternal
	}

	if session.UserID.String() != userID {
		return apperrors.ErrSessionNotFound
	}

	if err := s.userRepo.RevokeSessionByID(sessionUUID); err != nil {
		log.Printf(
			"RevokeSession: failed to revoke session=%s user=%s: %v",
			sessionID,
			userID,
			err,
		)
		return apperrors.ErrInternal
	}

	revokeSessionsInRedis([]uuid.UUID{sessionUUID})
	return nil
}

func (s *ProfileService) SignOutOtherSessions(userID string, currentSessionID uuid.UUID) error {
	_, err := s.userRepo.GetUserByID(userID)
	if err != nil {
		return apperrors.ErrUserNotFound
	}

	sessions, err := s.userRepo.GetSessionsByUserID(userID)
	if err != nil {
		log.Printf("SignOutOtherSessions: failed to list sessions user=%s: %v", userID, err)
		return apperrors.ErrInternal
	}
	var revoked []uuid.UUID
	for _, session := range sessions {
		if session.ID != currentSessionID {
			revoked = append(revoked, session.ID)
		}
	}

	if err := s.userRepo.RevokeOtherSessions(userID, currentSessionID); err != nil {
		log.Printf("SignOutOtherSessions: failed for user=%s: %v", userID, err)
		return apperrors.ErrInternal
	}

	revokeSessionsInRedis(revoked)
	return nil
}

func (s *ProfileService) DeleteAccountPermanently(userID string, password string) error {
	user, err := s.userRepo.GetUserByID(userID)
	if err != nil {
		return apperrors.ErrUserNotFound
	}

	if err := requireReauthForSensitiveAction(user, password); err != nil {
		return err
	}

	// PROFILE-101: purge the profile's Cloudinary assets and profile row before
	// the user row is deleted, mirroring the scheduled-deletion cleanup in
	// jobs/cleanup_job.go so both deletion paths behave the same.
	s.purgeDeletedAccountProfile(user)

	if err := s.userRepo.WithTransaction(func(txRepo authrepo.UserRepository) error {
		if err := txRepo.RevokeAllSessions(userID); err != nil {
			return err
		}
		return txRepo.DeleteUser(userID)
	}); err != nil {
		log.Printf("DeleteAccountPermanently: transaction failed user=%s: %v", userID, err)
		return apperrors.ErrInternal
	}

	revokeUserInRedis(userID)
	return nil
}

// requireReauthForSensitiveAction enforces re-authentication before a destructive
// account action. Password accounts must present their password; OAuth-only
// accounts (no password hash) are allowed through on the strength of their
// authenticated OAuth session, which the controller has already verified belongs
// to this user. Any other empty-password account is refused.
func requireReauthForSensitiveAction(user *models.User, password string) error {
	if user.PasswordHash != "" {
		if !utils.CheckPassword(password, user.PasswordHash) {
			return apperrors.ErrInvalidPassword
		}
		return nil
	}
	if user.OAuthProvider != nil && *user.OAuthProvider != "" &&
		user.OAuthID != nil && *user.OAuthID != "" {
		return nil
	}
	return apperrors.ErrPasswordNotSet
}

// purgeDeletedAccountProfile removes the Cloudinary assets referenced by the
// user's profile and hard-deletes the profile row. Assets are deleted with the
// same resource type they were uploaded with (avatar/logo "image", resume
// "raw"). Best-effort: a Cloudinary failure must not block the deletion.
func (s *ProfileService) purgeDeletedAccountProfile(user *models.User) {
	if user == nil || user.AccountType == nil {
		return
	}

	userID := user.ID.String()

	switch *user.AccountType {
	case models.AccountTypeIndividual:
		profile, err := s.userRepo.GetIndividualProfileByUserID(userID)
		if err != nil {
			return
		}
		if publicID := appcloudinary.ExtractCloudinaryPublicID(profile.AvatarURL); publicID != "" {
			_ = cloudinaryDeleteFunc(publicID, "image")
		}
		if publicID := appcloudinary.ExtractCloudinaryPublicID(profile.CoverURL); publicID != "" {
			_ = cloudinaryDeleteFunc(publicID, "image")
		}
		if publicID := appcloudinary.ExtractCloudinaryPublicID(profile.ResumeURL); publicID != "" {
			_ = cloudinaryDeleteFunc(publicID, "raw")
		}
		postgres.DB.Unscoped().Delete(profile)

	case models.AccountTypeAgencyAdmin:
		profile, err := s.userRepo.GetAgencyProfileByUserID(userID)
		if err != nil {
			return
		}
		if publicID := appcloudinary.ExtractCloudinaryPublicID(profile.LogoURL); publicID != "" {
			_ = cloudinaryDeleteFunc(publicID, "image")
		}
		postgres.DB.Unscoped().Delete(profile)

	case models.AccountTypeClientAdmin:
		profile, err := s.userRepo.GetClientProfileByUserID(userID)
		if err != nil {
			return
		}
		if publicID := appcloudinary.ExtractCloudinaryPublicID(profile.LogoURL); publicID != "" {
			_ = cloudinaryDeleteFunc(publicID, "image")
		}
		postgres.DB.Unscoped().Delete(profile)
	}
}
