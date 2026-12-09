package service

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"techguild-backend/apperrors"
	"techguild-backend/config"
	"techguild-backend/database/postgres"
	"techguild-backend/integrations/paymentprovider"
	"techguild-backend/models"
	paymentsdto "techguild-backend/modules/payments/dto"
)

// PAY-002 regression: refunds must be recorded as `processing` (not `completed`)
// until the provider status is final, and a late payment.failed must not undo a
// refunded milestone.

func setupRefundStateTestDB(t *testing.T) {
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
		&models.Quest{},
		&models.QuestSkill{},
		&models.QuestMilestone{},
		&models.Task{},
		&models.Payment{},
		&models.MilestonePayment{},
		&models.EscrowTransaction{},
		&models.PlatformFee{},
		&models.Refund{},
		&models.PaymentTransaction{},
	); err != nil {
		t.Fatalf("auto-migrate test schema: %v", err)
	}

	previous := postgres.DB
	postgres.DB = db
	t.Cleanup(func() { postgres.DB = previous })
}

// refundStatusProvider is the mock provider with a controllable refund status.
type refundStatusProvider struct {
	paymentprovider.PaymentProvider
	status string
}

func (p refundStatusProvider) Name() string { return "mock" }

func (p refundStatusProvider) RefundPayment(req paymentprovider.RefundRequest) (*paymentprovider.RefundResult, error) {
	return &paymentprovider.RefundResult{
		ProviderRefundID: "mock_rf_" + p.status,
		Status:           p.status,
		Amount:           req.Amount,
		Currency:         req.Currency,
	}, nil
}

func seedRefundableMilestone(t *testing.T, clientID uuid.UUID) (*models.Quest, *models.QuestMilestone, *models.Payment, *models.MilestonePayment) {
	t.Helper()

	quest, ms := seedFundingQuestWithMilestone(t, clientID)
	if err := postgres.DB.Model(&models.QuestMilestone{}).
		Where("id = ?", ms.ID).
		Update("status", models.MilestoneStatusWorkInProgress).Error; err != nil {
		t.Fatalf("set milestone work_in_progress: %v", err)
	}
	ms.Status = models.MilestoneStatusWorkInProgress

	payment, mp := seedFundedPayment(t, quest, ms, "fund-"+uuid.NewString())
	providerPaymentID := "pay_" + uuid.NewString()
	orderID := "order_" + uuid.NewString()
	payment.Provider = "razorpay"
	payment.ProviderPaymentID = &providerPaymentID
	payment.ProviderOrderID = &orderID
	if err := postgres.DB.Save(payment).Error; err != nil {
		t.Fatalf("set payment provider refs: %v", err)
	}
	if err := postgres.DB.Model(&models.EscrowTransaction{}).
		Where("quest_milestone_id = ?", ms.ID).
		Update("provider_escrow_id", "esc_"+uuid.NewString()).Error; err != nil {
		t.Fatalf("set escrow provider ref: %v", err)
	}
	if err := postgres.DB.Create(&models.PlatformFee{
		ID:                 uuid.New(),
		PaymentID:          payment.ID,
		MilestonePaymentID: mp.ID,
		QuestID:            quest.ID,
		Side:               models.PlatformFeeSideFreelancer,
		FeeType:            models.FeeTypePercentage,
		Amount:             10000,
		Currency:           "INR",
		Status:             models.PlatformFeePending,
	}).Error; err != nil {
		t.Fatalf("seed platform fee: %v", err)
	}
	return quest, ms, payment, mp
}

func reloadMilestone(t *testing.T, id uuid.UUID) models.QuestMilestone {
	t.Helper()
	var m models.QuestMilestone
	if err := postgres.DB.Where("id = ?", id).First(&m).Error; err != nil {
		t.Fatalf("reload milestone: %v", err)
	}
	return m
}

func reloadEscrow(t *testing.T, milestoneID uuid.UUID) models.EscrowTransaction {
	t.Helper()
	var e models.EscrowTransaction
	if err := postgres.DB.Where("quest_milestone_id = ? AND status <> ?", milestoneID, models.EscrowStatusFailed).
		First(&e).Error; err != nil {
		t.Fatalf("reload escrow: %v", err)
	}
	return e
}

func TestRequestRefund_ProcessingStatusKeepsRefundNonFinal(t *testing.T) {
	setupRefundStateTestDB(t)

	user := uuid.New()
	quest, ms, _, _ := seedRefundableMilestone(t, user)

	svc := NewRefundService(&config.Config{}, refundStatusProvider{status: "processing"})
	resp, err := svc.RequestRefund(user.String(), quest.ID.String(), ms.ID.String(),
		paymentsdto.RequestRefundBody{Reason: "work not as described", IdempotencyKey: "refund-proc-1"})
	if err != nil {
		t.Fatalf("request refund: %v", err)
	}
	if resp.Status != string(models.RefundStatusProcessing) {
		t.Fatalf("response status = %q, want processing", resp.Status)
	}

	var refund models.Refund
	if err := postgres.DB.Where("idempotency_key = ?", "refund-proc-1").First(&refund).Error; err != nil {
		t.Fatalf("load refund: %v", err)
	}
	if refund.Status != models.RefundStatusProcessing {
		t.Fatalf("refund row status = %s, want processing (provider not final)", refund.Status)
	}
	if refund.CompletedAt != nil {
		t.Fatalf("processing refund must not have completed_at set")
	}
	if refund.PriorMilestoneStatus != string(models.MilestoneStatusWorkInProgress) {
		t.Fatalf("prior milestone status = %q, want work_in_progress", refund.PriorMilestoneStatus)
	}
	if refund.PriorEscrowStatus != string(models.EscrowStatusHeld) {
		t.Fatalf("prior escrow status = %q, want held", refund.PriorEscrowStatus)
	}
	if m := reloadMilestone(t, ms.ID); m.Status != models.MilestoneStatusRefundPending {
		t.Fatalf("milestone status = %s, want refund_pending", m.Status)
	}
	if e := reloadEscrow(t, ms.ID); e.Status != models.EscrowStatusRefundPending {
		t.Fatalf("escrow status = %s, want refund_pending", e.Status)
	}
}

func TestRequestRefund_CompletedStatusFinalizes(t *testing.T) {
	setupRefundStateTestDB(t)

	user := uuid.New()
	quest, ms, _, mp := seedRefundableMilestone(t, user)

	svc := NewRefundService(&config.Config{}, paymentprovider.NewMockPaymentProvider())
	resp, err := svc.RequestRefund(user.String(), quest.ID.String(), ms.ID.String(),
		paymentsdto.RequestRefundBody{Reason: "client cancelled", IdempotencyKey: "refund-done-1"})
	if err != nil {
		t.Fatalf("request refund: %v", err)
	}
	if resp.Status != string(models.RefundStatusCompleted) {
		t.Fatalf("response status = %q, want completed", resp.Status)
	}
	if m := reloadMilestone(t, ms.ID); m.Status != models.MilestoneStatusRefunded {
		t.Fatalf("milestone status = %s, want refunded", m.Status)
	}
	if e := reloadEscrow(t, ms.ID); e.Status != models.EscrowStatusRefunded {
		t.Fatalf("escrow status = %s, want refunded", e.Status)
	}
	var reloadedMP models.MilestonePayment
	if err := postgres.DB.Where("id = ?", mp.ID).First(&reloadedMP).Error; err != nil {
		t.Fatalf("reload milestone payment: %v", err)
	}
	if reloadedMP.Status != models.MilestonePaymentRefunded {
		t.Fatalf("milestone payment status = %s, want refunded", reloadedMP.Status)
	}
}

func TestRefundProcessedWebhookFinalizesProcessingRefund(t *testing.T) {
	setupRefundStateTestDB(t)

	user := uuid.New()
	quest, ms, payment, mp := seedRefundableMilestone(t, user)

	// Emulate a refund that RequestRefund parked as processing.
	if err := postgres.DB.Model(&models.QuestMilestone{}).
		Where("id = ?", ms.ID).
		Update("status", models.MilestoneStatusRefundPending).Error; err != nil {
		t.Fatalf("park milestone: %v", err)
	}
	if err := postgres.DB.Model(&models.EscrowTransaction{}).
		Where("quest_milestone_id = ?", ms.ID).
		Update("status", models.EscrowStatusRefundPending).Error; err != nil {
		t.Fatalf("park escrow: %v", err)
	}
	providerRefundID := "rfnd_proc_1"
	refund := &models.Refund{
		ID:                 uuid.New(),
		PaymentID:          payment.ID,
		MilestonePaymentID: &mp.ID,
		QuestID:            quest.ID,
		Provider:           "razorpay",
		ProviderRefundID:   &providerRefundID,
		Amount:             mp.MilestoneAmountMinor,
		Currency:           "INR",
		Status:             models.RefundStatusProcessing,
		Reason:             "awaiting provider",
		IdempotencyKey:     "refund-proc-webhook-1",
	}
	if err := postgres.DB.Create(refund).Error; err != nil {
		t.Fatalf("seed processing refund: %v", err)
	}

	svc := NewWebhookService(nil, nil, nil)
	event := &paymentprovider.WebhookEvent{
		Provider:  "razorpay",
		EventType: "refund.processed",
		Raw: map[string]any{
			"payload": map[string]any{
				"refund": map[string]any{
					"entity": map[string]any{"id": providerRefundID},
				},
			},
		},
	}
	if err := svc.handleRefundProcessed(event); err != nil {
		t.Fatalf("refund.processed webhook: %v", err)
	}

	var reloaded models.Refund
	if err := postgres.DB.Where("id = ?", refund.ID).First(&reloaded).Error; err != nil {
		t.Fatalf("reload refund: %v", err)
	}
	if reloaded.Status != models.RefundStatusCompleted {
		t.Fatalf("refund status = %s, want completed", reloaded.Status)
	}
	if m := reloadMilestone(t, ms.ID); m.Status != models.MilestoneStatusRefunded {
		t.Fatalf("milestone status = %s, want refunded", m.Status)
	}
	if e := reloadEscrow(t, ms.ID); e.Status != models.EscrowStatusRefunded {
		t.Fatalf("escrow status = %s, want refunded", e.Status)
	}
}

func TestMarkPaymentFailed_DoesNotRevertRefundedMilestone(t *testing.T) {
	setupRefundStateTestDB(t)

	user := uuid.New()
	quest, ms, payment, _ := seedRefundableMilestone(t, user)

	// A stale/out-of-order failure attempt on a milestone that has since been
	// refunded must not knock it back to `agreed`.
	orderID := "order_late_fail_1"
	if err := postgres.DB.Model(&models.Payment{}).
		Where("id = ?", payment.ID).
		Updates(map[string]interface{}{
			"status":            models.PaymentStatusPending,
			"provider":          "razorpay",
			"provider_order_id": orderID,
		}).Error; err != nil {
		t.Fatalf("park payment pending: %v", err)
	}
	if err := postgres.DB.Model(&models.QuestMilestone{}).
		Where("id = ?", ms.ID).
		Update("status", models.MilestoneStatusRefunded).Error; err != nil {
		t.Fatalf("set milestone refunded: %v", err)
	}
	_ = quest

	svc := NewMilestoneFundingService(&config.Config{}, paymentprovider.NewMockPaymentProvider())
	if err := svc.MarkPaymentFailed(orderID, "late failure"); err != nil {
		t.Fatalf("mark payment failed: %v", err)
	}

	if m := reloadMilestone(t, ms.ID); m.Status != models.MilestoneStatusRefunded {
		t.Fatalf("late payment.failed reverted a refunded milestone to %s", m.Status)
	}
}

func TestRefundFailedWebhookRestoresReservation(t *testing.T) {
	setupRefundStateTestDB(t)

	user := uuid.New()
	quest, ms, payment, mp := seedRefundableMilestone(t, user)

	// Emulate an async refund parked as processing: reservation in place and the
	// prior states saved on the refund row.
	if err := postgres.DB.Model(&models.QuestMilestone{}).
		Where("id = ?", ms.ID).
		Update("status", models.MilestoneStatusRefundPending).Error; err != nil {
		t.Fatalf("park milestone: %v", err)
	}
	if err := postgres.DB.Model(&models.EscrowTransaction{}).
		Where("quest_milestone_id = ?", ms.ID).
		Update("status", models.EscrowStatusRefundPending).Error; err != nil {
		t.Fatalf("park escrow: %v", err)
	}
	providerRefundID := "rfnd_fail_1"
	refund := &models.Refund{
		ID:                   uuid.New(),
		PaymentID:            payment.ID,
		MilestonePaymentID:   &mp.ID,
		QuestID:              quest.ID,
		Provider:             "razorpay",
		ProviderRefundID:     &providerRefundID,
		Amount:               mp.MilestoneAmountMinor,
		Currency:             "INR",
		Status:               models.RefundStatusProcessing,
		Reason:               "awaiting provider",
		PriorMilestoneStatus: string(models.MilestoneStatusWorkInProgress),
		PriorEscrowStatus:    string(models.EscrowStatusHeld),
		IdempotencyKey:       "refund-fail-webhook-1",
	}
	if err := postgres.DB.Create(refund).Error; err != nil {
		t.Fatalf("seed processing refund: %v", err)
	}

	svc := NewWebhookService(nil, nil, nil)
	event := &paymentprovider.WebhookEvent{
		Provider:  "razorpay",
		EventType: "refund.failed",
		Raw: map[string]any{
			"payload": map[string]any{
				"refund": map[string]any{
					"entity": map[string]any{
						"id":             providerRefundID,
						"failure_reason": "beneficiary bank declined",
					},
				},
			},
		},
	}
	if err := svc.handleRefundFailed(event); err != nil {
		t.Fatalf("refund.failed webhook: %v", err)
	}

	var reloaded models.Refund
	if err := postgres.DB.Where("id = ?", refund.ID).First(&reloaded).Error; err != nil {
		t.Fatalf("reload refund: %v", err)
	}
	if reloaded.Status != models.RefundStatusFailed {
		t.Fatalf("refund status = %s, want failed", reloaded.Status)
	}
	if m := reloadMilestone(t, ms.ID); m.Status != models.MilestoneStatusWorkInProgress {
		t.Fatalf("milestone status = %s, want restored work_in_progress", m.Status)
	}
	if e := reloadEscrow(t, ms.ID); e.Status != models.EscrowStatusHeld {
		t.Fatalf("escrow status = %s, want restored held", e.Status)
	}
}

// ---- helpers for the Pay-002 safety-guard guards ----

func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return &buf
}

func refundFailedEvent(providerRefundID string) *paymentprovider.WebhookEvent {
	return &paymentprovider.WebhookEvent{
		Provider:  "razorpay",
		EventType: "refund.failed",
		Raw: map[string]any{
			"payload": map[string]any{
				"refund": map[string]any{
					"entity": map[string]any{
						"id":             providerRefundID,
						"failure_reason": "beneficiary bank declined",
					},
				},
			},
		},
	}
}

// seedProcessingRefundForFailure seeds a refund in `processing` with the given
// prior states while the milestone + escrow sit in `refund_pending`.
func seedProcessingRefundForFailure(t *testing.T, providerRefundID, priorMilestone, priorEscrow string) (*models.Refund, *models.QuestMilestone) {
	t.Helper()

	user := uuid.New()
	quest, ms, payment, mp := seedRefundableMilestone(t, user)
	if err := postgres.DB.Model(&models.QuestMilestone{}).
		Where("id = ?", ms.ID).
		Update("status", models.MilestoneStatusRefundPending).Error; err != nil {
		t.Fatalf("park milestone: %v", err)
	}
	if err := postgres.DB.Model(&models.EscrowTransaction{}).
		Where("quest_milestone_id = ?", ms.ID).
		Update("status", models.EscrowStatusRefundPending).Error; err != nil {
		t.Fatalf("park escrow: %v", err)
	}

	refund := &models.Refund{
		ID:                   uuid.New(),
		PaymentID:            payment.ID,
		MilestonePaymentID:   &mp.ID,
		QuestID:              quest.ID,
		Provider:             "razorpay",
		ProviderRefundID:     &providerRefundID,
		Amount:               mp.MilestoneAmountMinor,
		Currency:             "INR",
		Status:               models.RefundStatusProcessing,
		Reason:               "awaiting provider",
		PriorMilestoneStatus: priorMilestone,
		PriorEscrowStatus:    priorEscrow,
		IdempotencyKey:       "refund-fail-" + uuid.NewString(),
	}
	if err := postgres.DB.Create(refund).Error; err != nil {
		t.Fatalf("seed processing refund: %v", err)
	}
	return refund, ms
}

func TestRequestRefund_RejectsTerminalMilestone(t *testing.T) {
	cases := []struct {
		name   string
		status models.MilestoneStatus
	}{
		{"released", models.MilestoneStatusReleased},
		{"cancelled", models.MilestoneStatusCancelled},
		{"refunded", models.MilestoneStatusRefunded},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setupRefundStateTestDB(t)

			user := uuid.New()
			quest, ms, _, _ := seedRefundableMilestone(t, user)
			if err := postgres.DB.Model(&models.QuestMilestone{}).
				Where("id = ?", ms.ID).
				Update("status", tc.status).Error; err != nil {
				t.Fatalf("set milestone %s: %v", tc.status, err)
			}

			key := "refund-terminal-" + tc.name
			svc := NewRefundService(&config.Config{}, paymentprovider.NewMockPaymentProvider())
			resp, err := svc.RequestRefund(user.String(), quest.ID.String(), ms.ID.String(),
				paymentsdto.RequestRefundBody{Reason: "terminal state test", IdempotencyKey: key})

			if !errors.Is(err, apperrors.ErrRefInvalidState) {
				t.Fatalf("status %s: err = %v, resp = %+v; want ErrRefInvalidState", tc.status, err, resp)
			}

			var n int64
			if err := postgres.DB.Model(&models.Refund{}).
				Where("idempotency_key = ?", key).
				Count(&n).Error; err != nil {
				t.Fatalf("count refund rows: %v", err)
			}
			if n != 0 {
				t.Fatalf("status %s: created %d refund row(s), want 0", tc.status, n)
			}

			if m := reloadMilestone(t, ms.ID); m.Status != tc.status {
				t.Fatalf("status %s: milestone changed to %s", tc.status, m.Status)
			}
		})
	}
}

func TestHandleRefundFailed_ConcurrentWebhooks_Idempotent(t *testing.T) {
	setupRefundStateTestDB(t)

	refund, ms := seedProcessingRefundForFailure(t, "rfnd_concurrent_1", "work_in_progress", "held")

	svc := NewWebhookService(nil, nil, nil)
	event := refundFailedEvent("rfnd_concurrent_1")

	const racers = 2
	var wg sync.WaitGroup
	start := make(chan struct{})
	errs := make([]error, racers)
	for i := 0; i < racers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			errs[i] = svc.handleRefundFailed(event)
		}(i)
	}
	close(start)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("racer %d returned error: %v", i, err)
		}
	}

	var reloaded models.Refund
	if err := postgres.DB.Where("id = ?", refund.ID).First(&reloaded).Error; err != nil {
		t.Fatalf("reload refund: %v", err)
	}
	if reloaded.Status != models.RefundStatusFailed {
		t.Fatalf("refund status = %s, want failed", reloaded.Status)
	}
	if m := reloadMilestone(t, ms.ID); m.Status != models.MilestoneStatusWorkInProgress {
		t.Fatalf("milestone status = %s, want restored (once) to work_in_progress", m.Status)
	}
	if e := reloadEscrow(t, ms.ID); e.Status != models.EscrowStatusHeld {
		t.Fatalf("escrow status = %s, want restored (once) to held", e.Status)
	}
}

func TestHandleRefundFailed_TerminalPriorState_SkipsRestore(t *testing.T) {
	priorStatuses := []models.MilestoneStatus{
		models.MilestoneStatusReleased,
		models.MilestoneStatusCancelled,
		models.MilestoneStatusRefunded,
	}

	for _, prior := range priorStatuses {
		t.Run(string(prior), func(t *testing.T) {
			setupRefundStateTestDB(t)
			buf := captureLogs(t)

			refund, ms := seedProcessingRefundForFailure(t, "rfnd_terminal_"+string(prior), string(prior), "held")

			svc := NewWebhookService(nil, nil, nil)
			if err := svc.handleRefundFailed(refundFailedEvent("rfnd_terminal_" + string(prior))); err != nil {
				t.Fatalf("refund.failed webhook: %v", err)
			}

			var reloaded models.Refund
			if err := postgres.DB.Where("id = ?", refund.ID).First(&reloaded).Error; err != nil {
				t.Fatalf("reload refund: %v", err)
			}
			if reloaded.Status != models.RefundStatusFailed {
				t.Fatalf("refund status = %s, want failed", reloaded.Status)
			}
			if m := reloadMilestone(t, ms.ID); m.Status != models.MilestoneStatusRefundPending {
				t.Fatalf("terminal prior %s: milestone = %s, want left refund_pending", prior, m.Status)
			}
			if e := reloadEscrow(t, ms.ID); e.Status != models.EscrowStatusRefundPending {
				t.Fatalf("terminal prior %s: escrow = %s, want left refund_pending", prior, e.Status)
			}
			if !strings.Contains(buf.String(), "CRITICAL") {
				t.Fatalf("terminal prior %s: expected CRITICAL log, got %q", prior, buf.String())
			}
		})
	}
}

func TestHandleRefundFailed_EmptyPriorState_SkipsRestore(t *testing.T) {
	setupRefundStateTestDB(t)
	buf := captureLogs(t)

	refund, ms := seedProcessingRefundForFailure(t, "rfnd_empty_1", "", "")

	svc := NewWebhookService(nil, nil, nil)
	if err := svc.handleRefundFailed(refundFailedEvent("rfnd_empty_1")); err != nil {
		t.Fatalf("refund.failed webhook: %v", err)
	}

	var reloaded models.Refund
	if err := postgres.DB.Where("id = ?", refund.ID).First(&reloaded).Error; err != nil {
		t.Fatalf("reload refund: %v", err)
	}
	if reloaded.Status != models.RefundStatusFailed {
		t.Fatalf("refund status = %s, want failed", reloaded.Status)
	}
	if m := reloadMilestone(t, ms.ID); m.Status != models.MilestoneStatusRefundPending {
		t.Fatalf("empty prior: milestone = %s, want left refund_pending", m.Status)
	}
	if e := reloadEscrow(t, ms.ID); e.Status != models.EscrowStatusRefundPending {
		t.Fatalf("empty prior: escrow = %s, want left refund_pending", e.Status)
	}
	if !strings.Contains(buf.String(), "CRITICAL") {
		t.Fatalf("empty prior: expected CRITICAL log, got %q", buf.String())
	}
}
