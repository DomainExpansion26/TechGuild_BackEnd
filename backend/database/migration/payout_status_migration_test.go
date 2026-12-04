package migration

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"techguild-backend/models"
)

// PAY-001: payouts.status is guarded by the chk_payout_status CHECK constraint.
// Adding the reconciliation_required value means the constraint has to be
// widened, and the migration must be safe to run on every boot.

// TestPayoutStatusConstraintSQL_IncludesEveryPayoutStatus pins the exact value
// list: all six previous statuses plus reconciliation_required. This is the
// Postgres-only part of the change expressed as a string assertion, so it runs
// without a database.
func TestPayoutStatusConstraintSQL_IncludesEveryPayoutStatus(t *testing.T) {
	statement := payoutStatusConstraintSQL()

	want := []string{
		"pending",
		"processing",
		"paid",
		"failed",
		"cancelled",
		"reversed",
		"reconciliation_required",
	}
	for _, status := range want {
		if !strings.Contains(statement, "'"+status+"'") {
			t.Fatalf("constraint SQL is missing status %q:\n%s", status, statement)
		}
	}
	if !strings.Contains(statement, "chk_payout_status") {
		t.Fatalf("constraint SQL must (re)create chk_payout_status:\n%s", statement)
	}
	if !strings.Contains(payoutStatusConstraintDropSQL(), "DROP CONSTRAINT IF EXISTS chk_payout_status") {
		t.Fatalf("drop statement must be idempotent, got: %s", payoutStatusConstraintDropSQL())
	}
}

// TestMigratePayoutStatusConstraint_RunsTwice keeps the boot path idempotent: the
// migration runs on every start. On SQLite the helper is a no-op (no named CHECK
// constraints exist there), so this asserts "twice, no error"; the Postgres
// definition itself is covered by the string assertion above.
func TestMigratePayoutStatusConstraint_RunsTwice(t *testing.T) {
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

	if err := db.AutoMigrate(&models.Payout{}); err != nil {
		t.Fatalf("auto-migrate payouts: %v", err)
	}

	if err := migratePayoutStatusConstraint(db); err != nil {
		t.Fatalf("first run: %v", err)
	}
	if err := migratePayoutStatusConstraint(db); err != nil {
		t.Fatalf("second run must be idempotent: %v", err)
	}
}
