package service

import (
	"errors"
	"fmt"
	"log"

	"techguild-backend/apperrors"
	"techguild-backend/database/postgres"
	"techguild-backend/integrations/paymentprovider"
	"techguild-backend/models"
	walletrepo "techguild-backend/modules/wallet/repository"
	"time"

	"github.com/google/uuid"
)

// reconciliationAlertAge — a payout that is still waiting for reconciliation
// after this long needs a human: the lookup keeps failing, so the funds stay
// held indefinitely.
const reconciliationAlertAge = 24 * time.Hour

// PayoutReconciliationService resolves withdrawals whose provider outcome is
// unknown (models.PayoutStatusReconciliationRequired — PAY-001).
//
// It asks the provider what happened to the payout we referenced with our own
// payout id (sent as reference_id on create) and then either settles the payout
// or — only when the provider conclusively has no payout for that reference —
// returns the reserved debit to the wallet. It is the only code besides a
// confirmed payout.failed/reversed webhook that may re-credit such a payout.
type PayoutReconciliationService struct {
	provider   paymentprovider.PaymentProvider
	payoutRepo walletrepo.PayoutRepository
}

func NewPayoutReconciliationService(provider paymentprovider.PaymentProvider) *PayoutReconciliationService {
	return &PayoutReconciliationService{
		provider:   provider,
		payoutRepo: walletrepo.NewPayoutRepository(),
	}
}

// ReconcileUnknownPayouts resolves every payout that has been waiting for
// reconciliation for longer than `olderThan`. Returns how many payouts reached a
// final state. Lookup failures are logged and retried on the next run: a failed
// lookup proves nothing and must never release funds.
func (s *PayoutReconciliationService) ReconcileUnknownPayouts(olderThan time.Duration) (int, error) {
	stale, err := s.payoutRepo.ListStaleReconciliationRequired(time.Now().Add(-olderThan))
	if err != nil {
		return 0, fmt.Errorf("list payouts awaiting reconciliation: %w", err)
	}

	resolved := 0
	for i := range stale {
		p := &stale[i]
		settled, err := s.reconcilePayout(p)
		if err != nil {
			log.Printf("[PayoutReconciliation] payout=%s user=%s unresolved: %v", p.ID, p.UserID, err)
			continue
		}
		if settled {
			resolved++
		}
	}
	return resolved, nil
}

// AlertStuckPayouts logs one CRITICAL line per payout that has been stuck in
// reconciliation_required for longer than reconciliationAlertAge (24h). The
// reconciliation job calls it every pass so log-based alerting can page on
// "CRITICAL" — an unresolved payout keeps the user's money held.
func (s *PayoutReconciliationService) AlertStuckPayouts() {
	stuck, err := s.payoutRepo.ListStaleReconciliationRequired(time.Now().Add(-reconciliationAlertAge))
	if err != nil {
		log.Printf("[PayoutReconciliation] could not list payouts stuck over %s: %v", reconciliationAlertAge, err)
		return
	}
	for i := range stuck {
		p := &stuck[i]
		log.Printf("CRITICAL: payout=%s user=%s amount_minor=%d stuck in %s for over %s — provider outcome still unresolved, manual RazorpayX lookup required",
			p.ID, p.UserID, p.Amount, models.PayoutStatusReconciliationRequired, reconciliationAlertAge)
	}
}

// reconcilePayout asks the provider about one payout. It returns true when the
// payout reached a final local state (paid, processing with a known provider id,
// or refunded after a conclusive "no payout").
func (s *PayoutReconciliationService) reconcilePayout(p *models.Payout) (bool, error) {
	reference := p.ID.String()

	result, err := s.provider.GetPayoutByReference(reference)
	if err != nil {
		if errors.Is(err, apperrors.ErrProviderPayoutNotFound) {
			// reference_id is our own payout UUID and is stable across retries, so
			// "no payout for this reference" is conclusive: nothing was created.
			// The debit may be returned — exactly once (compensatePayoutDebit
			// re-checks the row and reuses the shared reversal key).
			if compErr := compensatePayoutDebit(p.ID, "provider has no payout for reference "+reference); compErr != nil {
				return false, fmt.Errorf("compensate payout with no provider record: %w", compErr)
			}
			log.Printf("[PayoutReconciliation] payout=%s had no provider record — funds returned", p.ID)
			return true, nil
		}
		return false, err
	}

	switch models.PayoutStatus(result.Status) {
	case models.PayoutStatusPaid:
		if err := settlePayout(p.ID, result, models.PayoutStatusPaid); err != nil {
			return false, err
		}
		log.Printf("[PayoutReconciliation] payout=%s paid at provider (%s) — funds stay debited", p.ID, result.ProviderPayoutID)
		return true, nil

	case models.PayoutStatusProcessing, models.PayoutStatusPending:
		// The payout exists and is still moving: store the provider id (so later
		// webhooks resolve it) but keep the funds held.
		if err := settlePayout(p.ID, result, models.PayoutStatusProcessing); err != nil {
			return false, err
		}
		log.Printf("[PayoutReconciliation] payout=%s still in flight at provider (%s)", p.ID, result.ProviderPayoutID)
		return true, nil

	case models.PayoutStatusFailed, models.PayoutStatusCancelled, models.PayoutStatusReversed:
		reason := result.FailureReason
		if reason == "" {
			reason = "provider reports payout " + result.Status
		}
		if err := storeProviderPayoutID(p.ID, result.ProviderPayoutID); err != nil {
			return false, err
		}
		if compErr := compensatePayoutDebit(p.ID, reason); compErr != nil {
			return false, fmt.Errorf("compensate failed payout: %w", compErr)
		}
		log.Printf("[PayoutReconciliation] payout=%s failed at provider (%s) — funds returned", p.ID, reason)
		return true, nil
	}

	// Unknown provider status: keep the funds held and try again later.
	return false, fmt.Errorf("provider returned unhandled payout status %q", result.Status)
}

// settlePayout records the provider payout id and the new local status.
func settlePayout(payoutID uuid.UUID, result *paymentprovider.PayoutResult, status models.PayoutStatus) error {
	updates := map[string]interface{}{"status": status}
	if result.ProviderPayoutID != "" {
		updates["provider_payout_id"] = result.ProviderPayoutID
	}
	if status == models.PayoutStatusPaid {
		updates["processed_at"] = time.Now()
	}
	if err := postgres.DB.Model(&models.Payout{}).Where("id = ?", payoutID).Updates(updates).Error; err != nil {
		return fmt.Errorf("update payout from reconciliation: %w", err)
	}
	return nil
}

// storeProviderPayoutID records the provider id before compensating, so the
// payout row keeps the provider reference for audit.
func storeProviderPayoutID(payoutID uuid.UUID, providerPayoutID string) error {
	if providerPayoutID == "" {
		return nil
	}
	if err := postgres.DB.Model(&models.Payout{}).
		Where("id = ?", payoutID).
		Update("provider_payout_id", providerPayoutID).Error; err != nil {
		return fmt.Errorf("store provider payout id: %w", err)
	}
	return nil
}
