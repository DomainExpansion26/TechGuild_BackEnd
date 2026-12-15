package service

import (
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"techguild-backend/apperrors"
	"techguild-backend/config"
	"techguild-backend/database/postgres"
	profiledto "techguild-backend/modules/profile/dto"
	"techguild-backend/models"
	"techguild-backend/utils"
)

// PROFILE-101: permanent delete must purge the profile's Cloudinary assets with
// the right resource types and remove the profile row before the user row, and
// OAuth-only accounts must be able to re-authenticate without a password.

func setupProfileDeleteTestDB(t *testing.T) {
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
		&models.UserSession{},
	); err != nil {
		t.Fatalf("auto-migrate test schema: %v", err)
	}

	previous := postgres.DB
	postgres.DB = db
	t.Cleanup(func() { postgres.DB = previous })
}

func stubProfileCloudinaryDelete(t *testing.T) *[]string {
	t.Helper()

	var calls []string
	previous := cloudinaryDeleteFunc
	cloudinaryDeleteFunc = func(publicID string, resourceType string) error {
		calls = append(calls, publicID+"|"+resourceType)
		return nil
	}
	t.Cleanup(func() { cloudinaryDeleteFunc = previous })

	return &calls
}

func seedProfileUser(t *testing.T, password string, oauthOnly bool) models.User {
	t.Helper()

	accountType := models.AccountTypeIndividual
	user := models.User{
		FirstName:   "Test",
		Email:       "pd-" + uuid.NewString() + "@example.com",
		Status:      models.StatusActive,
		AccountType: &accountType,
	}

	if password != "" {
		hash, err := utils.HashPassword(password)
		if err != nil {
			t.Fatalf("hash password failed: %v", err)
		}
		user.PasswordHash = hash
	}
	if oauthOnly {
		provider := "google"
		subject := "sub-" + uuid.NewString()
		user.OAuthProvider = &provider
		user.OAuthID = &subject
	}

	if err := postgres.DB.Create(&user).Error; err != nil {
		t.Fatalf("seed profile user failed: %v", err)
	}
	return user
}

func TestDeleteAccountPermanently_PurgesProfileAndAssets(t *testing.T) {
	setupProfileDeleteTestDB(t)
	calls := stubProfileCloudinaryDelete(t)

	user := seedProfileUser(t, "Sup3rSecret!", false)
	profile := models.IndividualProfile{
		UserID:    user.ID,
		AvatarURL: "https://res.cloudinary.com/demo/image/upload/v1/avatars/pd-avatar.png",
		ResumeURL: "https://res.cloudinary.com/demo/raw/upload/v1/resumes/pd-resume.pdf",
	}
	if err := postgres.DB.Create(&profile).Error; err != nil {
		t.Fatalf("seed profile failed: %v", err)
	}

	svc := NewProfileService(&config.Config{})
	if err := svc.DeleteAccountPermanently(user.ID.String(), "Sup3rSecret!"); err != nil {
		t.Fatalf("permanent delete must succeed for a password user: %v", err)
	}

	want := map[string]bool{
		"avatars/pd-avatar|image": false,
		"resumes/pd-resume|raw":   false,
	}
	for _, c := range *calls {
		if _, ok := want[c]; ok {
			want[c] = true
		}
	}
	for call, seen := range want {
		if !seen {
			t.Errorf("expected Cloudinary delete %q to be invoked", call)
		}
	}

	var profileCount int64
	if err := postgres.DB.Unscoped().Model(&models.IndividualProfile{}).
		Where("user_id = ?", user.ID).Count(&profileCount).Error; err != nil {
		t.Fatalf("count profile rows: %v", err)
	}
	if profileCount != 0 {
		t.Fatalf("profile row must be removed, got %d", profileCount)
	}

	var userCount int64
	if err := postgres.DB.Unscoped().Model(&models.User{}).
		Where("id = ?", user.ID).Count(&userCount).Error; err != nil {
		t.Fatalf("count user rows: %v", err)
	}
	if userCount != 0 {
		t.Fatalf("user row must be removed, got %d", userCount)
	}
}

func TestDeactivateAccount_OAuthOnlyUserSucceeds(t *testing.T) {
	setupProfileDeleteTestDB(t)

	user := seedProfileUser(t, "", true)
	svc := NewProfileService(&config.Config{})

	req := profiledto.DeactivateAccountRequest{Password: "", Confirmation: true}
	if err := svc.DeactivateAccount(user.ID.String(), req); err != nil {
		t.Fatalf("OAuth-only deactivate must succeed via the OAuth session: %v", err)
	}

	var reloaded models.User
	if err := postgres.DB.Where("id = ?", user.ID).First(&reloaded).Error; err != nil {
		t.Fatalf("reload user failed: %v", err)
	}
	if reloaded.Status != models.StatusDeactivated {
		t.Fatalf("status = %q, want %q", reloaded.Status, models.StatusDeactivated)
	}
}

func TestDeleteAccountPermanently_OAuthOnlyUserSucceeds(t *testing.T) {
	setupProfileDeleteTestDB(t)

	user := seedProfileUser(t, "", true)
	svc := NewProfileService(&config.Config{})

	if err := svc.DeleteAccountPermanently(user.ID.String(), ""); err != nil {
		t.Fatalf("OAuth-only permanent delete must succeed via the OAuth session: %v", err)
	}

	var userCount int64
	if err := postgres.DB.Unscoped().Model(&models.User{}).
		Where("id = ?", user.ID).Count(&userCount).Error; err != nil {
		t.Fatalf("count user rows: %v", err)
	}
	if userCount != 0 {
		t.Fatalf("user row must be removed, got %d", userCount)
	}
}

func TestSensitiveAccountActions_PasswordUserStillRequiresPassword(t *testing.T) {
	setupProfileDeleteTestDB(t)

	user := seedProfileUser(t, "Correct1!", false)
	svc := NewProfileService(&config.Config{})

	if err := svc.DeactivateAccount(user.ID.String(), profiledto.DeactivateAccountRequest{
		Password:     "Wrong1!",
		Confirmation: true,
	}); !errors.Is(err, apperrors.ErrInvalidPassword) {
		t.Fatalf("deactivate with a wrong password must be rejected, got %v", err)
	}

	if err := svc.DeleteAccountPermanently(user.ID.String(), ""); !errors.Is(err, apperrors.ErrInvalidPassword) {
		t.Fatalf("permanent delete with an empty password must be rejected, got %v", err)
	}

	// The account is untouched.
	var reloaded models.User
	if err := postgres.DB.Where("id = ?", user.ID).First(&reloaded).Error; err != nil {
		t.Fatalf("reload user failed: %v", err)
	}
	if reloaded.Status != models.StatusActive {
		t.Fatalf("a rejected action must not change the account, status = %q", reloaded.Status)
	}
}

func TestSensitiveAccountActions_EmptyPasswordNonOAuthRefused(t *testing.T) {
	setupProfileDeleteTestDB(t)

	user := seedProfileUser(t, "", false) // no password and no OAuth identity
	svc := NewProfileService(&config.Config{})

	if err := svc.DeactivateAccount(user.ID.String(), profiledto.DeactivateAccountRequest{
		Password:     "x",
		Confirmation: true,
	}); !errors.Is(err, apperrors.ErrPasswordNotSet) {
		t.Fatalf("deactivate without password or OAuth must be refused, got %v", err)
	}

	if err := svc.DeleteAccountPermanently(user.ID.String(), "x"); !errors.Is(err, apperrors.ErrPasswordNotSet) {
		t.Fatalf("permanent delete without password or OAuth must be refused, got %v", err)
	}
}
