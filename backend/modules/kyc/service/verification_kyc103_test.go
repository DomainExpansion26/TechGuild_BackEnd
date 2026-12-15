package service

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"techguild-backend/models"
)

// KYC-103: one failing record must not poison the batch. The two good records
// must still commit, the failing record must be rolled back to its pre-routing
// state, and the failure must surface in the per-record summary.
func TestRouteMLCompleted_PartialSuccessRollsBackBadRecord(t *testing.T) {
	db := setupEscalationTestDB(t)

	approveOpts := routerRecordOpts{
		aiPriority:    models.ReviewPriorityAutoEligible,
		faceSim:       0.90,
		isLive:        true,
		livenessScore: 0.96,
	}

	good1 := createRouterTestRecord(t, db, approveOpts)
	bad := createRouterTestRecord(t, db, approveOpts)
	good2 := createRouterTestRecord(t, db, approveOpts)

	// Deterministic batch order: good1, bad, good2.
	for id, at := range map[uuid.UUID]time.Time{
		good1.ID: time.Now().Add(-3 * time.Hour),
		bad.ID:   time.Now().Add(-2 * time.Hour),
		good2.ID: time.Now().Add(-1 * time.Hour),
	} {
		if err := db.Model(&models.VerificationRecord{}).
			Where("id = ?", id).
			Update("ml_completed_at", at).Error; err != nil {
			t.Fatalf("pin ml_completed_at for %s: %v", id, err)
		}
	}

	// The failing record's approve guard passes, but its side effects error out
	// (no user to activate). Without a savepoint the guard's half-applied
	// approval would be committed by the outer transaction.
	if err := db.Model(&models.VerificationRecord{}).
		Where("id = ?", bad.ID).
		Update("user_id", uuid.Nil).Error; err != nil {
		t.Fatalf("detach failing record from its user: %v", err)
	}

	svc := setupRouterService(db, false, 100)

	routed, approved, rejected, manual, outcomes, err := svc.RouteMLCompleted(10)
	if err != nil {
		t.Fatalf("RouteMLCompleted returned an error (partial success must commit): %v", err)
	}
	if routed != 2 || approved != 2 || rejected != 0 || manual != 0 {
		t.Fatalf("counts = routed:%d approved:%d rejected:%d manual:%d, want 2/2/0/0",
			routed, approved, rejected, manual)
	}
	if len(outcomes) != 3 {
		t.Fatalf("outcomes = %d, want 3 (one per claimed record)", len(outcomes))
	}

	// The good records commit.
	for _, id := range []uuid.UUID{good1.ID, good2.ID} {
		got := reloadRouterRecord(t, db, id)
		if got.Status != models.VerificationApproved || got.RoutingState != models.RoutingRouted {
			t.Fatalf("good record %s not approved/routed: status=%q routing=%q",
				id, got.Status, got.RoutingState)
		}
	}

	// The failing record is rolled back: untouched and still claimable.
	badAfter := reloadRouterRecord(t, db, bad.ID)
	if badAfter.Status != models.VerificationPending {
		t.Fatalf("failing record status = %q, want pending (half-applied approve must roll back)", badAfter.Status)
	}
	if badAfter.RoutingState != models.RoutingPending || badAfter.DecisionSource != "" {
		t.Fatalf("failing record mutated: routing_state=%q decision_source=%q, want pending/empty",
			badAfter.RoutingState, badAfter.DecisionSource)
	}

	// The failure is reported, not swallowed.
	var badOutcome *RouteOutcome
	for i := range outcomes {
		if outcomes[i].ID == bad.ID {
			badOutcome = &outcomes[i]
		}
	}
	if badOutcome == nil {
		t.Fatal("no outcome recorded for the failing record")
	}
	if badOutcome.Err == nil {
		t.Fatal("failing record reported a nil error (failure swallowed)")
	}
}
