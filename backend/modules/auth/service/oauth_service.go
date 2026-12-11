package service

import (
	"errors"
	"strings"
	authdto "techguild-backend/modules/auth/dto"
	authrepo "techguild-backend/modules/auth/repository"
	"time"

	"techguild-backend/models"
	"techguild-backend/utils"

	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

type OAuthService struct {
	userRepo authrepo.UserRepository
	tfaRepo  authrepo.TwoFactorRepository
	redis    *redis.Client
}

func NewOAuthService(redisClient *redis.Client) *OAuthService {
	return &OAuthService{
		userRepo: authrepo.NewUserRepository(),
		tfaRepo:  authrepo.NewTwoFactorRepository(),
		redis:    redisClient,
	}
}

func stringPtr(s string) *string {
	return &s
}

// checkTwoFactor returns (temporaryToken, requiresTwoFactor, error).
// FAILS CLOSED: any real DB error is returned as error, not treated as "no 2FA".
func (s *OAuthService) checkTwoFactor(user *models.User) (string, bool, error) {
	if !user.TwoFactorEnabled {
		return "", false, nil
	}

	record, err := s.tfaRepo.GetByUserID(user.ID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", false, nil
		}
		return "", false, err
	}
	if record.Status != models.TwoFAStatusEnabled {
		return "", false, nil
	}

	tempToken, err := utils.GenerateTemporary2FAToken(user.ID.String())
	if err != nil {
		return "", false, err
	}
	return tempToken, true, nil
}

func splitName(fullName string) (string, string) {
	firstName := fullName
	lastName := ""
	if parts := strings.Split(fullName, " "); len(parts) > 1 {
		firstName = parts[0]
		lastName = strings.Join(parts[1:], " ")
	}
	return firstName, lastName
}

// linkOAuthIdentity binds the incoming provider identity to the account the
// first time it is linked. Once an identity exists it must match exactly — a
// different provider/subject is rejected and never overwrites the stored one
// (AUTH-103).
func linkOAuthIdentity(user *models.User, provider, subject string) error {
	if user.OAuthID == nil {
		user.OAuthProvider = stringPtr(provider)
		user.OAuthID = stringPtr(subject)
		return nil
	}
	if user.OAuthProvider == nil || *user.OAuthProvider != provider || *user.OAuthID != subject {
		return errors.New("oauth identity does not match this account")
	}
	return nil
}

func (s *OAuthService) GoogleLogin(req authdto.GoogleLoginRequest, device, ipAddress, userAgent string) (*authdto.GoogleLoginResponse, string, error) {

	req.Email = utils.NormalizeEmail(req.Email)

	user, err := s.userRepo.GetUserByEmail(req.Email)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, "", errors.New("something went wrong please try again")
	}

	if user == nil {
		firstName, lastName := splitName(req.FullName)

		newUser := &models.User{
			Email:         req.Email,
			FirstName:     firstName,
			LastName:      lastName,
			PasswordHash:  "",
			Status:        models.StatusActive,
			EmailVerified: true,
			OAuthProvider: stringPtr("google"),
			OAuthID:       stringPtr(req.GoogleID),
		}

		err = s.userRepo.CreateUser(newUser)
		if err != nil {
			if utils.IsDuplicateKeyError(err) {
				// race: someone else created this user between our GetUserByEmail and CreateUser.
				// self-heal by re-fetching instead of erroring.
				user, err = s.userRepo.GetUserByEmail(req.Email)
				if err != nil {
					return nil, "", errors.New("something went wrong please try again")
				}
			} else {
				return nil, "", err
			}
		} else {
			// AUTH-103: no IndividualProfile here — the profile row is created
			// only after the account type is selected.
			user = newUser
		}
	}

	// user now guaranteed non-nil (new, raced-and-refetched, or pre-existing)
	// M2: an email-owned account must not be silently claimed by OAuth —
	// require the user to sign in with their password first
	if user.OAuthID == nil && user.PasswordHash != "" {
		return nil, "", errors.New("an account with this email already exists; please sign in with your password first")
	}
	if err := linkOAuthIdentity(user, "google", req.GoogleID); err != nil {
		return nil, "", err
	}
	if !user.EmailVerified {
		user.EmailVerified = true
	}
	if user.Status == models.StatusPendingDeletion || user.Status == models.StatusDeactivated {
		user.Status = models.StatusActive
		user.ScheduledDeletionDate = nil
	}
	if err := s.userRepo.UpdateUser(user); err != nil {
		return nil, "", err
	}
	if user.Status != models.StatusActive {
		return nil, "", errors.New("user account is not active")
	}

	requiresAccountType := user.AccountType == nil || *user.AccountType == ""

	oauthUser := &authdto.OAuthUser{
		ID:    user.ID.String(),
		Email: user.Email,
		Name:  user.FirstName + " " + user.LastName,
	}
	if user.AccountType != nil {
		oauthUser.Role = string(*user.AccountType)
	}

	tempToken, requires2FA, err := s.checkTwoFactor(user)
	if err != nil {
		return nil, "", err
	}
	if requires2FA {
		return &authdto.GoogleLoginResponse{
			Message:             "2FA verification required",
			RequiresTwoFactor:   true,
			TemporaryToken:      tempToken,
			RequiresAccountType: requiresAccountType,
			User:                oauthUser,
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
		ExpiresAt:    time.Now().Add(utils.RefreshTokenTTL),
		IsRevoked:    false,
	}
	if err := s.userRepo.CreateSession(session); err != nil {
		return nil, "", errors.New("failed to create session")
	}

	accessToken, err := utils.GenerateAccessToken(user.ID.String(), session.ID.String())
	if err != nil {
		return nil, "", err
	}

	return &authdto.GoogleLoginResponse{
		Message:             "Google login successful",
		AccessToken:         accessToken,
		ExpiresIn:           int(utils.AccessTokenTTL.Seconds()),
		RequiresAccountType: requiresAccountType,
		User:                oauthUser,
	}, refreshToken, nil
}

func (s *OAuthService) GitHubLogin(req authdto.GitHubLoginRequest, device, ipAddress, userAgent string) (*authdto.GitHubLoginResponse, string, error) {

	req.Email = utils.NormalizeEmail(req.Email)

	user, err := s.userRepo.GetUserByEmail(req.Email)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, "", errors.New("something went wrong please try again")
	}

	if user == nil {
		firstName, lastName := splitName(req.FullName)

		newUser := &models.User{
			Email:         req.Email,
			FirstName:     firstName,
			LastName:      lastName,
			PasswordHash:  "",
			Status:        models.StatusActive,
			EmailVerified: true,
			OAuthProvider: stringPtr("github"),
			OAuthID:       stringPtr(req.GitHubID),
		}

		err = s.userRepo.CreateUser(newUser)
		if err != nil {
			if utils.IsDuplicateKeyError(err) {
				user, err = s.userRepo.GetUserByEmail(req.Email)
				if err != nil {
					return nil, "", errors.New("something went wrong please try again")
				}
			} else {
				return nil, "", err
			}
		} else {
			// AUTH-103: no IndividualProfile here — the profile row is created
			// only after the account type is selected.
			user = newUser
		}
	}

	// M2: an email-owned account must not be silently claimed by OAuth —
	// require the user to sign in with their password first
	if user.OAuthID == nil && user.PasswordHash != "" {
		return nil, "", errors.New("an account with this email already exists; please sign in with your password first")
	}
	if err := linkOAuthIdentity(user, "github", req.GitHubID); err != nil {
		return nil, "", err
	}
	if !user.EmailVerified {
		user.EmailVerified = true
	}
	if user.Status == models.StatusPendingDeletion || user.Status == models.StatusDeactivated {
		user.Status = models.StatusActive
		user.ScheduledDeletionDate = nil
	}
	if err := s.userRepo.UpdateUser(user); err != nil {
		return nil, "", err
	}
	if user.Status != models.StatusActive {
		return nil, "", errors.New("user account is not active")
	}

	requiresAccountType := user.AccountType == nil || *user.AccountType == ""

	oauthUser := &authdto.OAuthUser{
		ID:    user.ID.String(),
		Email: user.Email,
		Name:  user.FirstName + " " + user.LastName,
	}
	if user.AccountType != nil {
		oauthUser.Role = string(*user.AccountType)
	}

	tempToken, requires2FA, err := s.checkTwoFactor(user)
	if err != nil {
		return nil, "", err
	}
	if requires2FA {
		return &authdto.GitHubLoginResponse{
			Message:             "2FA verification required",
			RequiresTwoFactor:   true,
			TemporaryToken:      tempToken,
			RequiresAccountType: requiresAccountType,
			User:                oauthUser,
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
		ExpiresAt:    time.Now().Add(utils.RefreshTokenTTL),
		IsRevoked:    false,
	}
	if err := s.userRepo.CreateSession(session); err != nil {
		return nil, "", errors.New("failed to create session")
	}

	accessToken, err := utils.GenerateAccessToken(user.ID.String(), session.ID.String())
	if err != nil {
		return nil, "", err
	}

	return &authdto.GitHubLoginResponse{
		Message:             "GitHub login successful",
		AccessToken:         accessToken,
		ExpiresIn:           int(utils.AccessTokenTTL.Seconds()),
		RequiresAccountType: requiresAccountType,
		User:                oauthUser,
	}, refreshToken, nil
}
