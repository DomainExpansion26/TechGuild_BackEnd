package service

import (
	"errors"
	"fmt"
	"log"
	"techguild-backend/apperrors"
	"techguild-backend/integrations/paymentprovider"
	walletdto "techguild-backend/modules/wallet/dto"
	walletrepo "techguild-backend/modules/wallet/repository"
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

type WalletWithdrawalService struct {
	cfg         *config.Config
	provider    paymentprovider.PaymentProvider
	walletRepo  walletrepo.WalletRepository
	wtRepo      walletrepo.WalletTransactionRepository
	payoutRepo  walletrepo.PayoutRepository
	payoutMRepo walletrepo.PayoutMethodRepository
}

func NewWalletWithdrawalService(cfg *config.Config, provider paymentprovider.PaymentProvider) *WalletWithdrawalService {
	return &WalletWithdrawalService{
		cfg:         cfg,
		provider:    provider,
		walletRepo:  walletrepo.NewWalletRepository(),
		wtRepo:      walletrepo.NewWalletTransactionRepository(),
		payoutRepo:  walletrepo.NewPayoutRepository(),
		payoutMRepo: walletrepo.NewPayoutMethodRepository(),
	}
}

// ============================================================
// RequestWithdrawal
// ============================================================

func (s *WalletWithdrawalService) RequestWithdrawal(
	userIDStr string,
	req walletdto.RequestWithdrawalBody,
) (*walletdto.RequestWithdrawalResponse, error) {

	userUUID, err := uuid.Parse(userIDStr)
	if err != nil {
		return nil, errors.New("invalid user id")
	}
	if req.IdempotencyKey == "" {
		return nil, errors.New("idempotency_key required")
	}
	if req.Amount <= 0 {
		return nil, apperrors.ErrWDInvalidAmount
	}
	amountMinor := utils.RupeesToPaise(req.Amount)

	// ---- 1. Idempotency check (SEC-003: user-scoped — another user's key
	// must be indistinguishable from "not found"; never resolve their row) ----
	existing, err := s.payoutRepo.GetByIdempotencyKey(req.IdempotencyKey, userUUID)
	if err == nil && existing != nil {
		return s.buildIdempotentResponse(existing)
	}
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	// ---- 2. Load wallet + check balance ----
	wallet, err := s.walletRepo.GetByUserID(userUUID)
	if err != nil {
		if errors.Is(err, apperrors.ErrWalletNotFound) {
			return nil, apperrors.ErrWDWalletNotFound
		}
		return nil, err
	}
	if wallet.AvailableBalanceMinor < amountMinor {
		return nil, apperrors.ErrWDInsufficient
	}

	// ---- 3. Load payout method ----
	pmUUID, err := uuid.Parse(req.PayoutMethodID)
	if err != nil {
		return nil, apperrors.ErrWDPayoutMethodError
	}
	pm, err := s.payoutMRepo.GetByIDAndUser(pmUUID, userUUID)
	if err != nil {
		return nil, apperrors.ErrWDPayoutMethodError
	}
	if pm.Status != models.PayoutMethodStatusVerified {
		return nil, errors.New("payout method must be verified")
	}
	if pm.ProviderMethodID == nil || *pm.ProviderMethodID == "" {
		return nil, errors.New("payout method has no provider reference")
	}
	if pm.Purpose != models.PayoutMethodPurposePayout {
		return nil, errors.New("payout method is not a payout destination")
	}
	if pm.Provider != s.provider.Name() {
		return nil, errors.New("payout method belongs to a different provider")
	}

	// ---- 4. Step A: reserve + debit in ONE tx; Payout starts as `pending` ----
	var (
		payoutID   uuid.UUID
		walletTxID uuid.UUID
		newBalance int64
	)

	err = postgres.DB.Transaction(func(tx *gorm.DB) error {
		now := time.Now()

		var w models.Wallet
		// clause.Locking, not raw "FOR UPDATE" SQL: identical SELECT ... FOR
		// UPDATE on postgres, and sqlite-tolerant for tests.
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ?", wallet.ID).
			First(&w).Error; err != nil {
			return fmt.Errorf("lock wallet: %w", err)
		}
		if w.AvailableBalanceMinor < amountMinor {
			return apperrors.ErrWDInsufficient
		}

		// Create the Payout first so both the wallet transaction and the ledger row
		// can reference its real id — no follow-up UPDATE needed.
		source := models.PayoutSourceWalletWithdrawal
		payout := &models.Payout{
			UserID:             userUUID,
			Source:             source,
			PayoutMethodID:     pm.ID,
			Provider:           s.provider.Name(),
			Amount:             amountMinor,
			Currency:           wallet.Currency,
			SettlementAmount:   amountMinor,
			SettlementCurrency: wallet.Currency,
			Status:             models.PayoutStatusPending,
			IdempotencyKey:     req.IdempotencyKey,
		}
		if err := tx.Create(payout).Error; err != nil {
			return fmt.Errorf("create payout: %w", err)
		}
		payoutID = payout.ID

		newBalance = w.AvailableBalanceMinor - amountMinor
		if err := tx.Model(&models.Wallet{}).
			Where("id = ?", w.ID).
			Updates(map[string]interface{}{
				"available_balance_minor": newBalance,
				"total_withdrawn_minor":   w.TotalWithdrawnMinor + amountMinor,
				"updated_at":              now,
			}).Error; err != nil {
			return fmt.Errorf("debit wallet: %w", err)
		}

		wt := &models.WalletTransaction{
			WalletID:          w.ID,
			UserID:            userUUID,
			Type:              models.WalletTxTypeDebit,
			AmountMinor:       -amountMinor, // negative for debit
			BalanceAfterMinor: newBalance,
			Currency:          w.Currency,
			Reference:         payoutID.String(),
			Description:       "Wallet withdrawal",
			IdempotencyKey:    req.IdempotencyKey + ":wallet",
		}
		if err := tx.Create(wt).Error; err != nil {
			return fmt.Errorf("wallet tx: %w", err)
		}
		walletTxID = wt.ID

		ledgerRec := &models.PaymentTransaction{
			PaymentID:             nil, // withdrawal me payment nahi
			QuestID:               nil,
			QuestMilestoneID:      nil,
			TransactionType:       models.TxTypeWithdrawal,
			Amount:                -amountMinor,
			Currency:              wallet.Currency,
			Provider:              s.provider.Name(),
			ProviderTransactionID: nil, // filled by the provider call in Step B
			Reference:             payoutID.String(),
			IdempotencyKey:        req.IdempotencyKey + ":ledger:withdrawal",
			CreatedAt:             now,
		}
		if err := tx.Create(ledgerRec).Error; err != nil {
			return fmt.Errorf("ledger: %w", err)
		}

		return nil
	})

	if err != nil {
		// SEC-003: uniq_payout_idem is globally unique — a cross-user key
		// collision surfaces here as a duplicate-index error. Return a safe
		// conflict with no data about the other user.
		if utils.IsIdempotencyConflict(err) {
			return nil, apperrors.ErrIdempotencyKeyConflict
		}
		log.Printf("Withdrawal reserve TX failed for user=%s: %v", userUUID, err)
		return nil, fmt.Errorf("failed to process withdrawal: %w", err)
	}

	// ---- 5. Step B: provider call, OUTSIDE the DB lock ----
	providerPayout, providerErr := s.provider.CreatePayout(paymentprovider.PayoutRequest{
		UserID:                userUUID.String(),
		Amount:                amountMinor,
		Currency:              wallet.Currency,
		ProviderFundAccountID: *pm.ProviderMethodID,
		IdempotencyKey:        req.IdempotencyKey,
		Description:           "Wallet withdrawal",
		// Our payout id travels to the provider as reference_id, so a payout whose
		// create response is lost can still be reconciled by looking it up.
		ReferenceID: payoutID.String(),
	})

	// ---- 6. Step C: finalize, park for reconciliation, or compensate ----
	if providerErr != nil {
		// PAY-001: compensating is only safe when the provider DEFINITELY created
		// no payout. A timeout/5xx may mean the payout was accepted, and
		// re-crediting the wallet then pays the user twice.
		if mustReconcile(providerErr) {
			log.Printf("CRITICAL: provider outcome UNKNOWN for user=%s payout=%s — funds held for reconciliation: %v",
				userUUID, payoutID, providerErr)
			if markErr := markPayoutReconciliationRequired(payoutID, providerErr.Error()); markErr != nil {
				// The debit is still reserved (no double payout), but the row could
				// not be parked, so an operator has to look at it.
				log.Printf("CRITICAL: could not park payout=%s as reconciliation_required: %v", payoutID, markErr)
				return nil, apperrors.ErrWDReversalFailed
			}
			return nil, apperrors.ErrWDReconciliationRequired
		}
		log.Printf("provider CreatePayout failed for user=%s payout=%s: %v", userUUID, payoutID, providerErr)
		if compErr := compensatePayoutDebit(payoutID, providerErr.Error()); compErr != nil {
			log.Printf("CRITICAL: withdrawal compensation FAILED user=%s payout=%s amount_minor=%d: %v", userUUID, payoutID, amountMinor, compErr)
			return nil, apperrors.ErrWDReversalFailed
		}
		return nil, apperrors.ErrWDProviderFailed
	}

	err = postgres.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.Payout{}).
			Where("id = ?", payoutID).
			Updates(map[string]interface{}{
				"provider_payout_id": providerPayout.ProviderPayoutID,
				"status":             models.PayoutStatus(providerPayout.Status),
				"processed_at":       time.Now(),
			}).Error; err != nil {
			return fmt.Errorf("finalize payout: %w", err)
		}
		return tx.Model(&models.WalletTransaction{}).
			Where("id = ?", walletTxID).
			Update("reference", providerPayout.ProviderPayoutID).Error
	})
	if err != nil {
		// The debit is already committed and the provider accepted the payout, so this
		// is NOT compensated here — the payout webhook reconciles the row.
		log.Printf("CRITICAL: payout finalize failed user=%s payout=%s provider_payout=%s: %v", userUUID, payoutID, providerPayout.ProviderPayoutID, err)
		return nil, fmt.Errorf("failed to finalize withdrawal: %w", err)
	}

	// ---- 7. Response ----
	return &walletdto.RequestWithdrawalResponse{
		PayoutID:                    payoutID.String(),
		WalletTxID:                  walletTxID.String(),
		Amount:                      utils.PaiseToRupees(amountMinor),
		AmountMinor:                 amountMinor,
		Currency:                    wallet.Currency,
		Status:                      providerPayout.Status,
		ProviderPayoutID:            providerPayout.ProviderPayoutID,
		WalletAvailableBalance:      utils.PaiseToRupees(newBalance),
		WalletAvailableBalanceMinor: newBalance,
		Message:                     "Withdrawal successful. Funds on the way to your account.",
	}, nil
}

// mustReconcile reports whether a provider error leaves the payout outcome
// unknown. Fail-closed: an untyped error counts as unknown too, because the funds
// may only be released on an error that PROVES no payout exists.
func mustReconcile(providerErr error) bool {
	if paymentprovider.IsProviderRejection(providerErr) {
		return false // provider answered and refused; nothing was created
	}
	if paymentprovider.IsOutcomeUnknown(providerErr) && !paymentprovider.OutcomeUnknownRequestSent(providerErr) {
		return false // transport failed before the request could be sent
	}
	return true
}

// compensatePayoutDebit returns a withdrawal's reserved debit to the wallet.
// Callers must have proven that no payout exists at the provider: a definite
// rejection, a provably-unsent request, or a reconciliation lookup that found
// nothing.
//
// Safe to call from the sync path, the reconciliation job and a webhook: it
// re-checks the payout status under a row lock and writes the reversal with the
// shared "payout:<id>:reversal" idempotency key, which is unique in
// wallet_transactions, so the debit can never be returned twice.
func compensatePayoutDebit(payoutID uuid.UUID, reason string) error {
	return postgres.DB.Transaction(func(tx *gorm.DB) error {
		var p models.Payout
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ?", payoutID).
			First(&p).Error; err != nil {
			return fmt.Errorf("lock payout: %w", err)
		}
		// Only a payout whose debit is still reserved may be reversed. A payout the
		// provider paid (paid/processing) or one already reversed must never be
		// re-credited — that is the double payout PAY-001 fixes.
		if p.Status != models.PayoutStatusPending && p.Status != models.PayoutStatusReconciliationRequired {
			return nil
		}

		if err := tx.Model(&models.Payout{}).
			Where("id = ?", payoutID).
			Updates(map[string]interface{}{
				"status":         models.PayoutStatusFailed,
				"failure_reason": reason,
			}).Error; err != nil {
			return fmt.Errorf("mark payout failed: %w", err)
		}

		var w models.Wallet
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("user_id = ?", p.UserID).
			First(&w).Error; err != nil {
			return fmt.Errorf("lock wallet: %w", err)
		}

		newAvailable := w.AvailableBalanceMinor + p.Amount
		totalWithdrawn := w.TotalWithdrawnMinor - p.Amount
		if totalWithdrawn < 0 {
			totalWithdrawn = 0 // chk_wallet_balances_nonneg
		}
		if err := tx.Model(&models.Wallet{}).
			Where("id = ?", w.ID).
			Updates(map[string]interface{}{
				"available_balance_minor": newAvailable,
				"total_withdrawn_minor":   totalWithdrawn,
				"updated_at":              time.Now(),
			}).Error; err != nil {
			return fmt.Errorf("re-credit wallet: %w", err)
		}

		if err := tx.Create(&models.WalletTransaction{
			WalletID:          w.ID,
			UserID:            p.UserID,
			Type:              models.WalletTxTypeWithdrawalFailed,
			AmountMinor:       p.Amount,
			BalanceAfterMinor: newAvailable,
			Currency:          w.Currency,
			Reference:         payoutID.String(),
			Description:       "Withdrawal failed: funds returned",
			IdempotencyKey:    "payout:" + payoutID.String() + ":reversal",
		}).Error; err != nil {
			return err
		}

		// Compensating ledger entry so the immutable ledger reconciles with the
		// wallet after the reversal (PAY-001). The original withdrawal wrote a
		// negative TxTypeWithdrawal row; this positive adjustment reverses it.
		return tx.Create(&models.PaymentTransaction{
			TransactionType: models.TxTypeAdjustment,
			Amount:          p.Amount,
			Currency:        w.Currency,
			Provider:        p.Provider,
			Reference:       payoutID.String(),
			IdempotencyKey:  "payout:" + payoutID.String() + ":reversal:ledger",
			CreatedAt:       time.Now(),
		}).Error
	})
}

// markPayoutReconciliationRequired parks a payout whose provider outcome is
// unknown. The Step-A debit stays committed: the money must not return to the
// user's available balance until the provider lookup (or a confirmed
// failed/reversed webhook) proves no payout exists.
func markPayoutReconciliationRequired(payoutID uuid.UUID, reason string) error {
	res := postgres.DB.Model(&models.Payout{}).
		Where("id = ? AND status = ?", payoutID, models.PayoutStatusPending).
		Updates(map[string]interface{}{
			"status":         models.PayoutStatusReconciliationRequired,
			"failure_reason": reason,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// ============================================================
// ListWithdrawals
// ============================================================

func (s *WalletWithdrawalService) ListWithdrawals(
	userIDStr string,
	limit, offset int,
) (*walletdto.ListWithdrawalsResponse, error) {

	userUUID, err := uuid.Parse(userIDStr)
	if err != nil {
		return nil, errors.New("invalid user id")
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	if offset < 0 {
		offset = 0
	}

	payouts, total, err := s.payoutRepo.ListWithdrawalsByUser(userUUID, limit, offset)
	if err != nil {
		return nil, err
	}

	items := make([]walletdto.WithdrawalItem, 0, len(payouts))
	for _, p := range payouts {
		item := walletdto.WithdrawalItem{
			ID:             p.ID.String(),
			Amount:         utils.PaiseToRupees(p.Amount),
			AmountMinor:    p.Amount,
			Currency:       p.Currency,
			Status:         string(p.Status),
			PayoutMethodID: p.PayoutMethodID.String(),
			FailureReason:  p.FailureReason,
			ProcessedAt:    p.ProcessedAt,
			CreatedAt:      p.CreatedAt,
		}
		if p.ProviderPayoutID != nil {
			item.ProviderPayoutID = *p.ProviderPayoutID
		}
		items = append(items, item)
	}

	return &walletdto.ListWithdrawalsResponse{
		Withdrawals: items,
		Total:       total,
		Limit:       limit,
		Offset:      offset,
	}, nil
}

// ============================================================
// GetWithdrawal
// ============================================================

func (s *WalletWithdrawalService) GetWithdrawal(
	userIDStr, payoutIDStr string,
) (*walletdto.WithdrawalItem, error) {

	userUUID, err := uuid.Parse(userIDStr)
	if err != nil {
		return nil, errors.New("invalid user id")
	}
	payoutUUID, err := uuid.Parse(payoutIDStr)
	if err != nil {
		return nil, apperrors.ErrWDNotFound
	}

	p, err := s.payoutRepo.GetByID(payoutUUID)
	if err != nil {
		return nil, apperrors.ErrWDNotFound
	}
	if p.UserID != userUUID {
		return nil, apperrors.ErrWDNotFound
	}
	if p.Source != models.PayoutSourceWalletWithdrawal {
		return nil, apperrors.ErrWDNotFound
	}

	item := &walletdto.WithdrawalItem{
		ID:             p.ID.String(),
		Amount:         utils.PaiseToRupees(p.Amount),
		AmountMinor:    p.Amount,
		Currency:       p.Currency,
		Status:         string(p.Status),
		PayoutMethodID: p.PayoutMethodID.String(),
		FailureReason:  p.FailureReason,
		ProcessedAt:    p.ProcessedAt,
		CreatedAt:      p.CreatedAt,
	}
	if p.ProviderPayoutID != nil {
		item.ProviderPayoutID = *p.ProviderPayoutID
	}
	return item, nil
}

// ============================================================
// Helper — idempotent response
// ============================================================

func (s *WalletWithdrawalService) buildIdempotentResponse(
	p *models.Payout,
) (*walletdto.RequestWithdrawalResponse, error) {

	wallet, err := s.walletRepo.GetByUserID(p.UserID)
	if err != nil {
		return nil, err
	}

	var providerID string
	if p.ProviderPayoutID != nil {
		providerID = *p.ProviderPayoutID
	}

	// Find wallet transaction by reference (provider_payout_id)
	var walletTxID uuid.UUID
	var wtx models.WalletTransaction
	if err := postgres.DB.
		Where("reference = ? AND type = ?", providerID, models.WalletTxTypeDebit).
		First(&wtx).Error; err == nil {
		walletTxID = wtx.ID
	}

	return &walletdto.RequestWithdrawalResponse{
		PayoutID:                    p.ID.String(),
		WalletTxID:                  walletTxID.String(),
		Amount:                      utils.PaiseToRupees(p.Amount),
		AmountMinor:                 p.Amount,
		Currency:                    p.Currency,
		Status:                      string(p.Status),
		ProviderPayoutID:            providerID,
		WalletAvailableBalance:      utils.PaiseToRupees(wallet.AvailableBalanceMinor),
		WalletAvailableBalanceMinor: wallet.AvailableBalanceMinor,
		Message:                     "Withdrawal already processed (idempotent)",
	}, nil
}
