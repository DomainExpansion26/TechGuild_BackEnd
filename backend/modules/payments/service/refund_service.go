package service

import (
	"errors"
	"fmt"
	"log"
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
// Allowed states: work_in_progress, submitted_for_release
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
		return s.buildRefundResponseFromMilestone(milestone, questUUID)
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
		if lockedMilestone.Status != models.MilestoneStatusWorkInProgress &&
			lockedMilestone.Status != models.MilestoneStatusSubmittedForRelease {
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
		if compErr := postgres.DB.Transaction(func(tx *gorm.DB) error {
			if err := tx.Model(&models.EscrowTransaction{}).
				Where("id = ?", escrow.ID).
				Update("status", models.EscrowStatusHeld).Error; err != nil {
				return err
			}
			return tx.Model(&models.QuestMilestone{}).
				Where("id = ?", milestoneUUID).
				Update("status", priorMilestoneStatus).Error
		}); compErr != nil {
			log.Printf("CRITICAL: refund reservation release FAILED milestone=%s: %v", milestoneUUID, compErr)
		}
		return nil, apperrors.ErrRefProviderFailed
	}

	// ---- 8. Finalize ----
	var refundID uuid.UUID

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
			PaymentID:          mp.PaymentID,
			MilestonePaymentID: &mpID,
			QuestID:            questUUID,
			Provider:           s.provider.Name(),
			ProviderRefundID:   &providerRefundID,
			Amount:             refundAmount,
			Currency:           mp.Currency,
			Status:             models.RefundStatusCompleted,
			Reason:             req.Reason,
			IdempotencyKey:     req.IdempotencyKey,
			CompletedAt:        &now,
		}
		if err := tx.Create(refund).Error; err != nil {
			return fmt.Errorf("create refund: %w", err)
		}
		refundID = refund.ID

		// 7b. Escrow: held → refunded
		if err := tx.Model(&models.EscrowTransaction{}).
			Where("id = ?", escrow.ID).
			Updates(map[string]interface{}{
				"status":      models.EscrowStatusRefunded,
				"refunded_at": now,
			}).Error; err != nil {
			return fmt.Errorf("update escrow: %w", err)
		}

		// 7c. PlatformFee (freelancer side): pending → reversed (cancelled)
		if err := tx.Model(&models.PlatformFee{}).
			Where("milestone_payment_id = ? AND side = ?", mp.ID, models.PlatformFeeSideFreelancer).
			Updates(map[string]interface{}{
				"status": models.PlatformFeeReversed,
			}).Error; err != nil {
			return fmt.Errorf("reverse freelancer fee: %w", err)
		}

		// 7d. MilestonePayment: funded → refunded (guarded — never a blind update)
		mpRes := tx.Model(&models.MilestonePayment{}).
			Where("id = ? AND status = ?", mp.ID, models.MilestonePaymentFunded).
			Update("status", models.MilestonePaymentRefunded)
		if mpRes.Error != nil {
			return fmt.Errorf("update milestone_payment: %w", mpRes.Error)
		}
		if mpRes.RowsAffected == 0 {
			return apperrors.ErrRefStateRace
		}

		// 7d-bis. Payment: captured → partially_refunded (the client fee is
		// retained, so a full refund is not reachable today — computed anyway).
		// ponytail: per-milestone guard makes one refund per payment enough;
		// use SumCompletedByPayment if a payment ever funds several refunds.
		paymentStatus := models.PaymentStatusPartiallyRefunded
		if refundAmount >= payment.Amount {
			paymentStatus = models.PaymentStatusRefunded
		}
		if err := tx.Model(&models.Payment{}).
			Where("id = ?", payment.ID).
			Update("status", paymentStatus).Error; err != nil {
			return fmt.Errorf("update payment status: %w", err)
		}

		// 7e. Milestone: → refunded
		if err := tx.Model(&models.QuestMilestone{}).
			Where("id = ?", milestoneUUID).
			Updates(map[string]interface{}{
				"status": models.MilestoneStatusRefunded,
			}).Error; err != nil {
			return fmt.Errorf("update milestone: %w", err)
		}

		// 7f. Ledger entries
		msPtr := milestoneUUID
		paymentPtr := mp.PaymentID
		questPtr := questUUID

		entries := []LedgerEntry{
			{
				PaymentID:        &paymentPtr,
				QuestID:          &questPtr,
				QuestMilestoneID: &msPtr,
				TransactionType:  models.TxTypeEscrowRefund,
				Amount:           -refundAmount,
				Currency:         mp.Currency,
				Provider:         s.provider.Name(),
				Reference:        providerRefund.ProviderRefundID,
				IdempotencyKey:   req.IdempotencyKey + ":ledger:escrow_refund",
			},
			{
				PaymentID:        &paymentPtr,
				QuestID:          &questPtr,
				QuestMilestoneID: &msPtr,
				TransactionType:  models.TxTypeRefund,
				Amount:           -refundAmount,
				Currency:         mp.Currency,
				Provider:         s.provider.Name(),
				Reference:        refund.ID.String(),
				IdempotencyKey:   req.IdempotencyKey + ":ledger:refund",
			},
		}
		for _, e := range entries {
			if err := s.ledgerSvc.Append(tx, e); err != nil {
				return fmt.Errorf("append ledger: %w", err)
			}
		}

		return nil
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
	return &paymentsdto.RefundResponse{
		RefundID:               refundID.String(),
		EscrowID:               escrow.ID.String(),
		MilestonePaymentID:     mp.ID.String(),
		QuestID:                questUUID.String(),
		MilestoneID:            milestoneUUID.String(),
		Status:                 string(models.RefundStatusCompleted),
		RefundAmount:           utils.PaiseToRupees(refundAmount),
		RefundAmountMinor:      refundAmount,
		ClientFeeRetained:      utils.PaiseToRupees(mp.ClientFeeMinor),
		ClientFeeRetainedMinor: mp.ClientFeeMinor,
		Currency:               mp.Currency,
		EscrowStatus:           string(models.EscrowStatusRefunded),
		MilestoneStatus:        string(models.MilestoneStatusRefunded),
		Reason:                 req.Reason,
		CompletedAt:            timePtr(time.Now()),
		Message:                "Refund processed. Milestone amount credited back to your original payment method.",
	}, nil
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
