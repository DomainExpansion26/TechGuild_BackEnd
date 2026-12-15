package service

import (
	"context"
	"errors"
	"net/netip"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"techguild-backend/apperrors"
	"techguild-backend/models"
	kycrepo "techguild-backend/modules/kyc/repository"
)

// KYC-104: a submit whose Redis publish fails must leave a recoverable record.
// The recovery cron then re-enqueues it exactly once.
func TestSubmit_XAddFailure_RecoverableThenReenqueued(t *testing.T) {
	ip := netip.MustParseAddr("203.0.113.7")

	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	svc, db, userID := setupRateLimitedSubmit(t, models.VerificationDraft, rdb)
	// Recovery reloads documents from the DB, so it needs the real repository.
	svc.verificationRecordsRepo = kycrepo.NewVerificationRecordsRepository()

	seedHourlyCounter(t, db, userID, 2) // 1 slot remaining
	mr.SetError("redis down")           // every command fails -> XAdd fails

	err := svc.SubmitVerification(context.Background(), userID.String(), ip, "")
	if !errors.Is(err, apperrors.ErrMLQueueFailed) {
		t.Fatalf("submit error = %v, want apperrors.ErrMLQueueFailed", err)
	}

	// The user is not artificially locked out: the failed publish released the
	// reserved quota, and a retry is not rate limited.
	if got := userHourlyCount(t, db, userID); got != 2 {
		t.Fatalf("hourly counter = %d, want 2 (failed publish releases the slot)", got)
	}
	retryErr := svc.SubmitVerification(context.Background(), userID.String(), ip, "")
	var rlErr *kycrepo.RateLimitError
	if errors.As(retryErr, &rlErr) {
		t.Fatalf("retry after a failed publish was rate limited: %v", retryErr)
	}

	// The committed record is recoverable: pending + queued + no dispatch marker.
	var rec models.VerificationRecord
	if err := db.First(&rec, "user_id = ?", userID).Error; err != nil {
		t.Fatalf("load record: %v", err)
	}
	if rec.Status != models.VerificationPending || rec.MLStatus != models.MLStatusQueued {
		t.Fatalf("record state = %s/%s, want pending/queued", rec.Status, rec.MLStatus)
	}
	if rec.MLEnqueuedAt != nil {
		t.Fatalf("ml_enqueued_at = %v, want NULL (needs dispatch)", rec.MLEnqueuedAt)
	}
	if n, _ := rdb.XLen(context.Background(), kycJobStream).Result(); n != 0 {
		t.Fatalf("stream length = %d before recovery, want 0", n)
	}

	// Redis recovers; the recovery cron re-enqueues the stranded record.
	mr.SetError("")
	requeued, err := svc.RequeueStrandedMLJobs(10, 0)
	if err != nil {
		t.Fatalf("RequeueStrandedMLJobs: %v", err)
	}
	if requeued != 1 {
		t.Fatalf("requeued = %d, want 1", requeued)
	}
	if n, _ := rdb.XLen(context.Background(), kycJobStream).Result(); n != 1 {
		t.Fatalf("stream length = %d after recovery, want 1", n)
	}

	var after models.VerificationRecord
	if err := db.First(&after, "id = ?", rec.ID).Error; err != nil {
		t.Fatalf("reload record: %v", err)
	}
	if after.MLEnqueuedAt == nil {
		t.Fatal("ml_enqueued_at not stamped after a successful re-enqueue")
	}
	if after.MLJobID != rec.MLJobID {
		t.Fatalf("ml_job_id changed on recovery: %q -> %q", rec.MLJobID, after.MLJobID)
	}

	// Idempotent: a second sweep finds nothing (marker set) -> still one entry.
	requeuedAgain, err := svc.RequeueStrandedMLJobs(10, 0)
	if err != nil {
		t.Fatalf("second RequeueStrandedMLJobs: %v", err)
	}
	if requeuedAgain != 0 {
		t.Fatalf("second sweep requeued = %d, want 0 (already dispatched)", requeuedAgain)
	}
	if n, _ := rdb.XLen(context.Background(), kycJobStream).Result(); n != 1 {
		t.Fatalf("stream length after duplicate sweep = %d, want 1", n)
	}
}

// KYC-104: the recovery sweep only touches stale, pending, queued records that
// still lack a dispatch marker.
func TestRequeueStrandedMLJobs_MinAgeAndStateGuards(t *testing.T) {
	rdb := newTestRedis(t)
	svc, db, _ := setupRateLimitedSubmit(t, models.VerificationDraft, rdb)
	svc.verificationRecordsRepo = kycrepo.NewVerificationRecordsRepository()

	now := time.Now()
	stale := now.Add(-2 * time.Hour)

	fresh := models.VerificationRecord{
		ID: uuid.New(), UserID: uuid.New(), Type: models.VerificationIndividual,
		Status: models.VerificationPending, MLStatus: models.MLStatusQueued,
		MLJobID: "job-fresh", SubmittedAt: &now,
	}
	stuck := models.VerificationRecord{
		ID: uuid.New(), UserID: uuid.New(), Type: models.VerificationIndividual,
		Status: models.VerificationPending, MLStatus: models.MLStatusQueued,
		MLJobID: "job-stuck", SubmittedAt: &stale,
	}
	draft := models.VerificationRecord{
		ID: uuid.New(), UserID: uuid.New(), Type: models.VerificationIndividual,
		Status: models.VerificationDraft, MLStatus: models.MLStatusIdle,
		SubmittedAt: &stale,
	}
	for _, rec := range []*models.VerificationRecord{&fresh, &stuck, &draft} {
		if err := db.Create(rec).Error; err != nil {
			t.Fatalf("seed record %s: %v", rec.ID, err)
		}
	}

	requeued, err := svc.RequeueStrandedMLJobs(10, time.Hour)
	if err != nil {
		t.Fatalf("RequeueStrandedMLJobs: %v", err)
	}
	if requeued != 1 {
		t.Fatalf("requeued = %d, want 1 (only the stale queued record)", requeued)
	}

	var gotStuck, gotFresh models.VerificationRecord
	if err := db.First(&gotStuck, "id = ?", stuck.ID).Error; err != nil {
		t.Fatalf("reload stuck record: %v", err)
	}
	if err := db.First(&gotFresh, "id = ?", fresh.ID).Error; err != nil {
		t.Fatalf("reload fresh record: %v", err)
	}
	if gotStuck.MLEnqueuedAt == nil {
		t.Error("stale queued record was not marked enqueued")
	}
	if gotFresh.MLEnqueuedAt != nil {
		t.Error("fresh record (inside the grace window) must not be enqueued")
	}
}
