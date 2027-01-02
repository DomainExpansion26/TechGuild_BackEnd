package service

import (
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
	"techguild-backend/models"
	"techguild-backend/utils"

	"github.com/google/uuid"
	gonanoid "github.com/matoous/go-nanoid/v2"
	"gorm.io/gorm"
)

const maxSlugRetries = 3

// cloudinaryDeleteFunc is an indirection over cloudinary.DeleteFromCloudinary so
// tests can observe the exact public id + resource type of every delete without
// hitting the real Cloudinary API (same pattern as the KYC cleanup job).
var (
	cloudinaryDeleteFunc      = cloudinary.DeleteFromCloudinary
	cloudinaryUploadImageFunc = cloudinary.UploadImageToCloudinary
	cloudinaryUploadPDFFunc   = cloudinary.UploadPDFToCloudinary
)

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

	req.LinkedinURL = strings.TrimSpace(req.LinkedinURL)
	if req.LinkedinURL == "" {
		return "", fmt.Errorf("%w: linkedin_url is required to create a profile", apperrors.ErrValidation)
	}
	req.ResumeURL = strings.TrimSpace(req.ResumeURL)
	if req.ResumeURL == "" {
		return "", fmt.Errorf("%w: resume_url is required to create a profile", apperrors.ErrValidation)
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
		HoursPerWeek:      req.HoursPerWeek,
		Skills:            req.Skills,
		ToolsTechnologies: req.ToolsTechnologies,
		ServiceCategories: req.ServiceCategories,
		PortfolioURL:      req.PortfolioURL,
		AvatarURL:         req.AvatarURL,
		CoverURL:          req.CoverURL,
		GithubURL:         req.GithubURL,
		LinkedinURL:       &req.LinkedinURL,
		DateOfBirth:       req.DateOfBirth,
		Gender:            req.Gender,
		PreferredLanguage: req.PreferredLanguage,
		TermsConfirmed:    req.TermsConfirmed,
		ResumeURL:         &req.ResumeURL,
	}); err != nil {
		return "", err
	}

	for attempt := 1; attempt <= maxSlugRetries; attempt++ {
		slug, err := s.generateUniqueSlug(user.FirstName + " " + user.LastName)
		if err != nil {
			return "", err
		}
		profile.PublicUrlSlug = slug
		// Save() treats a non-zero primary key as an update. Clear the ID and
		// timestamps from a failed insert so slug-collision retries always
		// perform a fresh INSERT instead of updating another row.
		profile.ID = uuid.Nil
		profile.CreatedAt = time.Time{}
		profile.UpdatedAt = time.Time{}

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

type uploadedProfileAsset struct {
	url          string
	resourceType string
}

func rollbackProfileAssets(assets ...uploadedProfileAsset) {
	for _, asset := range assets {
		if asset.url == "" {
			continue
		}
		if publicID := appcloudinary.ExtractCloudinaryPublicID(asset.url); publicID != "" {
			_ = cloudinaryDeleteFunc(publicID, asset.resourceType)
		}
	}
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
	if req.CoverURL != nil {
		profile.CoverURL = *req.CoverURL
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
	if req.HoursPerWeek != nil {
		profile.HoursPerWeek = req.HoursPerWeek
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

const (
	minSlugLength      = 3
	maxSlugLength      = 50
	fallbackSlugBase   = "user"
	slugRandomAlphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	slugRandomLength   = 6
)

var slugInvalidChars = regexp.MustCompile(`[^a-z0-9]+`)

func (s *ProfileService) generateUniqueSlug(fullName string) (string, error) {
	baseSlug := slugify(fullName)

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
		candidate := slugWithSuffix(baseSlug, fmt.Sprintf("-%d", suffixNum))
		taken, err := s.isSlugTaken(candidate)
		if err != nil {
			return "", err
		}
		if !taken {
			return candidate, nil
		}
	}

	// Fallback: random lowercase alphanumeric suffix
	for attempt := 0; attempt < 5; attempt++ {
		id, err := gonanoid.Generate(slugRandomAlphabet, slugRandomLength)
		if err != nil {
			return "", err
		}
		candidate := slugWithSuffix(baseSlug, "-"+id)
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
	s := strings.ToLower(strings.TrimSpace(input))
	s = slugInvalidChars.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if len(s) > maxSlugLength {
		s = strings.TrimRight(s[:maxSlugLength], "-")
	}
	if s == "" {
		return fallbackSlugBase
	}
	if len(s) < minSlugLength {
		s = s + "-" + fallbackSlugBase
	}
	return s
}

// slugWithSuffix appends a suffix while preserving the 3-50 character
// lowercase [a-z0-9-] slug contract enforced by the public profile and
// check-slug endpoints.
func slugWithSuffix(base, suffix string) string {
	maxBaseLen := maxSlugLength - len(suffix)
	if maxBaseLen < 1 {
		maxBaseLen = 1
	}
	if len(base) > maxBaseLen {
		base = strings.TrimRight(base[:maxBaseLen], "-")
		if base == "" {
			base = fallbackSlugBase
			if len(base) > maxBaseLen {
				base = base[:maxBaseLen]
			}
		}
	}
	candidate := base + suffix
	if len(candidate) < minSlugLength {
		candidate += strings.Repeat("0", minSlugLength-len(candidate))
	}
	return candidate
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
		CoverURL:          profile.CoverURL,
		Bio:               profile.Bio,
		Country:           profile.Country,
		City:              profile.City,
		Headline:          profile.Headline,
		PreferredLanguage: profile.PreferredLanguage,
		TimeZone:          profile.TimeZone,
		CountryCode:       profile.CountryCode,
		ExperienceLevel:   profile.ExperienceLevel,
		Availability:      profile.Availability,
		HoursPerWeek:      profile.HoursPerWeek,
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

func (s *ProfileService) DeleteCover(userID string) error {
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

	if profile.CoverURL == "" {
		return apperrors.ErrNothingToDelete
	}

	publicID := appcloudinary.ExtractCloudinaryPublicID(profile.CoverURL)
	if publicID != "" {
		_ = cloudinaryDeleteFunc(publicID, "image")
	}

	profile.CoverURL = ""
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
		CoverURL:          profile.CoverURL,
		Bio:               profile.Bio,
		Country:           profile.Country,
		Headline:          profile.Headline,
		PreferredLanguage: profile.PreferredLanguage,
		TimeZone:          profile.TimeZone,
		PublicUrlSlug:     profile.PublicUrlSlug,
		ExperienceLevel:   profile.ExperienceLevel,
		Availability:      profile.Availability,
		HoursPerWeek:      profile.HoursPerWeek,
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
			slugWithSuffix(slug, "-pro"),
			slugWithSuffix(slug, "-1"),
			slugWithSuffix(slug, "-official"),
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

var customSlugPattern = regexp.MustCompile(`^[a-z0-9-]+$`)

// UpdateSlug validates the requested slug, checks that it is available across
// all three profile types, and updates the authenticated user's profile row.
// Re-submitting the current slug is treated as a no-op success.
func (s *ProfileService) UpdateSlug(userID, slug string) (string, error) {
	if len(slug) < minSlugLength || len(slug) > maxSlugLength || !customSlugPattern.MatchString(slug) {
		return "", fmt.Errorf("%w: slug must be 3-50 characters and contain only lowercase letters, numbers, and hyphens", apperrors.ErrValidation)
	}

	user, err := s.userRepo.GetUserByID(userID)
	if err != nil {
		return "", apperrors.ErrUserNotFound
	}
	if user.AccountType == nil {
		return "", apperrors.ErrAccountTypeNotSet
	}

	checkAvailable := func(currentSlug string) error {
		if slug == currentSlug {
			return nil
		}
		taken, err := s.isSlugTaken(slug)
		if err != nil {
			return err
		}
		if taken {
			return apperrors.ErrSlugTaken
		}
		return nil
	}

	switch *user.AccountType {
	case models.AccountTypeIndividual:
		profile, err := s.userRepo.GetIndividualProfileByUserID(userID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return "", apperrors.ErrProfileNotFound
			}
			return "", err
		}
		if err := checkAvailable(profile.PublicUrlSlug); err != nil {
			return "", err
		}
		if profile.PublicUrlSlug == slug {
			return slug, nil
		}
		profile.PublicUrlSlug = slug
		if err := s.userRepo.UpdateIndividualProfile(profile); err != nil {
			if utils.IsDuplicateKeyError(err) {
				return "", apperrors.ErrSlugTaken
			}
			log.Printf("individual profile slug update failed for user_id=%s: %v", userID, err)
			return "", apperrors.ErrInternal
		}
		return slug, nil

	case models.AccountTypeAgencyAdmin:
		profile, err := s.userRepo.GetAgencyProfileByUserID(userID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return "", apperrors.ErrProfileNotFound
			}
			return "", err
		}
		if err := checkAvailable(profile.PublicUrlSlug); err != nil {
			return "", err
		}
		if profile.PublicUrlSlug == slug {
			return slug, nil
		}
		profile.PublicUrlSlug = slug
		if err := s.userRepo.UpdateAgencyProfile(profile); err != nil {
			if utils.IsDuplicateKeyError(err) {
				return "", apperrors.ErrSlugTaken
			}
			log.Printf("agency profile slug update failed for user_id=%s: %v", userID, err)
			return "", apperrors.ErrInternal
		}
		return slug, nil

	case models.AccountTypeClientAdmin:
		profile, err := s.userRepo.GetClientProfileByUserID(userID)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return "", apperrors.ErrProfileNotFound
			}
			return "", err
		}
		if err := checkAvailable(profile.PublicUrlSlug); err != nil {
			return "", err
		}
		if profile.PublicUrlSlug == slug {
			return slug, nil
		}
		profile.PublicUrlSlug = slug
		if err := s.userRepo.UpdateClientProfile(profile); err != nil {
			if utils.IsDuplicateKeyError(err) {
				return "", apperrors.ErrSlugTaken
			}
			log.Printf("client profile slug update failed for user_id=%s: %v", userID, err)
			return "", apperrors.ErrInternal
		}
		return slug, nil

	default:
		return "", apperrors.ErrForbidden
	}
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

// ================= UPLOAD + SAVE (ATOMIC) =================

// requireIndividualAccount blocks avatar/cover/resume uploads for non-individual
// accounts; without it a client/agency user pre-profile would get a bare
// Cloudinary URL from the not-found path in the UploadAndSave* functions.
func (s *ProfileService) requireIndividualAccount(userID string) error {
	user, err := s.userRepo.GetUserByID(userID)
	if err != nil {
		return apperrors.ErrUserNotFound
	}
	if user.AccountType == nil || *user.AccountType != models.AccountTypeIndividual {
		return apperrors.ErrForbidden
	}
	return nil
}

// UploadAndSaveAvatar uploads to Cloudinary AND persists URL to profile.
// If DB save fails, newly uploaded Cloudinary file is rolled back.
// If save succeeds, previous avatar is deleted from Cloudinary (best effort).
func (s *ProfileService) UploadAndSaveAvatar(userID string, file multipart.File, filename string) (string, error) {
	if err := s.requireIndividualAccount(userID); err != nil {
		return "", err
	}

	profile, err := s.userRepo.GetIndividualProfileByUserID(userID)
	profileNotFound := false
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// Pre-profile wizard upload: return URL now; create-profile persists it.
			profileNotFound = true
		} else {
			return "", apperrors.ErrInternal
		}
	}

	newURL, err := cloudinaryUploadImageFunc(file, filename)
	if err != nil {
		if errors.Is(err, apperrors.ErrInvalidFileType) {
			return "", fmt.Errorf("%w: %v", apperrors.ErrValidation, err)
		}
		log.Printf("UploadAndSaveAvatar: cloudinary upload failed for user=%s: %v", userID, err)
		return "", fmt.Errorf("%w: failed to upload avatar", apperrors.ErrInternal)
	}
	if profileNotFound {
		return newURL, nil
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

func (s *ProfileService) UploadAndSaveCover(userID string, file multipart.File, filename string) (string, error) {
	if err := s.requireIndividualAccount(userID); err != nil {
		return "", err
	}

	profile, err := s.userRepo.GetIndividualProfileByUserID(userID)
	profileNotFound := false
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// Pre-profile wizard upload: return URL now; create-profile persists it.
			profileNotFound = true
		} else {
			return "", apperrors.ErrInternal
		}
	}

	newURL, err := cloudinaryUploadImageFunc(file, filename)
	if err != nil {
		if errors.Is(err, apperrors.ErrInvalidFileType) {
			return "", fmt.Errorf("%w: %v", apperrors.ErrValidation, err)
		}
		log.Printf("UploadAndSaveCover: cloudinary upload failed for user=%s: %v", userID, err)
		return "", fmt.Errorf("%w: failed to upload cover", apperrors.ErrInternal)
	}
	if profileNotFound {
		return newURL, nil
	}

	oldURL := profile.CoverURL
	profile.CoverURL = newURL

	if err := s.userRepo.UpdateIndividualProfile(profile); err != nil {
		if publicID := appcloudinary.ExtractCloudinaryPublicID(newURL); publicID != "" {
			_ = cloudinaryDeleteFunc(publicID, "image")
		}
		log.Printf("UploadAndSaveCover: db save failed for user=%s: %v", userID, err)
		return "", apperrors.ErrInternal
	}

	if oldURL != "" && oldURL != newURL {
		if oldID := appcloudinary.ExtractCloudinaryPublicID(oldURL); oldID != "" {
			_ = cloudinaryDeleteFunc(oldID, "image")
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

	newURL, err := cloudinaryUploadImageFunc(file, filename)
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
			if errors.Is(err, gorm.ErrRecordNotFound) {
				// Pre-profile wizard upload: return URL now; create-profile persists it.
				return newURL, nil
			}
			rollback()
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
			if errors.Is(err, gorm.ErrRecordNotFound) {
				// Pre-profile wizard upload: return URL now; create-profile persists it.
				return newURL, nil
			}
			rollback()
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
	if err := s.requireIndividualAccount(userID); err != nil {
		return "", err
	}

	profile, err := s.userRepo.GetIndividualProfileByUserID(userID)
	profileNotFound := false
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// Pre-profile wizard upload: return URL now; create-profile persists it (resume_url is required there).
			profileNotFound = true
		} else {
			return "", apperrors.ErrInternal
		}
	}

	newURL, err := cloudinaryUploadPDFFunc(file, filename)
	if err != nil {
		if errors.Is(err, apperrors.ErrInvalidFileType) {
			return "", fmt.Errorf("%w: %v", apperrors.ErrValidation, err)
		}
		log.Printf("UploadAndSaveResume: cloudinary upload failed for user=%s: %v", userID, err)
		return "", fmt.Errorf("%w: failed to upload resume", apperrors.ErrInternal)
	}
	if profileNotFound {
		return newURL, nil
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
