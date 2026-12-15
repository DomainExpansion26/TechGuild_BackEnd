package service

import (
	"context"
	"net/netip"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm/clause"

	"techguild-backend/models"
	kycrepo "techguild-backend/modules/kyc/repository"
)

// KYC-102: resubmitting a previously-escalated record must shed every terminal
// routing/escalation marker so the ML worker and Go router will process it
// again (both refuse a record while system_escalated_at is set).
func TestApplySubmitTransition_ClearsEscalationAndIsRoutable(t *testing.T) {
	escalated := time.Now().Add(-2 * time.Hour)
	adminReqAt := time.Now().Add(-2 * time.Hour)
	adminReqBy := uuid.New()
	bulkReqAt := time.Now().Add(-2 * time.Hour)
	autoApproved := time.Now().Add(-2 * time.Hour)
	autoRejected := time.Now().Add(-2 * time.Hour)
	bulkApproved := time.Now().Add(-2 * time.Hour)
	rejectedAt := time.Now().Add(-2 * time.Hour)

	record := &models.VerificationRecord{
		Status:                 models.VerificationRejected,
		MLStatus:               models.MLStatusCompleted,
		RoutingState:           models.RoutingRouted,
		ReviewPriority:         models.ReviewPriorityManual,
		SystemEscalatedAt:      &escalated,
		AdminReviewRequestedAt: &adminReqAt,
		AdminReviewRequestedBy: &adminReqBy,
		BulkReviewRequestedAt:  &bulkReqAt,
		AutoApprovedAt:         &autoApproved,
		AutoRejectedAt:         &autoRejected,
		BulkApprovedAt:         &bulkApproved,
		RejectedAt:             &rejectedAt,
	}

	applySubmitTransition(record, time.Now())

	if record.SystemEscalatedAt != nil {
		t.Fatalf("SystemEscalatedAt not cleared: %v", *record.SystemEscalatedAt)
	}
	if record.AdminReviewRequestedAt != nil || record.AdminReviewRequestedBy != nil {
		t.Error("admin review markers not cleared")
	}
	if record.BulkReviewRequestedAt != nil {
		t.Error("bulk review marker not cleared")
	}
	if record.AutoApprovedAt != nil || record.AutoRejectedAt != nil || record.BulkApprovedAt != nil || record.RejectedAt != nil {
		t.Error("previous decision markers not cleared")
	}
	if record.Status != models.VerificationPending {
		t.Errorf("status = %q, want pending", record.Status)
	}
	if record.MLStatus != models.MLStatusQueued {
		t.Errorf("ml_status = %q, want queued", record.MLStatus)
	}
	// Routable: the worker hands ml_completed records to the router only while
	// routing_state='pending' and system_escalated_at IS NULL.
	if record.RoutingState != models.RoutingPending {
		t.Errorf("routing_state = %q, want pending", record.RoutingState)
	}
}

// KYC-102 integration: a real resubmission persists the cleared escalation, and
// the row then matches the ML worker's claim predicate exactly.
func TestSubmitVerification_ResubmitClearsEscalation(t *testing.T) {
	db := setupEscalationTestDB(t)
	rdb := newTestRedis(t)

	userID := uuid.New()
	escalated := time.Now().Add(-2 * time.Hour)
	record := models.VerificationRecord{
		ID:                uuid.New(),
		UserID:            userID,
		Type:              models.VerificationIndividual,
		Status:            models.VerificationRejected,
		GovtIDHash:        "hash-resubmit",
		MLStatus:          models.MLStatusCompleted,
		RoutingState:      models.RoutingRouted,
		ReviewPriority:    models.ReviewPriorityManual,
		SystemEscalatedAt: &escalated,
	}
	if err := db.Omit(clause.Associations).Create(&record).Error; err != nil {
		t.Fatalf("seed escalated record: %v", err)
	}
	docs := []models.VerificationDocument{
		{VerificationRecordID: record.ID, DocumentType: models.DocTypeSelfie, FileURL: "https://cdn.example/selfie.jpg"},
		{VerificationRecordID: record.ID, DocumentType: models.DocTypeAadhaar, FileURL: "https://cdn.example/aadhaar.jpg"},
	}
	if err := db.Create(&docs).Error; err != nil {
		t.Fatalf("seed documents: %v", err)
	}

	// attemptsRepo is nil, so SubmitVerification takes the legacy path that ends
	// in applySubmitTransition + Save.
	svc := newTestVerificationService(t, kycrepo.NewVerificationRecordsRepository(), &mockUserRepo{}, rdb)
	if err := svc.SubmitVerification(context.Background(), userID.String(), netip.MustParseAddr("203.0.113.7"), ""); err != nil {
		t.Fatalf("resubmit returned an error: %v", err)
	}

	var got models.VerificationRecord
	if err := db.First(&got, "id = ?", record.ID).Error; err != nil {
		t.Fatalf("reload record: %v", err)
	}
	if got.SystemEscalatedAt != nil {
		t.Fatalf("SystemEscalatedAt not cleared on resubmit: %v", *got.SystemEscalatedAt)
	}
	if got.RoutingState != models.RoutingPending {
		t.Fatalf("routing_state = %q, want pending", got.RoutingState)
	}
	if got.MLStatus != models.MLStatusQueued {
		t.Fatalf("ml_status = %q, want queued", got.MLStatus)
	}

	// The row must satisfy the worker's claim guard.
	var claimable int64
	if err := db.Model(&models.VerificationRecord{}).
		Where("ml_status IN ? AND system_escalated_at IS NULL AND routing_state = ?",
			[]string{string(models.MLStatusQueued), string(models.MLStatusProcessing)}, models.RoutingPending).
		Count(&claimable).Error; err != nil {
		t.Fatalf("worker claim query: %v", err)
	}
	if claimable != 1 {
		t.Fatalf("worker claim predicate matched %d record(s), want 1", claimable)
	}
}
