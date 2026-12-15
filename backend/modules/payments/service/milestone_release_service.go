package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"techguild-backend/apperrors"
	"techguild-backend/integrations/paymentprovider"
	paymentsdto "techguild-backend/modules/payments/dto"
	paymentsrepo "techguild-backend/modules/payments/repository"
	questboarddto "techguild-backend/modules/questboard/dto"
	questboardrepo "techguild-backend/modules/questboard/repository"
	taskmanagementrepo "techguild-backend/modules/taskmanagement/repository"
	walletrepo "techguild-backend/modules/wallet/repository"
	walletsvc "techguild-backend/modules/wallet/service"
	"time"

	"techguild-backend/config"
	"techguild-backend/database/postgres"
	"techguild-backend/models"
	"techguild-backend/utils"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

// ============================================================
// Errors
// ============================================================

var ()

// errReleaseReplay signals that another caller already completed this release;
// it is converted into the idempotent 200 response outside the transaction.
var errReleaseReplay = errors.New("milestone already released")

// ============================================================
// Service
// ============================================================

type MilestoneReleaseService struct {
	cfg       *config.Config
	provider  paymentprovider.PaymentProvider
	ledgerSvc *PaymentLedgerService
	walletSvc *walletsvc.WalletService

	questRepo       questboardrepo.QuestRepository
	milestoneRepo   questboardrepo.QuestMilestoneRepository
	mpRepo          paymentsrepo.MilestonePaymentRepository
	escrowRepo      paymentsrepo.EscrowTransactionRepository
	platformFeeRepo paymentsrepo.PlatformFeeRepository
	activityRepo    taskmanagementrepo.TaskManagementRepository
}

func NewMilestoneReleaseService(cfg *config.Config, provider paymentprovider.PaymentProvider) *MilestoneReleaseService {
	return &MilestoneReleaseService{
		cfg:             cfg,
		provider:        provider,
		ledgerSvc:       NewPaymentLedgerService(),
		walletSvc:       walletsvc.NewWalletService(cfg),
		questRepo:       questboardrepo.NewQuestRepository(),
		milestoneRepo:   questboardrepo.NewQuestMilestoneRepository(),
		mpRepo:          paymentsrepo.NewMilestonePaymentRepository(),
		escrowRepo:      paymentsrepo.NewEscrowTransactionRepository(),
		platformFeeRepo: paymentsrepo.NewPlatformFeeRepository(),
		activityRepo:    taskmanagementrepo.NewTaskManagementRepository(),
	}
}

// ============================================================
// 1. SubmitForRelease (freelancer)
// work_in_progress → submitted_for_release
// ============================================================

func (s *MilestoneReleaseService) SubmitForRelease(
	userIDStr, questIDStr, milestoneIDStr string,
	req paymentsdto.SubmitForReleaseBody,
) (*questboarddto.MilestoneDetailResponse, error) {

	userUUID, err := uuid.Parse(userIDStr)
	if err != nil {
		return nil, errors.New("invalid user id")
	}
	questUUID, err := uuid.Parse(questIDStr)
	if err != nil {
		return nil, apperrors.ErrRelQuestNotFound
	}
	milestoneUUID, err := uuid.Parse(milestoneIDStr)
	if err != nil {
		return nil, apperrors.ErrRelMilestoneNotFound
	}

	quest, err := s.questRepo.FindByID(questUUID)
	if err != nil {
		return nil, apperrors.ErrRelQuestNotFound
	}
	if quest.AssignedFreelancerID == nil || *quest.AssignedFreelancerID != userUUID {
		return nil, apperrors.ErrRelNotAssignedFreelancer
	}

	milestone, err := s.milestoneRepo.FindByID(milestoneUUID)
	if err != nil {
		return nil, apperrors.ErrRelMilestoneNotFound
	}
	if milestone.QuestID != questUUID {
		return nil, apperrors.ErrRelMilestoneNotFound
	}
	if milestone.Status != models.MilestoneStatusWorkInProgress {
		return nil, apperrors.ErrRelInvalidState
	}

	if err := s.milestoneRepo.UpdateStatus(
		milestone.ID,
		models.MilestoneStatusSubmittedForRelease,
	); err != nil {
		return nil, err
	}

	_ = s.activityRepo.CreateActivity(&models.QuestActivity{
		QuestID:     questUUID,
		MilestoneID: &milestone.ID,
		ActorID:     userUUID,
		ActionType:  models.ActivityMilestoneSubmittedForRelease,
		Title:       fmt.Sprintf("Milestone '%s' Submitted for Release", milestone.Title),
		Description: req.Note,
	})

	milestone.Status = models.MilestoneStatusSubmittedForRelease
	resp := toMilestoneDetailResponse(milestone)
	return &resp, nil
}

// ============================================================
// 2. ReleaseMilestone (client)
// submitted_for_release → released
//
// Flow:
//   1. Validate auth + state
//   2. Load MilestonePayment + EscrowTransaction
//   3. Provider: ReleaseEscrow (outside tx)
//   4. DB TX:
//      - escrow: held → released
//      - platform fee (freelancer side): pending → settled
//      - milestone_payment: funded → released
//      - wallet: +freelancer_net
//      - wallet_transaction: credit
//      - ledger: escrow_release, platform_fee_freelancer, wallet_credit
//      - milestone: submitted_for_release → released
//   5. Activity log
// ============================================================

func (s *MilestoneReleaseService) ReleaseMilestone(
	userIDStr, questIDStr, milestoneIDStr string,
	req paymentsdto.ReleaseMilestoneBody,
) (*paymentsdto.ReleaseMilestoneResponse, error) {

	userUUID, err := uuid.Parse(userIDStr)
	if err != nil {
		return nil, errors.New("invalid user id")
	}
	questUUID, err := uuid.Parse(questIDStr)
	if err != nil {
		return nil, apperrors.ErrRelQuestNotFound
	}
	milestoneUUID, err := uuid.Parse(milestoneIDStr)
	if err != nil {
		return nil, apperrors.ErrRelMilestoneNotFound
	}
	if req.IdempotencyKey == "" {
		return nil, errors.New("idempotency_key is required")
	}

	// ---- 1. Load + Auth ----
	quest, err := s.questRepo.FindByID(questUUID)
	if err != nil {
		return nil, apperrors.ErrRelQuestNotFound
	}
	if quest.ClientID != userUUID {
		return nil, apperrors.ErrRelNotQuestClient
	}

	milestone, err := s.milestoneRepo.FindByID(milestoneUUID)
	if err != nil {
		return nil, apperrors.ErrRelMilestoneNotFound
	}
	if milestone.QuestID != questUUID {
		return nil, apperrors.ErrRelMilestoneNotFound
	}

	// Idempotency: if already released, return existing response
	if milestone.Status == models.MilestoneStatusReleased {
		return s.buildReleaseResponseFromExisting(milestone, questUUID)
	}

	if milestone.Status != models.MilestoneStatusSubmittedForRelease {
		return nil, apperrors.ErrRelInvalidState
	}

	// ---- 2. Load payment + escrow ----
	mp, err := s.mpRepo.GetByQuestMilestoneID(milestoneUUID)
	if err != nil {
		return nil, apperrors.ErrRelPaymentNotFound
	}
	escrow, err := s.escrowRepo.GetByQuestMilestoneID(milestoneUUID)
	if err != nil {
		return nil, errors.New("escrow record not found")
	}
	if escrow.ProviderEscrowID == nil || *escrow.ProviderEscrowID == "" {
		return nil, errors.New("escrow has no provider reference")
	}

	// Replay of an already-completed release carrying the same idempotency key.
	// Scope the lookup to this milestone so another quest's key never replays here.
	if prior, err := s.escrowRepo.GetByReleaseIdempotencyKey(milestoneUUID, req.IdempotencyKey); err == nil && prior != nil && prior.Status == models.EscrowStatusReleased {
		return s.buildReleaseResponseFromExisting(milestone, questUUID)
	}

	// ---- 3. Provider: ReleaseEscrow (OUTSIDE tx) ----
	if _, err := s.provider.ReleaseEscrow(paymentprovider.EscrowReleaseRequest{
		ProviderEscrowID: *escrow.ProviderEscrowID,
		Amount:           escrow.Amount,
		Currency:         escrow.Currency,
		IdempotencyKey:   req.IdempotencyKey,
	}); err != nil {
		log.Printf("ReleaseEscrow failed for milestone=%s: %v", milestoneUUID, err)
		return nil, apperrors.ErrRelProviderFailed
	}

	// ---- 4. DB TX ----
	var walletTxID uuid.UUID
	var walletAfter int64
	var walletPendingAfter int64

	err = postgres.DB.Transaction(func(tx *gorm.DB) error {
		now := time.Now()

		// Re-verify state under a row lock: the checks above ran outside the tx, so a
		// concurrent release could otherwise credit the freelancer wallet twice.
		lockedMilestone, lockErr := questboardrepo.NewQuestMilestoneRepositoryTx(tx).FindByIDForUpdate(milestoneUUID)
		if lockErr != nil {
			return apperrors.ErrRelMilestoneNotFound
		}
		if lockedMilestone.Status == models.MilestoneStatusReleased {
			return errReleaseReplay
		}
		if lockedMilestone.Status != models.MilestoneStatusSubmittedForRelease {
			return apperrors.ErrRelInvalidState
		}
		lockedEscrow, lockErr := paymentsrepo.NewEscrowTransactionRepositoryTx(tx).GetByQuestMilestoneIDForUpdate(milestoneUUID)
		if lockErr != nil {
			return errors.New("escrow record not found")
		}

		// 4a. Escrow: held → released (persist the release key so replays are detectable)
		if err := tx.Model(&models.EscrowTransaction{}).
			Where("id = ?", lockedEscrow.ID).
			Updates(map[string]interface{}{
				"status":                  models.EscrowStatusReleased,
				"released_at":             now,
				"release_idempotency_key": req.IdempotencyKey,
			}).Error; err != nil {
			return fmt.Errorf("update escrow: %w", err)
		}

		// 4b. Platform fee (freelancer side): pending → settled
		if err := tx.Model(&models.PlatformFee{}).
			Where("milestone_payment_id = ? AND side = ?", mp.ID, models.PlatformFeeSideFreelancer).
			Updates(map[string]interface{}{
				"status":     models.PlatformFeeSettled,
				"settled_at": now,
			}).Error; err != nil {
			return fmt.Errorf("settle freelancer fee: %w", err)
		}

		// 4c. MilestonePayment: funded → released
		if err := tx.Model(&models.MilestonePayment{}).
			Where("id = ?", mp.ID).
			Updates(map[string]interface{}{
				"status":      models.MilestonePaymentReleased,
				"released_at": now,
			}).Error; err != nil {
			return fmt.Errorf("update milestone_payment: %w", err)
		}

		// 4d. Milestone: submitted_for_release → released
		if err := tx.Model(&models.QuestMilestone{}).
			Where("id = ?", milestoneUUID).
			Updates(map[string]interface{}{
				"status":      models.MilestoneStatusReleased,
				"released_at": now,
			}).Error; err != nil {
			return fmt.Errorf("update milestone: %w", err)
		}

		// 4e. Wallet HOLD (via tx-scoped repos) — pending until the quest is approved
		wallet, err := creditWalletInTx(tx, quest.AssignedFreelancerID, mp.FreelancerNetMinor, mp.Currency, mp.ID.String(), "Milestone release: "+milestone.Title, req.IdempotencyKey+":wallet_hold")
		if err != nil {
			return fmt.Errorf("wallet hold: %w", err)
		}
		walletTxID = wallet.TxID
		walletAfter = wallet.BalanceAfter
		walletPendingAfter = wallet.PendingAfter

		// 4f. Ledger entries (pointers)
		msPtr := milestoneUUID
		paymentPtr := mp.PaymentID
		questPtr := questUUID

		entries := []LedgerEntry{
			{
				PaymentID:        &paymentPtr,
				QuestID:          &questPtr,
				QuestMilestoneID: &msPtr,
				TransactionType:  models.TxTypeEscrowRelease,
				Amount:           -mp.MilestoneAmountMinor,
				Currency:         mp.Currency,
				Provider:         s.provider.Name(),
				Reference:        req.IdempotencyKey,
				IdempotencyKey:   req.IdempotencyKey + ":ledger:escrow_release",
			},
			{
				PaymentID:        &paymentPtr,
				QuestID:          &questPtr,
				QuestMilestoneID: &msPtr,
				TransactionType:  models.TxTypePlatformFeeFreelancer,
				Amount:           mp.FreelancerFeeMinor,
				Currency:         mp.Currency,
				Provider:         s.provider.Name(),
				Reference:        mp.ID.String(),
				IdempotencyKey:   req.IdempotencyKey + ":ledger:platform_fee_freelancer",
			},
			{
				PaymentID:        &paymentPtr,
				QuestID:          &questPtr,
				QuestMilestoneID: &msPtr,
				TransactionType:  models.TxTypeWalletCredit,
				Amount:           mp.FreelancerNetMinor,
				Currency:         mp.Currency,
				Provider:         s.provider.Name(),
				Reference:        walletTxID.String(),
				IdempotencyKey:   req.IdempotencyKey + ":ledger:wallet_credit",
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
		if errors.Is(err, errReleaseReplay) {
			// Another caller completed the release first: answer with the current row.
			fresh, ferr := s.milestoneRepo.FindByID(milestoneUUID)
			if ferr != nil {
				return nil, apperrors.ErrRelMilestoneNotFound
			}
			return s.buildReleaseResponseFromExisting(fresh, questUUID)
		}
		log.Printf("Release TX failed for milestone=%s: %v", milestoneUUID, err)
		return nil, fmt.Errorf("failed to release: %w", err)
	}

	// ---- 5. Activity log ----
	_ = s.activityRepo.CreateActivity(&models.QuestActivity{
		QuestID:     questUUID,
		MilestoneID: &milestoneUUID,
		ActorID:     userUUID,
		ActionType:  models.ActivityMilestoneReleased,
		Title:       fmt.Sprintf("Milestone '%s' Released", milestone.Title),
		Description: fmt.Sprintf("Client released ₹%.2f to freelancer wallet", utils.PaiseToRupees(mp.FreelancerNetMinor)),
	})

	// ---- 6. Response ----
	return &paymentsdto.ReleaseMilestoneResponse{
		MilestonePaymentID:          mp.ID.String(),
		EscrowID:                    escrow.ID.String(),
		PayoutWalletTxID:            walletTxID.String(),
		MilestoneID:                 milestoneUUID.String(),
		QuestID:                     questUUID.String(),
		Status:                      string(models.MilestonePaymentReleased),
		MilestoneAmount:             utils.PaiseToRupees(mp.MilestoneAmountMinor),
		PlatformFee:                 utils.PaiseToRupees(mp.FreelancerFeeMinor),
		FreelancerNet:               utils.PaiseToRupees(mp.FreelancerNetMinor),
		MilestoneAmountMinor:        mp.MilestoneAmountMinor,
		PlatformFeeMinor:            mp.FreelancerFeeMinor,
		FreelancerNetMinor:          mp.FreelancerNetMinor,
		Currency:                    mp.Currency,
		WalletAvailableBalance:      utils.PaiseToRupees(walletAfter),
		WalletPendingBalance:        utils.PaiseToRupees(walletPendingAfter),
		WalletAvailableBalanceMinor: walletAfter,
		WalletPendingBalanceMinor:   walletPendingAfter,
		ReleasedAt:                  time.Now(),
		NextUnfundedMilestoneID:     s.nextUnfundedMilestoneID(questUUID),
		Message:                     "Milestone released. Funds are held as pending until the quest is completed.",
	}, nil
}

// ============================================================
// Helpers
// ============================================================

// creditWalletInTx — reused logic, in same tx as release.
// Returns (wallet_tx_id, balance_after).
func creditWalletInTx(
	tx *gorm.DB,
	userID *uuid.UUID,
	amountMinor int64,
	currency string,
	reference string,
	description string,
	idempotencyKey string,
) (struct {
	TxID         uuid.UUID
	BalanceAfter int64
	PendingAfter int64
}, error) {

	var result struct {
		TxID         uuid.UUID
		BalanceAfter int64
		PendingAfter int64
	}

	if userID == nil {
		return result, errors.New("no freelancer assigned")
	}

	// Idempotency
	var count int64
	if err := tx.Model(&models.WalletTransaction{}).
		Where("idempotency_key = ?", idempotencyKey).
		Count(&count).Error; err != nil {
		return result, err
	}
	if count > 0 {
		return result, errors.New("wallet transaction already processed")
	}

	// Get or create wallet with lock
	var wallet models.Wallet
	err := tx.Clauses().Where("user_id = ?", *userID).First(&wallet).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			wallet = models.Wallet{
				UserID:   *userID,
				Currency: currency,
			}
			if err := tx.Create(&wallet).Error; err != nil {
				return result, fmt.Errorf("create wallet: %w", err)
			}
		} else {
			return result, err
		}
	}

	// Lock existing row
	if err := tx.Raw("SELECT * FROM wallets WHERE id = ? FOR UPDATE", wallet.ID).
		Scan(&wallet).Error; err != nil {
		return result, err
	}

	// Hold, don't credit: the freelancer cannot withdraw milestone money until the
	// whole quest is approved. available_balance_minor is deliberately untouched, so
	// BalanceAfterMinor stays the available-balance snapshot.
	newPending := wallet.PendingBalanceMinor + amountMinor
	updates := map[string]interface{}{
		"pending_balance_minor": newPending,
		"total_earned_minor":    wallet.TotalEarnedMinor + amountMinor,
		"updated_at":            time.Now(),
	}
	if err := tx.Model(&models.Wallet{}).
		Where("id = ?", wallet.ID).
		Updates(updates).Error; err != nil {
		return result, err
	}

	holdMeta, _ := json.Marshal(map[string]interface{}{
		"pending_balance_after_minor": newPending,
		"milestone_payment_id":        reference,
	})

	wtx := &models.WalletTransaction{
		WalletID:          wallet.ID,
		UserID:            *userID,
		Type:              models.WalletTxTypeHold,
		AmountMinor:       amountMinor,
		BalanceAfterMinor: wallet.AvailableBalanceMinor,
		Currency:          currency,
		Reference:         reference,
		Description:       description,
		IdempotencyKey:    idempotencyKey,
		Metadata:          datatypes.JSON(holdMeta),
	}
	if err := tx.Create(wtx).Error; err != nil {
		return result, err
	}

	result.TxID = wtx.ID
	result.BalanceAfter = wallet.AvailableBalanceMinor
	result.PendingAfter = newPending
	return result, nil
}

// buildReleaseResponseFromExisting — idempotent release response.
func (s *MilestoneReleaseService) buildReleaseResponseFromExisting(
	milestone *models.QuestMilestone,
	questUUID uuid.UUID,
) (*paymentsdto.ReleaseMilestoneResponse, error) {
	mp, err := s.mpRepo.GetByQuestMilestoneID(milestone.ID)
	if err != nil {
		return nil, err
	}
	escrow, err := s.escrowRepo.GetByQuestMilestoneID(milestone.ID)
	if err != nil {
		return nil, err
	}

	// Fetch wallet + wallet transaction for accurate values
	var walletBalance int64
	var walletPending int64
	var walletTxID uuid.UUID

	walletRepo := walletrepo.NewWalletRepository()
	if quest, err := s.questRepo.FindByID(questUUID); err == nil && quest.AssignedFreelancerID != nil {
		if w, err := walletRepo.GetByUserID(*quest.AssignedFreelancerID); err == nil {
			walletBalance = w.AvailableBalanceMinor
			walletPending = w.PendingBalanceMinor
		}

		// Find wallet transaction by reference (milestone_payment_id).
		// Phase 2 holds rather than credits, so the row type is `hold`.
		var wtx models.WalletTransaction
		if err := postgres.DB.
			Where("reference = ? AND type = ?", mp.ID.String(), models.WalletTxTypeHold).
			First(&wtx).Error; err == nil {
			walletTxID = wtx.ID
		}
	}

	releasedAt := time.Now()
	if mp.ReleasedAt != nil {
		releasedAt = *mp.ReleasedAt
	}

	return &paymentsdto.ReleaseMilestoneResponse{
		MilestonePaymentID:          mp.ID.String(),
		EscrowID:                    escrow.ID.String(),
		PayoutWalletTxID:            walletTxID.String(),
		MilestoneID:                 milestone.ID.String(),
		QuestID:                     questUUID.String(),
		Status:                      string(mp.Status),
		MilestoneAmount:             utils.PaiseToRupees(mp.MilestoneAmountMinor),
		PlatformFee:                 utils.PaiseToRupees(mp.FreelancerFeeMinor),
		FreelancerNet:               utils.PaiseToRupees(mp.FreelancerNetMinor),
		MilestoneAmountMinor:        mp.MilestoneAmountMinor,
		PlatformFeeMinor:            mp.FreelancerFeeMinor,
		FreelancerNetMinor:          mp.FreelancerNetMinor,
		Currency:                    mp.Currency,
		WalletAvailableBalance:      utils.PaiseToRupees(walletBalance),
		WalletPendingBalance:        utils.PaiseToRupees(walletPending),
		WalletAvailableBalanceMinor: walletBalance,
		WalletPendingBalanceMinor:   walletPending,
		ReleasedAt:                  releasedAt,
		NextUnfundedMilestoneID:     s.nextUnfundedMilestoneID(questUUID),
		Message:                     "Milestone already released (idempotent)",
	}, nil
}

// nextUnfundedMilestoneID returns the next milestone awaiting escrow funding
// (status agreed), or nil when none remains.
func (s *MilestoneReleaseService) nextUnfundedMilestoneID(questID uuid.UUID) *string {
	next, err := s.milestoneRepo.FindNextUnfunded(questID)
	if err != nil || next == nil {
		return nil
	}
	id := next.ID.String()
	return &id
}

// toMilestoneDetailResponse — simple helper for milestone response without revisions.
func toMilestoneDetailResponse(m *models.QuestMilestone) questboarddto.MilestoneDetailResponse {
	resp := questboarddto.MilestoneDetailResponse{
		ID:             m.ID.String(),
		QuestID:        m.QuestID.String(),
		CreatedByID:    m.CreatedByID.String(),
		Title:          m.Title,
		Description:    m.Description,
		AmountMinor:    m.AmountMinor,
		Amount:         utils.PaiseToRupees(m.AmountMinor),
		Currency:       "INR",
		DueDays:        m.DueDays,
		OrderIndex:     m.OrderIndex,
		Status:         string(m.Status),
		RevisionCount:  m.RevisionCount,
		ClientFeedback: m.ClientFeedback,
		StartDate:      m.StartDate,
		DueDate:        m.DueDate,
		AgreedAt:       m.AgreedAt,
		FundedAt:       m.FundedAt,
		ReleasedAt:     m.ReleasedAt,
		CreatedAt:      m.CreatedAt,
		UpdatedAt:      m.UpdatedAt,
	}

	tasks := make([]questboarddto.MilestoneTaskSummary, 0, len(m.Tasks))
	for _, t := range m.Tasks {
		tasks = append(tasks, questboarddto.MilestoneTaskSummary{
			ID:          t.ID.String(),
			Title:       t.Title,
			Description: t.Description,
			Status:      string(t.Status),
			StartDate:   t.StartDate,
			EndDate:     t.EndDate,
		})
	}
	resp.Tasks = tasks
	return resp
}
