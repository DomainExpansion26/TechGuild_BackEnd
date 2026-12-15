package service

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	razorpay "github.com/razorpay/razorpay-go"
	"github.com/google/uuid"

	"techguild-backend/database/postgres"
	"techguild-backend/models"
	paymentsdto "techguild-backend/modules/payments/dto"
	paymentsrepo "techguild-backend/modules/payments/repository"
)

// PAY-101: Razorpay's Order.Fetch response does not embed a "payments" array,
// so reconciliation must query the Payment API instead of reading a field that
// never exists — otherwise MarkPaymentCaptured is never called.

type reconciliationFundingStub struct {
	calls []string
	err   error
}

func (s *reconciliationFundingStub) MarkPaymentCaptured(orderID, paymentID string) (*paymentsdto.FundMilestoneResponse, error) {
	s.calls = append(s.calls, orderID+"|"+paymentID)
	if s.err != nil {
		return nil, s.err
	}
	return &paymentsdto.FundMilestoneResponse{}, nil
}

func razorpayClientForTest(t *testing.T, baseURL string) *razorpay.Client {
	t.Helper()
	client := razorpay.NewClient("test_key", "test_secret")
	client.BaseURL = baseURL
	return client
}

func TestReconcileSinglePayment_FetchesPaymentAndMarksCaptured(t *testing.T) {
	paymentPathHit := false

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasPrefix(r.URL.Path, "/v1/orders/"):
			// Order object ONLY — no "payments" key, exactly like Razorpay.
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"id":     "order_abc",
				"status": "paid",
			})
		case r.URL.Path == "/v1/payments":
			paymentPathHit = true
			if got := r.URL.Query().Get("order_id"); got != "order_abc" {
				t.Errorf("payments query order_id = %q, want order_abc", got)
			}
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"entity": "collection",
				"count":  1,
				"items": []interface{}{
					map[string]interface{}{"id": "pay_abc", "status": "captured", "order_id": "order_abc"},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	stub := &reconciliationFundingStub{}
	svc := &ReconciliationService{
		fundingSvc: stub,
		rzpClient:  razorpayClientForTest(t, srv.URL),
	}

	orderID := "order_abc"
	svc.reconcileSinglePayment(models.Payment{ID: uuid.New(), Provider: "razorpay", ProviderOrderID: &orderID})

	if !paymentPathHit {
		t.Fatal("reconciliation never called the Payment API for the paid order")
	}
	if len(stub.calls) != 1 || stub.calls[0] != "order_abc|pay_abc" {
		t.Fatalf("MarkPaymentCaptured calls = %v, want [order_abc|pay_abc]", stub.calls)
	}
}

func TestReconcileSinglePayment_PaymentFetchErrorSkips(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/orders/") {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"id": "order_err", "status": "paid"})
			return
		}
		// Razorpay error envelope for the payments call.
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"error": map[string]interface{}{"description": "server exploded"},
		})
	}))
	defer srv.Close()

	stub := &reconciliationFundingStub{}
	svc := &ReconciliationService{
		fundingSvc: stub,
		rzpClient:  razorpayClientForTest(t, srv.URL),
	}

	orderID := "order_err"
	// Must not panic, must not change state.
	svc.reconcileSinglePayment(models.Payment{ID: uuid.New(), Provider: "razorpay", ProviderOrderID: &orderID})

	if len(stub.calls) != 0 {
		t.Fatalf("MarkPaymentCaptured must not run when the payments fetch fails; calls = %v", stub.calls)
	}
}

func TestListPendingOlderThan_BatchLimitAndStableOrder(t *testing.T) {
	setupFundingIdemTestDB(t)

	repo := paymentsrepo.NewPaymentRepository()
	base := time.Now().Add(-time.Hour)

	ids := make([]uuid.UUID, 0, 25)
	for i := 0; i < 25; i++ {
		p := &models.Payment{
			ID:               uuid.New(),
			UserID:           uuid.New(),
			QuestID:          uuid.New(),
			QuestMilestoneID: uuid.New(),
			Provider:         "razorpay",
			Amount:           1000,
			Currency:         "INR",
			Status:           models.PaymentStatusPending,
			IdempotencyKey:   fmt.Sprintf("pay101-%d", i),
			CreatedAt:        base.Add(time.Duration(i) * time.Minute),
		}
		if err := postgres.DB.Create(p).Error; err != nil {
			t.Fatalf("seed payment %d: %v", i, err)
		}
		ids = append(ids, p.ID)
	}

	page1, err := repo.ListPendingOlderThan(10, 10)
	if err != nil {
		t.Fatalf("list page 1: %v", err)
	}
	if len(page1) != 10 {
		t.Fatalf("page 1 size = %d, want 10 (batch limit)", len(page1))
	}
	for i := range page1 {
		if page1[i].ID != ids[i] {
			t.Fatalf("page 1[%d] = %s, want %s (oldest-first stable order)", i, page1[i].ID, ids[i])
		}
	}

	// Simulate a reconciliation pass capturing page 1; page 2 must resume where
	// the previous pass stopped.
	page1IDs := make([]uuid.UUID, 0, len(page1))
	for _, p := range page1 {
		page1IDs = append(page1IDs, p.ID)
	}
	if err := postgres.DB.Model(&models.Payment{}).
		Where("id IN ?", page1IDs).
		Update("status", models.PaymentStatusCaptured).Error; err != nil {
		t.Fatalf("mark page 1 captured: %v", err)
	}

	page2, err := repo.ListPendingOlderThan(10, 10)
	if err != nil {
		t.Fatalf("list page 2: %v", err)
	}
	if len(page2) != 10 {
		t.Fatalf("page 2 size = %d, want 10", len(page2))
	}
	for i := range page2 {
		if page2[i].ID != ids[10+i] {
			t.Fatalf("page 2[%d] = %s, want %s (same stable order)", i, page2[i].ID, ids[10+i])
		}
	}

	// A non-positive limit falls back to the default batch and returns what is
	// left after page 1 was captured (page 2 was only read, not yet processed).
	rest, err := repo.ListPendingOlderThan(10, 0)
	if err != nil {
		t.Fatalf("list remaining: %v", err)
	}
	if len(rest) != 15 {
		t.Fatalf("remaining pending rows = %d, want 15", len(rest))
	}
	if rest[0].ID != ids[10] {
		t.Fatalf("remaining[0] = %s, want %s (order preserved)", rest[0].ID, ids[10])
	}
}
