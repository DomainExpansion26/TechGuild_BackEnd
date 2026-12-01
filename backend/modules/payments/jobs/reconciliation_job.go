package jobs

import (
	"log"
	paymentssvc "techguild-backend/modules/payments/service"
	"time"

	"techguild-backend/config"
)

func StartReconciliationJob(cfg *config.Config, fundingSvc *paymentssvc.MilestoneFundingService) {
	reconSvc := paymentssvc.NewReconciliationService(cfg, fundingSvc)

	interval := cfg.ReconciliationIntervalSeconds
	if interval <= 0 {
		interval = 180
	}
	ticker := time.NewTicker(time.Duration(interval) * time.Second)

	go func() {
		for range ticker.C {
			reconSvc.ReconcilePendingPayments()
		}
	}()

	log.Printf("[Job] Reconciliation job started (interval %ds)", interval)
}
