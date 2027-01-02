package service

import (
	"fmt"
	"testing"

	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"techguild-backend/database/postgres"
	"techguild-backend/models"
	kycrepo "techguild-backend/modules/kyc/repository"
)

func setupKYC101TestDB(t *testing.T) *gorm.DB {
	t.Helper()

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
		&models.VerificationRecord{},
		&models.VerificationDocument{},
		&models.GovtIDDedup{},
		&models.BusinessPANDedup{},
		&models.BulkReviewItem{},
		&models.VerificationAuditLog{},
	); err != nil {
		t.Fatalf("auto-migrate test schema: %v", err)
	}

	previous := postgres.DB
	postgres.DB = db
	t.Cleanup(func() { postgres.DB = previous })

	return db
}

func seedKYC101User(t *testing.T, db *gorm.DB) models.User {
	t.Helper()
	user := models.User{
		FirstName: "Kyc",
		LastName:  "User",
		Email:     fmt.Sprintf("%s@example.com", uuid.NewString()),
		Status:    models.StatusActive,
	}
	if err := db.Create(&user).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}
	return user
}

// KYC-101: polling status for an already-approved user must return the approved
// terminal record and must not create a second draft.
func TestGetStatus_ApprovedUserGetsNoNewDraft(t *testing.T) {
	db := setupKYC101TestDB(t)
	user := seedKYC101User(t, db)
	record := models.VerificationRecord{
		UserID:     user.ID,
		Type:       models.VerificationIndividual,
		Status:     models.VerificationApproved,
		GovtIDHash: "hash-approved",
	}
	if err := db.Omit(clause.Associations).Create(&record).Error; err != nil {
		t.Fatalf("seed approved record: %v", err)
	}

	svc := newTestVerificationService(t, kycrepo.NewVerificationRecordsRepository(), &mockUserRepo{}, nil)

	status, err := svc.GetStatus(user.ID.String())
	if err != nil {
		t.Fatalf("GetStatus returned an error: %v", err)
	}
	if status.Status != string(models.VerificationApproved) {
		t.Fatalf("status = %q, want approved", status.Status)
	}

	var count int64
	if err := db.Model(&models.VerificationRecord{}).Where("user_id = ?", user.ID).Count(&count).Error; err != nil {
		t.Fatalf("count records: %v", err)
	}
	if count != 1 {
		t.Fatalf("verification records = %d, want 1 (no new draft for an approved user)", count)
	}
}

// KYC-101: approving twice must award the +40 bonus exactly once.
func TestAdminBulkApprove_AwardsBonusPointsOnce(t *testing.T) {
	db := setupKYC101TestDB(t)
	user := seedKYC101User(t, db)
	record := models.VerificationRecord{
		UserID:         user.ID,
		Type:           models.VerificationIndividual,
		Status:         models.VerificationPending,
		MLStatus:       models.MLStatusCompleted,
		ReviewPriority: models.ReviewPriorityAutoEligible,
		GovtIDHash:     "hash-once",
	}
	if err := db.Omit(clause.Associations).Create(&record).Error; err != nil {
		t.Fatalf("seed pending record: %v", err)
	}

	svc := newTestVerificationService(t, kycrepo.NewVerificationRecordsRepository(), &mockUserRepo{}, nil)
	adminID := uuid.NewString()

	count, err := svc.AdminBulkApprove([]string{record.ID.String()}, adminID)
	if err != nil {
		t.Fatalf("first bulk approve returned an error: %v", err)
	}
	if count != 1 {
		t.Fatalf("first bulk approve count = %d, want 1", count)
	}
	count, err = svc.AdminBulkApprove([]string{record.ID.String()}, adminID)
	if err != nil {
		t.Fatalf("duplicate bulk approve must be a no-op, got: %v", err)
	}
	if count != 0 {
		t.Fatalf("duplicate bulk approve count = %d, want 0", count)
	}

	var got models.User
	if err := db.First(&got, "id = ?", user.ID).Error; err != nil {
		t.Fatalf("reload user: %v", err)
	}
	if got.Points != kycApprovalBonusPoints {
		t.Fatalf("points = %d, want %d (awarded exactly once)", got.Points, kycApprovalBonusPoints)
	}

	var rec models.VerificationRecord
	if err := db.First(&rec, "id = ?", record.ID).Error; err != nil {
		t.Fatalf("reload record: %v", err)
	}
	if rec.Status != models.VerificationApproved {
		t.Fatalf("status = %q, want approved", rec.Status)
	}
	if rec.BonusAwardedAt == nil {
		t.Fatal("bonus_awarded_at = nil, want set (idempotency marker)")
	}
}
