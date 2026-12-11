package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"mime/multipart"
	"regexp"
	"strings"
	"techguild-backend/apperrors"
	appcloudinary "techguild-backend/integrations/cloudinary"
	cloudinary "techguild-backend/integrations/cloudinary"
	mailer "techguild-backend/integrations/mailer"
	authrepo "techguild-backend/modules/auth/repository"
	profiledto "techguild-backend/modules/profile/dto"
	"time"

	"techguild-backend/config"
	"techguild-backend/database/postgres"
	"techguild-backend/models"
	"techguild-backend/utils"

	"github.com/google/uuid"
	gonanoid "github.com/matoous/go-nanoid/v2"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

const maxSlugRetries = 3

// cloudinaryDeleteFunc is an indirection over cloudinary.DeleteFromCloudinary so
// tests can observe the exact public id + resource type of every delete without
// hitting the real Cloudinary API (same pattern as the KYC cleanup job).
var cloudinaryDeleteFunc = cloudinary.DeleteFromCloudinary

type ProfileService struct {
	cfg      *config.Config
	userRepo authrepo.UserRepository
}

func NewProfileService(cfg *config.Config) *ProfileService {
	return &ProfileService{
		cfg:      cfg,
		userRepo: authrepo.NewUserRepository(),
	}
}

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

// ================= INDIVIDUAL =================
func (s *ProfileService) CreateIndividualProfile(userID string, req profiledto.CreateIndividualProfileRequest) (string, error) {
	user, err := s.userRepo.GetUserByID(userID)
	if err != nil {
		return "", apperrors.ErrUserNotFound
	}

	if user.AccountType == nil || *user.AccountType != models.AccountTypeIndividual {
		return "", apperrors.ErrForbidden
	}

	_, err = s.userRepo.GetIndividualProfileByUserID(userID)
	if err == nil {
		return "", apperrors.ErrProfileAlreadyExists
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return "", err
	}

	profile := &models.IndividualProfile{UserID: user.ID, ProfileVisibility: "public"}
	profile.Phone = utils.NormalizeOptionalPhone(req.Phone)

	if err := applyIndividualFields(profile, profiledto.UpdateIndividualProfileRequest{
		Country:           req.Country,
		City:              req.City,
		TimeZone:          req.TimeZone,
		Headline:          req.Headline,
		Bio:               req.Bio,
		ExperienceLevel:   req.ExperienceLevel,
		Availability:      req.Availability,
		Skills:            req.Skills,
		ToolsTechnologies: req.ToolsTechnologies,
		ServiceCategories: req.ServiceCategories,
		PortfolioURL:      req.PortfolioURL,
		AvatarURL:         req.AvatarURL,
		GithubURL:         req.GithubURL,
		LinkedinURL:       req.LinkedinURL,
		DateOfBirth:       req.DateOfBirth,
		Gender:            req.Gender,
		PreferredLanguage: req.PreferredLanguage,
		TermsConfirmed:    req.TermsConfirmed,
		ResumeURL:         req.ResumeURL,
	}); err != nil {
		return "", err
	}

	for attempt := 1; attempt <= maxSlugRetries; attempt++ {
		slug, err := s.generateUniqueSlug(user.FirstName + " " + user.LastName)
		if err != nil {
			return "", err
		}
		profile.PublicUrlSlug = slug

		err = s.userRepo.UpdateIndividualProfile(profile)
		if err == nil {
			s.checkAndActivateUser(userID)
			return profile.PublicUrlSlug, nil
		}

		constraint := utils.GetDuplicateKeyConstraint(err)
		switch {
		case constraint == "":
			log.Printf("profile save failed for user_id=%s: %v", userID, err)
			return "", apperrors.ErrInternal
		case strings.Contains(constraint, "phone"):
			return "", fmt.Errorf("%w: phone number already in use", apperrors.ErrValidation)
		case strings.Contains(constraint, "slug"), strings.Contains(constraint, "public_url"):
			log.Printf("slug collision for user_id=%s, retrying (attempt %d/%d)", userID, attempt, maxSlugRetries)
			continue // race condition on slug — retry with a fresh one
		default:
			log.Printf("profile save failed (unhandled constraint %s) for user_id=%s: %v", constraint, userID, err)
			return "", apperrors.ErrInternal
		}
	}

	return "", fmt.Errorf("%w: unable to create a unique profile URL, please try again", apperrors.ErrValidation)
}

func (s *ProfileService) UpdateIndividualProfile(userID string, req profiledto.UpdateIndividualProfileRequest) (string, error) {
	user, err := s.userRepo.GetUserByID(userID)
	if err != nil {
		return "", apperrors.ErrUserNotFound
	}

	if user.AccountType == nil || *user.AccountType != models.AccountTypeIndividual {
		return "", apperrors.ErrForbidden
	}

	profile, err := s.userRepo.GetIndividualProfileByUserID(userID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", apperrors.ErrProfileNotFound
		}
		return "", err
	}

	if err := applyIndividualFields(profile, req); err != nil {
		return "", err
	}

	if err := s.userRepo.UpdateIndividualProfile(profile); err != nil {
		if utils.IsDuplicateKeyError(err) {
			return "", fmt.Errorf("%w: phone number already in use", apperrors.ErrValidation)
		}
		log.Printf("profile save failed for user_id=%s: %v", userID, err)
		return "", apperrors.ErrInternal
	}

	s.checkAndActivateUser(userID)
	return profile.PublicUrlSlug, nil
}

// applyIndividualFields selectively updates only the fields present (non-nil) in req.
func applyIndividualFields(profile *models.IndividualProfile, req profiledto.UpdateIndividualProfileRequest) error {
	if req.Phone != nil {
		profile.Phone = utils.NormalizeOptionalPhone(req.Phone)
	}
	if req.DateOfBirth != nil {
		t, err := time.Parse("2006-01-02", *req.DateOfBirth)
		if err != nil {
			return fmt.Errorf("%w: invalid date_of_birth format, expected YYYY-MM-DD", apperrors.ErrValidation)
		}
		profile.DateOfBirth = &t
	}
	if req.Gender != nil {
		profile.Gender = models.Gender(*req.Gender)
	}
	if req.AvatarURL != nil {
		profile.AvatarURL = *req.AvatarURL
	}
	if req.Bio != nil {
		profile.Bio = *req.Bio
	}
	if req.Country != nil {
		profile.Country = *req.Country
	}
	if req.City != nil {
		profile.City = *req.City
	}
	if req.Headline != nil {
		profile.Headline = *req.Headline
	}
	if req.PreferredLanguage != nil {
		profile.PreferredLanguage = *req.PreferredLanguage
	}
	if req.TimeZone != nil {
		profile.TimeZone = *req.TimeZone
	}
	if req.ExperienceLevel != nil {
		profile.ExperienceLevel = *req.ExperienceLevel
	}
	if req.Availability != nil {
		profile.Availability = *req.Availability
	}
	if req.Skills != nil {
		profile.Skills = *req.Skills
	}
	if req.ToolsTechnologies != nil {
		profile.ToolsTechnologies = *req.ToolsTechnologies
	}
	if req.ServiceCategories != nil {
		profile.ServiceCategories = *req.ServiceCategories
	}
	if req.PortfolioURL != nil {
		profile.PortfolioURL = *req.PortfolioURL
	}
	if req.GithubURL != nil {
		profile.GithubURL = *req.GithubURL
	}
	if req.LinkedinURL != nil {
		profile.LinkedinURL = *req.LinkedinURL
	}
	if req.ResumeURL != nil {
		profile.ResumeURL = *req.ResumeURL
	}
	if req.TermsConfirmed != nil {
		profile.TermsConfirmed = *req.TermsConfirmed
	}
	return nil
}

// ================= AGENCY =================

func (s *ProfileService) CreateAgencyProfile(userID string, req profiledto.CreateAgencyProfileRequest) (string, error) {
	user, err := s.userRepo.GetUserByID(userID)
	if err != nil {
		return "", apperrors.ErrUserNotFound
	}

	if user.AccountType == nil || *user.AccountType != models.AccountTypeAgencyAdmin {
		return "", apperrors.ErrForbidden
	}

	_, err = s.userRepo.GetAgencyProfileByUserID(userID)
	if err == nil {
		return "", apperrors.ErrProfileAlreadyExists
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return "", err
	}

	req.AgencyName = utils.NormalizeName(req.AgencyName)
	if req.AgencyName == "" {
		return "", fmt.Errorf("%w: agency_name is required to create a profile", apperrors.ErrValidation)
	}

	profile := &models.AgencyProfile{UserID: user.ID, ProfileVisibility: "public"}
	profile.AgencyName = req.AgencyName
	profile.Phone = utils.NormalizeOptionalPhone(req.Phone)

	applyAgencyFields(profile, profiledto.UpdateAgencyProfileRequest{
		LogoURL:         req.LogoURL,
		Description:     req.Description,
		WebsiteURL:      req.WebsiteURL,
		ServicesOffered: req.ServicesOffered,
		Industries:      req.Industries,
		TeamSize:        req.TeamSize,
		ContactName:     req.ContactName,
		Country:         req.Country,
		City:            req.City,
		TimeZone:        req.TimeZone,
	})

	for attempt := 1; attempt <= maxSlugRetries; attempt++ {
		slug, err := s.generateUniqueSlug(req.AgencyName) // FIXED: was user.FirstName+LastName — agency slug must come from the agency's own name
		if err != nil {
			return "", err
		}
		profile.PublicUrlSlug = slug

		err = s.userRepo.UpdateAgencyProfile(profile)
		if err == nil {
			s.checkAndActivateUser(userID)
			return profile.PublicUrlSlug, nil
		}

		constraint := utils.GetDuplicateKeyConstraint(err)
		switch {
		case constraint == "":
			log.Printf("profile save failed for user_id=%s: %v", userID, err)
			return "", apperrors.ErrInternal
		case strings.Contains(constraint, "phone"):
			return "", fmt.Errorf("%w: phone number already in use", apperrors.ErrValidation)
		case strings.Contains(constraint, "slug"), strings.Contains(constraint, "public_url"):
			log.Printf("slug collision for user_id=%s, retrying (attempt %d/%d)", userID, attempt, maxSlugRetries)
			continue // race condition on slug — retry with a fresh one
		default:
			log.Printf("profile save failed (unhandled constraint %s) for user_id=%s: %v", constraint, userID, err)
			return "", apperrors.ErrInternal
		}
	}

	return "", fmt.Errorf("%w: unable to create a unique profile URL, please try again", apperrors.ErrValidation)
}

func (s *ProfileService) UpdateAgencyProfile(userID string, req profiledto.UpdateAgencyProfileRequest) (string, error) {
	user, err := s.userRepo.GetUserByID(userID)
	if err != nil {
		return "", apperrors.ErrUserNotFound
	}

	if user.AccountType == nil || *user.AccountType != models.AccountTypeAgencyAdmin {
		return "", apperrors.ErrForbidden
	}

	profile, err := s.userRepo.GetAgencyProfileByUserID(userID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", apperrors.ErrProfileNotFound
		}
		return "", err
	}

	applyAgencyFields(profile, req)

	if err := s.userRepo.UpdateAgencyProfile(profile); err != nil {
		if utils.IsDuplicateKeyError(err) {
			return "", fmt.Errorf("%w: phone number already in use", apperrors.ErrValidation)
		}
		log.Printf("agency profile save failed for user_id=%s: %v", userID, err)
		return "", apperrors.ErrInternal
	}

	s.checkAndActivateUser(userID)
	return profile.PublicUrlSlug, nil
}

func applyAgencyFields(profile *models.AgencyProfile, req profiledto.UpdateAgencyProfileRequest) {
	if req.Phone != nil {
		profile.Phone = utils.NormalizeOptionalPhone(req.Phone)
	}
	if req.AgencyName != nil {
		if trimmed := utils.NormalizeName(*req.AgencyName); trimmed != "" {
			profile.AgencyName = trimmed
		}
	}
	if req.LogoURL != nil {
		profile.LogoURL = *req.LogoURL
	}
	if req.Description != nil {
		profile.Description = *req.Description
	}
	if req.WebsiteURL != nil {
		profile.WebsiteURL = *req.WebsiteURL
	}
	if req.ServicesOffered != nil {
		profile.ServicesOffered = *req.ServicesOffered
	}
	if req.Industries != nil {
		profile.Industries = *req.Industries
	}
	if req.TeamSize != nil {
		profile.TeamSize = *req.TeamSize
	}
	if req.ContactName != nil {
		profile.ContactName = *req.ContactName
	}
	if req.Country != nil {
		profile.Country = *req.Country
	}
	if req.City != nil {
		profile.City = *req.City
	}
	if req.TimeZone != nil {
		profile.TimeZone = *req.TimeZone
	}
}

// ================= CLIENT =================

func (s *ProfileService) CreateClientProfile(userID string, req profiledto.CreateClientProfileRequest) (string, error) {
	user, err := s.userRepo.GetUserByID(userID)
	if err != nil {
		return "", apperrors.ErrUserNotFound
	}

	if user.AccountType == nil || *user.AccountType != models.AccountTypeClientAdmin {
		return "", apperrors.ErrForbidden
	}

	_, err = s.userRepo.GetClientProfileByUserID(userID)
	if err == nil {
		return "", apperrors.ErrProfileAlreadyExists
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return "", err
	}

	req.CompanyName = utils.NormalizeName(req.CompanyName)
	if req.CompanyName == "" {
		return "", fmt.Errorf("%w: company_name is required to create a profile", apperrors.ErrValidation)
	}

	profile := &models.ClientProfile{UserID: user.ID, ProfileVisibility: "public"}
	profile.CompanyName = req.CompanyName
	profile.Phone = utils.NormalizeOptionalPhone(req.Phone)

	applyClientFields(profile, profiledto.UpdateClientProfileRequest{
		LogoURL:      req.LogoURL,
		Industry:     req.Industry,
		WebsiteURL:   req.WebsiteURL,
		ProjectTypes: req.ProjectTypes,
		BudgetRange:  req.BudgetRange,
		TeamSize:     req.TeamSize,
		Country:      req.Country,
		City:         req.City,
		TimeZone:     req.TimeZone,
	})

	for attempt := 1; attempt <= maxSlugRetries; attempt++ {
		slug, err := s.generateUniqueSlug(req.CompanyName)
		if err != nil {
			return "", err
		}
		profile.PublicUrlSlug = slug

		err = s.userRepo.UpdateClientProfile(profile)
		if err == nil {
			s.checkAndActivateUser(userID)
			return profile.PublicUrlSlug, nil
		}

		constraint := utils.GetDuplicateKeyConstraint(err)
		switch {
		case constraint == "":
			log.Printf("client profile save failed for user_id=%s: %v", userID, err)
			return "", apperrors.ErrInternal
		case strings.Contains(constraint, "phone"):
			return "", fmt.Errorf("%w: phone number already in use", apperrors.ErrValidation)
		case strings.Contains(constraint, "slug"), strings.Contains(constraint, "public_url"):
			log.Printf("slug collision for user_id=%s, retrying (attempt %d/%d)", userID, attempt, maxSlugRetries)
			continue
		default:
			log.Printf("client profile save failed (unhandled constraint %s) for user_id=%s: %v", constraint, userID, err)
			return "", apperrors.ErrInternal
		}
	}

	return "", fmt.Errorf("%w: unable to create a unique profile URL, please try again", apperrors.ErrValidation)
}

func (s *ProfileService) UpdateClientProfile(userID string, req profiledto.UpdateClientProfileRequest) (string, error) {
	user, err := s.userRepo.GetUserByID(userID)
	if err != nil {
		return "", apperrors.ErrUserNotFound
	}

	if user.AccountType == nil || *user.AccountType != models.AccountTypeClientAdmin {
		return "", apperrors.ErrForbidden
	}

	profile, err := s.userRepo.GetClientProfileByUserID(userID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", apperrors.ErrProfileNotFound
		}
		return "", err
	}

	applyClientFields(profile, req)

	if err := s.userRepo.UpdateClientProfile(profile); err != nil {
		if utils.IsDuplicateKeyError(err) {
			return "", fmt.Errorf("%w: phone number already in use", apperrors.ErrValidation)
		}
		log.Printf("client profile save failed for user_id=%s: %v", userID, err)
		return "", apperrors.ErrInternal
	}

	s.checkAndActivateUser(userID)
	return profile.PublicUrlSlug, nil
}

func applyClientFields(profile *models.ClientProfile, req profiledto.UpdateClientProfileRequest) {
	if req.Phone != nil {
		profile.Phone = utils.NormalizeOptionalPhone(req.Phone)
	}
	if req.CompanyName != nil {
		if trimmed := utils.NormalizeName(*req.CompanyName); trimmed != "" {
			profile.CompanyName = trimmed
		}
	}
	if req.LogoURL != nil {
		profile.LogoURL = *req.LogoURL
	}
	if req.Industry != nil {
		profile.Industry = *req.Industry
	}
	if req.WebsiteURL != nil {
		profile.WebsiteURL = *req.WebsiteURL
	}
	if req.ProjectTypes != nil {
		profile.ProjectTypes = *req.ProjectTypes
	}
	if req.BudgetRange != nil {
		profile.BudgetRange = *req.BudgetRange
	}
	if req.TeamSize != nil {
		profile.TeamSize = *req.TeamSize
	}
	if req.Country != nil {
		profile.Country = *req.Country
	}
	if req.City != nil {
		profile.City = *req.City
	}
	if req.TimeZone != nil {
		profile.TimeZone = *req.TimeZone
	}
}

// ================= SHARED HELPERS =================

func (s *ProfileService) checkAndActivateUser(userID string) {
	verification, err := s.userRepo.GetVerificationRecordByUserID(userID)
	if err != nil {
		// New users often have no verification record yet — skip silently.
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return
		}
		log.Printf("checkAndActivateUser: failed to load verification for user_id=%s: %v", userID, err)
		return
	}
	if verification == nil || verification.Status != models.VerificationApproved {
		return
	}
	if err := s.userRepo.UpdateUserStatus(userID, string(models.StatusActive)); err != nil {
		log.Printf("checkAndActivateUser: failed to activate user_id=%s: %v", userID, err)
	}
}

func (s *ProfileService) generateUniqueSlug(fullName string) (string, error) {
	baseSlug := slugify(fullName)

	if baseSlug == "" {
		baseSlug = "user"
	}

	// Attempt 1: clean name, no suffix.
	taken, err := s.isSlugTaken(baseSlug)
	if err != nil {
		return "", err
	}
	if !taken {
		return baseSlug, nil
	}

	// Attempt 2-6: sequential number suffix (e.g. fuzel-patel-2, fuzel-patel-3)
	for suffixNum := 2; suffixNum <= 6; suffixNum++ {
		candidate := fmt.Sprintf("%s-%d", baseSlug, suffixNum)
		taken, err := s.isSlugTaken(candidate)
		if err != nil {
			return "", err
		}
		if !taken {
			return candidate, nil
		}
	}

	// Fallback: random suffix
	for attempt := 0; attempt < 5; attempt++ {
		id, err := gonanoid.New(6)
		if err != nil {
			return "", err
		}
		candidate := baseSlug + "-" + id
		taken, err := s.isSlugTaken(candidate)
		if err != nil {
			return "", err
		}
		if !taken {
			return candidate, nil
		}
	}

	return "", errors.New("failed to generate unique slug after multiple attempts")
}

func slugify(input string) string {
	s := strings.ToLower(input)
	reg := regexp.MustCompile("[^a-z0-9]+")
	s = reg.ReplaceAllString(s, "-")
	return strings.Trim(s, "-")
}

func (s *ProfileService) GetMyProfile(userID string) (*profiledto.GetMyProfileResponse, error) {
	user, err := s.userRepo.GetUserByID(userID)
	if err != nil {
		return nil, apperrors.ErrUserNotFound
	}

	// Base response — user-level info always present, profile_completed=false by default.
	resp := &profiledto.GetMyProfileResponse{
		ProfileCompleted: false,
		User: profiledto.UserSummary{
			ID:            user.ID.String(),
			Email:         user.Email,
			FirstName:     user.FirstName,
			LastName:      user.LastName,
			EmailVerified: user.EmailVerified,
			Status:        string(user.Status),
			Points:        user.Points,
			Rank:          user.Rank,
		},
	}

	// No account type set yet — return partial response (user info only).
	if user.AccountType == nil {
		return resp, nil
	}

	resp.AccountType = string(*user.AccountType)

	// Fetch profile based on account type. Missing profile = partial response, not error.
	switch *user.AccountType {
	case models.AccountTypeIndividual:
		profile, err := s.userRepo.GetIndividualProfileByUserID(userID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return resp, nil // profile not created yet — partial
			}
			return nil, err
		}
		resp.Individual = s.buildMyIndividualProfile(profile)
		resp.ProfileCompleted = true

	case models.AccountTypeAgencyAdmin:
		profile, err := s.userRepo.GetAgencyProfileByUserID(userID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return resp, nil
			}
			return nil, err
		}
		resp.Agency = s.buildMyAgencyProfile(profile)
		resp.ProfileCompleted = true

	case models.AccountTypeClientAdmin:
		profile, err := s.userRepo.GetClientProfileByUserID(userID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return resp, nil
			}
			return nil, err
		}
		resp.Client = s.buildMyClientProfile(profile)
		resp.ProfileCompleted = true

	default:
		// Unknown account type — still return user info, don't blow up.
		return resp, nil
	}

	return resp, nil
}

func (s *ProfileService) buildMyIndividualProfile(profile *models.IndividualProfile) *profiledto.MyIndividualProfile {
	return &profiledto.MyIndividualProfile{
		PublicUrlSlug:     profile.PublicUrlSlug,
		Phone:             profile.Phone,
		DateOfBirth:       formatDate(profile.DateOfBirth),
		Gender:            string(profile.Gender),
		AvatarURL:         profile.AvatarURL,
		Bio:               profile.Bio,
		Country:           profile.Country,
		City:              profile.City,
		Headline:          profile.Headline,
		PreferredLanguage: profile.PreferredLanguage,
		TimeZone:          profile.TimeZone,
		CountryCode:       profile.CountryCode,
		ExperienceLevel:   profile.ExperienceLevel,
		Availability:      profile.Availability,
		Skills:            profile.Skills,
		ToolsTechnologies: profile.ToolsTechnologies,
		ServiceCategories: profile.ServiceCategories,
		PortfolioURL:      profile.PortfolioURL,
		GithubURL:         profile.GithubURL,
		LinkedinURL:       profile.LinkedinURL,
		ResumeURL:         profile.ResumeURL,
		ProfileVisibility: profile.ProfileVisibility,
	}
}

func (s *ProfileService) buildMyAgencyProfile(profile *models.AgencyProfile) *profiledto.MyAgencyProfile {
	return &profiledto.MyAgencyProfile{
		PublicUrlSlug:     profile.PublicUrlSlug,
		AgencyName:        profile.AgencyName,
		LogoURL:           profile.LogoURL,
		Description:       profile.Description,
		WebsiteURL:        profile.WebsiteURL,
		ServicesOffered:   profile.ServicesOffered,
		Industries:        profile.Industries,
		TeamSize:          profile.TeamSize,
		ContactName:       profile.ContactName,
		Phone:             profile.Phone,
		RegistrationNo:    profile.RegistrationNo,
		Country:           profile.Country,
		City:              profile.City,
		TimeZone:          profile.TimeZone,
		CountryCode:       profile.CountryCode,
		ProfileVisibility: profile.ProfileVisibility,
	}
}

func (s *ProfileService) buildMyClientProfile(profile *models.ClientProfile) *profiledto.MyClientProfile {
	return &profiledto.MyClientProfile{
		PublicUrlSlug:     profile.PublicUrlSlug,
		CompanyName:       profile.CompanyName,
		LogoURL:           profile.LogoURL,
		Industry:          profile.Industry,
		WebsiteURL:        profile.WebsiteURL,
		ProjectTypes:      profile.ProjectTypes,
		BudgetRange:       profile.BudgetRange,
		TeamSize:          profile.TeamSize,
		ContactName:       profile.ContactName,
		Phone:             profile.Phone,
		Country:           profile.Country,
		City:              profile.City,
		TimeZone:          profile.TimeZone,
		CountryCode:       profile.CountryCode,
		ProfileVisibility: profile.ProfileVisibility,
	}
}

// formatDate renders a time as YYYY-MM-DD to keep the public/API contract
// consistent with the accepted input format.
func formatDate(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format("2006-01-02")
}

func (s *ProfileService) DeleteAvatar(userID string) error {
	user, err := s.userRepo.GetUserByID(userID)
	if err != nil {
		return apperrors.ErrUserNotFound
	}
	if user.AccountType == nil || *user.AccountType != models.AccountTypeIndividual {
		return apperrors.ErrForbidden
	}

	profile, err := s.userRepo.GetIndividualProfileByUserID(userID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return apperrors.ErrProfileNotFound
		}
		return err
	}

	if profile.AvatarURL == "" {
		return apperrors.ErrNothingToDelete
	}

	publicID := appcloudinary.ExtractCloudinaryPublicID(profile.AvatarURL)
	if publicID != "" {
		_ = cloudinary.DeleteFromCloudinary(publicID, "image")
	}

	profile.AvatarURL = ""
	return s.userRepo.UpdateIndividualProfile(profile)
}

func (s *ProfileService) DeleteLogo(userID string) error {
	user, err := s.userRepo.GetUserByID(userID)
	if err != nil {
		return apperrors.ErrUserNotFound
	}

	if user.AccountType != nil && *user.AccountType == models.AccountTypeAgencyAdmin {
		profile, err := s.userRepo.GetAgencyProfileByUserID(userID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return apperrors.ErrProfileNotFound
			}
			return err
		}
		if profile.LogoURL == "" {
			return apperrors.ErrNothingToDelete
		}
		publicID := appcloudinary.ExtractCloudinaryPublicID(profile.LogoURL)
		if publicID != "" {
			_ = cloudinary.DeleteFromCloudinary(publicID, "image")
		}
		profile.LogoURL = ""
		return s.userRepo.UpdateAgencyProfile(profile)
	} else if user.AccountType != nil && *user.AccountType == models.AccountTypeClientAdmin {
		profile, err := s.userRepo.GetClientProfileByUserID(userID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return apperrors.ErrProfileNotFound
			}
			return err
		}
		if profile.LogoURL == "" {
			return apperrors.ErrNothingToDelete
		}
		publicID := appcloudinary.ExtractCloudinaryPublicID(profile.LogoURL)
		if publicID != "" {
			_ = cloudinary.DeleteFromCloudinary(publicID, "image")
		}
		profile.LogoURL = ""
		return s.userRepo.UpdateClientProfile(profile)
	}

	return apperrors.ErrForbidden
}

func (s *ProfileService) DeleteResume(userID string) error {
	user, err := s.userRepo.GetUserByID(userID)
	if err != nil {
		return apperrors.ErrUserNotFound
	}
	if user.AccountType == nil || *user.AccountType != models.AccountTypeIndividual {
		return apperrors.ErrForbidden
	}

	profile, err := s.userRepo.GetIndividualProfileByUserID(userID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return apperrors.ErrProfileNotFound
		}
		return err
	}

	if profile.ResumeURL == "" {
		return apperrors.ErrNothingToDelete
	}

	publicID := appcloudinary.ExtractCloudinaryPublicID(profile.ResumeURL)
	if publicID != "" {
		_ = cloudinary.DeleteFromCloudinary(publicID, "raw")
	}

	profile.ResumeURL = ""
	return s.userRepo.UpdateIndividualProfile(profile)
}

func (s *ProfileService) GetPublicProfile(slug string) (*profiledto.GetPublicProfileResponse, error) {
	// Individual
	if profile, err := s.userRepo.GetIndividualProfileBySlug(slug); err == nil {
		built, err := s.buildIndividualPublicProfileResponse(profile)
		if err != nil {
			return nil, err
		}
		return &profiledto.GetPublicProfileResponse{
			AccountType: "individual",
			Individual:  built,
		}, nil
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		log.Printf("GetPublicProfile: individual lookup failed for slug=%s: %v", slug, err)
		return nil, apperrors.ErrInternal
	}

	// Agency
	if profile, err := s.userRepo.GetAgencyProfileBySlug(slug); err == nil {
		built, err := s.buildAgencyPublicProfileResponse(profile)
		if err != nil {
			return nil, err
		}
		return &profiledto.GetPublicProfileResponse{
			AccountType: "agency",
			Agency:      built,
		}, nil
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		log.Printf("GetPublicProfile: agency lookup failed for slug=%s: %v", slug, err)
		return nil, apperrors.ErrInternal
	}

	// Client
	if profile, err := s.userRepo.GetClientProfileBySlug(slug); err == nil {
		built, err := s.buildClientPublicProfileResponse(profile)
		if err != nil {
			return nil, err
		}
		return &profiledto.GetPublicProfileResponse{
			AccountType: "client",
			Client:      built,
		}, nil
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		log.Printf("GetPublicProfile: client lookup failed for slug=%s: %v", slug, err)
		return nil, apperrors.ErrInternal
	}

	return nil, apperrors.ErrProfileNotFound
}

func (s *ProfileService) buildIndividualPublicProfileResponse(profile *models.IndividualProfile) (*profiledto.PublicIndividualProfile, error) {
	if profile.ProfileVisibility != "public" {
		return nil, apperrors.ErrProfilePrivate
	}

	user, err := s.userRepo.GetUserByID(profile.UserID.String())
	if err != nil {
		return nil, apperrors.ErrUserNotFound
	}

	resp := &profiledto.PublicIndividualProfile{
		FirstName:         user.FirstName,
		LastName:          user.LastName,
		AvatarURL:         profile.AvatarURL,
		Bio:               profile.Bio,
		Country:           profile.Country,
		Headline:          profile.Headline,
		PreferredLanguage: profile.PreferredLanguage,
		TimeZone:          profile.TimeZone,
		PublicUrlSlug:     profile.PublicUrlSlug,
		ExperienceLevel:   profile.ExperienceLevel,
		Availability:      profile.Availability,
		Skills:            profile.Skills,
		ToolsTechnologies: profile.ToolsTechnologies,
		ServiceCategories: profile.ServiceCategories,
		PortfolioURL:      profile.PortfolioURL,
		GithubURL:         profile.GithubURL,
		LinkedinURL:       profile.LinkedinURL,
		MemberSince:       user.CreatedAt.Format("January 2006"),
	}

	return resp, nil
}

func (s *ProfileService) buildAgencyPublicProfileResponse(profile *models.AgencyProfile) (*profiledto.PublicAgencyProfile, error) {
	if profile.ProfileVisibility != "public" { // ADDED — was missing, agency privacy leak
		return nil, apperrors.ErrProfilePrivate
	}

	user, err := s.userRepo.GetUserByID(profile.UserID.String())
	if err != nil {
		return nil, apperrors.ErrUserNotFound
	}

	return &profiledto.PublicAgencyProfile{
		FirstName:       user.FirstName,
		LastName:        user.LastName,
		AgencyName:      profile.AgencyName,
		LogoURL:         profile.LogoURL,
		Description:     profile.Description,
		WebsiteURL:      profile.WebsiteURL,
		ServicesOffered: profile.ServicesOffered,
		Industries:      profile.Industries,
		TeamSize:        profile.TeamSize,
		Country:         profile.Country,
		TimeZone:        profile.TimeZone,
		PublicUrlSlug:   profile.PublicUrlSlug,
		MemberSince:     user.CreatedAt.Format("January 2006"),
	}, nil
}

func (s *ProfileService) buildClientPublicProfileResponse(profile *models.ClientProfile) (*profiledto.PublicClientProfile, error) {
	if profile.ProfileVisibility != "public" { // ADDED — was missing, client privacy leak
		return nil, apperrors.ErrProfilePrivate
	}

	user, err := s.userRepo.GetUserByID(profile.UserID.String())
	if err != nil {
		return nil, apperrors.ErrUserNotFound
	}

	return &profiledto.PublicClientProfile{
		FirstName:     user.FirstName,
		LastName:      user.LastName,
		CompanyName:   profile.CompanyName,
		LogoURL:       profile.LogoURL,
		Industry:      profile.Industry,
		WebsiteURL:    profile.WebsiteURL,
		ProjectTypes:  profile.ProjectTypes,
		TeamSize:      profile.TeamSize,
		Country:       profile.Country,
		TimeZone:      profile.TimeZone,
		PublicUrlSlug: profile.PublicUrlSlug,
		MemberSince:   user.CreatedAt.Format("January 2006"),
	}, nil
}

func (s *ProfileService) GetUserPoints(userID string) (*profiledto.UserPointsResponse, error) {
	user, err := s.userRepo.GetUserByID(userID)
	if err != nil {
		return nil, apperrors.ErrUserNotFound
	}

	accountType := ""
	if user.AccountType != nil {
		accountType = string(*user.AccountType)
	}

	profileComplete := false
	if user.AccountType != nil {
		switch *user.AccountType {
		case models.AccountTypeIndividual:
			profile, err := s.userRepo.GetIndividualProfileByUserID(userID)
			if err == nil && profile.Headline != "" && profile.Bio != "" {
				profileComplete = true
			}
		case models.AccountTypeAgencyAdmin:
			profile, err := s.userRepo.GetAgencyProfileByUserID(userID)
			if err == nil && profile.AgencyName != "" {
				profileComplete = true
			}
		case models.AccountTypeClientAdmin:
			profile, err := s.userRepo.GetClientProfileByUserID(userID)
			if err == nil && profile.CompanyName != "" {
				profileComplete = true
			}
		}
	}

	return &profiledto.UserPointsResponse{
		Points:          user.Points,
		AccountType:     accountType,
		ProfileComplete: profileComplete,
	}, nil
}

func (s *ProfileService) ExportUserData(userID string) (*profiledto.ExportResponse, error) {
	user, err := s.userRepo.GetUserByID(userID)
	if err != nil {
		return nil, apperrors.ErrUserNotFound
	}

	if user.AccountType == nil {
		return nil, apperrors.ErrAccountTypeNotSet
	}

	var profileData interface{}
	switch *user.AccountType {
	case models.AccountTypeIndividual:
		profile, err := s.userRepo.GetIndividualProfileByUserID(userID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, apperrors.ErrProfileNotFound
			}
			return nil, apperrors.ErrInternal
		}
		profileData = profile
	case models.AccountTypeAgencyAdmin:
		profile, err := s.userRepo.GetAgencyProfileByUserID(userID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, apperrors.ErrProfileNotFound
			}
			return nil, apperrors.ErrInternal
		}
		profileData = profile
	case models.AccountTypeClientAdmin:
		profile, err := s.userRepo.GetClientProfileByUserID(userID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, apperrors.ErrProfileNotFound
			}
			return nil, apperrors.ErrInternal
		}
		profileData = profile
	default:
		return nil, apperrors.ErrInvalidAccountType
	}
	exportData := map[string]interface{}{
		"user": map[string]interface{}{
			"id":             user.ID,
			"first_name":     user.FirstName,
			"last_name":      user.LastName,
			"email":          user.Email,
			"account_type":   user.AccountType,
			"status":         user.Status,
			"email_verified": user.EmailVerified,
			"points":         user.Points,
			"created_at":     user.CreatedAt,
			"updated_at":     user.UpdatedAt,
		},
		"profile":     profileData,
		"exported_at": time.Now().UTC().Format(time.RFC3339),
	}

	jsonData, err := json.MarshalIndent(exportData, "", "  ")
	if err != nil {
		return nil, errors.New("failed to generate export file")
	}

	filename := fmt.Sprintf("export-%s-%d", userID, time.Now().Unix())
	downloadURL, err := cloudinary.UploadJSONToCloudinary(jsonData, filename)
	if err != nil {
		return nil, errors.New("failed to upload export file")
	}

	go mailer.SendDataExportEmail(s.cfg, user.Email, user.FirstName, downloadURL)

	return &profiledto.ExportResponse{
		Message:     "Your data export is ready. A download link has been sent to your email.",
		DownloadURL: downloadURL,
		ExpiresAt:   "never (Cloudinary raw files are permanent — delete manually if needed)",
	}, nil
}

func (s *ProfileService) CheckSlugAvailability(slug string) (*profiledto.CheckSlugResponse, error) {
	taken, err := s.isSlugTaken(slug)
	if err != nil {
		return nil, err
	}

	if taken {
		alternatives := []string{
			slug + "-pro",
			slug + "-1",
			slug + "-official",
		}
		return &profiledto.CheckSlugResponse{
			Available:    false,
			Alternatives: alternatives,
		}, nil
	}

	return &profiledto.CheckSlugResponse{
		Available: true,
	}, nil
}

// isSlugTaken checks all three profile tables (individual, agency, client)
// since all public slugs share the same namespace.
func (s *ProfileService) isSlugTaken(slug string) (bool, error) {
	if _, err := s.userRepo.GetIndividualProfileBySlug(slug); err == nil {
		return true, nil
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return false, err
	}

	if _, err := s.userRepo.GetAgencyProfileBySlug(slug); err == nil {
		return true, nil
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return false, err
	}

	if _, err := s.userRepo.GetClientProfileBySlug(slug); err == nil {
		return true, nil
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return false, err
	}

	return false, nil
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

func (s *ProfileService) UpdateNotifications(userID string, req profiledto.UpdateNotificationsRequest) error {
	user, err := s.userRepo.GetUserByID(userID)
	if err != nil {
		return apperrors.ErrUserNotFound
	}

	b, err := json.Marshal(req.Preferences)
	if err != nil {
		log.Printf("UpdateNotifications: marshal failed user=%s: %v", userID, err)
		return apperrors.ErrInternal
	}
	user.NotificationPreferences = datatypes.JSON(b)

	return s.userRepo.UpdateUser(user)
}

func (s *ProfileService) UpdatePrivacySettings(userID string, req profiledto.UpdatePrivacyRequest) error {
	user, err := s.userRepo.GetUserByID(userID)
	if err != nil {
		return apperrors.ErrUserNotFound
	}

	if user.AccountType == nil {
		return apperrors.ErrAccountTypeNotSet
	}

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

	pref := map[string]interface{}{"profile_visibility": req.ProfileVisibility}
	b, err := json.Marshal(pref)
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
	return &profiledto.GetPrivacySettingsResponse{
		ProfileVisibility: visibility,
	}, nil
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

func (s *ProfileService) RevokeSession(userID string, sessionID string) error {
	_, err := s.userRepo.GetUserByID(userID)
	if err != nil {
		return apperrors.ErrUserNotFound
	}

	sessionUUID, err := uuid.Parse(sessionID)
	if err != nil {
		return apperrors.ErrValidation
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

// ================= UPLOAD + SAVE (ATOMIC) =================

// UploadAndSaveAvatar uploads to Cloudinary AND persists URL to profile.
// If DB save fails, newly uploaded Cloudinary file is rolled back.
// If save succeeds, previous avatar is deleted from Cloudinary (best effort).
func (s *ProfileService) UploadAndSaveAvatar(userID string, file multipart.File, filename string) (string, error) {
	profile, err := s.userRepo.GetIndividualProfileByUserID(userID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", apperrors.ErrProfileNotFound
		}
		return "", apperrors.ErrInternal
	}

	newURL, err := cloudinary.UploadImageToCloudinary(file, filename)
	if err != nil {
		if errors.Is(err, apperrors.ErrInvalidFileType) {
			return "", fmt.Errorf("%w: %v", apperrors.ErrValidation, err)
		}
		log.Printf("UploadAndSaveAvatar: cloudinary upload failed for user=%s: %v", userID, err)
		return "", fmt.Errorf("%w: failed to upload avatar", apperrors.ErrInternal)
	}

	oldURL := profile.AvatarURL
	profile.AvatarURL = newURL

	if err := s.userRepo.UpdateIndividualProfile(profile); err != nil {
		// rollback cloudinary upload
		if publicID := appcloudinary.ExtractCloudinaryPublicID(newURL); publicID != "" {
			_ = cloudinary.DeleteFromCloudinary(publicID, "image")
		}
		log.Printf("UploadAndSaveAvatar: db save failed for user=%s: %v", userID, err)
		return "", apperrors.ErrInternal
	}

	// best-effort cleanup of previous avatar
	if oldURL != "" && oldURL != newURL {
		if oldID := appcloudinary.ExtractCloudinaryPublicID(oldURL); oldID != "" {
			_ = cloudinary.DeleteFromCloudinary(oldID, "image")
		}
	}

	return newURL, nil
}

// UploadAndSaveLogo uploads to Cloudinary AND persists URL to the correct
// profile (agency OR client) based on the user's account type.
func (s *ProfileService) UploadAndSaveLogo(userID string, file multipart.File, filename string) (string, error) {
	user, err := s.userRepo.GetUserByID(userID)
	if err != nil {
		return "", apperrors.ErrUserNotFound
	}

	if user.AccountType == nil {
		return "", apperrors.ErrAccountTypeNotSet
	}

	newURL, err := cloudinary.UploadImageToCloudinary(file, filename)
	if err != nil {
		if errors.Is(err, apperrors.ErrInvalidFileType) {
			return "", fmt.Errorf("%w: %v", apperrors.ErrValidation, err)
		}
		log.Printf("UploadAndSaveLogo: cloudinary upload failed for user=%s: %v", userID, err)
		return "", fmt.Errorf("%w: failed to upload logo", apperrors.ErrInternal)
	}

	// rollback on any error below
	rollback := func() {
		if publicID := appcloudinary.ExtractCloudinaryPublicID(newURL); publicID != "" {
			_ = cloudinary.DeleteFromCloudinary(publicID, "image")
		}
	}

	switch *user.AccountType {
	case models.AccountTypeAgencyAdmin:
		profile, err := s.userRepo.GetAgencyProfileByUserID(userID)
		if err != nil {
			rollback()
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return "", apperrors.ErrProfileNotFound
			}
			return "", apperrors.ErrInternal
		}
		oldURL := profile.LogoURL
		profile.LogoURL = newURL
		if err := s.userRepo.UpdateAgencyProfile(profile); err != nil {
			rollback()
			log.Printf("UploadAndSaveLogo: db save failed (agency) for user=%s: %v", userID, err)
			return "", apperrors.ErrInternal
		}
		if oldURL != "" && oldURL != newURL {
			if oldID := appcloudinary.ExtractCloudinaryPublicID(oldURL); oldID != "" {
				_ = cloudinary.DeleteFromCloudinary(oldID, "image")
			}
		}
		return newURL, nil

	case models.AccountTypeClientAdmin:
		profile, err := s.userRepo.GetClientProfileByUserID(userID)
		if err != nil {
			rollback()
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return "", apperrors.ErrProfileNotFound
			}
			return "", apperrors.ErrInternal
		}
		oldURL := profile.LogoURL
		profile.LogoURL = newURL
		if err := s.userRepo.UpdateClientProfile(profile); err != nil {
			rollback()
			log.Printf("UploadAndSaveLogo: db save failed (client) for user=%s: %v", userID, err)
			return "", apperrors.ErrInternal
		}
		if oldURL != "" && oldURL != newURL {
			if oldID := appcloudinary.ExtractCloudinaryPublicID(oldURL); oldID != "" {
				_ = cloudinary.DeleteFromCloudinary(oldID, "image")
			}
		}
		return newURL, nil

	default:
		rollback()
		return "", apperrors.ErrForbidden
	}
}

// UploadAndSaveResume uploads a PDF to Cloudinary AND persists URL to profile.
// If DB save fails, newly uploaded file is rolled back.
func (s *ProfileService) UploadAndSaveResume(userID string, file multipart.File, filename string) (string, error) {
	profile, err := s.userRepo.GetIndividualProfileByUserID(userID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", apperrors.ErrProfileNotFound
		}
		return "", apperrors.ErrInternal
	}

	newURL, err := cloudinary.UploadPDFToCloudinary(file, filename)
	if err != nil {
		if errors.Is(err, apperrors.ErrInvalidFileType) {
			return "", fmt.Errorf("%w: %v", apperrors.ErrValidation, err)
		}
		log.Printf("UploadAndSaveResume: cloudinary upload failed for user=%s: %v", userID, err)
		return "", fmt.Errorf("%w: failed to upload resume", apperrors.ErrInternal)
	}

	oldURL := profile.ResumeURL
	profile.ResumeURL = newURL

	if err := s.userRepo.UpdateIndividualProfile(profile); err != nil {
		if publicID := appcloudinary.ExtractCloudinaryPublicID(newURL); publicID != "" {
			_ = cloudinary.DeleteFromCloudinary(publicID, "raw")
		}
		log.Printf("UploadAndSaveResume: db save failed for user=%s: %v", userID, err)
		return "", apperrors.ErrInternal
	}

	if oldURL != "" && oldURL != newURL {
		if oldID := appcloudinary.ExtractCloudinaryPublicID(oldURL); oldID != "" {
			_ = cloudinary.DeleteFromCloudinary(oldID, "raw")
		}
	}

	return newURL, nil
}
