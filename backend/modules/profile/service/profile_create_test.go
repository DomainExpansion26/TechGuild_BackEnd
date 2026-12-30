package service

import (
	"errors"
	"fmt"
	"mime/multipart"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"techguild-backend/apperrors"
	"techguild-backend/config"
	"techguild-backend/database/postgres"
	"techguild-backend/models"
	profiledto "techguild-backend/modules/profile/dto"
	"techguild-backend/utils"
)

var contractSlugPattern = regexp.MustCompile(`^[a-z0-9-]+$`)

type recordedCloudinaryDelete struct {
	publicID     string
	resourceType string
}

func setupIndividualCreateTestDB(t *testing.T) {
	t.Helper()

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

	if err := db.AutoMigrate(
		&models.User{},
		&models.IndividualProfile{},
		&models.AgencyProfile{},
		&models.ClientProfile{},
		&models.VerificationRecord{},
	); err != nil {
		t.Fatalf("auto-migrate test schema: %v", err)
	}

	previous := postgres.DB
	postgres.DB = db
	t.Cleanup(func() { postgres.DB = previous })
}

func stubCreateCloudinaryUploads(
	t *testing.T,
	imageFn func(multipart.File, string) (string, error),
	pdfFn func(multipart.File, string) (string, error),
) *[]recordedCloudinaryDelete {
	t.Helper()

	var deletes []recordedCloudinaryDelete
	previousDelete := cloudinaryDeleteFunc
	previousImage := cloudinaryUploadImageFunc
	previousPDF := cloudinaryUploadPDFFunc
	t.Cleanup(func() {
		cloudinaryDeleteFunc = previousDelete
		cloudinaryUploadImageFunc = previousImage
		cloudinaryUploadPDFFunc = previousPDF
	})

	cloudinaryDeleteFunc = func(publicID string, resourceType string) error {
		deletes = append(deletes, recordedCloudinaryDelete{publicID: publicID, resourceType: resourceType})
		return nil
	}
	if imageFn != nil {
		cloudinaryUploadImageFunc = imageFn
	}
	if pdfFn != nil {
		cloudinaryUploadPDFFunc = pdfFn
	}
	return &deletes
}

func seedCreateTestUser(t *testing.T, firstName, lastName string) models.User {
	t.Helper()

	accountType := models.AccountTypeIndividual
	user := models.User{
		FirstName:   firstName,
		LastName:    lastName,
		Email:       "create-" + uuid.NewString() + "@example.com",
		Status:      models.StatusActive,
		AccountType: &accountType,
	}
	if err := postgres.DB.Create(&user).Error; err != nil {
		t.Fatalf("seed user failed: %v", err)
	}
	return user
}

func seedCreateTestSlug(t *testing.T, slug string) {
	t.Helper()

	user := seedCreateTestUser(t, "Seed", "User")
	profile := models.IndividualProfile{
		UserID:            user.ID,
		PublicUrlSlug:     slug,
		ProfileVisibility: "public",
	}
	if err := postgres.DB.Create(&profile).Error; err != nil {
		t.Fatalf("seed profile with slug %q failed: %v", slug, err)
	}
}

func testUploadFile(t *testing.T) *os.File {
	t.Helper()

	f, err := os.CreateTemp(t.TempDir(), "upload-*")
	if err != nil {
		t.Fatalf("create temp upload file: %v", err)
	}
	if _, err := f.WriteString("test file contents"); err != nil {
		t.Fatalf("write temp upload file: %v", err)
	}
	if _, err := f.Seek(0, 0); err != nil {
		t.Fatalf("rewind temp upload file: %v", err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

func validIndividualCreateRequest() profiledto.CreateIndividualProfileRequest {
	skills := []string{"Go", "React"}
	tools := []string{"Docker"}
	categories := []string{"Backend Development"}
	return profiledto.CreateIndividualProfileRequest{
		Phone:             utils.Ptr("+919812345678"),
		DateOfBirth:       utils.Ptr("1990-01-15"),
		Gender:            utils.Ptr("female"),
		CoverURL:          utils.Ptr("https://cdn.techguild.in/covers/kash.png"),
		Bio:               utils.Ptr("Backend engineer with 8 years of experience."),
		Country:           utils.Ptr("India"),
		City:              utils.Ptr("Bengaluru"),
		Headline:          utils.Ptr("Lead Backend Engineer"),
		PreferredLanguage: utils.Ptr("en"),
		TimeZone:          utils.Ptr("Asia/Kolkata"),
		ExperienceLevel:   utils.Ptr("senior"),
		Availability:      utils.Ptr("full-time"),
		HoursPerWeek:      utils.Ptr(40),
		Skills:            &skills,
		ToolsTechnologies: &tools,
		ServiceCategories: &categories,
		PortfolioURL:      utils.Ptr("https://cdn.techguild.in/portfolio/kash"),
		GithubURL:         utils.Ptr("https://github.com/kash"),
		LinkedinURL:       "https://linkedin.com/in/kash",
		TermsConfirmed:    utils.Ptr(true),
	}
}

func TestCreateIndividualProfile_UploadsFilesAndPersistsProfile(t *testing.T) {
	setupIndividualCreateTestDB(t)

	var imageName, pdfName string
	deletes := stubCreateCloudinaryUploads(t,
		func(_ multipart.File, filename string) (string, error) {
			imageName = filename
			return "https://res.cloudinary.com/demo/image/upload/v1/avatars/kash-avatar", nil
		},
		func(_ multipart.File, filename string) (string, error) {
			pdfName = filename
			return "https://res.cloudinary.com/demo/raw/upload/v1/resumes/kash-resume", nil
		},
	)

	user := seedCreateTestUser(t, "Kash", "Ek")
	svc := NewProfileService(&config.Config{})

	slug, err := svc.CreateIndividualProfile(
		user.ID.String(),
		validIndividualCreateRequest(),
		testUploadFile(t),
		"avatar-id",
		testUploadFile(t),
		"resume-id",
	)
	if err != nil {
		t.Fatalf("CreateIndividualProfile() error = %v", err)
	}
	if slug != "kash-ek" {
		t.Fatalf("slug = %q, want kash-ek", slug)
	}
	if imageName != "avatar-id" || pdfName != "resume-id" {
		t.Fatalf("upload filenames = (%q, %q), want (avatar-id, resume-id)", imageName, pdfName)
	}
	if len(*deletes) != 0 {
		t.Fatalf("unexpected Cloudinary rollback deletes: %+v", *deletes)
	}

	profile, err := svc.userRepo.GetIndividualProfileByUserID(user.ID.String())
	if err != nil {
		t.Fatalf("load created profile: %v", err)
	}
	if profile.PublicUrlSlug != "kash-ek" {
		t.Errorf("PublicUrlSlug = %q, want kash-ek", profile.PublicUrlSlug)
	}
	if profile.AvatarURL != "https://res.cloudinary.com/demo/image/upload/v1/avatars/kash-avatar" {
		t.Errorf("AvatarURL = %q", profile.AvatarURL)
	}
	if profile.ResumeURL != "https://res.cloudinary.com/demo/raw/upload/v1/resumes/kash-resume" {
		t.Errorf("ResumeURL = %q", profile.ResumeURL)
	}
	if profile.CoverURL != "https://cdn.techguild.in/covers/kash.png" {
		t.Errorf("CoverURL = %q", profile.CoverURL)
	}
	if profile.Phone == nil || *profile.Phone != "+919812345678" {
		t.Errorf("Phone = %v", profile.Phone)
	}
	if profile.Gender != models.GenderFemale {
		t.Errorf("Gender = %q, want female", profile.Gender)
	}
	if profile.HoursPerWeek == nil || *profile.HoursPerWeek != 40 {
		t.Errorf("HoursPerWeek = %v, want 40", profile.HoursPerWeek)
	}
	if len(profile.Skills) != 2 || profile.Skills[0] != "Go" || profile.Skills[1] != "React" {
		t.Errorf("Skills = %v, want [Go React]", profile.Skills)
	}
	if profile.LinkedinURL != "https://linkedin.com/in/kash" {
		t.Errorf("LinkedinURL = %q", profile.LinkedinURL)
	}
	if !profile.TermsConfirmed {
		t.Error("TermsConfirmed = false, want true")
	}
}

func TestCreateIndividualProfile_RollsBackAvatarWhenResumeUploadFails(t *testing.T) {
	for _, tc := range []struct {
		name      string
		uploadErr error
		wantErrIs error
	}{
		{
			name:      "invalid resume type maps to validation error",
			uploadErr: fmt.Errorf("%w: expected application/pdf", apperrors.ErrInvalidFileType),
			wantErrIs: apperrors.ErrValidation,
		},
		{
			name:      "cloudinary failure maps to internal error",
			uploadErr: errors.New("cloudinary unavailable"),
			wantErrIs: apperrors.ErrInternal,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupIndividualCreateTestDB(t)
			deletes := stubCreateCloudinaryUploads(t,
				func(multipart.File, string) (string, error) {
					return "https://res.cloudinary.com/demo/image/upload/v1/avatars/kash-avatar", nil
				},
				func(multipart.File, string) (string, error) {
					return "", tc.uploadErr
				},
			)

			user := seedCreateTestUser(t, "Kash", "Ek")
			svc := NewProfileService(&config.Config{})
			_, err := svc.CreateIndividualProfile(
				user.ID.String(),
				validIndividualCreateRequest(),
				testUploadFile(t),
				"avatar-id",
				testUploadFile(t),
				"resume-id",
			)
			if !errors.Is(err, tc.wantErrIs) {
				t.Fatalf("error = %v, want errors.Is(%v)", err, tc.wantErrIs)
			}
			assertDeleteRecorded(t, *deletes, "avatars/kash-avatar", "image")
			if len(*deletes) != 1 {
				t.Fatalf("deletes = %+v, want only the avatar rollback", *deletes)
			}
			var count int64
			if err := postgres.DB.Model(&models.IndividualProfile{}).Where("user_id = ?", user.ID).Count(&count).Error; err != nil {
				t.Fatalf("count profiles: %v", err)
			}
			if count != 0 {
				t.Fatalf("profile rows = %d, want 0 after failed create", count)
			}
		})
	}
}

func TestCreateIndividualProfile_RollsBackFilesWhenDBSaveFails(t *testing.T) {
	setupIndividualCreateTestDB(t)

	deletes := stubCreateCloudinaryUploads(t,
		func(multipart.File, string) (string, error) {
			return "https://res.cloudinary.com/demo/image/upload/v1/avatars/kash-avatar", nil
		},
		func(multipart.File, string) (string, error) {
			return "https://res.cloudinary.com/demo/raw/upload/v1/resumes/kash-resume", nil
		},
	)

	otherUser := seedCreateTestUser(t, "Other", "User")
	otherProfile := models.IndividualProfile{
		UserID:            otherUser.ID,
		Phone:             utils.Ptr("+919812345678"),
		PublicUrlSlug:     "other-user",
		ProfileVisibility: "public",
	}
	if err := postgres.DB.Create(&otherProfile).Error; err != nil {
		t.Fatalf("seed conflicting profile: %v", err)
	}

	user := seedCreateTestUser(t, "Kash", "Ek")
	svc := NewProfileService(&config.Config{})
	_, err := svc.CreateIndividualProfile(
		user.ID.String(),
		validIndividualCreateRequest(),
		testUploadFile(t),
		"avatar-id",
		testUploadFile(t),
		"resume-id",
	)
	if !errors.Is(err, apperrors.ErrInternal) {
		t.Fatalf("error = %v, want internal error", err)
	}
	assertDeleteRecorded(t, *deletes, "avatars/kash-avatar", "image")
	assertDeleteRecorded(t, *deletes, "resumes/kash-resume", "raw")
	if len(*deletes) != 2 {
		t.Fatalf("deletes = %+v, want avatar and resume rollback", *deletes)
	}

	var count int64
	if err := postgres.DB.Model(&models.IndividualProfile{}).Where("user_id = ?", user.ID).Count(&count).Error; err != nil {
		t.Fatalf("count profiles: %v", err)
	}
	if count != 0 {
		t.Fatalf("profile rows = %d, want 0 after failed create", count)
	}
}

func assertDeleteRecorded(t *testing.T, deletes []recordedCloudinaryDelete, publicID, resourceType string) {
	t.Helper()
	for _, del := range deletes {
		if del.publicID == publicID && del.resourceType == resourceType {
			return
		}
	}
	t.Fatalf("expected Cloudinary delete %q (%s), got %+v", publicID, resourceType, deletes)
}

func assertValidContractSlug(t *testing.T, slug string) {
	t.Helper()
	if len(slug) < minSlugLength || len(slug) > maxSlugLength {
		t.Fatalf("slug %q length = %d, want %d..%d", slug, len(slug), minSlugLength, maxSlugLength)
	}
	if !contractSlugPattern.MatchString(slug) {
		t.Fatalf("slug %q does not match %s", slug, contractSlugPattern)
	}
	if strings.HasPrefix(slug, "-") || strings.HasSuffix(slug, "-") {
		t.Fatalf("slug %q must not start or end with a hyphen", slug)
	}
}

func TestSlugifyFollowsContract(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{name: "normal name", input: "Kash Ek", want: "kash-ek"},
		{name: "special characters collapse", input: "John--Doe__123!", want: "john-doe-123"},
		{name: "empty base falls back", input: "!!!", want: "user"},
		{name: "short base is padded", input: "A", want: "a-user"},
		{name: "long base is truncated", input: strings.Repeat("a", 60), want: strings.Repeat("a", 50)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := slugify(tc.input)
			if got != tc.want {
				t.Fatalf("slugify(%q) = %q, want %q", tc.input, got, tc.want)
			}
			assertValidContractSlug(t, got)
		})
	}

	truncatedWithHyphen := slugify(strings.Repeat("word ", 20))
	assertValidContractSlug(t, truncatedWithHyphen)
}

func TestGenerateUniqueSlugHandlesCollisionsAndLimits(t *testing.T) {
	setupIndividualCreateTestDB(t)
	svc := NewProfileService(&config.Config{})

	t.Run("numeric suffix on collision", func(t *testing.T) {
		seedCreateTestSlug(t, "kash-ek")
		seedCreateTestSlug(t, "kash-ek-2")
		slug, err := svc.generateUniqueSlug("Kash Ek")
		if err != nil {
			t.Fatalf("generateUniqueSlug() error = %v", err)
		}
		if slug != "kash-ek-3" {
			t.Fatalf("slug = %q, want kash-ek-3", slug)
		}
		assertValidContractSlug(t, slug)
	})

	t.Run("short name stays valid after suffix", func(t *testing.T) {
		seedCreateTestSlug(t, "a-user")
		slug, err := svc.generateUniqueSlug("A")
		if err != nil {
			t.Fatalf("generateUniqueSlug() error = %v", err)
		}
		if slug != "a-user-2" {
			t.Fatalf("slug = %q, want a-user-2", slug)
		}
		assertValidContractSlug(t, slug)
	})

	t.Run("long name collision stays within max length", func(t *testing.T) {
		base := strings.Repeat("b", 50)
		seedCreateTestSlug(t, base)
		slug, err := svc.generateUniqueSlug(strings.Repeat("b", 70))
		if err != nil {
			t.Fatalf("generateUniqueSlug() error = %v", err)
		}
		if slug == base {
			t.Fatalf("slug = %q, want a suffixed collision candidate", slug)
		}
		assertValidContractSlug(t, slug)
	})

	t.Run("random fallback uses contract-safe suffix", func(t *testing.T) {
		base := "fallback-name"
		seedCreateTestSlug(t, base)
		for n := 2; n <= 6; n++ {
			seedCreateTestSlug(t, fmt.Sprintf("%s-%d", base, n))
		}
		slug, err := svc.generateUniqueSlug("Fallback Name")
		if err != nil {
			t.Fatalf("generateUniqueSlug() error = %v", err)
		}
		assertValidContractSlug(t, slug)
		prefix := base + "-"
		if !strings.HasPrefix(slug, prefix) {
			t.Fatalf("slug = %q, want prefix %q", slug, prefix)
		}
		suffix := strings.TrimPrefix(slug, prefix)
		if len(suffix) != slugRandomLength || !regexp.MustCompile(`^[a-z0-9]+$`).MatchString(suffix) {
			t.Fatalf("fallback suffix = %q, want %d lowercase alphanumeric chars", suffix, slugRandomLength)
		}
	})

	t.Run("check-slug alternatives respect contract", func(t *testing.T) {
		longSlug := strings.Repeat("c", 50)
		seedCreateTestSlug(t, longSlug)
		resp, err := svc.CheckSlugAvailability(longSlug)
		if err != nil {
			t.Fatalf("CheckSlugAvailability() error = %v", err)
		}
		if resp.Available {
			t.Fatal("Available = true, want false")
		}
		if len(resp.Alternatives) != 3 {
			t.Fatalf("Alternatives = %v, want 3 candidates", resp.Alternatives)
		}
		for _, alt := range resp.Alternatives {
			assertValidContractSlug(t, alt)
		}
	})
}
