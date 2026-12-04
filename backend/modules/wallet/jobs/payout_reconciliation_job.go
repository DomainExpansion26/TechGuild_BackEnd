package jobs

import (
	"log"
	"time"

	paymentprovider "techguild-backend/integrations/paymentprovider"
	walletsvc "techguild-backend/modules/wallet/service"
)

const (
	// defaultPayoutReconcileInterval — how often payouts with an unknown provider
	// outcome are re-checked when no interval is configured.
	defaultPayoutReconcileInterval = 5 * time.Minute

	// payoutReconcileMinAge — only payouts older than this are reconciled, giving
	// a slow provider call (or a late webhook) the chance to resolve them first.
	payoutReconcileMinAge = 10 * time.Minute
)

// StartPayoutReconciliationJob resolves withdrawals left in
// reconciliation_required by an unknown provider outcome (PAY-001). Only this job
// and a confirmed payout.failed/reversed webhook may return such a payout's
// funds to the wallet — the synchronous withdrawal path never does.
func StartPayoutReconciliationJob(provider paymentprovider.PaymentProvider, intervalSeconds int) {
	svc := walletsvc.NewPayoutReconciliationService(provider)

	interval := time.Duration(intervalSeconds) * time.Second
	if interval <= 0 {
		interval = defaultPayoutReconcileInterval
	}

	ticker := time.NewTicker(interval)
	go func() {
		for range ticker.C {
			resolved, err := svc.ReconcileUnknownPayouts(payoutReconcileMinAge)
			if err != nil {
				log.Printf("[Job] payout reconciliation failed: %v", err)
				continue
			}
			if resolved > 0 {
				log.Printf("[Job] payout reconciliation resolved %d payout(s)", resolved)
			}
			// Alert on anything the lookup still cannot settle after 24h: those
			// funds stay held until a human checks them at the provider.
			svc.AlertStuckPayouts()
		}
	}()

	log.Printf("[Job] Payout reconciliation job started (interval %s, min age %s)", interval, payoutReconcileMinAge)
}
