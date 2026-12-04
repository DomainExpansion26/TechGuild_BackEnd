package razorpay

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"techguild-backend/apperrors"
	paymentprovider "techguild-backend/integrations/paymentprovider"
)

// PAY-001: the RazorpayX adapter must let the caller tell a DEFINITE rejection
// (4xx, nothing created) apart from an UNKNOWN outcome (timeout, 5xx, unreadable
// body — the payout may exist). Reconciliation also needs GetPayoutByReference.

const testReferenceID = "6f1d9f0a-0000-4000-8000-00000000beef"

func newTestAdapter(t *testing.T, handler http.HandlerFunc) *Adapter {
	t.Helper()

	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	client, err := NewClient("rzp_test_key", "rzp_test_secret")
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	adapter := NewAdapterWithPayouts(client, "1234567890")
	adapter.baseURL = srv.URL
	return adapter
}

func payoutRequest() paymentprovider.PayoutRequest {
	return paymentprovider.PayoutRequest{
		UserID:                "user-1",
		Amount:                5000000,
		Currency:              "INR",
		ProviderFundAccountID: "fa_1",
		IdempotencyKey:        "wd-key-1",
		Description:           "Wallet withdrawal",
		ReferenceID:           testReferenceID,
	}
}

func TestCreatePayout_SendsOurPayoutIDAsReferenceID(t *testing.T) {
	var gotReference string

	adapter := newTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request body: %v", err)
		}
		gotReference, _ = body["reference_id"].(string)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"pout_1","status":"processing","amount":5000000,"currency":"INR"}`))
	})

	result, err := adapter.CreatePayout(payoutRequest())
	if err != nil {
		t.Fatalf("create payout: %v", err)
	}
	if gotReference != testReferenceID {
		t.Fatalf("reference_id sent = %q, want our payout id %q (reconciliation looks payouts up by it)",
			gotReference, testReferenceID)
	}
	if result.ProviderPayoutID != "pout_1" || result.Status != "processing" {
		t.Fatalf("unexpected result: %+v", result)
	}
}

func TestCreatePayout_DefiniteRejectionIsTyped(t *testing.T) {
	adapter := newTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"code":"BAD_REQUEST_ERROR","description":"insufficient funds"}}`))
	})

	_, err := adapter.CreatePayout(payoutRequest())
	if err == nil {
		t.Fatal("400 must return an error")
	}
	if !paymentprovider.IsProviderRejection(err) {
		t.Fatalf("400 must be a definite rejection, got: %v", err)
	}
	if paymentprovider.IsOutcomeUnknown(err) {
		t.Fatalf("400 must not be classified as unknown outcome: %v", err)
	}
	var rejection *paymentprovider.ProviderRejectionError
	if !errors.As(err, &rejection) || rejection.StatusCode != http.StatusBadRequest {
		t.Fatalf("rejection must carry the HTTP status, got: %+v", rejection)
	}
}

func TestCreatePayout_ServerErrorIsUnknownOutcome(t *testing.T) {
	adapter := newTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"internal"}`))
	})

	_, err := adapter.CreatePayout(payoutRequest())
	if err == nil {
		t.Fatal("5xx must return an error")
	}
	if !paymentprovider.IsOutcomeUnknown(err) {
		t.Fatalf("5xx must be an unknown outcome, got: %v", err)
	}
	if paymentprovider.IsProviderRejection(err) {
		t.Fatalf("5xx must never be treated as a definite rejection: %v", err)
	}
	if !paymentprovider.OutcomeUnknownRequestSent(err) {
		t.Fatal("5xx means the request reached the provider and must be marked as sent")
	}
}

func TestCreatePayout_TimeoutIsUnknownOutcomeAfterRequestSent(t *testing.T) {
	adapter := newTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		_, _ = w.Write([]byte(`{"id":"pout_slow","status":"processing"}`))
	})
	adapter.timeout = 50 * time.Millisecond

	_, err := adapter.CreatePayout(payoutRequest())
	if err == nil {
		t.Fatal("timeout must return an error")
	}
	if !paymentprovider.IsOutcomeUnknown(err) {
		t.Fatalf("timeout must be an unknown outcome, got: %v", err)
	}
	if !paymentprovider.OutcomeUnknownRequestSent(err) {
		t.Fatal("a timeout happens after the request was sent — funds must stay reserved")
	}
}

func TestCreatePayout_UnparseableBodyIsUnknownOutcome(t *testing.T) {
	adapter := newTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`not json at all`))
	})

	_, err := adapter.CreatePayout(payoutRequest())
	if err == nil {
		t.Fatal("an unreadable 2xx body must return an error")
	}
	if !paymentprovider.IsOutcomeUnknown(err) || !paymentprovider.OutcomeUnknownRequestSent(err) {
		t.Fatalf("an accepted-but-unparseable response is an unknown outcome, got: %v", err)
	}
}

func TestCreatePayout_DialFailureIsUnknownButNotSent(t *testing.T) {
	client, err := NewClient("rzp_test_key", "rzp_test_secret")
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	adapter := NewAdapterWithPayouts(client, "1234567890")
	adapter.baseURL = "http://127.0.0.1:1" // nothing listens here

	_, err = adapter.CreatePayout(payoutRequest())
	if err == nil {
		t.Fatal("dial failure must return an error")
	}
	if !paymentprovider.IsOutcomeUnknown(err) {
		t.Fatalf("a dial failure must be typed, got: %v", err)
	}
	if paymentprovider.OutcomeUnknownRequestSent(err) {
		t.Fatal("a dial failure means the request never left — compensation is safe")
	}
}

// requirePayoutLookupQuery behaves like the real RazorpayX API: GET /payouts
// needs BOTH reference_id and account_number, and answers 400 when either is
// missing. Handler returns false (and writes the 400) in that case.
func requirePayoutLookupQuery(t *testing.T, w http.ResponseWriter, r *http.Request) bool {
	t.Helper()
	if r.Method != http.MethodGet || r.URL.Path != "/payouts" {
		t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
	}
	if got := r.URL.Query().Get("account_number"); got == "" {
		t.Errorf("GET /payouts sent no account_number — RazorpayX rejects the lookup with 400")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"code":"BAD_REQUEST_ERROR","description":"account_number is required"}}`))
		return false
	}
	return true
}

func TestGetPayoutByReference_ReturnsProviderPayout(t *testing.T) {
	var gotQuery string

	adapter := newTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		if !requirePayoutLookupQuery(t, w, r) {
			return
		}
		gotQuery = r.URL.Query().Get("reference_id")
		_, _ = w.Write([]byte(`{"entity":"collection","count":1,"items":[{"id":"pout_9","reference_id":"` + testReferenceID + `","status":"processed","amount":5000000,"currency":"INR"}]}`))
	})

	result, err := adapter.GetPayoutByReference(testReferenceID)
	if err != nil {
		t.Fatalf("lookup: %v", err)
	}
	if gotQuery != testReferenceID {
		t.Fatalf("reference_id filter = %q, want %q", gotQuery, testReferenceID)
	}
	if result.ProviderPayoutID != "pout_9" {
		t.Fatalf("provider payout id = %q, want pout_9", result.ProviderPayoutID)
	}
	if result.Status != "paid" {
		t.Fatalf("status = %q, want paid (processed is normalized)", result.Status)
	}
}

func TestGetPayoutByReference_EmptyResultIsNotFound(t *testing.T) {
	adapter := newTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		if !requirePayoutLookupQuery(t, w, r) {
			return
		}
		_, _ = w.Write([]byte(`{"entity":"collection","count":0,"items":[]}`))
	})

	_, err := adapter.GetPayoutByReference(testReferenceID)
	if !errors.Is(err, apperrors.ErrProviderPayoutNotFound) {
		t.Fatalf("empty result must be ErrProviderPayoutNotFound, got: %v", err)
	}
}

func TestGetPayoutByReference_LookupFailureIsNotNotFound(t *testing.T) {
	adapter := newTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		if !requirePayoutLookupQuery(t, w, r) {
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":"unavailable"}`))
	})

	_, err := adapter.GetPayoutByReference(testReferenceID)
	if err == nil {
		t.Fatal("a failed lookup must return an error")
	}
	if errors.Is(err, apperrors.ErrProviderPayoutNotFound) {
		t.Fatal("a transient lookup failure must never look like 'payout does not exist'")
	}
}

// PAY-001 follow-up: the provider's reference_id filter must be verified, not
// trusted. Items that do not carry our reference prove nothing about our payout,
// so the lookup must fail WITHOUT claiming the payout is absent (that would
// compensate and pay the user twice).
func TestGetPayoutByReference_MismatchedReferenceIsPlainError(t *testing.T) {
	adapter := newTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		if !requirePayoutLookupQuery(t, w, r) {
			return
		}
		_, _ = w.Write([]byte(`{"entity":"collection","count":2,"items":[` +
			`{"id":"pout_other_1","reference_id":"some-other-payout","status":"processed","amount":5000000,"currency":"INR"},` +
			`{"id":"pout_other_2","reference_id":"yet-another-payout","status":"failed","amount":5000000,"currency":"INR"}]}`))
	})

	result, err := adapter.GetPayoutByReference(testReferenceID)
	if err == nil {
		t.Fatalf("a result set without our reference must not be trusted: %+v", result)
	}
	if result != nil {
		t.Fatalf("no payout may be returned on a reference mismatch: %+v", result)
	}
	if errors.Is(err, apperrors.ErrProviderPayoutNotFound) {
		t.Fatalf("items exist, so the payout is not conclusively absent — must not be ErrProviderPayoutNotFound: %v", err)
	}
	if !strings.Contains(err.Error(), testReferenceID) {
		t.Fatalf("mismatch error should name the reference we looked up, got: %v", err)
	}
}

// A matching reference anywhere in the result set wins, even when the provider
// returns it after unrelated rows.
func TestGetPayoutByReference_PicksMatchingItem(t *testing.T) {
	adapter := newTestAdapter(t, func(w http.ResponseWriter, r *http.Request) {
		if !requirePayoutLookupQuery(t, w, r) {
			return
		}
		_, _ = w.Write([]byte(`{"entity":"collection","count":2,"items":[` +
			`{"id":"pout_other_1","reference_id":"some-other-payout","status":"processed","amount":100,"currency":"INR"},` +
			`{"id":"pout_ours","reference_id":"` + testReferenceID + `","status":"failed","amount":5000000,"currency":"INR","failure_reason":"ims rejected"}]}`))
	})

	result, err := adapter.GetPayoutByReference(testReferenceID)
	if err != nil {
		t.Fatalf("lookup: %v", err)
	}
	if result.ProviderPayoutID != "pout_ours" || result.Status != "failed" || result.FailureReason != "ims rejected" {
		t.Fatalf("unexpected result: %+v", result)
	}
}

// PAY-001 follow-up: an adapter built without a RazorpayX source account cannot
// send a payout at all. That must read as a definite rejection (StatusCode 0,
// nothing sent) so the withdrawal path compensates instead of parking the debit.
func TestCreatePayout_UnconfiguredSourceAccountIsRejection(t *testing.T) {
	client, err := NewClient("rzp_test_key", "rzp_test_secret")
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	adapter := NewAdapter(client) // no source account number

	result, err := adapter.CreatePayout(payoutRequest())
	if err == nil {
		t.Fatalf("an unconfigured adapter must refuse the payout, got: %+v", result)
	}
	if !paymentprovider.IsProviderRejection(err) {
		t.Fatalf("refusal before sending must be a definite rejection, got: %v", err)
	}
	if paymentprovider.IsOutcomeUnknown(err) {
		t.Fatalf("nothing was sent — must never be an unknown outcome: %v", err)
	}
	var rejection *paymentprovider.ProviderRejectionError
	if !errors.As(err, &rejection) || rejection.StatusCode != 0 {
		t.Fatalf("rejection must carry StatusCode 0 (no HTTP call), got: %+v", rejection)
	}
	if !strings.Contains(rejection.Message, apperrors.ErrProviderUnsupported.Error()) {
		t.Fatalf("rejection must explain the unsupported payout capability, got: %q", rejection.Message)
	}
}
