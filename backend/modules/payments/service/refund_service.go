package service

import (
	"errors"
	"fmt"
	"log"
	"strings"
	"techguild-backend/apperrors"
	"techguild-backend/integrations/paymentprovider"
	paymentsdto "techguild-backend/modules/payments/dto"
	paymentsrepo "techguild-backend/modules/payments/repository"
	questboardrepo "techguild-backend/modules/questboard/repository"
	taskmanagementrepo "techguild-backend/modules/taskmanagement/repository"
	"time"

	"techguild-backend/config"
	"techguild-backend/database/postgres"
	"techguild-backend/models"
	"techguild-backend/utils"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ()

// ============================================================
// Service
// ============================================================

type RefundService struct {
	cfg       *config.Config
	provider  paymentprovider.PaymentProvider
	ledgerSvc *PaymentLedgerService

	questRepo       questboardrepo.QuestRepository
	milestoneRepo   questboardrepo.QuestMilestoneRepository
	mpRepo          paymentsrepo.MilestonePaymentRepository
	escrowRepo      paymentsrepo.EscrowTransactionRepository
	platformFeeRepo paymentsrepo.PlatformFeeRepository
	refundRepo      paymentsrepo.RefundRepository
	paymentRepo     paymentsrepo.PaymentRepository
	activityRepo    taskmanagementrepo.TaskManagementRepository
}

func NewRefundService(cfg *config.Config, provider paymentprovider.PaymentProvider) *RefundService {
	return &RefundService{
		cfg:             cfg,
		provider:        provider,
		ledgerSvc:       NewPaymentLedgerService(),
		questRepo:       questboardrepo.NewQuestRepository(),
		milestoneRepo:   questboardrepo.NewQuestMilestoneRepository(),
		mpRepo:          paymentsrepo.NewMilestonePaymentRepository(),
		escrowRepo:      paymentsrepo.NewEscrowTransactionRepository(),
		platformFeeRepo: paymentsrepo.NewPlatformFeeRepository(),
		refundRepo:      paymentsrepo.NewRefundRepository(),
		paymentRepo:     paymentsrepo.NewPaymentRepository(),
		activityRepo:    taskmanagementrepo.NewTaskManagementRepository(),
	}
}

// ============================================================
// RequestRefund (client only)
//
// Allowed states: work_in_progress, submitted_for_release, funded
// Refund amount: milestone amount only (client fee stays with platform)
// ============================================================

func (s *RefundService) RequestRefund(
	userIDStr, questIDStr, milestoneIDStr string,
	req paymentsdto.RequestRefundBody,
) (*paymentsdto.RefundResponse, error) {

	userUUID, err := uuid.Parse(userIDStr)
	if err != nil {
		return nil, errors.New("invalid user id")
	}
	questUUID, err := uuid.Parse(questIDStr)
	if err != nil {
		return nil, apperrors.ErrRefQuestNotFound
	}
	milestoneUUID, err := uuid.Parse(milestoneIDStr)
	if err != nil {
		return nil, apperrors.ErrRefMilestoneNotFound
	}
	if req.IdempotencyKey == "" {
		return nil, errors.New("idempotency_key is required")
	}
	if len(req.Reason) < 5 {
		return nil, apperrors.ErrRefReasonRequired
	}

	// ---- 1. Load + auth ----
	quest, err := s.questRepo.FindByID(questUUID)
	if err != nil {
		return nil, apperrors.ErrRefQuestNotFound
	}
	if quest.ClientID != userUUID {
		return nil, apperrors.ErrRefUnauthorized
	}

	milestone, err := s.milestoneRepo.FindByID(milestoneUUID)
	if err != nil {
		return nil, apperrors.ErrRefMilestoneNotFound
	}
	if milestone.QuestID != questUUID {
		return nil, apperrors.ErrRefMilestoneNotFound
	}

	// ---- 2. Idempotency check (SEC-003: quest-scoped — Refund has no
	// user_id column, but quest.ClientID == caller was verified above, so
	// another client's key is indistinguishable from "not found") ----
	existingRefund, err := s.refundRepo.GetByIdempotencyKey(req.IdempotencyKey, questUUID)
	if err == nil && existingRefund != nil {
		return s.buildRefundResponseFromExisting(existingRefund, milestone, questUUID)
	}
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	// ---- 3. Already refunded? ----
	if milestone.Status == models.MilestoneStatusRefunded {
		// Answer idempotently when a matching refund row exists; otherwise the
		// milestone is terminal and cannot be refunded again.
		resp, respErr := s.buildRefundResponseFromMilestone(milestone, questUUID)
		if errors.Is(respErr, apperrors.ErrRefNotFound) {
			return nil, apperrors.ErrRefInvalidState
		}
		return resp, respErr
	}

	// The remaining state preconditions (refund_pending, allowed statuses, escrow
	// held, payment funded) are all re-checked under FOR UPDATE inside the
	// reserve transaction below — checking them here too would only be drift.

	// ---- 4. Load payment + escrow ----
	mp, err := s.mpRepo.GetByQuestMilestoneID(milestoneUUID)
	if err != nil {
		return nil, apperrors.ErrRefPaymentNotFound
	}
	escrow, err := s.escrowRepo.GetByQuestMilestoneID(milestoneUUID)
	if err != nil {
		return nil, apperrors.ErrRefEscrowNotFound
	}
	if escrow.ProviderEscrowID == nil || *escrow.ProviderEscrowID == "" {
		return nil, errors.New("escrow has no provider reference")
	}

	payment, err := s.paymentRepo.GetByID(mp.PaymentID)
	if err != nil {
		return nil, errors.New("payment record not found")
	}
	if payment.ProviderPaymentID == nil || *payment.ProviderPaymentID == "" {
		return nil, errors.New("payment has no provider reference")
	}

	// Refund amount = milestone amount only
	refundAmount := mp.MilestoneAmountMinor

	// ---- 6. Reserve: lock + move to refund_pending BEFORE calling the provider ----
	// Without this, two concurrent requests both reach RefundPayment and the
	// provider refunds twice. The row lock plus the refund_pending state makes
	// the second request fail fast, before any money moves.
	priorMilestoneStatus := milestone.Status

	err = postgres.DB.Transaction(func(tx *gorm.DB) error {
		lockedMilestone, err := questboardrepo.NewQuestMilestoneRepositoryTx(tx).FindByIDForUpdate(milestoneUUID)
		if err != nil {
			return apperrors.ErrRefMilestoneNotFound
		}
		if lockedMilestone.Status == models.MilestoneStatusRefundPending {
			return apperrors.ErrRefStateRace
		}
		// QUEST-102: `funded` (escrow held, milestone payment funded) is a valid
		// refund start state so a quest cancel can return a client's money
		// before work begins. The reservation/transition mechanics below are
		// unchanged, and terminal states (released/cancelled/refunded) still fail.
		if lockedMilestone.Status != models.MilestoneStatusWorkInProgress &&
			lockedMilestone.Status != models.MilestoneStatusSubmittedForRelease &&
			lockedMilestone.Status != models.MilestoneStatusFunded {
			return apperrors.ErrRefInvalidState
		}

		lockedEscrow, err := paymentsrepo.NewEscrowTransactionRepositoryTx(tx).GetByQuestMilestoneIDForUpdate(milestoneUUID)
		if err != nil {
			return apperrors.ErrRefEscrowNotFound
		}
		if lockedEscrow.Status != models.EscrowStatusHeld {
			return apperrors.ErrRefEscrowNotHeld
		}

		lockedMP, err := paymentsrepo.NewMilestonePaymentRepositoryTx(tx).GetByQuestMilestoneIDForUpdate(milestoneUUID)
		if err != nil {
			return apperrors.ErrRefPaymentNotFound
		}
		if lockedMP.Status != models.MilestonePaymentFunded {
			return apperrors.ErrRefInvalidState
		}

		if err := tx.Model(&models.EscrowTransaction{}).
			Where("id = ?", lockedEscrow.ID).
			Update("status", models.EscrowStatusRefundPending).Error; err != nil {
			return fmt.Errorf("reserve escrow: %w", err)
		}
		return tx.Model(&models.QuestMilestone{}).
			Where("id = ?", lockedMilestone.ID).
			Update("status", models.MilestoneStatusRefundPending).Error
	})
	if err != nil {
		return nil, err
	}

	// ---- 7. Provider: RefundPayment (OUTSIDE tx, after the reservation) ----
	providerRefund, err := s.provider.RefundPayment(paymentprovider.RefundRequest{
		ProviderPaymentID: *payment.ProviderPaymentID,
		Amount:            refundAmount,
		Currency:          mp.Currency,
		Reason:            req.Reason,
		IdempotencyKey:    req.IdempotencyKey,
	})
	if err != nil {
		log.Printf("RefundPayment failed for milestone=%s: %v", milestoneUUID, err)
		// Hand the reservation back so the client can retry.
		releaseRefundReservation(escrow.ID, milestoneUUID, priorMilestoneStatus)
		return nil, apperrors.ErrRefProviderFailed
	}

	// A provider that refuses the refund has returned no money: release the
	// reservation so the milestone is not left stuck in refund_pending.
	providerStatus := strings.ToLower(strings.TrimSpace(providerRefund.Status))
	switch providerStatus {
	case "failed", "cancelled", "canceled", "rejected":
		log.Printf("RefundPayment refused by provider for milestone=%s status=%s", milestoneUUID, providerStatus)
		releaseRefundReservation(escrow.ID, milestoneUUID, priorMilestoneStatus)
		return nil, apperrors.ErrRefProviderFailed
	}

	// ---- 8. Finalize ----
	var refundID uuid.UUID

	// The provider decides whether the refund is final now or only reserved: a
	// processing/pending result means no money has moved yet, so escrow and
	// milestone stay in refund_pending until refund.processed arrives.
	refundFinal := providerStatus == "completed" || providerStatus == "processed" ||
		providerStatus == "captured" || providerStatus == "paid"
	refundStatus := models.RefundStatusProcessing
	if refundFinal {
		refundStatus = models.RefundStatusCompleted
	} else {
		log.Printf("refund for milestone=%s is not final yet (provider status=%q)", milestoneUUID, providerRefund.Status)
	}

	err = postgres.DB.Transaction(func(tx *gorm.DB) error {
		now := time.Now()

		// Re-verify the reservation under lock before any terminal write.
		lockedEscrow, err := paymentsrepo.NewEscrowTransactionRepositoryTx(tx).GetByQuestMilestoneIDForUpdate(milestoneUUID)
		if err != nil {
			return apperrors.ErrRefEscrowNotFound
		}
		if lockedEscrow.Status != models.EscrowStatusRefundPending {
			return apperrors.ErrRefStateRace
		}

		// 7a. Create Refund row
		mpID := mp.ID
		providerRefundID := providerRefund.ProviderRefundID
		refund := &models.Refund{
			PaymentID:            mp.PaymentID,
			MilestonePaymentID:   &mpID,
			QuestID:              questUUID,
			Provider:             s.provider.Name(),
			ProviderRefundID:     &providerRefundID,
			Amount:               refundAmount,
			Currency:             mp.Currency,
			Status:               refundStatus,
			Reason:               req.Reason,
			PriorMilestoneStatus: string(priorMilestoneStatus),
			PriorEscrowStatus:    string(models.EscrowStatusHeld),
			IdempotencyKey:       req.IdempotencyKey,
		}
		if refundFinal {
			refund.CompletedAt = &now
		}
		if err := tx.Create(refund).Error; err != nil {
			return fmt.Errorf("create refund: %w", err)
		}
		refundID = refund.ID

		if !refundFinal {
			// Reservation stays: escrow + milestone remain refund_pending until
			// the provider confirms the refund via refund.processed.
			return nil
		}

		// Terminal transitions + ledger live in the shared helper so the
		// asynchronous refund.processed webhook finalizes identically.
		return applyRefundFinalizationTx(tx, refund)
	})

	if err != nil {
		// SEC-003: uniq_refund_idem is globally unique — a cross-user key
		// collision surfaces here as a duplicate-index error. Return a safe
		// conflict with no data about the other user.
		if utils.IsIdempotencyConflict(err) {
			return nil, apperrors.ErrIdempotencyKeyConflict
		}
		log.Printf("Refund TX failed for milestone=%s: %v", milestoneUUID, err)
		return nil, fmt.Errorf("failed to process refund: %w", err)
	}

	// ---- 8. Activity log ----
	_ = s.activityRepo.CreateActivity(&models.QuestActivity{
		QuestID:     questUUID,
		MilestoneID: &milestoneUUID,
		ActorID:     userUUID,
		ActionType:  models.ActivityMilestoneRefunded,
		Title:       fmt.Sprintf("Milestone '%s' Refunded", milestone.Title),
		Description: fmt.Sprintf("Client received refund of ₹%.2f. Reason: %s", utils.PaiseToRupees(refundAmount), req.Reason),
	})

	// ---- 9. Response ----
	respStatus := string(refundStatus)
	respEscrowStatus := string(models.EscrowStatusRefundPending)
	respMilestoneStatus := string(models.MilestoneStatusRefundPending)
	var completedAt *time.Time
	message := "Refund accepted. The provider is processing it; this milestone settles once the refund completes."
	if refundFinal {
		respStatus = string(models.RefundStatusCompleted)
		respEscrowStatus = string(models.EscrowStatusRefunded)
		respMilestoneStatus = string(models.MilestoneStatusRefunded)
		completedAt = timePtr(time.Now())
		message = "Refund processed. Milestone amount credited back to your original payment method."
	}
	return &paymentsdto.RefundResponse{
		RefundID:               refundID.String(),
		EscrowID:               escrow.ID.String(),
		MilestonePaymentID:     mp.ID.String(),
		QuestID:                questUUID.String(),
		MilestoneID:            milestoneUUID.String(),
		Status:                 respStatus,
		RefundAmount:           utils.PaiseToRupees(refundAmount),
		RefundAmountMinor:      refundAmount,
		ClientFeeRetained:      utils.PaiseToRupees(mp.ClientFeeMinor),
		ClientFeeRetainedMinor: mp.ClientFeeMinor,
		Currency:               mp.Currency,
		EscrowStatus:           respEscrowStatus,
		MilestoneStatus:        respMilestoneStatus,
		Reason:                 req.Reason,
		CompletedAt:            completedAt,
		Message:                message,
	}, nil
}

// releaseRefundReservation undoes the refund_pending reservation so a failed or
// refused refund stays retryable.
func releaseRefundReservation(escrowID, milestoneID uuid.UUID, priorStatus models.MilestoneStatus) {
	if err := postgres.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.EscrowTransaction{}).
			Where("id = ?", escrowID).
			Update("status", models.EscrowStatusHeld).Error; err != nil {
			return err
		}
		return tx.Model(&models.QuestMilestone{}).
			Where("id = ?", milestoneID).
			Update("status", priorStatus).Error
	}); err != nil {
		log.Printf("CRITICAL: refund reservation release FAILED milestone=%s: %v", milestoneID, err)
	}
}

// restoreRefundReservationTx undoes a refund_pending reservation using the prior
// states recorded on the refund, so a failed asynchronous refund leaves the
// milestone where it was and the client can retry (PAY-002 Option a). Only rows
// still in refund_pending are touched — a finalized reservation is left alone.
func restoreRefundReservationTx(tx *gorm.DB, refund *models.Refund) error {
	// Terminal prior states are irreversible; empty prior state means
	// pre-migration row. Both need admin action — do not silently restore.
	if refund.PriorMilestoneStatus == "" ||
		refund.PriorMilestoneStatus == string(models.MilestoneStatusReleased) ||
		refund.PriorMilestoneStatus == string(models.MilestoneStatusCancelled) ||
		refund.PriorMilestoneStatus == string(models.MilestoneStatusRefunded) {
		log.Printf("CRITICAL: refund %s failed with unrerecoverable prior state %q — admin action required",
			refund.ID, refund.PriorMilestoneStatus)
		return nil
	}
	if refund.MilestonePaymentID == nil {
		return nil
	}
	var mp models.MilestonePayment
	if err := tx.Where("id = ?", *refund.MilestonePaymentID).First(&mp).Error; err != nil {
		return fmt.Errorf("load milestone payment: %w", err)
	}
	if refund.PriorEscrowStatus != "" {
		if err := tx.Model(&models.EscrowTransaction{}).
			Where("quest_milestone_id = ? AND status = ?", mp.QuestMilestoneID, models.EscrowStatusRefundPending).
			Update("status", refund.PriorEscrowStatus).Error; err != nil {
			return fmt.Errorf("restore escrow: %w", err)
		}
	}
	if refund.PriorMilestoneStatus != "" {
		if err := tx.Model(&models.QuestMilestone{}).
			Where("id = ? AND status = ?", mp.QuestMilestoneID, models.MilestoneStatusRefundPending).
			Update("status", refund.PriorMilestoneStatus).Error; err != nil {
			return fmt.Errorf("restore milestone: %w", err)
		}
	}
	return nil
}

// applyRefundFinalizationTx performs the terminal refund transitions for a
// refund the provider has confirmed. Shared by the synchronous RequestRefund
// path and the asynchronous refund.processed webhook so both move escrow,
// milestone, milestone_payment, fees and the ledger identically. Idempotent:
// it only acts while the milestone is still refund_pending, and the ledger's
// unique idempotency keys stop duplicate entries.
func applyRefundFinalizationTx(tx *gorm.DB, refund *models.Refund) error {
	now := time.Now()
	if refund.MilestonePaymentID == nil {
		return errors.New("refund has no milestone payment reference")
	}

	var mp models.MilestonePayment
	if err := tx.Where("id = ?", *refund.MilestonePaymentID).First(&mp).Error; err != nil {
		return fmt.Errorf("load milestone payment: %w", err)
	}

	// Lock the milestone and require it to still be awaiting the refund.
	var milestone models.QuestMilestone
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ?", mp.QuestMilestoneID).
		First(&milestone).Error; err != nil {
		return fmt.Errorf("load milestone: %w", err)
	}
	if milestone.Status == models.MilestoneStatusRefunded {
		return nil // already finalized by an earlier delivery
	}
	if milestone.Status != models.MilestoneStatusRefundPending {
		return apperrors.ErrRefStateRace
	}

	var escrow models.EscrowTransaction
	if err := tx.
		Where("quest_milestone_id = ? AND status <> ?", mp.QuestMilestoneID, models.EscrowStatusFailed).
		First(&escrow).Error; err != nil {
		return fmt.Errorf("load escrow: %w", err)
	}
	var payment models.Payment
	if err := tx.Where("id = ?", mp.PaymentID).First(&payment).Error; err != nil {
		return fmt.Errorf("load payment: %w", err)
	}

	// Escrow: refund_pending → refunded
	if err := tx.Model(&models.EscrowTransaction{}).
		Where("id = ? AND status = ?", escrow.ID, models.EscrowStatusRefundPending).
		Updates(map[string]interface{}{
			"status":      models.EscrowStatusRefunded,
			"refunded_at": now,
		}).Error; err != nil {
		return fmt.Errorf("update escrow: %w", err)
	}

	// PlatformFee (freelancer side): pending → reversed
	if err := tx.Model(&models.PlatformFee{}).
		Where("milestone_payment_id = ? AND side = ?", mp.ID, models.PlatformFeeSideFreelancer).
		Update("status", models.PlatformFeeReversed).Error; err != nil {
		return fmt.Errorf("reverse freelancer fee: %w", err)
	}

	// MilestonePayment: funded → refunded (guarded — never a blind update)
	if res := tx.Model(&models.MilestonePayment{}).
		Where("id = ? AND status = ?", mp.ID, models.MilestonePaymentFunded).
		Update("status", models.MilestonePaymentRefunded); res.Error != nil {
		return fmt.Errorf("update milestone_payment: %w", res.Error)
	}

	// Payment: captured → partially_refunded (a full refund is not reachable
	// today because the client fee is retained — computed anyway).
	paymentStatus := models.PaymentStatusPartiallyRefunded
	if refund.Amount >= payment.Amount {
		paymentStatus = models.PaymentStatusRefunded
	}
	if err := tx.Model(&models.Payment{}).
		Where("id = ?", payment.ID).
		Update("status", paymentStatus).Error; err != nil {
		return fmt.Errorf("update payment status: %w", err)
	}

	// Milestone: refund_pending → refunded (guarded — a stale finalize must not
	// move a milestone that has already been released)
	res := tx.Model(&models.QuestMilestone{}).
		Where("id = ? AND status = ?", mp.QuestMilestoneID, models.MilestoneStatusRefundPending).
		Update("status", models.MilestoneStatusRefunded)
	if res.Error != nil {
		return fmt.Errorf("update milestone: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return apperrors.ErrRefStateRace
	}

	providerRef := ""
	if refund.ProviderRefundID != nil {
		providerRef = *refund.ProviderRefundID
	}
	msPtr := mp.QuestMilestoneID
	paymentPtr := mp.PaymentID
	questPtr := refund.QuestID
	entries := []LedgerEntry{
		{
			PaymentID:        &paymentPtr,
			QuestID:          &questPtr,
			QuestMilestoneID: &msPtr,
			TransactionType:  models.TxTypeEscrowRefund,
			Amount:           -refund.Amount,
			Currency:         refund.Currency,
			Provider:         refund.Provider,
			Reference:        providerRef,
			IdempotencyKey:   refund.IdempotencyKey + ":ledger:escrow_refund",
		},
		{
			PaymentID:        &paymentPtr,
			QuestID:          &questPtr,
			QuestMilestoneID: &msPtr,
			TransactionType:  models.TxTypeRefund,
			Amount:           -refund.Amount,
			Currency:         refund.Currency,
			Provider:         refund.Provider,
			Reference:        refund.ID.String(),
			IdempotencyKey:   refund.IdempotencyKey + ":ledger:refund",
		},
	}
	ledger := NewPaymentLedgerService()
	for _, e := range entries {
		if err := ledger.Append(tx, e); err != nil {
			return fmt.Errorf("append ledger: %w", err)
		}
	}
	return nil
}

// ============================================================
// GetRefund — read existing refund for milestone
// ============================================================

func (s *RefundService) GetRefund(
	userIDStr, questIDStr, milestoneIDStr string,
) (*paymentsdto.RefundResponse, error) {

	userUUID, err := uuid.Parse(userIDStr)
	if err != nil {
		return nil, errors.New("invalid user id")
	}
	questUUID, err := uuid.Parse(questIDStr)
	if err != nil {
		return nil, apperrors.ErrRefQuestNotFound
	}
	milestoneUUID, err := uuid.Parse(milestoneIDStr)
	if err != nil {
		return nil, apperrors.ErrRefMilestoneNotFound
	}

	quest, err := s.questRepo.FindByID(questUUID)
	if err != nil {
		return nil, apperrors.ErrRefQuestNotFound
	}
	isClient := quest.ClientID == userUUID
	isFreelancer := quest.AssignedFreelancerID != nil && *quest.AssignedFreelancerID == userUUID
	if !isClient && !isFreelancer {
		return nil, apperrors.ErrRefUnauthorized
	}

	milestone, err := s.milestoneRepo.FindByID(milestoneUUID)
	if err != nil {
		return nil, apperrors.ErrRefMilestoneNotFound
	}
	if milestone.QuestID != questUUID {
		return nil, apperrors.ErrRefMilestoneNotFound
	}

	return s.buildRefundResponseFromMilestone(milestone, questUUID)
}

// ============================================================
// Helpers
// ============================================================

func (s *RefundService) buildRefundResponseFromExisting(
	refund *models.Refund,
	milestone *models.QuestMilestone,
	questUUID uuid.UUID,
) (*paymentsdto.RefundResponse, error) {

	mp, err := s.mpRepo.GetByQuestMilestoneID(milestone.ID)
	if err != nil {
		return nil, err
	}
	escrow, err := s.escrowRepo.GetByQuestMilestoneID(milestone.ID)
	if err != nil {
		return nil, err
	}

	resp := &paymentsdto.RefundResponse{
		RefundID:               refund.ID.String(),
		EscrowID:               escrow.ID.String(),
		MilestonePaymentID:     mp.ID.String(),
		QuestID:                questUUID.String(),
		MilestoneID:            milestone.ID.String(),
		Status:                 string(refund.Status),
		RefundAmount:           utils.PaiseToRupees(refund.Amount),
		RefundAmountMinor:      refund.Amount,
		ClientFeeRetained:      utils.PaiseToRupees(mp.ClientFeeMinor),
		ClientFeeRetainedMinor: mp.ClientFeeMinor,
		Currency:               refund.Currency,
		EscrowStatus:           string(escrow.Status),
		MilestoneStatus:        string(milestone.Status),
		Reason:                 refund.Reason,
		CompletedAt:            refund.CompletedAt,
		Message:                "Refund already processed (idempotent)",
	}
	return resp, nil
}

func (s *RefundService) buildRefundResponseFromMilestone(
	milestone *models.QuestMilestone,
	questUUID uuid.UUID,
) (*paymentsdto.RefundResponse, error) {

	mp, err := s.mpRepo.GetByQuestMilestoneID(milestone.ID)
	if err != nil {
		return nil, apperrors.ErrRefPaymentNotFound
	}
	escrow, err := s.escrowRepo.GetByQuestMilestoneID(milestone.ID)
	if err != nil {
		return nil, apperrors.ErrRefEscrowNotFound
	}

	// Find refund row
	refunds, _ := s.refundRepo.ListByPayment(mp.PaymentID)
	var lastRefund *models.Refund
	for i := range refunds {
		if refunds[i].MilestonePaymentID != nil && *refunds[i].MilestonePaymentID == mp.ID {
			lastRefund = &refunds[i]
			break
		}
	}
	if lastRefund == nil {
		return nil, apperrors.ErrRefNotFound
	}

	return &paymentsdto.RefundResponse{
		RefundID:               lastRefund.ID.String(),
		EscrowID:               escrow.ID.String(),
		MilestonePaymentID:     mp.ID.String(),
		QuestID:                questUUID.String(),
		MilestoneID:            milestone.ID.String(),
		Status:                 string(lastRefund.Status),
		RefundAmount:           utils.PaiseToRupees(lastRefund.Amount),
		RefundAmountMinor:      lastRefund.Amount,
		ClientFeeRetained:      utils.PaiseToRupees(mp.ClientFeeMinor),
		ClientFeeRetainedMinor: mp.ClientFeeMinor,
		Currency:               lastRefund.Currency,
		EscrowStatus:           string(escrow.Status),
		MilestoneStatus:        string(milestone.Status),
		Reason:                 lastRefund.Reason,
		CompletedAt:            lastRefund.CompletedAt,
		Message:                "Refund found",
	}, nil
}

func timePtr(t time.Time) *time.Time {
	return &t
}
