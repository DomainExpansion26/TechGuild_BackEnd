package jobs

import (
	"context"
	"log"
	kycsvc "techguild-backend/modules/kyc/service"
	"time"
)

// stalePendingEscalationInterval: how often the escalator scans for auto_eligible
// records whose hold window expired without a decision. 15 minutes keeps the
// manual-review handoff prompt without ever auto-approving a record.
const stalePendingEscalationInterval = 15 * time.Minute

// StartStalePendingEscalator launches the KYC stale-pending escalator cron in a
// background goroutine: run once at boot (clears overnight backlog), then every
// stalePendingEscalationInterval. Non-blocking — the server keeps starting while
// this runs.
func StartStalePendingEscalator(ctx context.Context, verificationService *kycsvc.VerificationService) {
	if ctx == nil {
		ctx = context.Background()
	}
	log.Printf("[KYC Escalator] starting stale-pending escalator job (every %s)", stalePendingEscalationInterval)

	go func() {
		runStalePendingEscalator(ctx, verificationService)

		ticker := time.NewTicker(stalePendingEscalationInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				log.Printf("[KYC Escalator] context done; job stopping")
				return
			case <-ticker.C:
				runStalePendingEscalator(ctx, verificationService)
			}
		}
	}()
}

// runStalePendingEscalator is the tick body; panic recovery so one bad record
// can never kill the job loop for the lifetime of the process.
func runStalePendingEscalator(ctx context.Context, verificationService *kycsvc.VerificationService) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[KYC Escalator] panic recovered, job will continue next tick: %v", r)
		}
	}()

	select {
	case <-ctx.Done():
		return
	default:
	}

	verificationService.ProcessStalePendingEscalations()
}
