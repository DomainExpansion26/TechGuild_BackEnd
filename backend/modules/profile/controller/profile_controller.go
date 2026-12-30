package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"techguild-backend/apperrors"
	profiledto "techguild-backend/modules/profile/dto"
	profilesvc "techguild-backend/modules/profile/service"
	"time"

	"techguild-backend/config"
	"techguild-backend/utils"

	"github.com/danielgtaylor/huma/v2"
)

type ProfileController struct {
	cfg *config.Config
}

func NewProfileController(cfg *config.Config) *ProfileController {
	return &ProfileController{cfg: cfg}
}

// ---------- CreateIndividualProfile (multipart form + files) ----------

func (c *ProfileController) CreateIndividualProfileHandler(ctx context.Context, input *profiledto.IndividualProfileInput) (*profiledto.IndividualProfileOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	form := input.RawBody.Data()
	avatar := form.Avatar
	if avatar.File != nil {
		defer func() { _ = avatar.File.Close() }()
	}
	resume := form.Resume
	if resume.File != nil {
		defer func() { _ = resume.File.Close() }()
	}

	if resume.File == nil || !resume.IsSet {
		return nil, huma.Error400BadRequest("resume file is required")
	}
	if strings.ToLower(filepath.Ext(resume.Filename)) != ".pdf" {
		return nil, huma.Error400BadRequest("only PDF files are allowed")
	}
	if resume.Size > utils.MaxUploadBytes {
		return nil, huma.Error400BadRequest("file size exceeds 2MB limit")
	}

	if avatar.File != nil {
		ext := strings.ToLower(filepath.Ext(avatar.Filename))
		if ext != ".jpg" && ext != ".jpeg" && ext != ".png" && ext != ".webp" {
			return nil, huma.Error400BadRequest("only JPG, PNG, and WebP images are allowed")
		}
		if avatar.Size > utils.MaxUploadBytes {
			return nil, huma.Error400BadRequest("file size exceeds 2MB limit")
		}
	}

	now := time.Now().Unix()
	avatarFilename := fmt.Sprintf("%s-avatar-%d", userID, now)
	resumeFilename := fmt.Sprintf("%s-resume-%d", userID, now)

	profileService := profilesvc.NewProfileService(c.cfg)
	slug, err := profileService.CreateIndividualProfile(
		userID,
		individualCreateRequestFromForm(form),
		avatar.File,
		avatarFilename,
		resume.File,
		resumeFilename,
	)
	if err != nil {
		return nil, mapProfileError(err)
	}

	return &profiledto.IndividualProfileOutput{
		Body: profiledto.CreateProfileResponse{
			Message:       "Individual profile created successfully",
			PublicUrlSlug: slug},
	}, nil
}

func individualCreateRequestFromForm(form *profiledto.CreateIndividualProfileForm) profiledto.CreateIndividualProfileRequest {
	req := profiledto.CreateIndividualProfileRequest{
		LinkedinURL:       form.LinkedinURL,
		Phone:             optionalFormString(form.Phone),
		CoverURL:          optionalFormString(form.CoverURL),
		Bio:               optionalFormString(form.Bio),
		Country:           optionalFormString(form.Country),
		City:              optionalFormString(form.City),
		Headline:          optionalFormString(form.Headline),
		PreferredLanguage: optionalFormString(form.PreferredLanguage),
		TimeZone:          optionalFormString(form.TimeZone),
		ExperienceLevel:   optionalFormString(form.ExperienceLevel),
		Availability:      optionalFormString(form.Availability),
		PortfolioURL:      optionalFormString(form.PortfolioURL),
		GithubURL:         optionalFormString(form.GithubURL),
		TermsConfirmed:    utils.Ptr(form.TermsConfirmed),
	}
	if dateOfBirth := optionalFormString(form.DateOfBirth); dateOfBirth != nil {
		req.DateOfBirth = dateOfBirth
	}
	if form.HoursPerWeek > 0 {
		req.HoursPerWeek = utils.Ptr(form.HoursPerWeek)
	}
	if skills := normalizeFormStringList(form.Skills); len(skills) > 0 {
		req.Skills = &skills
	}
	if tools := normalizeFormStringList(form.ToolsTechnologies); len(tools) > 0 {
		req.ToolsTechnologies = &tools
	}
	if categories := normalizeFormStringList(form.ServiceCategories); len(categories) > 0 {
		req.ServiceCategories = &categories
	}
	return req
}

func optionalFormString(value string) *string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	v := value
	return &v
}

// normalizeFormStringList accepts repeated multipart fields, a comma-separated
// field value, and a JSON array string (the three common ways browsers submit
// list fields in multipart/form-data).
func normalizeFormStringList(values []string) []string {
	var out []string
	for _, value := range values {
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "[") {
			var decoded []string
			if json.Unmarshal([]byte(trimmed), &decoded) == nil {
				for _, item := range decoded {
					if item = strings.TrimSpace(item); item != "" {
						out = append(out, item)
					}
				}
				continue
			}
		}
		for _, part := range strings.Split(trimmed, ",") {
			if item := strings.TrimSpace(part); item != "" {
				out = append(out, item)
			}
		}
	}
	return out
}

// ---------- UpdateIndividualProfile ----------

func (c *ProfileController) UpdateIndividualProfileHandler(ctx context.Context, input *profiledto.UpdateIndividualProfileInput) (*profiledto.UpdateIndividualProfileOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	profileService := profilesvc.NewProfileService(c.cfg)
	slug, err := profileService.UpdateIndividualProfile(userID, input.Body)

	if err != nil {
		return nil, mapProfileError(err)
	}

	return &profiledto.UpdateIndividualProfileOutput{
		Body: profiledto.CreateProfileResponse{
			Message:       "Individual profile updated successfully",
			PublicUrlSlug: slug},
	}, nil
}

// ---------- CreateOrUpdateAgencyProfile ----------

func (c *ProfileController) CreateAgencyProfileHandler(ctx context.Context, input *profiledto.AgencyProfileInput) (*profiledto.AgencyProfileOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	profileService := profilesvc.NewProfileService(c.cfg)
	slug, err := profileService.CreateAgencyProfile(userID, input.Body)
	if err != nil {
		return nil, mapProfileError(err)
	}

	return &profiledto.AgencyProfileOutput{
		Body: profiledto.CreateProfileResponse{
			Message:       "Agency profile created successfully",
			PublicUrlSlug: slug},
	}, nil
}

func (c *ProfileController) UpdateAgencyProfileHandler(ctx context.Context, input *profiledto.UpdateAgencyProfileInput) (*profiledto.UpdateAgencyProfileOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	profileService := profilesvc.NewProfileService(c.cfg)
	slug, err := profileService.UpdateAgencyProfile(userID, input.Body)
	if err != nil {
		return nil, mapProfileError(err)
	}

	return &profiledto.UpdateAgencyProfileOutput{
		Body: profiledto.CreateProfileResponse{
			Message:       "Agency profile updated successfully",
			PublicUrlSlug: slug},
	}, nil
}

// ---------- CreateOrUpdateClientProfile ----------
func (c *ProfileController) CreateClientProfileHandler(ctx context.Context, input *profiledto.ClientProfileInput) (*profiledto.ClientProfileOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	profileService := profilesvc.NewProfileService(c.cfg)
	slug, err := profileService.CreateClientProfile(userID, input.Body)
	if err != nil {
		return nil, mapProfileError(err)
	}

	return &profiledto.ClientProfileOutput{
		Body: profiledto.CreateProfileResponse{
			Message:       "Client profile created successfully",
			PublicUrlSlug: slug},
	}, nil
}

func (c *ProfileController) UpdateClientProfileHandler(ctx context.Context, input *profiledto.UpdateClientProfileInput) (*profiledto.UpdateClientProfileOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	profileService := profilesvc.NewProfileService(c.cfg)
	slug, err := profileService.UpdateClientProfile(userID, input.Body)
	if err != nil {
		return nil, mapProfileError(err)
	}

	return &profiledto.UpdateClientProfileOutput{
		Body: profiledto.CreateProfileResponse{
			Message:       "Client profile updated successfully",
			PublicUrlSlug: slug},
	}, nil
}

// ---------- UpdateSlug ----------

func (c *ProfileController) UpdateSlugHandler(ctx context.Context, input *profiledto.UpdateSlugInput) (*profiledto.UpdateSlugOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	profileService := profilesvc.NewProfileService(c.cfg)
	slug, err := profileService.UpdateSlug(userID, input.Body.Slug)
	if err != nil {
		return nil, mapProfileError(err)
	}

	return &profiledto.UpdateSlugOutput{
		Body: profiledto.CreateProfileResponse{
			Message:       "Public profile slug updated successfully",
			PublicUrlSlug: slug,
		},
	}, nil
}

// ---------- GetMyProfile ----------

func (c *ProfileController) GetMyProfileHandler(ctx context.Context, input *profiledto.GetMyProfileInput) (*profiledto.GetMyProfileOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	profileService := profilesvc.NewProfileService(c.cfg)
	profile, err := profileService.GetMyProfile(userID)
	if err != nil {
		return nil, mapProfileError(err)
	}

	return &profiledto.GetMyProfileOutput{Body: *profile}, nil
}

// ---------- UploadResume ----------
func (c *ProfileController) UploadResumeHandler(ctx context.Context, input *profiledto.UploadResumeInput) (*profiledto.UploadResumeOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	form := input.RawBody.Data()
	file := form.Resume

	if strings.ToLower(filepath.Ext(file.Filename)) != ".pdf" {
		return nil, huma.Error400BadRequest("only PDF files are allowed")
	}

	if file.Size > utils.MaxUploadBytes {
		return nil, huma.Error400BadRequest("file size exceeds 2MB limit")
	}

	filename := fmt.Sprintf("%s-%d", userID, time.Now().Unix())

	profileService := profilesvc.NewProfileService(c.cfg)
	fileURL, err := profileService.UploadAndSaveResume(userID, file, filename)
	if err != nil {
		return nil, mapProfileError(err)
	}

	return &profiledto.UploadResumeOutput{
		Body: profiledto.UploadResumeResponse{Message: "resume uploaded successfully", ResumeURL: fileURL},
	}, nil
}

// ---------- UploadAvatar ----------

func (c *ProfileController) UploadAvatarHandler(ctx context.Context, input *profiledto.UploadAvatarInput) (*profiledto.UploadAvatarOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	form := input.RawBody.Data()
	file := form.Avatar

	ext := strings.ToLower(filepath.Ext(file.Filename))
	if ext != ".jpg" && ext != ".jpeg" && ext != ".png" && ext != ".webp" {
		return nil, huma.Error400BadRequest("only JPG, PNG, and WebP images are allowed")
	}

	if file.Size > utils.MaxUploadBytes {
		return nil, huma.Error400BadRequest("file size exceeds 2MB limit")
	}

	filename := fmt.Sprintf("%s-%d", userID, time.Now().Unix())

	profileService := profilesvc.NewProfileService(c.cfg)
	fileURL, err := profileService.UploadAndSaveAvatar(userID, file, filename)
	if err != nil {
		return nil, mapProfileError(err)
	}

	return &profiledto.UploadAvatarOutput{
		Body: profiledto.UploadAvatarResponse{Message: "avatar uploaded successfully", AvatarURL: fileURL},
	}, nil
}

func (c *ProfileController) UploadCoverHandler(ctx context.Context, input *profiledto.UploadCoverInput) (*profiledto.UploadCoverOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	form := input.RawBody.Data()
	file := form.Cover

	ext := strings.ToLower(filepath.Ext(file.Filename))
	if ext != ".jpg" && ext != ".jpeg" && ext != ".png" && ext != ".webp" {
		return nil, huma.Error400BadRequest("only JPG, PNG, and WebP images are allowed")
	}

	if file.Size > utils.MaxUploadBytes {
		return nil, huma.Error400BadRequest("file size exceeds 2MB limit")
	}

	filename := fmt.Sprintf("%s-cover-%d", userID, time.Now().Unix())

	profileService := profilesvc.NewProfileService(c.cfg)
	fileURL, err := profileService.UploadAndSaveCover(userID, file, filename)
	if err != nil {
		return nil, mapProfileError(err)
	}

	return &profiledto.UploadCoverOutput{
		Body: profiledto.UploadCoverResponse{Message: "cover uploaded successfully", CoverURL: fileURL},
	}, nil
}

// ---------- UploadLogo ----------
func (c *ProfileController) UploadLogoHandler(ctx context.Context, input *profiledto.UploadLogoInput) (*profiledto.UploadLogoOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	form := input.RawBody.Data()
	file := form.Logo

	ext := strings.ToLower(filepath.Ext(file.Filename))
	if ext != ".jpg" && ext != ".jpeg" && ext != ".png" && ext != ".webp" {
		return nil, huma.Error400BadRequest("only JPG, PNG, and WebP images are allowed")
	}

	if file.Size > utils.MaxUploadBytes {
		return nil, huma.Error400BadRequest("file size exceeds 2MB limit")
	}

	filename := fmt.Sprintf("%s-logo-%d", userID, time.Now().Unix())

	profileService := profilesvc.NewProfileService(c.cfg)
	fileURL, err := profileService.UploadAndSaveLogo(userID, file, filename)
	if err != nil {
		return nil, mapProfileError(err)
	}

	return &profiledto.UploadLogoOutput{
		Body: profiledto.UploadLogoResponse{Message: "logo uploaded successfully", LogoURL: fileURL},
	}, nil
}

// ---------- DeleteAvatar / DeleteLogo / DeleteResume ----------

func (c *ProfileController) DeleteAvatarHandler(ctx context.Context, input *profiledto.DeleteAvatarInput) (*profiledto.DeleteAvatarOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	profileService := profilesvc.NewProfileService(c.cfg)
	if err := profileService.DeleteAvatar(userID); err != nil {
		return nil, mapProfileError(err)
	}

	return &profiledto.DeleteAvatarOutput{
		Body: profiledto.MessageResponse{Message: "avatar deleted successfully"},
	}, nil
}

func (c *ProfileController) DeleteCoverHandler(ctx context.Context, input *profiledto.DeleteCoverInput) (*profiledto.DeleteCoverOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	profileService := profilesvc.NewProfileService(c.cfg)
	if err := profileService.DeleteCover(userID); err != nil {
		return nil, mapProfileError(err)
	}

	return &profiledto.DeleteCoverOutput{
		Body: profiledto.MessageResponse{Message: "cover deleted successfully"},
	}, nil
}

func (c *ProfileController) DeleteLogoHandler(ctx context.Context, input *profiledto.DeleteLogoInput) (*profiledto.DeleteLogoOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	profileService := profilesvc.NewProfileService(c.cfg)
	if err := profileService.DeleteLogo(userID); err != nil {
		return nil, mapProfileError(err)
	}

	return &profiledto.DeleteLogoOutput{
		Body: profiledto.MessageResponse{Message: "logo deleted successfully"},
	}, nil
}

func (c *ProfileController) DeleteResumeHandler(ctx context.Context, input *profiledto.DeleteResumeInput) (*profiledto.DeleteResumeOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	profileService := profilesvc.NewProfileService(c.cfg)
	if err := profileService.DeleteResume(userID); err != nil {
		return nil, mapProfileError(err)
	}

	return &profiledto.DeleteResumeOutput{
		Body: profiledto.MessageResponse{Message: "resume deleted successfully"},
	}, nil
}

// ---------- GetPublicProfile ----------

func (c *ProfileController) GetPublicProfileHandler(ctx context.Context, input *profiledto.GetPublicProfileInput) (*profiledto.GetPublicProfileOutput, error) {
	profileService := profilesvc.NewProfileService(c.cfg)
	profile, err := profileService.GetPublicProfile(input.Slug)
	if err != nil {
		if errors.Is(err, apperrors.ErrProfileNotFound) {
			return nil, huma.Error404NotFound("profile not found")
		}
		return nil, mapProfileError(err)
	}

	return &profiledto.GetPublicProfileOutput{Body: *profile}, nil
}

// ---------- GetUserPoints ----------

func (c *ProfileController) GetUserPointsHandler(ctx context.Context, input *profiledto.GetUserPointsInput) (*profiledto.GetUserPointsOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	profileService := profilesvc.NewProfileService(c.cfg)
	points, err := profileService.GetUserPoints(userID)
	if err != nil {
		return nil, mapProfileError(err)
	}

	return &profiledto.GetUserPointsOutput{Body: *points}, nil
}

// ---------- ExportProfile ----------

func (c *ProfileController) ExportProfileHandler(ctx context.Context, input *profiledto.ExportProfileInput) (*profiledto.ExportProfileOutput, error) {
	userID, err := utils.GetUserIDFromHumaContext(ctx)
	if err != nil {
		return nil, huma.Error401Unauthorized(err.Error())
	}

	profileService := profilesvc.NewProfileService(c.cfg)
	result, err := profileService.ExportUserData(userID)
	if err != nil {
		if errors.Is(err, apperrors.ErrUserNotFound) {
			return nil, huma.Error404NotFound(err.Error())
		}
		if errors.Is(err, apperrors.ErrAccountTypeNotSet) {
			return nil, huma.Error400BadRequest("account type not set, cannot export profile")
		}
		if errors.Is(err, apperrors.ErrProfileNotFound) {
			return nil, huma.Error404NotFound("profile not found, create it first")
		}
		if errors.Is(err, apperrors.ErrInvalidAccountType) {
			return nil, huma.Error400BadRequest("invalid account type, cannot export profile")
		}
		log.Printf("[profile] export failed user=%s: %v", userID, err)
		return nil, huma.Error500InternalServerError("failed to export user data")
	}

	return &profiledto.ExportProfileOutput{Body: *result}, nil
}

// ---------- CheckSlug ----------

func (c *ProfileController) CheckSlugHandler(ctx context.Context, input *profiledto.CheckSlugInput) (*profiledto.CheckSlugOutput, error) {
	profileService := profilesvc.NewProfileService(c.cfg)
	resp, err := profileService.CheckSlugAvailability(input.Slug)
	if err != nil {
		return nil, mapProfileError(err)
	}

	return &profiledto.CheckSlugOutput{Body: *resp}, nil
}

// // ---------- DeprecatedProfileCreate ----------

// func (c *ProfileController) DeprecatedProfileCreateHandler(ctx context.Context, input *dto.DeprecatedProfileCreateInput) (*dto.DeprecatedProfileCreateOutput, error) {
// 	userID, err := utils.GetUserIDFromHumaContext(ctx)
// 	if err != nil {
// 		return nil, huma.Error401Unauthorized(err.Error())
// 	}

// 	profileService := profilesvc.NewProfileService(c.cfg)

// 	var slug string
// 	switch input.Body.AccountType {
// 	case "individual":
// 		var req profiledto.CreateIndividualProfileRequest
// 		if err := json.Unmarshal(input.Body.ProfileData, &req); err != nil {
// 			return nil, huma.Error400BadRequest("invalid request body")
// 		}
// 		slug, err = profileService.CreateIndividualProfile(userID, req)
// 	case "agency":
// 		var req profiledto.CreateAgencyProfileRequest
// 		if err := json.Unmarshal(input.Body.ProfileData, &req); err != nil {
// 			return nil, huma.Error400BadRequest("invalid request body")
// 		}
// 		slug, err = profileService.CreateAgencyProfile(userID, req)
// 	case "client":
// 		var req profiledto.CreateClientProfileRequest
// 		if err := json.Unmarshal(input.Body.ProfileData, &req); err != nil {
// 			return nil, huma.Error400BadRequest("invalid request body")
// 		}
// 		slug, err = profileService.CreateClientProfile(userID, req)
// 	default:
// 		return nil, huma.Error400BadRequest("unknown account_type: must be individual, agency, or client")
// 	}

// 	if err != nil {
// 		if errors.Is(err, apperrors.ErrUserNotFound) {
// 			return nil, huma.Error404NotFound(err.Error())
// 		}
// 		if errors.Is(err, apperrors.ErrProfileAlreadyExists) {
// 			return nil, huma.Error409Conflict(err.Error())
// 		}
// 		if errors.Is(err, apperrors.ErrForbidden) {
// 			return nil, huma.Error403Forbidden(err.Error())
// 		}
// 		if errors.Is(err, apperrors.ErrValidation) {
// 			return nil, huma.Error400BadRequest(err.Error())
// 		}
// 		if errors.Is(err, apperrors.ErrInternal) {
// 			return nil, huma.Error500InternalServerError(err.Error())
// 		}
// 		return nil, huma.Error500InternalServerError(err.Error())
// 	}

// 	return &dto.DeprecatedProfileCreateOutput{
// 		Body: profiledto.CreateProfileResponse{
// 			Message:       "Profile created successfully (deprecated: use POST /v1/profile/{type} instead)",
// 			PublicUrlSlug: slug,
// 		},
// 	}, nil
// }

// mapProfileError centralizes mapping of service-layer sentinel errors
// to HTTP status codes, avoiding duplication across handlers.
func mapProfileError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, apperrors.ErrUserNotFound):
		return huma.Error404NotFound(err.Error())
	case errors.Is(err, apperrors.ErrProfileNotFound):
		return huma.Error404NotFound("profile not found, create it first")
	case errors.Is(err, apperrors.ErrProfileAlreadyExists):
		return huma.Error409Conflict(err.Error())
	case errors.Is(err, apperrors.ErrForbidden):
		return huma.Error403Forbidden(err.Error())
	case errors.Is(err, apperrors.ErrValidation):
		return huma.Error400BadRequest(err.Error())
	case errors.Is(err, apperrors.ErrNothingToDelete):
		return huma.Error400BadRequest(err.Error())
	case errors.Is(err, apperrors.ErrAccountTypeNotSet):
		return huma.Error400BadRequest("account type not set")
	case errors.Is(err, apperrors.ErrInvalidAccountType):
		return huma.Error400BadRequest("invalid account type")
	case errors.Is(err, apperrors.ErrInvalidPassword):
		return huma.Error401Unauthorized("invalid password")
	case errors.Is(err, apperrors.ErrSessionNotFound):
		return huma.Error404NotFound("session not found")
	case errors.Is(err, apperrors.ErrPasswordNotSet):
		return huma.Error400BadRequest(err.Error())
	case errors.Is(err, apperrors.ErrProfilePrivate):
		return huma.Error404NotFound("this profile is private")
	case errors.Is(err, apperrors.ErrSlugTaken):
		return huma.Error409Conflict(err.Error())
	default:
		log.Printf("[profile] unhandled error: %v", err)
		return huma.Error500InternalServerError("internal server error")
	}
}
