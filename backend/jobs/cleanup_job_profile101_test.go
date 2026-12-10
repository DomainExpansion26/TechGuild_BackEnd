package jobs

import (
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"techguild-backend/database/postgres"
	"techguild-backend/models"
)

// PROFILE-101: the scheduled-deletion cleanup must delete a resume with the
// resource type it was uploaded as ("raw"), and must clear the phone number
// along with the rest of the PII when anonymizing the account.

func setupCleanupTestDB(t *testing.T) {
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
		&models.UserTwoFactorAuthentication{},
		&models.UserRecoveryCode{},
		&models.UserSession{},
	); err != nil {
		t.Fatalf("auto-migrate test schema: %v", err)
	}

	previous := postgres.DB
	postgres.DB = db
	t.Cleanup(func() { postgres.DB = previous })
}

func stubCleanupCloudinaryDelete(t *testing.T) *[]string {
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

func seedScheduledDeletionUser(t *testing.T, accountType models.AccountType, phone *string) models.User {
	t.Helper()

	past := time.Now().Add(-time.Hour)
	user := models.User{
		FirstName:             "Old",
		LastName:              "Name",
		Email:                 "cleanup-" + uuid.NewString() + "@example.com",
		Phone:                 phone,
		Status:                models.StatusDeactivated,
		AccountType:           &accountType,
		ScheduledDeletionDate: &past,
	}
	if err := postgres.DB.Create(&user).Error; err != nil {
		t.Fatalf("seed scheduled-deletion user failed: %v", err)
	}
	return user
}

func assertDeleteCalled(t *testing.T, calls []string, want string) {
	t.Helper()
	for _, c := range calls {
		if c == want {
			return
		}
	}
	t.Errorf("expected Cloudinary delete %q to be invoked; got %d call(s)", want, len(calls))
}

func TestCleanupJob_ResumeDeletedAsRawAsset(t *testing.T) {
	setupCleanupTestDB(t)
	calls := stubCleanupCloudinaryDelete(t)

	accountType := models.AccountTypeIndividual
	user := seedScheduledDeletionUser(t, accountType, nil)

	profile := models.IndividualProfile{
		UserID:    user.ID,
		AvatarURL: "https://res.cloudinary.com/demo/image/upload/v1/avatars/cleanup-avatar.png",
		ResumeURL: "https://res.cloudinary.com/demo/raw/upload/v1/resumes/cleanup-resume.pdf",
	}
	if err := postgres.DB.Create(&profile).Error; err != nil {
		t.Fatalf("seed profile failed: %v", err)
	}

	runCleanup()

	assertDeleteCalled(t, *calls, "avatars/cleanup-avatar|image")
	assertDeleteCalled(t, *calls, "resumes/cleanup-resume|raw")

	var profileCount int64
	if err := postgres.DB.Unscoped().Model(&models.IndividualProfile{}).
		Where("user_id = ?", user.ID).Count(&profileCount).Error; err != nil {
		t.Fatalf("count profile rows: %v", err)
	}
	if profileCount != 0 {
		t.Fatalf("profile row must be hard-deleted, got %d", profileCount)
	}
}

func TestCleanupJob_AnonymizationClearsPhone(t *testing.T) {
	setupCleanupTestDB(t)
	_ = stubCleanupCloudinaryDelete(t)

	phone := "+910000000000"
	user := seedScheduledDeletionUser(t, models.AccountTypeIndividual, &phone)

	runCleanup()

	var reloaded models.User
	if err := postgres.DB.Where("id = ?", user.ID).First(&reloaded).Error; err != nil {
		t.Fatalf("reload user failed: %v", err)
	}
	if reloaded.Phone != nil {
		t.Fatal("phone must be cleared when the account is anonymized")
	}
	if reloaded.Status != models.StatusDeleted {
		t.Fatalf("status = %q, want %q", reloaded.Status, models.StatusDeleted)
	}
}
