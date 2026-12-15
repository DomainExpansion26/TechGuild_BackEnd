package jobs

import (
	"context"
	"log"
	"time"

	kycsvc "techguild-backend/modules/kyc/service"
)

// mlQueueRecoveryInterval: how often the recovery cron scans for records whose
// submit committed but whose Redis publish never confirmed (KYC-104).
const mlQueueRecoveryInterval = 2 * time.Minute

// mlQueueRecoveryMinAge is the grace period before a queued record with no
// confirmed stream entry counts as stranded. It keeps the cron from racing the
// normal post-commit publish, which stamps the marker within milliseconds.
const mlQueueRecoveryMinAge = time.Minute

// mlQueueRecoveryBatchSize caps one sweep.
const mlQueueRecoveryBatchSize = 200

// StartMLQueueRecovery launches the KYC ML queue recovery cron in a background
// goroutine: run once at boot (clears the backlog stranded while Redis was
// down), then every mlQueueRecoveryInterval. Non-blocking, mirroring
// StartStalePendingEscalator.
func StartMLQueueRecovery(ctx context.Context, verificationService *kycsvc.VerificationService) {
	if ctx == nil {
		ctx = context.Background()
	}
	log.Printf("[KYC ML Recovery] starting ML queue recovery job (every %s)", mlQueueRecoveryInterval)

	go func() {
		runMLQueueRecovery(ctx, verificationService)

		ticker := time.NewTicker(mlQueueRecoveryInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				log.Printf("[KYC ML Recovery] context done; job stopping")
				return
			case <-ticker.C:
				runMLQueueRecovery(ctx, verificationService)
			}
		}
	}()
}

// runMLQueueRecovery is the tick body; panic recovery so one bad record can
// never kill the job loop for the lifetime of the process.
func runMLQueueRecovery(ctx context.Context, verificationService *kycsvc.VerificationService) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[KYC ML Recovery] panic recovered, job will continue next tick: %v", r)
		}
	}()

	select {
	case <-ctx.Done():
		return
	default:
	}

	requeued, err := verificationService.RequeueStrandedMLJobs(mlQueueRecoveryBatchSize, mlQueueRecoveryMinAge)
	if err != nil {
		log.Printf("[KYC ML Recovery] batch error: %v", err)
		return
	}
	if requeued > 0 {
		log.Printf("[KYC ML Recovery] batch re-enqueued=%d", requeued)
	}
}
