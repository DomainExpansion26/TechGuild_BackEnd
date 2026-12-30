package migration

import (
	"log"
	"strings"

	"techguild-backend/database/postgres"
	"techguild-backend/models"

	chatmodels "techguild-chat/models"

	"gorm.io/gorm"
)

func Migrate() {

	err := postgres.DB.AutoMigrate(

		// Users & Profiles
		&models.User{},
		&models.IndividualProfile{},
		&models.AgencyProfile{},
		&models.ClientProfile{},
		&models.UserSession{},

		// Verification
		&models.VerificationRecord{},
		&models.VerificationDocument{},
		&models.GovernmentID{},
		&models.GovtIDDedup{},
		&models.BusinessPANDedup{},
		&models.VerificationAuditLog{},
		&models.BulkReviewItem{},

		// Rules & Notifications
		&models.RuleDocument{},
		&models.PolicyChangeNotification{},

		// Audit
		&models.AuditLog{},

		// Projects (DISABLED — replaced by Quest flow)
		// &models.Project{},
		// &models.ProjectSkill{},
		// &models.ProjectAttachment{},
		// &models.ProjectApplication{},
		// &models.ProjectContract{},
		// &models.ProjectMilestone{},
		// &models.ProjectSubmission{},

		// Quests
		&models.Quest{},
		&models.QuestMilestone{},
		&models.QuestApplication{},
		&models.SavedQuest{},
		&models.QuestSkill{},
		&models.QuestChatChannel{},
		&models.MilestoneRevision{},

		// Party Collaboration
		&models.Party{},
		&models.PartyMember{},
		&models.PartyInvitation{},
		&models.PartyPortfolio{},
		&models.PartySkill{},

		// Task Management (Client TMD)
		&models.Task{},
		&models.QuestActivity{},
		&models.QuestReview{},
		&models.MilestoneApprovalLog{},

		// Solo freelancer deliverable verification / export library
		&models.MilestoneExportPackage{},

		// Party collaboration (team assignment + deliverables)
		&models.MilestoneAssignment{},
		&models.MilestoneAttachment{},

		// 2FA Authentication
		&models.UserTwoFactorAuthentication{},
		&models.UserRecoveryCode{},

		// Payment
		&models.PaymentCustomer{},
		&models.ClientPaymentMethod{},
		&models.PayoutMethod{},
		&models.PaymentWebhookEvent{},

		// Quest-based payments
		&models.Payment{},
		&models.MilestonePayment{},
		&models.EscrowTransaction{},

		&models.PaymentTransaction{},
		&models.PlatformFee{},
		&models.Payout{},
		&models.Refund{},

		// Wallet
		&models.Wallet{},
		&models.WalletTransaction{},

		//Guildhall
		&models.GuildhallPost{},
		&models.GuildhallComment{},
		&models.GuildhallReaction{},
		&models.GuildhallVote{},

		// Help & Support
		&models.HelpTicket{},
		&models.HelpTicketAttachment{},
		&models.HelpFeedback{},
	)

	if err != nil {
		log.Fatal("Migration Failed:", err)
	}

	// Raw SQL: CHECK constraints + partial unique indexes
	if err := migratePaymentConstraints(postgres.DB); err != nil {
		log.Fatal("Payment constraints migration failed:", err)
	}

	// Raw SQL: widen chk_payout_status for PAY-001 reconciliation state.
	if err := migratePayoutStatusConstraint(postgres.DB); err != nil {
		log.Fatal("Payout status constraint migration failed:", err)
	}

	if err := migrateMilestonePaymentConstraints(postgres.DB); err != nil {
		log.Fatal("Milestone payment constraints migration failed:", err)
	}

	// Raw SQL: KYC Phase 3 routing columns + router hot-query index
	if err := migrateVerificationRouting(postgres.DB); err != nil {
		log.Fatal("Verification routing migration failed:", err)
	}

	// Raw SQL: KYC Phase 4 attempt audit trail + rate-limit counters
	if err := migrateVerificationAttempts(postgres.DB); err != nil {
		log.Fatal("Verification attempts migration failed:", err)
	}

	// ChatSystem (techguild-chat): chat_channels, channel_members,
	// communication_records, message_reactions + their indexes.
	if err := chatmodels.AutoMigrate(postgres.DB); err != nil {
		log.Fatal("ChatSystem models migration failed:", err)
	}

	log.Println("Database Migrated Successfully")
}

// ============================================================
// Verification records (KYC Phase 3: Go router + evidence gates)
// ============================================================

// migrateVerificationRouting introduces the router-owned routing columns.
// Only records written with an explicit routing_state='pending' (new ML-job
// submits) are visible to the Go router; existing rows keep 'routed' so no
// historical record is suddenly re-evaluated.
func migrateVerificationRouting(db *gorm.DB) error {
	statements := []string{

		// 1. Columns (explicit idempotent ALTERs: AutoMigrate adds them from the
		//    model tags too, but the raw statements keep SQL migrations
		//    self-contained and reviewable).
		//
		// 2. Backfill for records that already completed ML before this phase:
		//    the historical 'auto_approved' priority (Phase 1.5 double-approve
		//    window, if any) maps to 'auto_eligible' so the router does not
		//    skip them.
		//
		// No CHECK constraint on ai_recommended_priority on purpose: the
		// review-priority enum may grow, and ReviewPriorityAutoApproved=
		// 'auto_approved' is still a valid historical value for review_priority.

		`ALTER TABLE verification_records
			ADD COLUMN IF NOT EXISTS ai_recommended_priority VARCHAR(20),
			ADD COLUMN IF NOT EXISTS routing_state VARCHAR(20) NOT NULL DEFAULT 'routed',
			ADD COLUMN IF NOT EXISTS shadow_mode_applied BOOLEAN NOT NULL DEFAULT false,
			ADD COLUMN IF NOT EXISTS decision_source VARCHAR(30),
			ADD COLUMN IF NOT EXISTS policy_version VARCHAR(50),
			ADD COLUMN IF NOT EXISTS system_escalated_at TIMESTAMP,
			ADD COLUMN IF NOT EXISTS user_id_validation JSONB;`,

		`UPDATE verification_records
		 SET ai_recommended_priority = CASE
				WHEN review_priority = 'auto_approved' THEN 'auto_eligible'
				ELSE review_priority::text
			END
		 WHERE ml_status = 'ml_completed' AND ai_recommended_priority IS NULL;`,

		`CREATE INDEX IF NOT EXISTS idx_vr_routing_pending
			ON verification_records (ml_completed_at)
			WHERE ml_status = 'ml_completed' AND routing_state = 'pending';`,
	}

	for _, stmt := range statements {
		if err := db.Exec(stmt).Error; err != nil {
			return err
		}
	}
	return nil
}

// ============================================================
// Verification attempts (KYC Phase 4: rate limiting)
// ============================================================

// migrateVerificationAttempts creates the append-only attempt audit trail and
// the per-window counters that back the KYC rate limiter.
func migrateVerificationAttempts(db *gorm.DB) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS verification_attempts (
			id BIGSERIAL PRIMARY KEY,
			user_id UUID NOT NULL,
			verification_id UUID,
			action VARCHAR(32) NOT NULL,
			outcome VARCHAR(32) NOT NULL,
			ip_hash VARCHAR(64) NOT NULL,
			user_agent_hash VARCHAR(64),
			request_id VARCHAR(64),
			created_at TIMESTAMPTZ NOT NULL DEFAULT now()
		)`,
		`CREATE INDEX IF NOT EXISTS idx_va_user_allowed_created
			ON verification_attempts (user_id, created_at DESC)
			WHERE outcome = 'allowed'`,
		`CREATE INDEX IF NOT EXISTS idx_va_ip_allowed_created
			ON verification_attempts (ip_hash, created_at DESC)
			WHERE outcome = 'allowed'`,
		`CREATE TABLE IF NOT EXISTS kyc_attempt_counters (
			subject_type VARCHAR(8) NOT NULL,
			subject_hash VARCHAR(64) NOT NULL,
			window_kind VARCHAR(8) NOT NULL,
			window_start TIMESTAMPTZ NOT NULL,
			count BIGINT NOT NULL DEFAULT 0,
			PRIMARY KEY (subject_type, subject_hash, window_kind, window_start)
		)`,
	}
	for _, s := range stmts {
		if err := db.Exec(s).Error; err != nil {
			return err
		}
	}
	return nil
}

// ============================================================
// Payment methods + webhook constraints (unchanged)
// ============================================================

func migratePaymentConstraints(db *gorm.DB) error {
	statements := []string{

		// ---------- client_payment_methods ----------
		`DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'chk_client_pm_type') THEN
				ALTER TABLE client_payment_methods
				ADD CONSTRAINT chk_client_pm_type
				CHECK (type IN ('card','upi','netbanking'));
			END IF;
		END $$;`,

		`DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'chk_client_pm_status') THEN
				ALTER TABLE client_payment_methods
				ADD CONSTRAINT chk_client_pm_status
				CHECK (status IN ('active','expired','disabled','failed'));
			END IF;
		END $$;`,

		`CREATE UNIQUE INDEX IF NOT EXISTS uniq_primary_client_pm
    		ON client_payment_methods (user_id, type)
    		WHERE is_primary = TRUE AND deleted_at IS NULL;`,

		// ---------- payout_methods ----------
		`DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'chk_payout_method_type') THEN
				ALTER TABLE payout_methods
				ADD CONSTRAINT chk_payout_method_type
				CHECK (type IN ('bank','upi','card','wallet'));
			END IF;
		END $$;`,

		`DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'chk_payout_method_status') THEN
				ALTER TABLE payout_methods
				ADD CONSTRAINT chk_payout_method_status
				CHECK (status IN ('pending_verification','verified','failed','disabled'));
			END IF;
		END $$;`,

		`DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'chk_payout_method_purpose') THEN
				ALTER TABLE payout_methods
				ADD CONSTRAINT chk_payout_method_purpose
				CHECK (purpose IN ('payout'));
			END IF;
		END $$;`,

		`CREATE UNIQUE INDEX IF NOT EXISTS uniq_primary_payout_method
    		ON payout_methods (user_id, purpose, type)
    		WHERE is_primary = TRUE AND deleted_at IS NULL;`,

		// ---------- payment_webhook_events ----------
		`DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'chk_webhook_event_status') THEN
				ALTER TABLE payment_webhook_events
				ADD CONSTRAINT chk_webhook_event_status
				CHECK (status IN ('received','processing','processed','failed'));
			END IF;
		END $$;`,
	}

	for _, stmt := range statements {
		if err := db.Exec(stmt).Error; err != nil {
			return err
		}
	}
	return nil
}

// ============================================================
// Quest-based payment flow constraints (DUAL-FEE MODEL)
// ============================================================

func migrateMilestonePaymentConstraints(db *gorm.DB) error {
	statements := []string{

		// ==================== payments ====================

		`DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'chk_payment_status') THEN
				ALTER TABLE payments ADD CONSTRAINT chk_payment_status
				CHECK (status IN ('pending','authorized','captured','failed','cancelled','refunded','partially_refunded'));
			END IF;
		END $$;`,

		`DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'chk_payment_amount_positive') THEN
				ALTER TABLE payments ADD CONSTRAINT chk_payment_amount_positive
				CHECK (amount > 0);
			END IF;
		END $$;`,

		// ==================== milestone_payments (DUAL FEE) ====================

		// Drop old constraints that reference removed fields (gross_amount, platform_fee, freelancer_amount, fee_rate_bps)
		`ALTER TABLE milestone_payments DROP CONSTRAINT IF EXISTS chk_milestone_amount_split;`,
		`ALTER TABLE milestone_payments DROP CONSTRAINT IF EXISTS chk_milestone_amounts_nonneg;`,

		// Retry support. The old full unique index on quest_milestone_id made every
		// failed payment permanent: MarkPaymentFailed resets the milestone to
		// `agreed` so the client can retry, but FundMilestone saw the leftover
		// failed row and answered 409. Uniqueness belongs on LIVE attempts only.
		`DROP INDEX IF EXISTS idx_milestone_payments_quest_milestone_id;`,
		`CREATE UNIQUE INDEX IF NOT EXISTS uniq_mp_live_per_milestone
			ON milestone_payments (quest_milestone_id)
			WHERE status NOT IN ('failed','refunded');`,

		`DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'chk_milestone_payment_status') THEN
				ALTER TABLE milestone_payments ADD CONSTRAINT chk_milestone_payment_status
				CHECK (status IN ('pending','funded','release_pending','released','refund_pending','refunded','disputed','failed'));
			END IF;
		END $$;`,

		`DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'chk_milestone_fee_type') THEN
				ALTER TABLE milestone_payments ADD CONSTRAINT chk_milestone_fee_type
				CHECK (fee_type IN ('percentage','fixed'));
			END IF;
		END $$;`,

		// CRITICAL: Dual-fee invariants
		`DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'chk_milestone_client_charged') THEN
				ALTER TABLE milestone_payments ADD CONSTRAINT chk_milestone_client_charged
				CHECK (client_charged_minor = milestone_amount_minor + client_fee_minor);
			END IF;
		END $$;`,

		`DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'chk_milestone_freelancer_net') THEN
				ALTER TABLE milestone_payments ADD CONSTRAINT chk_milestone_freelancer_net
				CHECK (freelancer_net_minor = milestone_amount_minor - freelancer_fee_minor);
			END IF;
		END $$;`,

		`DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'chk_milestone_platform_total') THEN
				ALTER TABLE milestone_payments ADD CONSTRAINT chk_milestone_platform_total
				CHECK (platform_total_minor = client_fee_minor + freelancer_fee_minor);
			END IF;
		END $$;`,

		`DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'chk_milestone_balance') THEN
				ALTER TABLE milestone_payments ADD CONSTRAINT chk_milestone_balance
				CHECK (client_charged_minor = freelancer_net_minor + platform_total_minor);
			END IF;
		END $$;`,

		`DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'chk_milestone_amounts_nonneg') THEN
				ALTER TABLE milestone_payments ADD CONSTRAINT chk_milestone_amounts_nonneg
				CHECK (
					milestone_amount_minor >= 0 AND
					client_fee_minor >= 0 AND
					freelancer_fee_minor >= 0 AND
					client_charged_minor >= 0 AND
					freelancer_net_minor >= 0 AND
					platform_total_minor >= 0 AND
					client_fee_rate_bps >= 0 AND
					freelancer_fee_rate_bps >= 0
				);
			END IF;
		END $$;`,

		// ==================== escrow_transactions ====================

		`DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'chk_escrow_status') THEN
				ALTER TABLE escrow_transactions ADD CONSTRAINT chk_escrow_status
				CHECK (status IN ('pending','held','release_pending','released','refund_pending','refunded','failed'));
			END IF;
		END $$;`,

		`DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'chk_escrow_amount_positive') THEN
				ALTER TABLE escrow_transactions ADD CONSTRAINT chk_escrow_amount_positive
				CHECK (amount > 0);
			END IF;
		END $$;`,

		// ==================== payment_transactions (ledger) ====================

		`DO $$ BEGIN
			IF EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'chk_tx_type') THEN
				ALTER TABLE payment_transactions DROP CONSTRAINT chk_tx_type;
			END IF;
			ALTER TABLE payment_transactions ADD CONSTRAINT chk_tx_type
			CHECK (transaction_type IN (
				'payment','capture','escrow_hold','escrow_release','escrow_refund',
				'platform_fee_client','platform_fee_freelancer',
				'payout','wallet_credit','withdrawal',
				'refund','chargeback','adjustment','fx_conversion'
			));
		END $$;`,

		// ==================== platform_fees ====================

		// Drop old unique index on milestone_payment_id (now 2 rows per mp)
		`DROP INDEX IF EXISTS idx_platform_fees_milestone_payment_id;`,

		`DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'chk_platform_fee_status') THEN
				ALTER TABLE platform_fees ADD CONSTRAINT chk_platform_fee_status
				CHECK (status IN ('pending','accrued','settled','reversed'));
			END IF;
		END $$;`,

		`DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'chk_platform_fee_type') THEN
				ALTER TABLE platform_fees ADD CONSTRAINT chk_platform_fee_type
				CHECK (fee_type IN ('percentage','fixed'));
			END IF;
		END $$;`,

		`DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'chk_platform_fee_side') THEN
				ALTER TABLE platform_fees ADD CONSTRAINT chk_platform_fee_side
				CHECK (side IN ('client','freelancer'));
			END IF;
		END $$;`,

		`DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'chk_platform_fee_amount_nonneg') THEN
				ALTER TABLE platform_fees ADD CONSTRAINT chk_platform_fee_amount_nonneg
				CHECK (amount >= 0 AND rate_bps >= 0);
			END IF;
		END $$;`,

		// Unique constraint: one row per (milestone_payment, side)
		`CREATE UNIQUE INDEX IF NOT EXISTS uniq_platform_fee_per_side
			ON platform_fees (milestone_payment_id, side);`,

		// ==================== payouts ====================

		// chk_payout_status is created by migratePayoutStatusConstraint, which can
		// also WIDEN an existing constraint (PAY-001 added reconciliation_required).

		`DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'chk_payout_amount_positive') THEN
				ALTER TABLE payouts ADD CONSTRAINT chk_payout_amount_positive
				CHECK (amount > 0);
			END IF;
		END $$;`,

		// ==================== refunds ====================

		`DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'chk_refund_status') THEN
				ALTER TABLE refunds ADD CONSTRAINT chk_refund_status
				CHECK (status IN ('pending','processing','completed','failed','cancelled'));
			END IF;
		END $$;`,

		`DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'chk_refund_amount_positive') THEN
				ALTER TABLE refunds ADD CONSTRAINT chk_refund_amount_positive
				CHECK (amount > 0);
			END IF;
		END $$;`,

		// ==================== indexes ====================

		`CREATE INDEX IF NOT EXISTS idx_payments_user_status
			ON payments (user_id, status);`,

		`CREATE INDEX IF NOT EXISTS idx_escrow_quest_milestone_status
			ON escrow_transactions (quest_milestone_id, status);`,

		`CREATE INDEX IF NOT EXISTS idx_payouts_user_status
			ON payouts (user_id, status);`,

		`CREATE INDEX IF NOT EXISTS idx_refunds_payment_status
			ON refunds (payment_id, status);`,

		`CREATE INDEX IF NOT EXISTS idx_ledger_payment_created
			ON payment_transactions (payment_id, created_at DESC);`,

		`CREATE INDEX IF NOT EXISTS idx_milestone_payments_quest
			ON milestone_payments (quest_id, status);`,

		`CREATE INDEX IF NOT EXISTS idx_payment_transactions_quest_milestone
			ON payment_transactions (quest_milestone_id, created_at DESC);`,

		// ==================== wallets (Phase 5) ====================

		`DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'chk_wallet_balances_nonneg') THEN
				ALTER TABLE wallets ADD CONSTRAINT chk_wallet_balances_nonneg
				CHECK (
					available_balance_minor >= 0 AND
					pending_balance_minor >= 0 AND
					total_earned_minor >= 0 AND
					total_withdrawn_minor >= 0
				);
			END IF;
		END $$;`,

		`DO $$ BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'chk_wallet_tx_type') THEN
				ALTER TABLE wallet_transactions ADD CONSTRAINT chk_wallet_tx_type
				CHECK (type IN ('credit','debit','hold','hold_release','withdrawal_failed'));
			END IF;
		END $$;`,

		`CREATE INDEX IF NOT EXISTS idx_wallet_tx_user_created
			ON wallet_transactions (user_id, created_at DESC);`,

		`CREATE INDEX IF NOT EXISTS idx_wallet_tx_reference
			ON wallet_transactions (reference);`,
	}

	for _, stmt := range statements {
		if err := db.Exec(stmt).Error; err != nil {
			return err
		}
	}
	return nil
}

// ============================================================
// Payout status constraint (PAY-001)
// ============================================================

// migratePayoutStatusConstraint installs chk_payout_status with every payout
// status the Go enum knows, including reconciliation_required.
//
// The previous version added the constraint only when it did not exist, which can
// never widen an existing one — a database that already had the six-value form
// would keep rejecting reconciliation_required. So the old constraint is dropped
// and re-added. Both statements run in ONE transaction: there is no window in
// which the column is unconstrained.
func migratePayoutStatusConstraint(db *gorm.DB) error {
	if db.Dialector.Name() != "postgres" {
		// SQLite (test harness) has no named CHECK constraints on payouts, so there
		// is nothing to widen — AutoMigrate already accepts any varchar status.
		return nil
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(payoutStatusConstraintDropSQL()).Error; err != nil {
			return err
		}
		return tx.Exec(payoutStatusConstraintSQL()).Error
	})
}

// payoutStatusConstraintDropSQL — idempotent drop of the previous constraint.
func payoutStatusConstraintDropSQL() string {
	return "ALTER TABLE payouts DROP CONSTRAINT IF EXISTS chk_payout_status"
}

// payoutStatusConstraintSQL returns the ADD CONSTRAINT statement for the payout
// status enum, built from the model constants so the SQL cannot drift from the Go
// enum. Kept as a function so the exact value list is testable without Postgres.
func payoutStatusConstraintSQL() string {
	statuses := []models.PayoutStatus{
		models.PayoutStatusPending,
		models.PayoutStatusProcessing,
		models.PayoutStatusPaid,
		models.PayoutStatusFailed,
		models.PayoutStatusCancelled,
		models.PayoutStatusReversed,
		models.PayoutStatusReconciliationRequired,
	}

	quoted := make([]string, 0, len(statuses))
	for _, status := range statuses {
		quoted = append(quoted, "'"+string(status)+"'")
	}
	return "ALTER TABLE payouts ADD CONSTRAINT chk_payout_status CHECK (status IN (" +
		strings.Join(quoted, ",") + "))"
}
