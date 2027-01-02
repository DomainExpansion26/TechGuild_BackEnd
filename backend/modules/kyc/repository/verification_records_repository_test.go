package repository

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"techguild-backend/apperrors"
	"techguild-backend/database/postgres"
	"techguild-backend/models"
)

// setupVerificationTestDB spins up an isolated in-memory SQLite database and
// swaps it into the package-level postgres.DB handle used by the repository.
// Each test gets its own database (unique DSN) so tests can't see each other's
// rows.
func setupVerificationTestDB(t *testing.T) *gorm.DB {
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
	// A single connection keeps the :memory: database alive and consistent.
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

func createTestUser(t *testing.T, db *gorm.DB) models.User {
	t.Helper()

	user := models.User{
		FirstName: "Test",
		LastName:  "User",
		Email:     fmt.Sprintf("test-%s@example.com", uuid.NewString()),
		Status:    models.StatusActive,
	}
	if err := db.Create(&user).Error; err != nil {
		t.Fatalf("create test user: %v", err)
	}
	return user
}

// seedVerificationRecord inserts a record with the auto-eligible baseline and
// lets the caller override individual fields.
func seedVerificationRecord(
	t *testing.T,
	db *gorm.DB,
	userID uuid.UUID,
	mutate func(*models.VerificationRecord),
) models.VerificationRecord {
	t.Helper()

	completed := time.Now().Add(-25 * time.Hour)
	record := models.VerificationRecord{
		UserID:         userID,
		Type:           models.VerificationIndividual,
		Status:         models.VerificationPending,
		MLStatus:       models.MLStatusCompleted,
		ReviewPriority: models.ReviewPriorityAutoEligible,
		MLCompletedAt:  &completed,
	}
	if mutate != nil {
		mutate(&record)
	}
	if err := db.Omit(clause.Associations).Create(&record).Error; err != nil {
		t.Fatalf("create verification record: %v", err)
	}
	return record
}

func hoursAgo(hours float64) *time.Time {
	value := time.Now().Add(-time.Duration(hours * float64(time.Hour)))
	return &value
}

func TestGetAutoEligibleQueue_FiltersAndOrders(t *testing.T) {
	db := setupVerificationTestDB(t)
	user := createTestUser(t, db)

	oldest := seedVerificationRecord(t, db, user.ID, func(r *models.VerificationRecord) {
		r.MLCompletedAt = hoursAgo(30)
	})
	newer := seedVerificationRecord(t, db, user.ID, func(r *models.VerificationRecord) {
		r.MLCompletedAt = hoursAgo(26)
	})

	// Every record below must be excluded by exactly one guard.
	seedVerificationRecord(t, db, user.ID, func(r *models.VerificationRecord) {
		r.MLCompletedAt = hoursAgo(23) // hold window not elapsed
	})
	seedVerificationRecord(t, db, user.ID, func(r *models.VerificationRecord) {
		r.MLCompletedAt = hoursAgo(30)
		r.AutoApprovedAt = hoursAgo(1)
	})
	seedVerificationRecord(t, db, user.ID, func(r *models.VerificationRecord) {
		r.MLCompletedAt = hoursAgo(30)
		r.BulkApprovedAt = hoursAgo(1)
	})
	seedVerificationRecord(t, db, user.ID, func(r *models.VerificationRecord) {
		r.MLCompletedAt = hoursAgo(30)
		r.RejectedAt = hoursAgo(1)
	})
	seedVerificationRecord(t, db, user.ID, func(r *models.VerificationRecord) {
		r.MLCompletedAt = hoursAgo(30)
		r.BulkReviewRequestedAt = hoursAgo(1)
	})
	seedVerificationRecord(t, db, user.ID, func(r *models.VerificationRecord) {
		r.MLCompletedAt = hoursAgo(30)
		r.ReviewPriority = models.ReviewPriorityManual
	})
	seedVerificationRecord(t, db, user.ID, func(r *models.VerificationRecord) {
		r.MLCompletedAt = hoursAgo(30)
		r.Status = models.VerificationApproved
	})
	seedVerificationRecord(t, db, user.ID, func(r *models.VerificationRecord) {
		r.MLCompletedAt = hoursAgo(30)
		r.MLStatus = models.MLStatusQueued
	})
	seedVerificationRecord(t, db, user.ID, func(r *models.VerificationRecord) {
		r.MLCompletedAt = nil // ML never completed
	})

	repo := NewVerificationRecordsRepository()

	records, total, err := repo.GetAutoEligibleQueue(10, 0, 24)
	if err != nil {
		t.Fatalf("GetAutoEligibleQueue returned an error: %v", err)
	}
	if total != 2 {
		t.Fatalf("total = %d, want 2", total)
	}
	if len(records) != 2 {
		t.Fatalf("returned %d record(s), want 2", len(records))
	}
	if records[0].ID != oldest.ID {
		t.Errorf("records[0] = %s, want oldest record %s", records[0].ID, oldest.ID)
	}
	if records[1].ID != newer.ID {
		t.Errorf("records[1] = %s, want newer record %s", records[1].ID, newer.ID)
	}

	// Pagination must keep the total (unfiltered by limit) and slice correctly.
	page, total, err := repo.GetAutoEligibleQueue(1, 0, 24)
	if err != nil {
		t.Fatalf("GetAutoEligibleQueue(limit=1) returned an error: %v", err)
	}
	if total != 2 || len(page) != 1 || page[0].ID != oldest.ID {
		t.Errorf("first page = (total=%d, len=%d), want (2, 1) starting at %s", total, len(page), oldest.ID)
	}

	page, total, err = repo.GetAutoEligibleQueue(1, 1, 24)
	if err != nil {
		t.Fatalf("GetAutoEligibleQueue(offset=1) returned an error: %v", err)
	}
	if total != 2 || len(page) != 1 || page[0].ID != newer.ID {
		t.Errorf("second page = (total=%d, len=%d), want (2, 1) starting at %s", total, len(page), newer.ID)
	}
}

func TestGetAutoEligibleQueue_RespectsConfiguredAge(t *testing.T) {
	db := setupVerificationTestDB(t)
	user := createTestUser(t, db)

	seedVerificationRecord(t, db, user.ID, func(r *models.VerificationRecord) {
		r.MLCompletedAt = hoursAgo(5)
	})

	repo := NewVerificationRecordsRepository()

	records, total, err := repo.GetAutoEligibleQueue(10, 0, 24)
	if err != nil {
		t.Fatalf("GetAutoEligibleQueue returned an error: %v", err)
	}
	if total != 0 || len(records) != 0 {
		t.Fatalf("24h window returned %d record(s) for a 5h-old record, want 0", len(records))
	}

	records, total, err = repo.GetAutoEligibleQueue(10, 0, 1)
	if err != nil {
		t.Fatalf("GetAutoEligibleQueue returned an error: %v", err)
	}
	if total != 1 || len(records) != 1 {
		t.Fatalf("1h window returned %d record(s) for a 5h-old record, want 1", len(records))
	}
}

// TestBulkApprove_RunsSideEffectsInSameTransaction locks in the HIGH-severity
// fix: bulk approve must register the dedup hash, award the KYC bonus and
// activate the account, and a failing hook must roll the whole batch back.
func TestBulkApprove_RunsSideEffectsInSameTransaction(t *testing.T) {
	db := setupVerificationTestDB(t)
	user := createTestUser(t, db)
	// Inactive until KYC approval activates it.
	if err := db.Model(&models.User{}).
		Where("id = ?", user.ID).
		Update("status", "pending").Error; err != nil {
		t.Fatalf("reset user status: %v", err)
	}

	const idHash = "hash-abc"
	record := seedVerificationRecord(t, db, user.ID, func(r *models.VerificationRecord) {
		r.GovtIDHash = idHash
	})

	repo := NewVerificationRecordsRepository()
	hookCalls := 0
	_, err := repo.BulkApprove([]string{record.ID.String()}, uuid.New(), func(tx *gorm.DB, rec *models.VerificationRecord) error {
		hookCalls++
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&models.GovtIDDedup{
			GovtIDHash: rec.GovtIDHash,
			UserID:     rec.UserID,
		}).Error; err != nil {
			return err
		}
		if err := tx.Model(&models.User{}).Where("id = ?", rec.UserID).
			UpdateColumn("points", gorm.Expr("points + ?", 40)).Error; err != nil {
			return err
		}
		return tx.Model(&models.User{}).Where("id = ?", rec.UserID).
			Update("status", string(models.StatusActive)).Error
	})
	if err != nil {
		t.Fatalf("BulkApprove returned an error: %v", err)
	}
	if hookCalls != 1 {
		t.Fatalf("side-effect hook ran %d time(s), want 1", hookCalls)
	}

	var dedup models.GovtIDDedup
	if err := db.Where("govt_id_hash = ?", idHash).First(&dedup).Error; err != nil {
		t.Fatalf("dedup hash was not registered by bulk approve: %v", err)
	}

	var refreshed models.User
	if err := db.First(&refreshed, "id = ?", user.ID).Error; err != nil {
		t.Fatalf("reload user: %v", err)
	}
	if refreshed.Points < 40 {
		t.Errorf("user points = %d after bulk approve, want >= 40", refreshed.Points)
	}
	if refreshed.Status != models.StatusActive {
		t.Errorf("user status = %q after bulk approve, want %q", refreshed.Status, models.StatusActive)
	}
}

// TestBulkApprove_RollsBackWhenSideEffectFails proves the batch is atomic: a
// failing side effect must leave the records unapproved and no dedup rows.
func TestBulkApprove_RollsBackWhenSideEffectFails(t *testing.T) {
	db := setupVerificationTestDB(t)
	user := createTestUser(t, db)
	record := seedVerificationRecord(t, db, user.ID, func(r *models.VerificationRecord) {
		r.GovtIDHash = "hash-rollback"
	})

	repo := NewVerificationRecordsRepository()
	boom := fmt.Errorf("simulated side-effect failure")
	_, err := repo.BulkApprove([]string{record.ID.String()}, uuid.New(),
		func(tx *gorm.DB, rec *models.VerificationRecord) error { return boom })
	if err == nil {
		t.Fatal("BulkApprove swallowed a side-effect failure")
	}

	var refreshed models.VerificationRecord
	if err := db.First(&refreshed, "id = ?", record.ID).Error; err != nil {
		t.Fatalf("reload record: %v", err)
	}
	if refreshed.Status == models.VerificationApproved {
		t.Error("record stayed approved after the side-effect failure rolled back")
	}
}

func TestBulkApprove_ValidatesInput(t *testing.T) {
	setupVerificationTestDB(t)
	repo := NewVerificationRecordsRepository()
	adminID := uuid.New()

	if _, err := repo.BulkApprove(nil, adminID, nil); err == nil {
		t.Fatal("BulkApprove accepted an empty ID list")
	}

	if _, err := repo.BulkApprove([]string{"not-a-uuid"}, adminID, nil); err == nil {
		t.Fatal("BulkApprove accepted an invalid verification UUID")
	}

	valid := uuid.NewString()
	if _, err := repo.BulkApprove([]string{valid, "still-not-a-uuid"}, adminID, nil); err == nil {
		t.Fatal("BulkApprove accepted a list containing an invalid verification UUID")
	}
}

func TestGetAutoEligibleQueue_ExcludesRecordsPulledForReview(t *testing.T) {
	db := setupVerificationTestDB(t)
	user := createTestUser(t, db)

	seedVerificationRecord(t, db, user.ID, func(r *models.VerificationRecord) {
		r.MLCompletedAt = hoursAgo(30)
		r.BulkReviewRequestedAt = hoursAgo(1)
	})

	repo := NewVerificationRecordsRepository()

	records, total, err := repo.GetAutoEligibleQueue(10, 0, 24)
	if err != nil {
		t.Fatalf("GetAutoEligibleQueue returned an error: %v", err)
	}
	if total != 0 || len(records) != 0 {
		t.Fatalf("record with bulk_review_requested_at was returned from the auto-eligible queue")
	}
}

// ---------------------------------------------------------------------------
// KYC-101: approved is terminal; approve actions are status-guarded
// ---------------------------------------------------------------------------

// An approved record must be visible to status lookup (terminal), so callers do
// not create a fresh draft for an already-verified user.
func TestGetActiveVerificationByUser_ReturnsApprovedRecord(t *testing.T) {
	db := setupVerificationTestDB(t)
	user := createTestUser(t, db)
	record := seedVerificationRecord(t, db, user.ID, func(r *models.VerificationRecord) {
		r.Status = models.VerificationApproved
	})

	repo := NewVerificationRecordsRepository()
	got, err := repo.GetActiveVerificationByUser(user.ID.String())
	if err != nil {
		t.Fatalf("GetActiveVerificationByUser returned an error: %v", err)
	}
	if got.ID != record.ID || got.Status != models.VerificationApproved {
		t.Fatalf("got (id=%s status=%s), want (id=%s status=approved)", got.ID, got.Status, record.ID)
	}
}

// Approving a non-pending record must be rejected and leave the record as-is.
func TestApproveVerification_RejectsNonPending(t *testing.T) {
	db := setupVerificationTestDB(t)
	user := createTestUser(t, db)
	record := seedVerificationRecord(t, db, user.ID, func(r *models.VerificationRecord) {
		r.Status = models.VerificationApproved
	})

	repo := NewVerificationRecordsRepository()
	if err := repo.ApproveVerification(record.ID.String()); !errors.Is(err, apperrors.ErrInvalidState) {
		t.Fatalf("ApproveVerification on an approved record = %v, want apperrors.ErrInvalidState", err)
	}

	var got models.VerificationRecord
	if err := db.First(&got, "id = ?", record.ID).Error; err != nil {
		t.Fatalf("reload record: %v", err)
	}
	if got.Status != models.VerificationApproved {
		t.Fatalf("status = %q, want approved (unchanged)", got.Status)
	}

	// A pending record still transitions.
	pending := seedVerificationRecord(t, db, user.ID, nil)
	if err := repo.ApproveVerification(pending.ID.String()); err != nil {
		t.Fatalf("ApproveVerification on a pending record returned an error: %v", err)
	}
}

// A duplicate bulk approve (all records already decided) is a no-op: no status
// change and no side-effect hook.
func TestBulkApprove_NoopOnNonPending(t *testing.T) {
	db := setupVerificationTestDB(t)
	user := createTestUser(t, db)
	record := seedVerificationRecord(t, db, user.ID, func(r *models.VerificationRecord) {
		r.Status = models.VerificationApproved
	})

	repo := NewVerificationRecordsRepository()
	hookCalls := 0
	_, err := repo.BulkApprove([]string{record.ID.String()}, uuid.New(), func(*gorm.DB, *models.VerificationRecord) error {
		hookCalls++
		return nil
	})
	if err != nil {
		t.Fatalf("BulkApprove on a non-pending record returned an error: %v", err)
	}
	if hookCalls != 0 {
		t.Fatalf("side-effect hook ran %d time(s), want 0", hookCalls)
	}

	var got models.VerificationRecord
	if err := db.First(&got, "id = ?", record.ID).Error; err != nil {
		t.Fatalf("reload record: %v", err)
	}
	if got.Status != models.VerificationApproved {
		t.Fatalf("status = %q, want approved (unchanged)", got.Status)
	}
}

// A manual action on a non-pending record must be rejected with no audit entry.
func TestMarkManualAction_RejectsNonPending(t *testing.T) {
	db := setupVerificationTestDB(t)
	user := createTestUser(t, db)
	record := seedVerificationRecord(t, db, user.ID, func(r *models.VerificationRecord) {
		r.Status = models.VerificationApproved
	})

	repo := NewVerificationRecordsRepository()
	if err := repo.MarkManualAction(record.ID.String(), "approve", uuid.New(), ""); err == nil {
		t.Fatal("MarkManualAction on an approved record must be rejected")
	}

	var audits int64
	if err := db.Model(&models.VerificationAuditLog{}).Where("verification_id = ?", record.ID).Count(&audits).Error; err != nil {
		t.Fatalf("count audit logs: %v", err)
	}
	if audits != 0 {
		t.Fatalf("audit entries written for a rejected non-pending action: %d", audits)
	}
}

func TestBulkApprove_CountsOnlyTransitionedRecords(t *testing.T) {
	db := setupVerificationTestDB(t)
	user := createTestUser(t, db)
	pending := seedVerificationRecord(t, db, user.ID, nil)
	alreadyApproved := seedVerificationRecord(t, db, user.ID, func(r *models.VerificationRecord) {
		r.Status = models.VerificationApproved
	})

	repo := NewVerificationRecordsRepository()
	ids := []string{pending.ID.String(), alreadyApproved.ID.String(), pending.ID.String()}

	count, err := repo.BulkApprove(ids, uuid.New(), nil)
	if err != nil {
		t.Fatalf("BulkApprove returned an error: %v", err)
	}
	if count != 1 {
		t.Fatalf("first BulkApprove count = %d, want 1 (already-approved/duplicate excluded)", count)
	}

	count, err = repo.BulkApprove(ids, uuid.New(), nil)
	if err != nil {
		t.Fatalf("second BulkApprove returned an error: %v", err)
	}
	if count != 0 {
		t.Fatalf("second BulkApprove count = %d, want 0 (idempotent no-op)", count)
	}
}

func TestRequestManualReview_RequiresRoutedPending(t *testing.T) {
	db := setupVerificationTestDB(t)
	user := createTestUser(t, db)
	pendingRouting := seedVerificationRecord(t, db, user.ID, func(r *models.VerificationRecord) {
		r.RoutingState = models.RoutingPending
		r.ReviewPriority = models.ReviewPriorityAutoEligible
	})

	repo := NewVerificationRecordsRepository()
	adminID := uuid.New()
	if err := repo.RequestManualReview(pendingRouting.ID.String(), adminID, "needs eyes"); err == nil {
		t.Fatal("RequestManualReview accepted a routing_state=pending record")
	}

	var unchanged models.VerificationRecord
	if err := db.First(&unchanged, "id = ?", pendingRouting.ID).Error; err != nil {
		t.Fatalf("reload record: %v", err)
	}
	if unchanged.AdminReviewRequestedAt != nil || unchanged.BulkReviewRequestedAt != nil {
		t.Error("rejected escalation mutated admin/bulk review fields")
	}

	routed := seedVerificationRecord(t, db, user.ID, func(r *models.VerificationRecord) {
		r.RoutingState = models.RoutingRouted
		r.ReviewPriority = models.ReviewPriorityAutoEligible
	})
	if err := repo.RequestManualReview(routed.ID.String(), adminID, "needs eyes"); err != nil {
		t.Fatalf("RequestManualReview on routed record returned an error: %v", err)
	}

	var updated models.VerificationRecord
	if err := db.First(&updated, "id = ?", routed.ID).Error; err != nil {
		t.Fatalf("reload routed record: %v", err)
	}
	if updated.ReviewPriority != models.ReviewPriorityManual {
		t.Errorf("review_priority = %q, want manual_review", updated.ReviewPriority)
	}
	if updated.AdminReviewRequestedAt == nil || updated.AdminReviewRequestedBy == nil {
		t.Error("admin review request fields were not stamped")
	}
}

func TestReplaceDocument_SwapsDocsAndUpdatesSelectedBusinessDoc(t *testing.T) {
	db := setupVerificationTestDB(t)
	user := createTestUser(t, db)
	record := seedVerificationRecord(t, db, user.ID, func(r *models.VerificationRecord) {
		r.Type = models.VerificationBusiness
		r.SelectedBusinessDoc = models.DocTypeGSTCert
	})

	oldDocs := []models.VerificationDocument{
		{VerificationRecordID: record.ID, DocumentType: models.DocTypeGSTCert, FileURL: "https://cdn.example/old-gst.jpg"},
		{VerificationRecordID: record.ID, DocumentType: models.DocTypePANCard, FileURL: "https://cdn.example/old-pan.jpg"},
		{VerificationRecordID: record.ID, DocumentType: models.DocTypeCancelledCheque, FileURL: "https://cdn.example/cheque.jpg"},
	}
	if err := db.Create(&oldDocs).Error; err != nil {
		t.Fatalf("seed documents: %v", err)
	}

	repo := NewVerificationRecordsRepository()
	newDoc := &models.VerificationDocument{
		VerificationRecordID: record.ID,
		DocumentType:         models.DocTypeIncCert,
		FileURL:              "https://cdn.example/new-inc.pdf",
		PublicID:             "verification_documents/new-inc",
		ContentType:          "application/pdf",
	}
	if err := repo.ReplaceDocument(newDoc, []string{models.DocTypeGSTCert, models.DocTypePANCard}, models.DocTypeIncCert); err != nil {
		t.Fatalf("ReplaceDocument returned an error: %v", err)
	}

	var docs []models.VerificationDocument
	if err := db.Where("verification_record_id = ?", record.ID).Find(&docs).Error; err != nil {
		t.Fatalf("load documents: %v", err)
	}
	if len(docs) != 2 {
		t.Fatalf("document count = %d, want 2 (cheque + new doc): %+v", len(docs), docs)
	}
	foundNew := false
	for _, d := range docs {
		if d.DocumentType == models.DocTypeIncCert {
			foundNew = true
			if d.ContentType != "application/pdf" {
				t.Errorf("new doc ContentType = %q, want application/pdf", d.ContentType)
			}
		}
		if d.DocumentType == models.DocTypeGSTCert || d.DocumentType == models.DocTypePANCard {
			t.Errorf("superseded document %q survived replacement", d.DocumentType)
		}
	}
	if !foundNew {
		t.Fatal("new document was not inserted")
	}

	var refreshed models.VerificationRecord
	if err := db.First(&refreshed, "id = ?", record.ID).Error; err != nil {
		t.Fatalf("reload record: %v", err)
	}
	if refreshed.SelectedBusinessDoc != models.DocTypeIncCert {
		t.Errorf("selected_business_doc = %q, want %q", refreshed.SelectedBusinessDoc, models.DocTypeIncCert)
	}
}

func TestGetDocumentsByRecordIDs_GroupsDocumentsInOneQuery(t *testing.T) {
	db := setupVerificationTestDB(t)
	user := createTestUser(t, db)
	first := seedVerificationRecord(t, db, user.ID, nil)
	second := seedVerificationRecord(t, db, user.ID, nil)
	empty := seedVerificationRecord(t, db, user.ID, nil)

	docs := []models.VerificationDocument{
		{VerificationRecordID: first.ID, DocumentType: models.DocTypeAadhaar, FileURL: "https://cdn.example/a.jpg"},
		{VerificationRecordID: first.ID, DocumentType: models.DocTypeSelfie, FileURL: "https://cdn.example/s.jpg"},
		{VerificationRecordID: second.ID, DocumentType: models.DocTypePANCard, FileURL: "https://cdn.example/p.jpg"},
	}
	if err := db.Create(&docs).Error; err != nil {
		t.Fatalf("seed documents: %v", err)
	}

	repo := NewVerificationRecordsRepository()
	grouped, err := repo.GetDocumentsByRecordIDs([]uuid.UUID{first.ID, second.ID, empty.ID})
	if err != nil {
		t.Fatalf("GetDocumentsByRecordIDs returned an error: %v", err)
	}

	if len(grouped) != 2 {
		t.Fatalf("grouped records = %d, want 2 (empty record omitted)", len(grouped))
	}
	if got := len(grouped[first.ID.String()]); got != 2 {
		t.Errorf("first record docs = %d, want 2", got)
	}
	if got := len(grouped[second.ID.String()]); got != 1 {
		t.Errorf("second record docs = %d, want 1", got)
	}
	if got := grouped[empty.ID.String()]; len(got) != 0 {
		t.Errorf("empty record docs = %d, want 0", len(got))
	}

	emptyResult, err := repo.GetDocumentsByRecordIDs(nil)
	if err != nil {
		t.Fatalf("GetDocumentsByRecordIDs(nil) returned an error: %v", err)
	}
	if len(emptyResult) != 0 {
		t.Errorf("GetDocumentsByRecordIDs(nil) = %v, want empty map", emptyResult)
	}
}
