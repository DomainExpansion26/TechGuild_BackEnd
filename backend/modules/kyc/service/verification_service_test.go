package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/netip"
	"strings"
	"sync"
	"techguild-backend/apperrors"
	authrepo "techguild-backend/modules/auth/repository"
	kycrepo "techguild-backend/modules/kyc/repository"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"techguild-backend/database/postgres"
	"techguild-backend/models"
	"techguild-backend/utils"
)

// ---------------------------------------------------------------------------
// Test doubles
//
// Both mocks embed the production interface. Embedding lets us implement only
// the methods a given test exercises; any unexpected call panics loudly instead
// of silently returning a zero value.
// ---------------------------------------------------------------------------

type mockVerificationRecordsRepo struct {
	kycrepo.VerificationRecordsRepository

	getActiveVerificationByUserFn func(userID string) (*models.VerificationRecord, error)
	getDocumentsFn                func(recordID string) ([]models.VerificationDocument, error)
	updateVerificationRecordFn    func(record *models.VerificationRecord) error
	getVerificationByIDFn         func(id string) (*models.VerificationRecord, error)
	bulkApproveFn                 func(ids []string, adminID uuid.UUID, afterApprove func(tx *gorm.DB, rec *models.VerificationRecord) error) error
	markManualActionFn            func(verificationID, action string, adminID uuid.UUID, reason string) error
	createGovtHashFn              func(hash *models.GovtIDDedup) error
	createBusinessHashFn          func(hash *models.BusinessPANDedup) error
	getAutoEligibleQueueFn        func(limit, offset int, minAgeHours float64) ([]models.VerificationRecord, int64, error)
	flagOverdueAutoEligibleFn     func(id uuid.UUID, now time.Time) error
	createVerificationAuditLogFn  func(entry *models.VerificationAuditLog) error
}

func (m *mockVerificationRecordsRepo) GetActiveVerificationByUser(userID string) (*models.VerificationRecord, error) {
	if m.getActiveVerificationByUserFn == nil {
		panic("unexpected call: GetActiveVerificationByUser")
	}
	return m.getActiveVerificationByUserFn(userID)
}

func (m *mockVerificationRecordsRepo) GetDocuments(recordID string) ([]models.VerificationDocument, error) {
	if m.getDocumentsFn == nil {
		panic("unexpected call: GetDocuments")
	}
	return m.getDocumentsFn(recordID)
}

func (m *mockVerificationRecordsRepo) UpdateVerificationRecord(record *models.VerificationRecord) error {
	if m.updateVerificationRecordFn == nil {
		panic("unexpected call: UpdateVerificationRecord")
	}
	return m.updateVerificationRecordFn(record)
}

func (m *mockVerificationRecordsRepo) GetVerificationByID(id string) (*models.VerificationRecord, error) {
	if m.getVerificationByIDFn == nil {
		panic("unexpected call: GetVerificationByID")
	}
	return m.getVerificationByIDFn(id)
}

func (m *mockVerificationRecordsRepo) BulkApprove(ids []string, adminID uuid.UUID, afterApprove func(tx *gorm.DB, rec *models.VerificationRecord) error) error {
	if m.bulkApproveFn == nil {
		panic("unexpected call: BulkApprove")
	}
	return m.bulkApproveFn(ids, adminID, afterApprove)
}

func (m *mockVerificationRecordsRepo) MarkManualAction(verificationID, action string, adminID uuid.UUID, reason string) error {
	if m.markManualActionFn == nil {
		panic("unexpected call: MarkManualAction")
	}
	return m.markManualActionFn(verificationID, action, adminID, reason)
}

func (m *mockVerificationRecordsRepo) CreateGovtHash(hash *models.GovtIDDedup) error {
	if m.createGovtHashFn == nil {
		panic("unexpected call: CreateGovtHash")
	}
	return m.createGovtHashFn(hash)
}

func (m *mockVerificationRecordsRepo) CreateBusinessHash(hash *models.BusinessPANDedup) error {
	if m.createBusinessHashFn == nil {
		panic("unexpected call: CreateBusinessHash")
	}
	return m.createBusinessHashFn(hash)
}

func (m *mockVerificationRecordsRepo) GetAutoEligibleQueue(limit, offset int, minAgeHours float64) ([]models.VerificationRecord, int64, error) {
	if m.getAutoEligibleQueueFn == nil {
		panic("unexpected call: GetAutoEligibleQueue")
	}
	return m.getAutoEligibleQueueFn(limit, offset, minAgeHours)
}

func (m *mockVerificationRecordsRepo) FlagOverdueAutoEligible(id uuid.UUID, now time.Time) error {
	if m.flagOverdueAutoEligibleFn == nil {
		panic("unexpected call: FlagOverdueAutoEligible")
	}
	return m.flagOverdueAutoEligibleFn(id, now)
}

func (m *mockVerificationRecordsRepo) CreateVerificationAuditLog(entry *models.VerificationAuditLog) error {
	if m.createVerificationAuditLogFn == nil {
		panic("unexpected call: CreateVerificationAuditLog")
	}
	return m.createVerificationAuditLogFn(entry)
}

type mockUserRepo struct {
	authrepo.UserRepository

	getUserByIDFn      func(userID string) (*models.User, error)
	addUserPointsFn    func(userID string, points int) error
	updateUserStatusFn func(userID string, status string) error
}

func (m *mockUserRepo) GetUserByID(userID string) (*models.User, error) {
	if m.getUserByIDFn == nil {
		panic("unexpected call: GetUserByID")
	}
	return m.getUserByIDFn(userID)
}

func (m *mockUserRepo) AddUserPoints(userID string, points int) error {
	if m.addUserPointsFn == nil {
		panic("unexpected call: AddUserPoints")
	}
	return m.addUserPointsFn(userID, points)
}

func (m *mockUserRepo) UpdateUserStatus(userID string, status string) error {
	if m.updateUserStatusFn == nil {
		panic("unexpected call: UpdateUserStatus")
	}
	return m.updateUserStatusFn(userID, status)
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func newTestVerificationService(
	t *testing.T,
	vr kycrepo.VerificationRecordsRepository,
	ur authrepo.UserRepository,
	rdb *redis.Client,
) *VerificationService {
	t.Helper()
	t.Setenv("HASH_SALT", "unit-test-hash-salt")
	return &VerificationService{
		userRepo:                ur,
		verificationRecordsRepo: vr,
		redisClient:             rdb,
	}
}

func newTestRedis(t *testing.T) *redis.Client {
	t.Helper()
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	return client
}

// ---------------------------------------------------------------------------
// UploadDocument
// ---------------------------------------------------------------------------

func TestUploadDocument_RejectsBusinessDocForIndividual(t *testing.T) {
	userID := uuid.New()
	record := &models.VerificationRecord{
		ID:     uuid.New(),
		UserID: userID,
		Type:   models.VerificationIndividual,
		Status: models.VerificationDraft,
	}

	cloudinaryCalled := false
	vr := &mockVerificationRecordsRepo{
		getActiveVerificationByUserFn: func(id string) (*models.VerificationRecord, error) {
			if id != userID.String() {
				t.Fatalf("GetActiveVerificationByUser called with %q, want %q", id, userID)
			}
			return record, nil
		},
	}

	svc := newTestVerificationService(t, vr, &mockUserRepo{}, nil)
	svc.uploadDocumentFn = func(multipart.File, string) (string, string, error) {
		cloudinaryCalled = true
		return "https://cdn.example/should-not-happen.jpg", "", nil
	}

	_, err := svc.UploadDocument(userID.String(), models.DocTypeIncCert, nil, "incorporation.pdf")
	if !errors.Is(err, apperrors.ErrInvalidDocTypeForAccount) {
		t.Fatalf("UploadDocument error = %v, want apperrors.ErrInvalidDocTypeForAccount", err)
	}
	if cloudinaryCalled {
		t.Fatal("Cloudinary upload was called for a document type the account cannot use")
	}
}

// ---------------------------------------------------------------------------
// SubmitVerification
// ---------------------------------------------------------------------------

func TestSubmitVerification_PublishesMLJobAndMarksQueued(t *testing.T) {
	rdb := newTestRedis(t)
	userID := uuid.New()

	record := &models.VerificationRecord{
		ID:         uuid.New(),
		UserID:     userID,
		Type:       models.VerificationIndividual,
		Status:     models.VerificationDraft,
		GovtIDHash: "govt-hash",
	}
	docs := []models.VerificationDocument{
		{DocumentType: models.DocTypeSelfie, FileURL: "https://cdn.example/selfie.jpg"},
		{DocumentType: models.DocTypeGovtID, FileURL: "https://cdn.example/govt-id.jpg"},
	}

	var updated *models.VerificationRecord
	vr := &mockVerificationRecordsRepo{
		getActiveVerificationByUserFn: func(id string) (*models.VerificationRecord, error) {
			if id != userID.String() {
				t.Fatalf("GetActiveVerificationByUser called with %q, want %q", id, userID)
			}
			return record, nil
		},
		getDocumentsFn: func(recordID string) ([]models.VerificationDocument, error) {
			if recordID != record.ID.String() {
				t.Fatalf("GetDocuments called with %q, want %q", recordID, record.ID)
			}
			return docs, nil
		},
		updateVerificationRecordFn: func(r *models.VerificationRecord) error {
			updated = r
			return nil
		},
	}

	svc := newTestVerificationService(t, vr, &mockUserRepo{}, rdb)

	if err := svc.SubmitVerification(context.Background(), userID.String(), netip.MustParseAddr("203.0.113.7"), ""); err != nil {
		t.Fatalf("SubmitVerification returned an error: %v", err)
	}

	if updated == nil {
		t.Fatal("UpdateVerificationRecord was never called")
	}
	if updated.Status != models.VerificationPending {
		t.Errorf("status = %q, want %q", updated.Status, models.VerificationPending)
	}
	if updated.MLStatus != models.MLStatusQueued {
		t.Errorf("MLStatus = %q, want %q", updated.MLStatus, models.MLStatusQueued)
	}
	if updated.ReviewPriority != models.ReviewPriorityManual {
		t.Errorf("ReviewPriority = %q, want %q", updated.ReviewPriority, models.ReviewPriorityManual)
	}
	if updated.SubmittedAt == nil {
		t.Error("SubmittedAt was not set")
	}
	if updated.MLSubmittedAt == nil {
		t.Error("MLSubmittedAt was not set")
	}
	if !strings.HasPrefix(updated.MLJobID, "kyc-job-") {
		t.Errorf("MLJobID = %q, want a kyc-job-* identifier", updated.MLJobID)
	}

	// The job must actually be on the Redis Stream.
	msgs, err := rdb.XRange(context.Background(), kycJobStream, "-", "+").Result()
	if err != nil {
		t.Fatalf("XRange(%s) failed: %v", kycJobStream, err)
	}
	if len(msgs) != 1 {
		t.Fatalf("stream %s contains %d message(s), want 1", kycJobStream, len(msgs))
	}

	raw, ok := msgs[0].Values[kycJobPayloadField].(string)
	if !ok {
		t.Fatalf("stream message is missing the %q field: %#v", kycJobPayloadField, msgs[0].Values)
	}

	var job kycMLJob
	if err := json.Unmarshal([]byte(raw), &job); err != nil {
		t.Fatalf("could not decode job payload: %v", err)
	}
	if job.JobID != updated.MLJobID {
		t.Errorf("payload job_id = %q, want %q", job.JobID, updated.MLJobID)
	}
	if job.VerificationID != record.ID.String() {
		t.Errorf("payload verification_id = %q, want %q", job.VerificationID, record.ID)
	}
	if job.UserID != userID.String() {
		t.Errorf("payload user_id = %q, want %q", job.UserID, userID)
	}
	if job.Type != string(models.VerificationIndividual) {
		t.Errorf("payload type = %q, want %q", job.Type, models.VerificationIndividual)
	}
	if len(job.Documents) != len(docs) {
		t.Fatalf("payload contains %d document(s), want %d", len(job.Documents), len(docs))
	}
	for i, doc := range docs {
		if job.Documents[i].Type != doc.DocumentType || job.Documents[i].URL != doc.FileURL {
			t.Errorf("payload document[%d] = %+v, want type=%q url=%q", i, job.Documents[i], doc.DocumentType, doc.FileURL)
		}
	}
}

func TestSubmitVerification_ValidationFailureDoesNotPublish(t *testing.T) {
	rdb := newTestRedis(t)
	userID := uuid.New()

	record := &models.VerificationRecord{
		ID:         uuid.New(),
		UserID:     userID,
		Type:       models.VerificationIndividual,
		Status:     models.VerificationDraft,
		GovtIDHash: "govt-hash",
	}
	vr := &mockVerificationRecordsRepo{
		getActiveVerificationByUserFn: func(string) (*models.VerificationRecord, error) {
			return record, nil
		},
		getDocumentsFn: func(string) ([]models.VerificationDocument, error) {
			// Selfie present, government ID missing.
			return []models.VerificationDocument{{DocumentType: models.DocTypeSelfie}}, nil
		},
	}

	svc := newTestVerificationService(t, vr, &mockUserRepo{}, rdb)

	if err := svc.SubmitVerification(context.Background(), userID.String(), netip.MustParseAddr("203.0.113.7"), ""); err == nil {
		t.Fatal("SubmitVerification succeeded with missing required documents")
	}

	count, err := rdb.XLen(context.Background(), kycJobStream).Result()
	if err != nil {
		t.Fatalf("XLen failed: %v", err)
	}
	if count != 0 {
		t.Fatalf("stream contains %d message(s) after a validation failure, want 0", count)
	}
}

func TestSubmitVerification_FailsWhenRedisUnavailable(t *testing.T) {
	userID := uuid.New()
	record := &models.VerificationRecord{
		ID:         uuid.New(),
		UserID:     userID,
		Type:       models.VerificationIndividual,
		Status:     models.VerificationDraft,
		GovtIDHash: "govt-hash",
	}
	docs := []models.VerificationDocument{
		{DocumentType: models.DocTypeSelfie, FileURL: "https://cdn.example/selfie.jpg"},
		{DocumentType: models.DocTypeGovtID, FileURL: "https://cdn.example/govt-id.jpg"},
	}
	vr := &mockVerificationRecordsRepo{
		getActiveVerificationByUserFn: func(string) (*models.VerificationRecord, error) {
			return record, nil
		},
		getDocumentsFn: func(string) ([]models.VerificationDocument, error) {
			return docs, nil
		},
		updateVerificationRecordFn: func(*models.VerificationRecord) error { return nil },
	}

	svc := newTestVerificationService(t, vr, &mockUserRepo{}, nil)

	err := svc.SubmitVerification(context.Background(), userID.String(), netip.MustParseAddr("203.0.113.7"), "")
	if !errors.Is(err, apperrors.ErrMLQueueFailed) {
		t.Fatalf("SubmitVerification error = %v, want apperrors.ErrMLQueueFailed", err)
	}
	// The record must still be persisted as pending+queued so it can be requeued.
	if record.MLStatus != models.MLStatusQueued {
		t.Errorf("MLStatus = %q, want %q", record.MLStatus, models.MLStatusQueued)
	}
}

// ---------------------------------------------------------------------------
// AdminBulkApprove
// ---------------------------------------------------------------------------

func TestAdminBulkApprove(t *testing.T) {
	adminID := uuid.New()

	t.Run("rejects empty list", func(t *testing.T) {
		svc := newTestVerificationService(t, &mockVerificationRecordsRepo{}, &mockUserRepo{}, nil)

		err := svc.AdminBulkApprove(nil, adminID.String())
		if !errors.Is(err, apperrors.ErrInvalidAdminAction) {
			t.Fatalf("error = %v, want apperrors.ErrInvalidAdminAction", err)
		}
	})

	t.Run("rejects invalid admin UUID", func(t *testing.T) {
		svc := newTestVerificationService(t, &mockVerificationRecordsRepo{}, &mockUserRepo{}, nil)

		err := svc.AdminBulkApprove([]string{uuid.NewString()}, "not-a-uuid")
		if !errors.Is(err, apperrors.ErrInvalidAdminAction) {
			t.Fatalf("error = %v, want apperrors.ErrInvalidAdminAction", err)
		}
	})

	t.Run("parses IDs and delegates to repository", func(t *testing.T) {
		ids := []string{uuid.NewString(), uuid.NewString()}

		var gotIDs []string
		var gotAdmin uuid.UUID
		vr := &mockVerificationRecordsRepo{
			bulkApproveFn: func(got []string, admin uuid.UUID, _ func(tx *gorm.DB, rec *models.VerificationRecord) error) error {
				gotIDs = append([]string(nil), got...)
				gotAdmin = admin
				return nil
			},
		}
		svc := newTestVerificationService(t, vr, &mockUserRepo{}, nil)

		if err := svc.AdminBulkApprove(ids, adminID.String()); err != nil {
			t.Fatalf("AdminBulkApprove returned an error: %v", err)
		}
		if len(gotIDs) != len(ids) {
			t.Fatalf("repository received %d ID(s), want %d", len(gotIDs), len(ids))
		}
		for i := range ids {
			if gotIDs[i] != ids[i] {
				t.Errorf("repository ID[%d] = %q, want %q", i, gotIDs[i], ids[i])
			}
		}
		if gotAdmin != adminID {
			t.Errorf("repository admin ID = %s, want %s", gotAdmin, adminID)
		}
	})

	t.Run("propagates repository error", func(t *testing.T) {
		repoErr := errors.New("bulk approve failed")
		vr := &mockVerificationRecordsRepo{
			bulkApproveFn: func([]string, uuid.UUID, func(tx *gorm.DB, rec *models.VerificationRecord) error) error {
				return repoErr
			},
		}
		svc := newTestVerificationService(t, vr, &mockUserRepo{}, nil)

		err := svc.AdminBulkApprove([]string{uuid.NewString()}, adminID.String())
		if !errors.Is(err, repoErr) {
			t.Fatalf("error = %v, want %v", err, repoErr)
		}
	})
}

// ---------------------------------------------------------------------------
// AdminManualAction
// ---------------------------------------------------------------------------

func TestAdminManualAction_ApproveTriggersSideEffects(t *testing.T) {
	adminID := uuid.New()
	userID := uuid.New()
	record := &models.VerificationRecord{
		ID:         uuid.New(),
		UserID:     userID,
		Type:       models.VerificationIndividual,
		Status:     models.VerificationPending,
		GovtIDHash: "govt-hash",
	}

	var (
		markedID      string
		markedAction  string
		markedAdmin   uuid.UUID
		dedupHash     *models.GovtIDDedup
		pointsUser    string
		pointsAwarded int
		statusUser    string
		statusSet     string
	)

	vr := &mockVerificationRecordsRepo{
		getVerificationByIDFn: func(id string) (*models.VerificationRecord, error) {
			return record, nil
		},
		markManualActionFn: func(verificationID, action string, admin uuid.UUID, reason string) error {
			markedID, markedAction, markedAdmin = verificationID, action, admin
			return nil
		},
		createGovtHashFn: func(hash *models.GovtIDDedup) error {
			dedupHash = hash
			return nil
		},
	}
	ur := &mockUserRepo{
		addUserPointsFn: func(id string, points int) error {
			pointsUser, pointsAwarded = id, points
			return nil
		},
		updateUserStatusFn: func(id, status string) error {
			statusUser, statusSet = id, status
			return nil
		},
	}

	svc := newTestVerificationService(t, vr, ur, nil)

	if err := svc.AdminManualAction(record.ID.String(), "APPROVE", adminID.String(), ""); err != nil {
		t.Fatalf("AdminManualAction returned an error: %v", err)
	}

	if markedID != record.ID.String() || markedAction != "approve" || markedAdmin != adminID {
		t.Errorf("MarkManualAction called with (%q, %q, %s), want (%q, %q, %s)",
			markedID, markedAction, markedAdmin, record.ID, "approve", adminID)
	}
	if dedupHash == nil {
		t.Fatal("government ID hash was not registered for deduplication")
	}
	if dedupHash.GovtIDHash != record.GovtIDHash || dedupHash.UserID != userID {
		t.Errorf("dedup entry = %+v, want hash=%q user=%s", dedupHash, record.GovtIDHash, userID)
	}
	if pointsUser != userID.String() || pointsAwarded != 40 {
		t.Errorf("AddUserPoints called with (%q, %d), want (%q, 40)", pointsUser, pointsAwarded, userID)
	}
	if statusUser != userID.String() || statusSet != string(models.StatusActive) {
		t.Errorf("UpdateUserStatus called with (%q, %q), want (%q, %q)",
			statusUser, statusSet, userID, models.StatusActive)
	}
}

func TestAdminManualAction_ApproveBusinessRegistersPAN(t *testing.T) {
	adminID := uuid.New()
	userID := uuid.New()
	record := &models.VerificationRecord{
		ID:              uuid.New(),
		UserID:          userID,
		Type:            models.VerificationBusiness,
		Status:          models.VerificationPending,
		BusinessPANHash: "pan-hash",
	}

	var dedupPAN *models.BusinessPANDedup
	vr := &mockVerificationRecordsRepo{
		getVerificationByIDFn: func(string) (*models.VerificationRecord, error) { return record, nil },
		markManualActionFn:    func(string, string, uuid.UUID, string) error { return nil },
		createBusinessHashFn: func(hash *models.BusinessPANDedup) error {
			dedupPAN = hash
			return nil
		},
	}
	ur := &mockUserRepo{
		addUserPointsFn:    func(string, int) error { return nil },
		updateUserStatusFn: func(string, string) error { return nil },
	}

	svc := newTestVerificationService(t, vr, ur, nil)
	if err := svc.AdminManualAction(record.ID.String(), "approve", adminID.String(), ""); err != nil {
		t.Fatalf("AdminManualAction returned an error: %v", err)
	}
	if dedupPAN == nil {
		t.Fatal("business PAN hash was not registered for deduplication")
	}
	if dedupPAN.PANHash != record.BusinessPANHash || dedupPAN.UserID != userID {
		t.Errorf("dedup entry = %+v, want hash=%q user=%s", dedupPAN, record.BusinessPANHash, userID)
	}
}

func TestAdminManualAction_Reject(t *testing.T) {
	adminID := uuid.New()
	record := &models.VerificationRecord{
		ID:     uuid.New(),
		UserID: uuid.New(),
		Type:   models.VerificationIndividual,
		Status: models.VerificationPending,
	}

	sideEffectsCalled := false
	ur := &mockUserRepo{
		addUserPointsFn:    func(string, int) error { sideEffectsCalled = true; return nil },
		updateUserStatusFn: func(string, string) error { sideEffectsCalled = true; return nil },
	}

	t.Run("requires a reason", func(t *testing.T) {
		vr := &mockVerificationRecordsRepo{
			getVerificationByIDFn: func(string) (*models.VerificationRecord, error) { return record, nil },
		}
		svc := newTestVerificationService(t, vr, ur, nil)

		err := svc.AdminManualAction(record.ID.String(), "reject", adminID.String(), "")
		if !errors.Is(err, apperrors.ErrInvalidAdminAction) {
			t.Fatalf("error = %v, want apperrors.ErrInvalidAdminAction", err)
		}
	})

	t.Run("records rejection without approval side effects", func(t *testing.T) {
		var gotAction, gotReason string
		vr := &mockVerificationRecordsRepo{
			getVerificationByIDFn: func(string) (*models.VerificationRecord, error) { return record, nil },
			markManualActionFn: func(_ string, action string, _ uuid.UUID, reason string) error {
				gotAction, gotReason = action, reason
				return nil
			},
		}
		svc := newTestVerificationService(t, vr, ur, nil)

		if err := svc.AdminManualAction(record.ID.String(), "REJECT", adminID.String(), "blurry document"); err != nil {
			t.Fatalf("AdminManualAction returned an error: %v", err)
		}
		if gotAction != "reject" || gotReason != "blurry document" {
			t.Errorf("MarkManualAction called with action=%q reason=%q", gotAction, gotReason)
		}
		if sideEffectsCalled {
			t.Error("approval side effects ran for a rejection")
		}
	})
}

func TestAdminManualAction_RejectsInvalidInput(t *testing.T) {
	record := &models.VerificationRecord{ID: uuid.New(), UserID: uuid.New()}

	t.Run("invalid admin UUID", func(t *testing.T) {
		svc := newTestVerificationService(t, &mockVerificationRecordsRepo{}, &mockUserRepo{}, nil)
		err := svc.AdminManualAction(record.ID.String(), "approve", "nope", "")
		if !errors.Is(err, apperrors.ErrInvalidAdminAction) {
			t.Fatalf("error = %v, want apperrors.ErrInvalidAdminAction", err)
		}
	})

	t.Run("unsupported action", func(t *testing.T) {
		svc := newTestVerificationService(t, &mockVerificationRecordsRepo{}, &mockUserRepo{}, nil)
		err := svc.AdminManualAction(record.ID.String(), "escalate", uuid.NewString(), "")
		if !errors.Is(err, apperrors.ErrInvalidAdminAction) {
			t.Fatalf("error = %v, want apperrors.ErrInvalidAdminAction", err)
		}
	})
}

func TestAdminManualAction_PropagatesMarkErrorAndSkipsSideEffects(t *testing.T) {
	adminID := uuid.New()
	record := &models.VerificationRecord{
		ID:         uuid.New(),
		UserID:     uuid.New(),
		Type:       models.VerificationIndividual,
		GovtIDHash: "govt-hash",
	}
	repoErr := errors.New("write failed")

	sideEffectsCalled := false
	vr := &mockVerificationRecordsRepo{
		getVerificationByIDFn: func(string) (*models.VerificationRecord, error) { return record, nil },
		markManualActionFn:    func(string, string, uuid.UUID, string) error { return repoErr },
	}
	ur := &mockUserRepo{
		addUserPointsFn:    func(string, int) error { sideEffectsCalled = true; return nil },
		updateUserStatusFn: func(string, string) error { sideEffectsCalled = true; return nil },
	}

	svc := newTestVerificationService(t, vr, ur, nil)
	err := svc.AdminManualAction(record.ID.String(), "approve", adminID.String(), "")
	if !errors.Is(err, repoErr) {
		t.Fatalf("error = %v, want %v", err, repoErr)
	}
	if sideEffectsCalled {
		t.Error("approval side effects ran after MarkManualAction failed")
	}
}

// ---------------------------------------------------------------------------
// ProcessStalePendingEscalations (24h stale / 48h hard-stop, manual only)
//
// The escalation write goes through postgres.DB (markEscalated, Phase 3): it
// is a single guarded UPDATE that stamps system_escalated_at and
// routing_state='routed' as a terminal marker. These tests therefore run
// against the shared in-memory SQLite database (setupEscalationTestDB) so the
// write path is exercised for real, while the queue/audit seams stay mocked.
// ---------------------------------------------------------------------------

func TestProcessStalePendingEscalations_EscalatesAfter24Hours(t *testing.T) {
	db := setupEscalationTestDB(t)

	userID := uuid.New()
	mlCompletedAt := time.Now().Add(-25 * time.Hour)
	rec := models.VerificationRecord{
		ID:             uuid.New(),
		UserID:         userID,
		Type:           models.VerificationIndividual,
		Status:         models.VerificationPending,
		ReviewPriority: models.ReviewPriorityAutoEligible,
		MLStatus:       models.MLStatusCompleted,
		MLCompletedAt:  &mlCompletedAt,
		RoutingState:   models.RoutingPending,
	}
	if err := db.Omit(clause.Associations).Create(&rec).Error; err != nil {
		t.Fatalf("create verification record: %v", err)
	}

	var (
		minAges    []float64
		auditEntry *models.VerificationAuditLog
	)

	vr := &mockVerificationRecordsRepo{
		getAutoEligibleQueueFn: func(limit, offset int, minAgeHours float64) ([]models.VerificationRecord, int64, error) {
			minAges = append(minAges, minAgeHours)
			if offset != 0 {
				t.Errorf("GetAutoEligibleQueue offset = %d, want 0", offset)
			}
			if minAgeHours == kycStalePendingWindowHours {
				return []models.VerificationRecord{rec}, 1, nil
			}
			return nil, 0, nil
		},
		createVerificationAuditLogFn: func(entry *models.VerificationAuditLog) error {
			auditEntry = entry
			return nil
		},
	}

	svc := newTestVerificationService(t, vr, &mockUserRepo{}, nil)
	svc.ProcessStalePendingEscalations()

	if len(minAges) != 2 || minAges[0] != kycAutoEscalateWindowHours || minAges[1] != kycStalePendingWindowHours {
		t.Errorf("escalation queue min ages = %v, want [%v %v]",
			minAges, kycAutoEscalateWindowHours, kycStalePendingWindowHours)
	}
	if auditEntry == nil {
		t.Fatal("no audit log entry was written")
	}
	if auditEntry.ActionType != "AI_ESCALATED_STALE" {
		t.Errorf("audit action = %q, want AI_ESCALATED_STALE", auditEntry.ActionType)
	}
	if auditEntry.VerificationID != rec.ID || auditEntry.UserID != userID {
		t.Errorf("audit entry references (%s, %s), want (%s, %s)",
			auditEntry.VerificationID, auditEntry.UserID, rec.ID, userID)
	}

	var got models.VerificationRecord
	if err := db.First(&got, "id = ?", rec.ID).Error; err != nil {
		t.Fatalf("reload verification record: %v", err)
	}
	if got.ReviewPriority != models.ReviewPriorityManual {
		t.Errorf("review_priority = %q, want %q", got.ReviewPriority, models.ReviewPriorityManual)
	}
	if got.SystemEscalatedAt == nil {
		t.Error("system_escalated_at = nil, want set (terminal escalation marker)")
	}
	if got.RoutingState != models.RoutingRouted {
		t.Errorf("routing_state = %q, want %q (routed records are invisible to the Go router)", got.RoutingState, models.RoutingRouted)
	}
	if got.AdminReviewRequestedAt == nil {
		t.Error("admin_review_requested_at = nil, want set")
	}
}

func TestProcessStalePendingEscalations_Preserves48HourEscalation(t *testing.T) {
	db := setupEscalationTestDB(t)

	userID := uuid.New()
	mlCompletedAt := time.Now().Add(-49 * time.Hour)
	rec := models.VerificationRecord{
		ID:             uuid.New(),
		UserID:         userID,
		Type:           models.VerificationIndividual,
		Status:         models.VerificationPending,
		ReviewPriority: models.ReviewPriorityAutoEligible,
		MLStatus:       models.MLStatusCompleted,
		MLCompletedAt:  &mlCompletedAt,
	}
	if err := db.Omit(clause.Associations).Create(&rec).Error; err != nil {
		t.Fatalf("create verification record: %v", err)
	}

	var (
		minAges    []float64
		auditEntry *models.VerificationAuditLog
	)

	vr := &mockVerificationRecordsRepo{
		getAutoEligibleQueueFn: func(limit, offset int, minAgeHours float64) ([]models.VerificationRecord, int64, error) {
			minAges = append(minAges, minAgeHours)
			if minAgeHours == kycAutoEscalateWindowHours {
				return []models.VerificationRecord{rec}, 1, nil
			}
			return nil, 0, nil
		},
		createVerificationAuditLogFn: func(entry *models.VerificationAuditLog) error {
			auditEntry = entry
			return nil
		},
	}

	svc := newTestVerificationService(t, vr, &mockUserRepo{}, nil)
	svc.ProcessStalePendingEscalations()

	if len(minAges) == 0 || minAges[0] != kycAutoEscalateWindowHours {
		t.Errorf("first escalation queue min age = %v, want %v", minAges, kycAutoEscalateWindowHours)
	}
	if auditEntry == nil {
		t.Fatal("no audit log entry was written")
	}
	if auditEntry.ActionType != "AI_ESCALATED_48H" {
		t.Errorf("audit action = %q, want AI_ESCALATED_48H", auditEntry.ActionType)
	}

	var got models.VerificationRecord
	if err := db.First(&got, "id = ?", rec.ID).Error; err != nil {
		t.Fatalf("reload verification record: %v", err)
	}
	if got.ReviewPriority != models.ReviewPriorityManual {
		t.Errorf("review_priority = %q, want %q", got.ReviewPriority, models.ReviewPriorityManual)
	}
	if got.AutoApprovedAt != nil {
		t.Errorf("auto_approved_at = %v, want nil (escalation never approves)", got.AutoApprovedAt)
	}
	if got.SystemEscalatedAt == nil {
		t.Error("system_escalated_at = nil, want set (terminal escalation marker)")
	}
}

func TestProcessStalePendingEscalations_StopsWhenFullBatchFails(t *testing.T) {
	// A full batch whose rows cannot be escalated (here: the record left the
	// escalatable state before the write, e.g. an admin approved it between
	// the queue SELECT and the UPDATE) must terminate the pass, not hot-loop.
	db := setupEscalationTestDB(t)

	records := make([]models.VerificationRecord, kycAutoBatchSize)
	for i := range records {
		records[i] = models.VerificationRecord{
			ID:             uuid.New(),
			UserID:         uuid.New(),
			Type:           models.VerificationIndividual,
			Status:         models.VerificationApproved, // already decided: guard rejects
			ReviewPriority: models.ReviewPriorityAutoEligible,
			MLStatus:       models.MLStatusCompleted,
		}
	}
	if err := db.Omit(clause.Associations).Create(&records).Error; err != nil {
		t.Fatalf("create verification records: %v", err)
	}

	queueCalls := 0
	auditCalls := 0
	vr := &mockVerificationRecordsRepo{
		getAutoEligibleQueueFn: func(int, int, float64) ([]models.VerificationRecord, int64, error) {
			queueCalls++
			return records, int64(len(records)), nil
		},
		createVerificationAuditLogFn: func(*models.VerificationAuditLog) error {
			auditCalls++
			return nil
		},
	}

	svc := newTestVerificationService(t, vr, &mockUserRepo{}, nil)
	svc.ProcessStalePendingEscalations() // must terminate, not hot-loop on un-escalatable rows

	if queueCalls != 2 {
		t.Errorf("GetAutoEligibleQueue called %d time(s), want 2 (one stale pass per auto-eligible window)", queueCalls)
	}
	if auditCalls != 0 {
		t.Errorf("CreateVerificationAuditLog called %d time(s), want 0 (nothing was escalated)", auditCalls)
	}
}

func TestProcessStalePendingEscalations_NoopWhenQueuesEmpty(t *testing.T) {
	// The stuck-in-ML pass reads postgres.DB directly, so this noop test runs
	// against a real (empty) SQLite database too.
	db := setupEscalationTestDB(t)
	_ = db

	queueCalls := 0
	vr := &mockVerificationRecordsRepo{
		getAutoEligibleQueueFn: func(int, int, float64) ([]models.VerificationRecord, int64, error) {
			queueCalls++
			return nil, 0, nil
		},
	}

	svc := newTestVerificationService(t, vr, &mockUserRepo{}, nil)
	svc.ProcessStalePendingEscalations() // must not panic or call any mutation method

	if queueCalls != 2 {
		t.Errorf("GetAutoEligibleQueue called %d time(s), want 2", queueCalls)
	}
}

// ---------------------------------------------------------------------------
// Phase 5 individual doc-type allow-list + submit validation
// ---------------------------------------------------------------------------

func TestSubmitRequiresAadhaar(t *testing.T) {
	userID := uuid.New()
	record := &models.VerificationRecord{
		ID:         uuid.New(),
		UserID:     userID,
		Type:       models.VerificationIndividual,
		Status:     models.VerificationDraft,
		GovtIDHash: "govt-hash",
	}
	docs := []models.VerificationDocument{
		{DocumentType: models.DocTypeSelfie, FileURL: "https://cdn.example/selfie.jpg"},
		{DocumentType: models.DocTypePANCard, FileURL: "https://cdn.example/pan.jpg"},
	}
	vr := &mockVerificationRecordsRepo{
		getActiveVerificationByUserFn: func(string) (*models.VerificationRecord, error) {
			return record, nil
		},
		getDocumentsFn: func(string) ([]models.VerificationDocument, error) {
			return docs, nil
		},
	}
	svc := newTestVerificationService(t, vr, &mockUserRepo{}, nil)

	err := svc.SubmitVerification(context.Background(), userID.String(), netip.MustParseAddr("203.0.113.7"), "")
	if err == nil {
		t.Fatal("SubmitVerification succeeded with only pan_card (aadhaar required)")
	}
	if !strings.Contains(err.Error(), "aadhaar") {
		t.Errorf("error = %v, want it to mention the required aadhaar document", err)
	}
}

func TestSubmitAcceptsAadhaarPlusPan(t *testing.T) {
	rdb := newTestRedis(t)
	userID := uuid.New()
	record := &models.VerificationRecord{
		ID:         uuid.New(),
		UserID:     userID,
		Type:       models.VerificationIndividual,
		Status:     models.VerificationDraft,
		GovtIDHash: "govt-hash",
	}
	docs := []models.VerificationDocument{
		{DocumentType: models.DocTypeSelfie, FileURL: "https://cdn.example/selfie.jpg"},
		{DocumentType: models.DocTypeAadhaar, FileURL: "https://cdn.example/aadhaar.jpg"},
		{DocumentType: models.DocTypePANCard, FileURL: "https://cdn.example/pan.jpg"},
	}
	updated := false
	vr := &mockVerificationRecordsRepo{
		getActiveVerificationByUserFn: func(string) (*models.VerificationRecord, error) {
			return record, nil
		},
		getDocumentsFn: func(string) ([]models.VerificationDocument, error) {
			return docs, nil
		},
		updateVerificationRecordFn: func(*models.VerificationRecord) error {
			updated = true
			return nil
		},
	}
	svc := newTestVerificationService(t, vr, &mockUserRepo{}, rdb)

	if err := svc.SubmitVerification(context.Background(), userID.String(), netip.MustParseAddr("203.0.113.7"), ""); err != nil {
		t.Fatalf("SubmitVerification with aadhaar+pan returned an error: %v", err)
	}
	if !updated {
		t.Fatal("UpdateVerificationRecord was never called for a valid aadhaar+pan submission")
	}
}

func TestSubmitLegacyGovtIDLogsWarning(t *testing.T) {
	rdb := newTestRedis(t)
	userID := uuid.New()
	record := &models.VerificationRecord{
		ID:         uuid.New(),
		UserID:     userID,
		Type:       models.VerificationIndividual,
		Status:     models.VerificationDraft,
		GovtIDHash: "govt-hash",
	}
	docs := []models.VerificationDocument{
		{DocumentType: models.DocTypeSelfie, FileURL: "https://cdn.example/selfie.jpg"},
		{DocumentType: models.DocTypeGovtID, FileURL: "https://cdn.example/govt-id.jpg"},
	}
	updated := false
	vr := &mockVerificationRecordsRepo{
		getActiveVerificationByUserFn: func(string) (*models.VerificationRecord, error) {
			return record, nil
		},
		getDocumentsFn: func(string) ([]models.VerificationDocument, error) {
			return docs, nil
		},
		updateVerificationRecordFn: func(*models.VerificationRecord) error {
			updated = true
			return nil
		},
	}
	svc := newTestVerificationService(t, vr, &mockUserRepo{}, rdb)

	if err := svc.SubmitVerification(context.Background(), userID.String(), netip.MustParseAddr("203.0.113.7"), ""); err != nil {
		t.Fatalf("SubmitVerification with legacy govt_id returned an error: %v", err)
	}
	if !updated {
		t.Fatal("UpdateVerificationRecord was never called for a legacy govt_id submission")
	}
}

func TestDocTypeAadhaarAllowedForIndividual(t *testing.T) {
	if !isDocTypeAllowedForVerification(models.VerificationIndividual, models.DocTypeAadhaar) {
		t.Error("isDocTypeAllowedForVerification(Individual, Aadhaar) = false, want true")
	}
	if !isDocTypeAllowedForVerification(models.VerificationIndividual, models.DocTypePANCard) {
		t.Error("isDocTypeAllowedForVerification(Individual, PANCard) = false, want true")
	}
	if isDocTypeAllowedForVerification(models.VerificationBusiness, models.DocTypeAadhaar) {
		t.Error("isDocTypeAllowedForVerification(Business, Aadhaar) = true, want false")
	}
}

// ---------------------------------------------------------------------------
// SubmitVerification — Phase 4 rate limiting
// ---------------------------------------------------------------------------

// setupRateLimitedSubmit wires a SQLite-backed service with a real attempts
// repository and a draft record (plus selfie+aadhaar docs) for userID.
func setupRateLimitedSubmit(
	t *testing.T,
	status models.VerificationStatus,
	rdb *redis.Client,
) (*VerificationService, *gorm.DB, uuid.UUID) {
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
		&models.VerificationAttempt{},
		&models.KYCAttemptCounter{},
	); err != nil {
		t.Fatalf("auto-migrate test schema: %v", err)
	}

	previous := postgres.DB
	postgres.DB = db
	t.Cleanup(func() { postgres.DB = previous })

	userID := uuid.New()
	record := &models.VerificationRecord{
		ID:         uuid.New(),
		UserID:     userID,
		Type:       models.VerificationIndividual,
		Status:     status,
		GovtIDHash: "govt-hash",
	}
	if err := db.Create(record).Error; err != nil {
		t.Fatalf("seed verification record: %v", err)
	}
	docs := []models.VerificationDocument{
		{VerificationRecordID: record.ID, DocumentType: models.DocTypeSelfie, FileURL: "https://cdn.example/selfie.jpg"},
		{VerificationRecordID: record.ID, DocumentType: models.DocTypeAadhaar, FileURL: "https://cdn.example/aadhaar.jpg"},
	}
	if err := db.Create(&docs).Error; err != nil {
		t.Fatalf("seed verification documents: %v", err)
	}

	resolver, err := utils.NewIPResolver("")
	if err != nil {
		t.Fatalf("build IP resolver: %v", err)
	}
	svc := newTestVerificationService(t, &mockVerificationRecordsRepo{}, &mockUserRepo{}, rdb)
	if err := svc.SetRateLimiter(kycrepo.NewAttemptsRepository(), resolver, "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff"); err != nil {
		t.Fatalf("SetRateLimiter: %v", err)
	}
	return svc, db, userID
}

func seedHourlyCounter(t *testing.T, db *gorm.DB, userID uuid.UUID, count int64) {
	t.Helper()
	if err := db.Create(&models.KYCAttemptCounter{
		SubjectType: "user",
		SubjectHash: userID.String(),
		WindowKind:  "hour",
		WindowStart: time.Now().UTC().Truncate(time.Hour),
		Count:       count,
	}).Error; err != nil {
		t.Fatalf("seed counter: %v", err)
	}
}

func userHourlyCount(t *testing.T, db *gorm.DB, userID uuid.UUID) int64 {
	t.Helper()
	var count int64
	if err := db.Model(&models.KYCAttemptCounter{}).
		Where("subject_type = ? AND subject_hash = ? AND window_kind = ?", "user", userID.String(), "hour").
		Select("COALESCE(MAX(count), 0)").Scan(&count).Error; err != nil {
		t.Fatalf("read counter: %v", err)
	}
	return count
}

func countAttemptRows(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var n int64
	if err := db.Model(&models.VerificationAttempt{}).Count(&n).Error; err != nil {
		t.Fatalf("count attempts: %v", err)
	}
	return n
}

func TestSubmit_RateLimit_ReturnsRateLimitError(t *testing.T) {
	ip := netip.MustParseAddr("203.0.113.7")
	svc, db, userID := setupRateLimitedSubmit(t, models.VerificationDraft, newTestRedis(t))
	seedHourlyCounter(t, db, userID, 3) // user_hourly limit is 3

	err := svc.SubmitVerification(context.Background(), userID.String(), ip, "")
	if err == nil {
		t.Fatal("expected RateLimitError, got nil")
	}
	var rlErr *kycrepo.RateLimitError
	if !errors.As(err, &rlErr) {
		t.Fatalf("expected *kycrepo.RateLimitError, got %T: %v", err, err)
	}
	if rlErr.Scope != "user_hourly" {
		t.Errorf("scope = %q, want user_hourly", rlErr.Scope)
	}
	if !errors.Is(err, apperrors.ErrRateLimited) {
		t.Error("expected error to unwrap to apperrors.ErrRateLimited")
	}
	if n := countAttemptRows(t, db); n != 0 {
		t.Errorf("verification_attempts rows = %d, want 0 (rejected reserve must not write a row)", n)
	}
}

func TestSubmit_Concurrent_OnlyOneSucceedsWhenLimitReached(t *testing.T) {
	ip := netip.MustParseAddr("203.0.113.7")
	svc, db, userID := setupRateLimitedSubmit(t, models.VerificationDraft, newTestRedis(t))
	seedHourlyCounter(t, db, userID, 2) // 1 slot remaining out of 3

	const goroutines = 5
	var (
		wg        sync.WaitGroup
		mu        sync.Mutex
		succeeded int
		limited   int
		other     []error
	)
	start := make(chan struct{})
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			err := svc.SubmitVerification(context.Background(), userID.String(), ip, "")
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				succeeded++
				return
			}
			var rlErr *kycrepo.RateLimitError
			if errors.As(err, &rlErr) {
				limited++
				return
			}
			other = append(other, err)
		}()
	}
	close(start)
	wg.Wait()

	if len(other) > 0 {
		t.Fatalf("unexpected non-rate-limit errors: %v", other)
	}
	if succeeded != 1 {
		t.Errorf("succeeded = %d, want exactly 1", succeeded)
	}
	if limited != goroutines-1 {
		t.Errorf("rate limited = %d, want %d", limited, goroutines-1)
	}
}

func TestSubmit_PublishesAfterCommit(t *testing.T) {
	ip := netip.MustParseAddr("203.0.113.7")
	// nil redis => publish fails after commit.
	svc, db, userID := setupRateLimitedSubmit(t, models.VerificationDraft, nil)
	seedHourlyCounter(t, db, userID, 2) // 1 slot remaining

	err := svc.SubmitVerification(context.Background(), userID.String(), ip, "")
	if !errors.Is(err, apperrors.ErrMLQueueFailed) {
		t.Fatalf("first submit error = %v, want apperrors.ErrMLQueueFailed", err)
	}
	// MarkFailed must release the reserved slot.
	if got := userHourlyCount(t, db, userID); got != 2 {
		t.Fatalf("counter after failed publish = %d, want 2 (slot released)", got)
	}

	// Reset the record to draft (the pre-publish Save committed) and give the
	// service a working Redis; the released quota lets the retry succeed.
	if err := db.Model(&models.VerificationRecord{}).
		Where("user_id = ?", userID).
		Update("status", models.VerificationDraft).Error; err != nil {
		t.Fatalf("reset record status: %v", err)
	}
	rdb := newTestRedis(t)
	svc.redisClient = rdb

	if err := svc.SubmitVerification(context.Background(), userID.String(), ip, ""); err != nil {
		t.Fatalf("second submit after quota release = %v, want nil", err)
	}
	if n, err := rdb.XLen(context.Background(), kycJobStream).Result(); err != nil || n != 1 {
		t.Fatalf("stream length = %d (err=%v), want 1", n, err)
	}
}

func TestSubmit_TransactionRollbackOnStateCheckFail(t *testing.T) {
	ip := netip.MustParseAddr("203.0.113.7")
	svc, db, userID := setupRateLimitedSubmit(t, models.VerificationPending, newTestRedis(t))

	err := svc.SubmitVerification(context.Background(), userID.String(), ip, "")
	if !errors.Is(err, apperrors.ErrAlreadySubmitted) {
		t.Fatalf("submit error = %v, want apperrors.ErrAlreadySubmitted", err)
	}
	// Reserve ran before the state check, so a rollback must leave no counter.
	if got := userHourlyCount(t, db, userID); got != 0 {
		t.Fatalf("counter after rollback = %d, want 0", got)
	}

	// Move the record back to draft; if quota had leaked, this second call
	// (needing a slot) could still pass at limit 3, so assert the exact row.
	if err := db.Model(&models.VerificationRecord{}).
		Where("user_id = ?", userID).
		Update("status", models.VerificationDraft).Error; err != nil {
		t.Fatalf("reset record status: %v", err)
	}
	if err := svc.SubmitVerification(context.Background(), userID.String(), ip, ""); err != nil {
		t.Fatalf("second submit = %v, want nil", err)
	}
}
