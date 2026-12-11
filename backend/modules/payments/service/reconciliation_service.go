package service

import (
	"log"
	paymentsdto "techguild-backend/modules/payments/dto"
	paymentsrepo "techguild-backend/modules/payments/repository"

	"techguild-backend/config"
	"techguild-backend/models"

	"github.com/razorpay/razorpay-go"
)

// reconciliationBatchSize is how many stale payments one pass inspects. Kept
// small so a large pending table cannot slow or OOM the background job.
const reconciliationBatchSize = 200

// paymentCapturer is the single MilestoneFundingService method reconciliation
// needs. Narrowed to an interface so the job is testable without a live
// provider and full DB fixture.
type paymentCapturer interface {
	MarkPaymentCaptured(orderID, paymentID string) (*paymentsdto.FundMilestoneResponse, error)
}

type ReconciliationService struct {
	paymentRepo paymentsrepo.PaymentRepository
	fundingSvc  paymentCapturer
	rzpClient   *razorpay.Client
}

func NewReconciliationService(cfg *config.Config, fundingSvc *MilestoneFundingService) *ReconciliationService {
	// Credentials come from config (validated at startup) with the same RazorpayX
	// fallback the payment-provider factory uses — previously this read
	// os.Getenv directly and silently got nothing.
	keyID, keySecret := cfg.RazorpayKeyID, cfg.RazorpayKeySecret
	if keyID == "" {
		keyID = cfg.RazorpayXKeyID
	}
	if keySecret == "" {
		keySecret = cfg.RazorpayXKeySecret
	}

	var client *razorpay.Client
	if keyID != "" && keySecret != "" {
		client = razorpay.NewClient(keyID, keySecret)
	}

	return &ReconciliationService{
		paymentRepo: paymentsrepo.NewPaymentRepository(),
		fundingSvc:  fundingSvc,
		rzpClient:   client,
	}
}

func (s *ReconciliationService) ReconcilePendingPayments() {
	log.Println("[Reconciliation] Starting pending payments check...")

	// 10 minute se purane pending/failed payments fetch karo (bounded batch)
	payments, err := s.paymentRepo.ListPendingOlderThan(10, reconciliationBatchSize)
	if err != nil {
		log.Printf("[Reconciliation] Error fetching pending payments: %v", err)
		return
	}

	if len(payments) == 0 {
		return
	}

	for _, p := range payments {
		// Sirf Razorpay payments ko process karo jinke paas Order ID hai
		if p.Provider == "razorpay" && p.ProviderOrderID != nil {
			s.reconcileSinglePayment(p)
		}
	}
	log.Println("[Reconciliation] Pending payments check complete.")
}

func (s *ReconciliationService) reconcileSinglePayment(p models.Payment) {
	if s.rzpClient == nil {
		log.Println("[Reconciliation] Skipping: Razorpay client not initialized (check .env keys)")
		return
	}

	log.Printf("[Reconciliation] Checking Razorpay Order: %s", *p.ProviderOrderID)

	// 1. Razorpay API se Order fetch karo
	orderData, err := s.rzpClient.Order.Fetch(*p.ProviderOrderID, nil, nil)
	if err != nil {
		log.Printf("[Reconciliation] Failed to fetch order %s: %v", *p.ProviderOrderID, err)
		return
	}

	// 2. Order ka status check karo
	status, ok := orderData["status"].(string)
	if !ok {
		return
	}

	if status != "paid" {
		log.Printf("[Reconciliation] Order %s is not paid (Status: %s). Skipping.", *p.ProviderOrderID, status)
		return
	}

	// 3. Payment ID nikal kar reconcile karo. Razorpay Order.Fetch returns the
	// order object ONLY — it does not embed a "payments" array, so the payments
	// must be fetched separately through the Payment API (order_id filter).
	// PAY-101: reading orderData["payments"] always failed the assertion and
	// MarkPaymentCaptured was never reached, so paid orders stayed pending.
	paymentsData, err := s.rzpClient.Payment.All(
		map[string]interface{}{"order_id": *p.ProviderOrderID}, nil,
	)
	if err != nil {
		// Keep the pre-existing failure path: a failed payments fetch logs and
		// skips this payment, leaving its state untouched.
		log.Printf("[Reconciliation] Failed to fetch payments for order %s: %v", *p.ProviderOrderID, err)
		return
	}

	paymentID := firstCapturedPaymentID(paymentsData["items"])
	if paymentID == "" {
		log.Printf("[Reconciliation] Order %s is paid but no payment ID found.", *p.ProviderOrderID)
		return
	}

	// 4. Call Funding Service to mark it as captured
	if _, err := s.fundingSvc.MarkPaymentCaptured(*p.ProviderOrderID, paymentID); err != nil {
		log.Printf("[Reconciliation] Failed to auto-repair payment %s: %v", p.ID, err)
	} else {
		log.Printf("[Reconciliation] ✅ Auto-repaired payment %s (Order: %s)", p.ID, *p.ProviderOrderID)
	}
}

// firstCapturedPaymentID picks the payment id from a Razorpay Payment.All
// "items" collection: the first captured entry, else the first usable id.
// Every assertion is comma-ok so a malformed response cannot panic the job.
func firstCapturedPaymentID(raw interface{}) string {
	items, ok := raw.([]interface{})
	if !ok {
		return ""
	}

	first := ""
	for _, entry := range items {
		item, ok := entry.(map[string]interface{})
		if !ok {
			continue
		}
		id, _ := item["id"].(string)
		if id == "" {
			continue
		}
		if first == "" {
			first = id
		}
		if st, _ := item["status"].(string); st == "captured" {
			return id
		}
	}
	return first
}
