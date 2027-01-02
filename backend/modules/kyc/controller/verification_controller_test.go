package controller

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"techguild-backend/database/postgres"
	"techguild-backend/models"
	kycdto "techguild-backend/modules/kyc/dto"
	kycsvc "techguild-backend/modules/kyc/service"
	"techguild-backend/utils"
)

func TestParseAIScores_ExposesDocInSelfieAndBusinessVerdicts(t *testing.T) {
	rec := &models.VerificationRecord{
		FaceMatchResult: datatypes.JSON(`{
			"face_similarity": 0.91,
			"document_in_selfie_decision": "approve",
			"document_in_selfie_score": 100,
			"document_in_selfie_match": true,
			"business_decision": "manual",
			"business_docs": {
				"decision": "manual",
				"score": 40,
				"reason": "document_mismatch",
				"signals": ["pan_mismatch", "ifsc_mismatch"]
			}
		}`),
		LivenessResult: datatypes.JSON(`{"liveness_score": 0.88}`),
	}

	scores := parseAIScores(rec)
	if scores == nil {
		t.Fatal("parseAIScores returned nil")
	}
	if scores.FaceSimilarity == nil || *scores.FaceSimilarity != 0.91 {
		t.Errorf("FaceSimilarity = %v, want 0.91", scores.FaceSimilarity)
	}
	if scores.DocumentInSelfieDecision == nil || *scores.DocumentInSelfieDecision != "approve" {
		t.Errorf("DocumentInSelfieDecision = %v, want approve", scores.DocumentInSelfieDecision)
	}
	if scores.DocumentInSelfieScore == nil || *scores.DocumentInSelfieScore != 100 {
		t.Errorf("DocumentInSelfieScore = %v, want 100", scores.DocumentInSelfieScore)
	}
	if scores.DocumentInSelfieMatch == nil || !*scores.DocumentInSelfieMatch {
		t.Errorf("DocumentInSelfieMatch = %v, want true", scores.DocumentInSelfieMatch)
	}
	if scores.BusinessDecision == nil || *scores.BusinessDecision != "manual" {
		t.Errorf("BusinessDecision = %v, want manual", scores.BusinessDecision)
	}
	if scores.BusinessDocsScore == nil || *scores.BusinessDocsScore != 40 {
		t.Errorf("BusinessDocsScore = %v, want 40", scores.BusinessDocsScore)
	}
	if scores.BusinessDocsReason == nil || *scores.BusinessDocsReason != "document_mismatch" {
		t.Errorf("BusinessDocsReason = %v, want document_mismatch", scores.BusinessDocsReason)
	}
	if len(scores.BusinessDocsSignals) != 2 || scores.BusinessDocsSignals[0] != "pan_mismatch" {
		t.Errorf("BusinessDocsSignals = %v, want [pan_mismatch ifsc_mismatch]", scores.BusinessDocsSignals)
	}
}

func TestParseAIScores_FallsBackToNestedVerdictShapes(t *testing.T) {
	rec := &models.VerificationRecord{
		FaceMatchResult: datatypes.JSON(`{
			"document_in_selfie": {"comparison": {"decision": "reject", "score": -100}},
			"business_docs": {"decision": "approve", "score": 100}
		}`),
	}

	scores := parseAIScores(rec)
	if scores == nil {
		t.Fatal("parseAIScores returned nil")
	}
	if scores.DocumentInSelfieDecision == nil || *scores.DocumentInSelfieDecision != "reject" {
		t.Errorf("DocumentInSelfieDecision = %v, want reject", scores.DocumentInSelfieDecision)
	}
	if scores.DocumentInSelfieScore == nil || *scores.DocumentInSelfieScore != -100 {
		t.Errorf("DocumentInSelfieScore = %v, want -100", scores.DocumentInSelfieScore)
	}
	if scores.BusinessDecision == nil || *scores.BusinessDecision != "approve" {
		t.Errorf("BusinessDecision = %v, want approve", scores.BusinessDecision)
	}
	if scores.BusinessDocsScore == nil || *scores.BusinessDocsScore != 100 {
		t.Errorf("BusinessDocsScore = %v, want 100", scores.BusinessDocsScore)
	}
}

func TestAdminBulkApproveHandler_ReturnsActualApprovedCount(t *testing.T) {
	dsn := "file:" + uuid.NewString() + "?mode=memory&cache=shared"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get sql.DB: %v", err)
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
		t.Fatalf("automigrate: %v", err)
	}
	previous := postgres.DB
	postgres.DB = db
	t.Cleanup(func() { postgres.DB = previous })

	user := models.User{
		FirstName: "Kyc",
		LastName:  "User",
		Email:     uuid.NewString() + "@example.com",
		Status:    models.StatusActive,
	}
	if err := db.Create(&user).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}
	pending := models.VerificationRecord{
		UserID:         user.ID,
		Type:           models.VerificationIndividual,
		Status:         models.VerificationPending,
		MLStatus:       models.MLStatusCompleted,
		ReviewPriority: models.ReviewPriorityAutoEligible,
	}
	approved := models.VerificationRecord{
		UserID:         user.ID,
		Type:           models.VerificationIndividual,
		Status:         models.VerificationApproved,
		MLStatus:       models.MLStatusCompleted,
		ReviewPriority: models.ReviewPriorityAutoEligible,
	}
	if err := db.Omit(clause.Associations).Create(&pending).Error; err != nil {
		t.Fatalf("seed pending record: %v", err)
	}
	if err := db.Omit(clause.Associations).Create(&approved).Error; err != nil {
		t.Fatalf("seed approved record: %v", err)
	}

	controller := NewVerificationController(kycsvc.NewVerificationService(nil))
	ctx := context.WithValue(context.Background(), utils.UserIDKey, uuid.NewString())
	out, err := controller.AdminBulkApproveHandler(ctx, &kycdto.AdminBulkApproveInput{
		Body: kycdto.BulkApproveRequest{
			VerificationIDs: []string{pending.ID.String(), approved.ID.String()},
		},
	})
	if err != nil {
		t.Fatalf("AdminBulkApproveHandler returned an error: %v", err)
	}
	if out.Body.ApprovedCount != 1 {
		t.Fatalf("ApprovedCount = %d, want 1 (already-approved ID excluded)", out.Body.ApprovedCount)
	}
}
