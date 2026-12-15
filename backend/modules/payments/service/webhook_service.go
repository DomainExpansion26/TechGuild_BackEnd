package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"techguild-backend/apperrors"
	"techguild-backend/integrations/paymentprovider"
	paymentsrepo "techguild-backend/modules/payments/repository"
	walletrepo "techguild-backend/modules/wallet/repository"
	"time"

	"techguild-backend/database/postgres"
	"techguild-backend/models"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ()

type WebhookService struct {
	verifiers  map[string]paymentprovider.WebhookVerifier
	eventRepo  paymentsrepo.PaymentWebhookEventRepository
	payoutRepo walletrepo.PayoutMethodRepository

	// For async payment events
	fundingSvc *MilestoneFundingService
}

func NewWebhookService(
	eventRepo paymentsrepo.PaymentWebhookEventRepository,
	payoutRepo walletrepo.PayoutMethodRepository,
	fundingSvc *MilestoneFundingService,
) *WebhookService {
	return &WebhookService{
		verifiers:  make(map[string]paymentprovider.WebhookVerifier),
		eventRepo:  eventRepo,
		payoutRepo: payoutRepo,
		fundingSvc: fundingSvc,
	}
}

func (s *WebhookService) RegisterVerifier(v paymentprovider.WebhookVerifier) {
	s.verifiers[v.Provider()] = v
}

// ProcessWebhook — idempotent
func (s *WebhookService) ProcessWebhook(provider string, payload []byte, signature string) error {
	verifier, ok := s.verifiers[provider]
	if !ok {
		return apperrors.ErrWebhookUnknownProvider
	}
	if err := verifier.Verify(payload, signature); err != nil {
		return fmt.Errorf("%w: %v", apperrors.ErrWebhookInvalidSig, err)
	}

	event, err := verifier.ParseEvent(payload)
	if err != nil {
		return fmt.Errorf("%w: %v", apperrors.ErrWebhookMalformed, err)
	}

	// Idempotency: a `processed` event is done, but a `failed` one must be
	// retryable — otherwise Razorpay's redelivery is silently swallowed and the
	// money never reconciles.
	var record *models.PaymentWebhookEvent

	existing, err := s.eventRepo.GetByProviderAndEventID(event.Provider, event.ProviderEventID)
	switch {
	case err == nil && existing != nil:
		if existing.Status == models.WebhookEventStatusProcessed {
			log.Printf("webhook duplicate: provider=%s event_id=%s already processed",
				event.Provider, event.ProviderEventID)
			return nil
		}
		log.Printf("webhook retry: provider=%s event_id=%s status=%s — re-dispatching",
			event.Provider, event.ProviderEventID, existing.Status)
		record = existing // reuse the row; fall through to the shared tail below

	case err != nil && !errors.Is(err, gorm.ErrRecordNotFound):
		return fmt.Errorf("idempotency check failed: %w", err)

	default:
		rawBytes, _ := json.Marshal(event.Raw)
		record = &models.PaymentWebhookEvent{
			Provider:        event.Provider,
			ProviderEventID: event.ProviderEventID,
			EventType:       event.EventType,
			Payload:         datatypes.JSON(rawBytes),
			Signature:       signature,
			Status:          models.WebhookEventStatusReceived,
		}
		if err := s.eventRepo.Create(record); err != nil {
			if errors.Is(err, apperrors.ErrWebhookEventDuplicate) {
				log.Printf("webhook race: provider=%s event_id=%s", event.Provider, event.ProviderEventID)
				return nil
			}
			return fmt.Errorf("failed to persist webhook: %w", err)
		}
	}

	if err := s.dispatch(event); err != nil {
		_ = s.eventRepo.MarkFailed(record.ID, err.Error())
		return err
	}

	return s.eventRepo.MarkProcessed(record.ID)
}

func (s *WebhookService) dispatch(event *paymentprovider.WebhookEvent) error {
	switch event.Provider {
	case "razorpay":
		return s.handleRazorpayEvent(event)
	case "mock":
		return s.handleMockEvent(event)
	default:
		log.Printf("webhook: no dispatcher for provider=%s event=%s",
			event.Provider, event.EventType)
		return nil
	}
}

// ============================================================
// Razorpay event routing
// ============================================================

func (s *WebhookService) handleRazorpayEvent(event *paymentprovider.WebhookEvent) error {
	switch event.EventType {
	// Payment lifecycle
	case "payment.captured":
		return s.handlePaymentCaptured(event)
	case "payment.failed":
		return s.handlePaymentFailed(event)

	// Fund account validation (RazorpayX)
	case "fund_account.validation.completed", "fund_account.validated":
		return s.handleFundAccountVerified(event)
	case "fund_account.validation.failed":
		return s.handleFundAccountFailed(event)

	// Payout lifecycle (RazorpayX)
	case "payout.processed":
		return s.handlePayoutProcessed(event)
	case "payout.failed":
		return s.handlePayoutFailed(event)
	case "payout.reversed":
		return s.handlePayoutReversed(event)

	// Refund lifecycle
	case "refund.processed":
		return s.handleRefundProcessed(event)
	case "refund.failed":
		return s.handleRefundFailed(event)

	default:
		log.Printf("razorpay webhook: unhandled event type=%s", event.EventType)
		return nil
	}
}

// ============================================================
// Payment handlers
// ============================================================

func (s *WebhookService) handlePaymentCaptured(event *paymentprovider.WebhookEvent) error {
	orderID, paymentID := extractPaymentIDs(event.Raw)
	if orderID == "" || paymentID == "" {
		log.Printf("razorpay: payment.captured missing order/payment id")
		return nil
	}

	if s.fundingSvc == nil {
		log.Printf("razorpay: funding service not wired — skipping payment.captured")
		return nil
	}

	log.Printf("razorpay: payment.captured order=%s payment=%s", orderID, paymentID)

	_, err := s.fundingSvc.MarkPaymentCaptured(orderID, paymentID)
	if err != nil {
		return fmt.Errorf("mark captured: %w", err)
	}
	return nil
}

func (s *WebhookService) handlePaymentFailed(event *paymentprovider.WebhookEvent) error {
	orderID, _ := extractPaymentIDs(event.Raw)
	if orderID == "" {
		return nil
	}
	reason := extractPaymentFailureReason(event.Raw)
	if reason == "" {
		reason = "razorpay payment failed"
	}

	if s.fundingSvc == nil {
		return nil
	}

	log.Printf("razorpay: payment.failed order=%s reason=%s", orderID, reason)
	return s.fundingSvc.MarkPaymentFailed(orderID, reason)
}

// ============================================================
// Fund account handlers (RazorpayX)
// ============================================================

func (s *WebhookService) handleFundAccountVerified(event *paymentprovider.WebhookEvent) error {
	fundAccountID := extractFundAccountID(event.Raw)
	if fundAccountID == "" {
		return nil
	}

	method, err := s.payoutRepo.GetByProviderMethodID("razorpay", fundAccountID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			log.Printf("razorpay: no payout method for fund_account_id=%s", fundAccountID)
			return nil
		}
		return err
	}

	if method.Status == models.PayoutMethodStatusVerified {
		return nil
	}

	if err := s.payoutRepo.UpdateStatus(method.ID, models.PayoutMethodStatusVerified, ""); err != nil {
		return err
	}
	log.Printf("razorpay: payout method %s verified", method.ID)
	return nil
}

func (s *WebhookService) handleFundAccountFailed(event *paymentprovider.WebhookEvent) error {
	fundAccountID := extractFundAccountID(event.Raw)
	if fundAccountID == "" {
		return nil
	}

	method, err := s.payoutRepo.GetByProviderMethodID("razorpay", fundAccountID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}

	// PAY-102: persist why verification failed so support/ops can diagnose the
	// rejected payout destination.
	reason := extractFundAccountFailureReason(event.Raw)
	if err := s.payoutRepo.UpdateStatus(method.ID, models.PayoutMethodStatusFailed, reason); err != nil {
		return err
	}
	log.Printf("razorpay: payout method %s failed reason=%q", method.ID, reason)
	return nil
}

// ============================================================
// Payout handlers (RazorpayX)
// ============================================================

func (s *WebhookService) handlePayoutProcessed(event *paymentprovider.WebhookEvent) error {
	payoutID := extractPayoutID(event.Raw)
	p, err := s.resolvePayoutForEvent(event)
	if err != nil || p == nil {
		log.Printf("razorpay: payout.processed id=%s — no matching payout row", payoutID)
		return nil
	}

	return postgres.DB.Transaction(func(tx *gorm.DB) error {
		// Lock the payout row before deciding, exactly like the reversal path
		// (reverseResolvedPayout). Without the lock a concurrent payout.failed/
		// reversed could commit between the status check and the update, leaving
		// a reversed payout marked paid (PAY-003).
		var locked models.Payout
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ?", p.ID).
			First(&locked).Error; err != nil {
			return fmt.Errorf("lock payout: %w", err)
		}
		// Only an in-flight payout may become paid: a late `processed` must never
		// resurrect a payout that was already failed or reversed. A payout parked in
		// reconciliation_required is still in flight — the provider has just told us
		// it paid it, so the reserved debit is a real payout after all (PAY-001).
		if locked.Status != models.PayoutStatusPending &&
			locked.Status != models.PayoutStatusProcessing &&
			locked.Status != models.PayoutStatusReconciliationRequired {
			log.Printf("razorpay: payout.processed id=%s ignored (status=%s)", payoutID, locked.Status)
			return nil
		}

		updates := map[string]interface{}{
			"status":       models.PayoutStatusPaid,
			"processed_at": time.Now(),
		}
		if payoutID != "" {
			updates["provider_payout_id"] = payoutID
		}
		if err := tx.Model(&models.Payout{}).Where("id = ?", locked.ID).Updates(updates).Error; err != nil {
			return fmt.Errorf("mark payout paid: %w", err)
		}
		return nil
	})
}

func (s *WebhookService) handlePayoutFailed(event *paymentprovider.WebhookEvent) error {
	payoutID := extractPayoutID(event.Raw)
	reason := extractPayoutFailureReason(event.Raw)
	p, err := s.resolvePayoutForEvent(event)
	if err != nil || p == nil {
		log.Printf("razorpay: payout.failed id=%s — no matching payout row", payoutID)
		return nil
	}
	log.Printf("razorpay: payout.failed id=%s reason=%s", payoutID, reason)
	return reverseResolvedPayout(p, payoutID, models.PayoutStatusFailed, reason)
}

func (s *WebhookService) handlePayoutReversed(event *paymentprovider.WebhookEvent) error {
	payoutID := extractPayoutID(event.Raw)
	p, err := s.resolvePayoutForEvent(event)
	if err != nil || p == nil {
		log.Printf("razorpay: payout.reversed id=%s — no matching payout row", payoutID)
		return nil
	}
	log.Printf("razorpay: payout.reversed id=%s", payoutID)
	return reverseResolvedPayout(p, payoutID, models.PayoutStatusReversed, "payout reversed by provider")
}

// resolvePayoutForEvent maps a RazorpayX payout event onto our payout row.
//
// provider_payout_id is the normal key. A payout whose create call timed out has
// no provider id stored — we sent our own payout id as reference_id, and the
// event carries it back, so the row can still be resolved (PAY-001). A stored
// provider id that contradicts the event means the event belongs to a different
// payout and is ignored.
func (s *WebhookService) resolvePayoutForEvent(event *paymentprovider.WebhookEvent) (*models.Payout, error) {
	payoutRepo := walletrepo.NewPayoutRepository()

	providerPayoutID := extractPayoutID(event.Raw)
	if providerPayoutID != "" {
		p, err := payoutRepo.GetByProviderPayoutID("razorpay", providerPayoutID)
		if err == nil && p != nil {
			return p, nil
		}
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
	}

	referenceID := extractPayoutReferenceID(event.Raw)
	if referenceID == "" {
		return nil, nil
	}
	id, err := uuid.Parse(referenceID)
	if err != nil {
		return nil, nil
	}
	p, err := payoutRepo.GetByID(id)
	if err != nil || p == nil {
		return nil, nil
	}
	if p.Provider != "razorpay" {
		return nil, nil
	}
	if p.ProviderPayoutID != nil && *p.ProviderPayoutID != "" && *p.ProviderPayoutID != providerPayoutID {
		return nil, nil
	}
	return p, nil
}

// reverseResolvedPayout returns a failed/reversed payout's money to the user's
// available balance. It shares its idempotency key with the synchronous
// compensation path and re-checks status under a row lock, so the two can never
// both re-credit the debit.
func reverseResolvedPayout(
	p *models.Payout,
	providerPayoutID string,
	target models.PayoutStatus,
	reason string,
) error {
	return postgres.DB.Transaction(func(tx *gorm.DB) error {
		var locked models.Payout
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ?", p.ID).
			First(&locked).Error; err != nil {
			return fmt.Errorf("lock payout: %w", err)
		}
		if locked.Status == models.PayoutStatusFailed || locked.Status == models.PayoutStatusReversed {
			return nil // already reversed (sync path, reconciliation or an earlier webhook)
		}

		updates := map[string]interface{}{
			"status":         target,
			"failure_reason": reason,
		}
		// A payout parked by a timed-out create has no provider id yet: keep the
		// one the event finally gave us.
		if providerPayoutID != "" && (locked.ProviderPayoutID == nil || *locked.ProviderPayoutID == "") {
			updates["provider_payout_id"] = providerPayoutID
		}
		if err := tx.Model(&models.Payout{}).
			Where("id = ?", locked.ID).
			Updates(updates).Error; err != nil {
			return fmt.Errorf("mark payout %s: %w", target, err)
		}

		var w models.Wallet
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("user_id = ?", locked.UserID).
			First(&w).Error; err != nil {
			return fmt.Errorf("lock wallet: %w", err)
		}

		newAvailable := w.AvailableBalanceMinor + locked.Amount
		totalWithdrawn := w.TotalWithdrawnMinor - locked.Amount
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
			UserID:            locked.UserID,
			Type:              models.WalletTxTypeWithdrawalFailed,
			AmountMinor:       locked.Amount,
			BalanceAfterMinor: newAvailable,
			Currency:          w.Currency,
			Reference:         locked.ID.String(),
			Description:       "Withdrawal reversed: funds returned",
			IdempotencyKey:    fmt.Sprintf("payout:%s:reversal", locked.ID),
		}).Error; err != nil {
			return err
		}

		// Compensating ledger entry so the immutable ledger reconciles with the
		// wallet after the reversal (PAY-001).
		return NewPaymentLedgerService().Append(tx, LedgerEntry{
			TransactionType: models.TxTypeAdjustment,
			Amount:          locked.Amount,
			Currency:        w.Currency,
			Provider:        locked.Provider,
			Reference:       locked.ID.String(),
			IdempotencyKey:  fmt.Sprintf("payout:%s:reversal:ledger", locked.ID),
		})
	})
}

// ============================================================
// Refund handlers
// ============================================================

func (s *WebhookService) handleRefundProcessed(event *paymentprovider.WebhookEvent) error {
	refundID := extractRefundID(event.Raw)
	if refundID == "" {
		return nil
	}
	refundRepo := paymentsrepo.NewRefundRepository()
	ref, err := refundRepo.GetByProviderRefundID("razorpay", refundID)
	if err != nil || ref == nil {
		log.Printf("razorpay: refund.processed id=%s — no matching refund row", refundID)
		return nil
	}
	if ref.Status == models.RefundStatusCompleted {
		return nil
	}

	return postgres.DB.Transaction(func(tx *gorm.DB) error {
		// Lock the refund row so a concurrent refund.failed cannot interleave.
		var locked models.Refund
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ?", ref.ID).
			First(&locked).Error; err != nil {
			return fmt.Errorf("lock refund: %w", err)
		}
		if locked.Status == models.RefundStatusCompleted {
			return nil
		}
		// A refund only reaches `processing` while the escrow and milestone are
		// parked in refund_pending (PAY-002): finish the terminal transitions
		// here, then flip the refund row to completed.
		if err := applyRefundFinalizationTx(tx, &locked); err != nil {
			return err
		}
		if err := tx.Model(&models.Refund{}).
			Where("id = ?", locked.ID).
			Updates(map[string]interface{}{
				"status":       models.RefundStatusCompleted,
				"completed_at": time.Now(),
			}).Error; err != nil {
			return fmt.Errorf("mark refund completed: %w", err)
		}
		log.Printf("razorpay: refund %s finalized as completed", locked.ID)
		return nil
	})
}

func (s *WebhookService) handleRefundFailed(event *paymentprovider.WebhookEvent) error {
	refundID := extractRefundID(event.Raw)
	if refundID == "" {
		return nil
	}
	refundRepo := paymentsrepo.NewRefundRepository()
	ref, err := refundRepo.GetByProviderRefundID("razorpay", refundID)
	if err != nil || ref == nil {
		log.Printf("razorpay: refund.failed id=%s — no matching refund row", refundID)
		return nil
	}
	// A locally-completed refund already released the escrow. Flipping it to
	// failed would leave the milestone marked refunded with no money returned,
	// so leave the state alone and shout instead.
	if ref.Status == models.RefundStatusCompleted {
		log.Printf("CRITICAL: razorpay reports refund %s FAILED but it is already completed locally — manual reconciliation required", refundID)
		return nil
	}
	reason := extractRefundFailureReason(event.Raw)
	if reason == "" {
		reason = "razorpay refund failed"
	}

	return postgres.DB.Transaction(func(tx *gorm.DB) error {
		// Lock + re-read so a concurrent refund.processed cannot interleave.
		var locked models.Refund
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ?", ref.ID).
			First(&locked).Error; err != nil {
			return fmt.Errorf("lock refund: %w", err)
		}
		if locked.Status == models.RefundStatusCompleted {
			log.Printf("CRITICAL: razorpay reports refund %s FAILED but it just completed locally — manual reconciliation required", refundID)
			return nil
		}

		// Restore the refund_pending reservation from the prior states recorded
		// at request time so the milestone is recoverable (PAY-002 Option a).
		if err := restoreRefundReservationTx(tx, &locked); err != nil {
			return err
		}

		return tx.Model(&models.Refund{}).
			Where("id = ?", locked.ID).
			Updates(map[string]interface{}{
				"status":         models.RefundStatusFailed,
				"failure_reason": reason,
			}).Error
	})
}

func (s *WebhookService) handleMockEvent(event *paymentprovider.WebhookEvent) error {
	log.Printf("mock webhook: type=%s event_id=%s", event.EventType, event.ProviderEventID)
	return nil
}

// ============================================================
// Helpers
// ============================================================

func extractFundAccountID(raw map[string]any) string {
	payload, ok := raw["payload"].(map[string]any)
	if !ok {
		return ""
	}
	fa, ok := payload["fund_account"].(map[string]any)
	if !ok {
		return ""
	}
	entity, ok := fa["entity"].(map[string]any)
	if !ok {
		return ""
	}
	id, _ := entity["id"].(string)
	return id
}

// extractFundAccountFailureReason reads the validation-failure reason from a
// fund_account.* payload. RazorpayX puts it either directly on the entity
// (failure_reason) or inside an error object (error.description); accept both.
func extractFundAccountFailureReason(raw map[string]any) string {
	payload, ok := raw["payload"].(map[string]any)
	if !ok {
		return ""
	}
	fa, ok := payload["fund_account"].(map[string]any)
	if !ok {
		return ""
	}
	entity, ok := fa["entity"].(map[string]any)
	if !ok {
		return ""
	}
	if reason, ok := entity["failure_reason"].(string); ok && reason != "" {
		return reason
	}
	if errObj, ok := entity["error"].(map[string]any); ok {
		if desc, ok := errObj["description"].(string); ok {
			return desc
		}
	}
	return ""
}

// extractPaymentIDs returns (order_id, payment_id) from payment event payload.
//
// Expected shape:
//
//	{ "payload": { "payment": { "entity": { "id": "pay_xxx", "order_id": "order_xxx" } } } }
func extractPaymentIDs(raw map[string]any) (string, string) {
	payload, ok := raw["payload"].(map[string]any)
	if !ok {
		return "", ""
	}
	payment, ok := payload["payment"].(map[string]any)
	if !ok {
		return "", ""
	}
	entity, ok := payment["entity"].(map[string]any)
	if !ok {
		return "", ""
	}
	orderID, _ := entity["order_id"].(string)
	paymentID, _ := entity["id"].(string)
	return orderID, paymentID
}

func extractPaymentFailureReason(raw map[string]any) string {
	payload, ok := raw["payload"].(map[string]any)
	if !ok {
		return ""
	}
	payment, ok := payload["payment"].(map[string]any)
	if !ok {
		return ""
	}
	entity, ok := payment["entity"].(map[string]any)
	if !ok {
		return ""
	}
	if errObj, ok := entity["error"].(map[string]any); ok {
		if desc, ok := errObj["description"].(string); ok {
			return desc
		}
	}
	return ""
}

func extractPayoutReferenceID(raw map[string]any) string {
	payload, ok := raw["payload"].(map[string]any)
	if !ok {
		return ""
	}
	payout, ok := payload["payout"].(map[string]any)
	if !ok {
		return ""
	}
	entity, ok := payout["entity"].(map[string]any)
	if !ok {
		return ""
	}
	ref, _ := entity["reference_id"].(string)
	return ref
}

func extractPayoutID(raw map[string]any) string {
	payload, ok := raw["payload"].(map[string]any)
	if !ok {
		return ""
	}
	payout, ok := payload["payout"].(map[string]any)
	if !ok {
		return ""
	}
	entity, ok := payout["entity"].(map[string]any)
	if !ok {
		return ""
	}
	id, _ := entity["id"].(string)
	return id
}

func extractPayoutFailureReason(raw map[string]any) string {
	payload, ok := raw["payload"].(map[string]any)
	if !ok {
		return ""
	}
	payout, ok := payload["payout"].(map[string]any)
	if !ok {
		return ""
	}
	entity, ok := payout["entity"].(map[string]any)
	if !ok {
		return ""
	}
	if reason, ok := entity["failure_reason"].(string); ok {
		return reason
	}
	return ""
}

func extractRefundFailureReason(raw map[string]any) string {
	payload, ok := raw["payload"].(map[string]any)
	if !ok {
		return ""
	}
	refund, ok := payload["refund"].(map[string]any)
	if !ok {
		return ""
	}
	entity, ok := refund["entity"].(map[string]any)
	if !ok {
		return ""
	}
	reason, _ := entity["failure_reason"].(string)
	return reason
}

func extractRefundID(raw map[string]any) string {
	payload, ok := raw["payload"].(map[string]any)
	if !ok {
		return ""
	}
	refund, ok := payload["refund"].(map[string]any)
	if !ok {
		return ""
	}
	entity, ok := refund["entity"].(map[string]any)
	if !ok {
		return ""
	}
	id, _ := entity["id"].(string)
	return id
}
