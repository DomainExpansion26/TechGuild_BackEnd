package razorpay

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sync"
	"techguild-backend/apperrors"
	paymentprovider "techguild-backend/integrations/paymentprovider"
	"time"

	"techguild-backend/models"
)

// Adapter implements paymentprovider.PaymentProvider for Razorpay.
//
// Capability matrix (as of Razorpay + RazorpayX public APIs):
//
//	Payments:        ✅ (Orders + Capture + Refund)
//	Escrow:          ❌ (no provider API — DB-only synthetic state)
//	Payouts:         ❌ (needs RazorpayX — not activated yet)
//	FIRC:            ❌ (future)
type Adapter struct {
	client        *Client
	accountNumber string

	// baseURL and timeout are overridable in tests (httptest server); production
	// always uses https://api.razorpay.com/v1 with a 30s client timeout.
	baseURL string
	timeout time.Duration

	httpClient     *http.Client
	httpClientOnce sync.Once
}

// NewAdapter — payments + refunds only (no RazorpayX account number).
func NewAdapter(client *Client) *Adapter {
	return &Adapter{client: client}
}

// NewAdapterWithPayouts — payments + refunds + RazorpayX payouts.
// accountNumber = RazorpayX source account (paisa yahase jaayega).
func NewAdapterWithPayouts(client *Client, accountNumber string) *Adapter {
	return &Adapter{
		client:        client,
		accountNumber: accountNumber,
	}
}

func (a *Adapter) Name() string {
	return "razorpay"
}

// apiBaseURL — production Razorpay API root, overridable in tests.
func (a *Adapter) apiBaseURL() string {
	if a.baseURL != "" {
		return a.baseURL
	}
	return "https://api.razorpay.com/v1"
}

// clientTimeout — production RazorpayX request timeout, overridable in tests.
func (a *Adapter) clientTimeout() time.Duration {
	if a.timeout > 0 {
		return a.timeout
	}
	return 30 * time.Second
}

func (a *Adapter) shareHTTPClient() *http.Client {
	// it ensures that the client would be initialized once
	a.httpClientOnce.Do(func() {
		// clone preserve the existing transport configuration
		transport := http.DefaultTransport.(*http.Transport).Clone()

		transport.MaxIdleConns = 100
		transport.MaxIdleConnsPerHost = 10
		transport.IdleConnTimeout = 90 * time.Second
		transport.TLSHandshakeTimeout = 10 * time.Second

		a.httpClient = &http.Client{
			Transport: transport,
			Timeout:   a.clientTimeout(),
		}
	})

	return a.httpClient
}

// ============================================================
// Customer
// ============================================================

func (a *Adapter) CreateCustomer(userID, email, phone string) (string, error) {
	data := map[string]interface{}{
		"fail_existing": "0",
		"notes": map[string]string{
			"techguild_user_id": userID,
		},
	}
	if email != "" {
		data["email"] = email
	}
	if phone != "" {
		data["contact"] = phone
	}

	body, err := a.client.SDK().Customer.Create(data, nil)
	if err != nil {
		return "", fmt.Errorf("razorpay customer create failed: %w", err)
	}

	id := toStr(body["id"])
	if id == "" {
		return "", errors.New("razorpay: customer id missing in response")
	}
	return id, nil
}

// AttachPaymentMethod — Razorpay tokenizes via Checkout SDK client-side.
// No server-side attach is required.
func (a *Adapter) AttachPaymentMethod(providerCustomerID, providerMethodID string) error {
	return nil
}

// DetachPaymentMethod — no-op for Razorpay (tokens expire naturally).
func (a *Adapter) DetachPaymentMethod(providerMethodID string) error {
	return nil
}

// razorpayReceipt builds a receipt that is unique per order and fits Razorpay's
// 40-character cap (PAY-103: the old "ms_<36-char-uuid>_<10-digit-ts>" was 50).
// The idempotency key is unique per order and stable across retries, so hashing
// it keeps the receipt deterministic and collision-safe (144 bits); an empty key
// falls back to the milestone id plus the nanosecond clock.
func razorpayReceipt(milestoneID, idempotencyKey string) string {
	seed := idempotencyKey
	if seed == "" {
		seed = fmt.Sprintf("%s:%d", milestoneID, time.Now().UnixNano())
	}
	sum := sha256.Sum256([]byte(seed))
	return "ms_" + hex.EncodeToString(sum[:])[:36]
}

// ============================================================
// Milestone funding (money IN) — Order create
// ============================================================
//
// Creates a Razorpay Order. The actual payment happens when the client
// completes Checkout on the frontend. Order status returned = "created".
//
// After the client pays, a webhook (payment.captured) or an explicit
// /fund/confirm call updates the local state.
func (a *Adapter) CreatePayment(req paymentprovider.CreatePaymentRequest) (*paymentprovider.PaymentResult, error) {
	if req.Amount <= 0 {
		return nil, errors.New("razorpay: amount must be positive")
	}
	if req.Currency == "" {
		req.Currency = "INR"
	}

	receipt := razorpayReceipt(req.QuestMilestoneID, req.IdempotencyKey)

	data := map[string]interface{}{
		"amount":   req.Amount, // paise
		"currency": req.Currency,
		"receipt":  receipt,
		"notes": map[string]string{
			"techguild_user_id":         req.UserID,
			"techguild_quest_id":        req.QuestID,
			"techguild_milestone_id":    req.QuestMilestoneID,
			"techguild_idempotency_key": req.IdempotencyKey,
		},
	}

	// Pass idempotency key as extra header (Razorpay respects X-Razorpay-Idempotency-Key)
	headers := map[string]string{
		"X-Razorpay-Idempotency-Key": req.IdempotencyKey,
	}

	body, err := a.client.SDK().Order.Create(data, headers)
	if err != nil {
		return nil, fmt.Errorf("razorpay order create failed: %w", err)
	}

	orderID := toStr(body["id"])
	status := toStr(body["status"])
	if orderID == "" {
		return nil, errors.New("razorpay: order id missing in response")
	}
	if status == "" {
		status = "created"
	}

	return &paymentprovider.PaymentResult{
		ProviderPaymentID:    orderID,
		Status:               status, // "created"
		Amount:               req.Amount,
		Currency:             req.Currency,
		RequiresConfirmation: true, // client must complete Checkout
		ClientKeyID:          a.client.KeyID(),
	}, nil
}

// CapturePayment captures an authorized payment.
// For Razorpay this is called after Checkout with the razorpay_payment_id.
func (a *Adapter) CapturePayment(providerPaymentID string, amount int64) (*paymentprovider.PaymentResult, error) {
	if providerPaymentID == "" {
		return nil, errors.New("razorpay: payment id required")
	}
	if amount <= 0 {
		return nil, errors.New("razorpay: capture amount must be positive")
	}

	// SDK signature: Capture(paymentID string, amount int, data map, headers map)
	body, err := a.client.SDK().Payment.Capture(
		providerPaymentID,
		int(amount),
		map[string]interface{}{},
		map[string]string{},
	)
	if err != nil {
		return nil, fmt.Errorf("razorpay capture failed: %w", err)
	}

	status := toStr(body["status"])
	amt := toInt64(body["amount"])
	currency := toStr(body["currency"])
	if currency == "" {
		currency = "INR"
	}

	return &paymentprovider.PaymentResult{
		ProviderPaymentID: providerPaymentID,
		OrderID:           toStr(body["order_id"]),
		Status:            status,
		Amount:            amt,
		Currency:          currency,
	}, nil
}

// ============================================================
// Escrow — synthetic (Razorpay has no escrow API)
// ============================================================
//
// Escrow is tracked as DB state in our system. Real money is held in the
// TechGuild Razorpay account until release. Release = our internal status
// change + later payout to freelancer.

func (a *Adapter) CreateEscrowHold(req paymentprovider.EscrowHoldRequest) (*paymentprovider.EscrowResult, error) {
	if req.Amount <= 0 {
		return nil, errors.New("razorpay: escrow amount must be positive")
	}

	// Synthetic ID — no provider call.
	syntheticID := "razorpay_escrow_" + shortID()

	return &paymentprovider.EscrowResult{
		ProviderEscrowID: syntheticID,
		Status:           "held",
		Amount:           req.Amount,
		Currency:         req.Currency,
	}, nil
}

func (a *Adapter) ReleaseEscrow(req paymentprovider.EscrowReleaseRequest) (*paymentprovider.EscrowResult, error) {
	if req.ProviderEscrowID == "" {
		return nil, errors.New("razorpay: provider_escrow_id required")
	}
	// No-op — escrow is DB state. Money stays in Razorpay account.
	return &paymentprovider.EscrowResult{
		ProviderEscrowID: req.ProviderEscrowID,
		Status:           "released",
		Amount:           req.Amount,
		Currency:         req.Currency,
	}, nil
}

// ============================================================
// Payouts — RazorpayX (direct HTTP — SDK lacks these endpoints)
// ============================================================
//
// RazorpayX flow:
//   1. Create Contact (beneficiary)
//   2. Create Fund Account (bank/UPI) under Contact
//   3. Create Payout from source account
//
// SDK v1.3.3 me Contact/FundAccount/CreatePayout methods nahi hain,
// isliye hum direct REST calls kar rahe hain.

func (a *Adapter) CreatePayoutFundAccount(req paymentprovider.FundAccountRequest) (*paymentprovider.FundAccountResult, error) {
	if a.accountNumber == "" {
		return nil, apperrors.ErrProviderUnsupported
	}

	// 1. Create Contact
	name := req.AccountHolder
	if name == "" {
		name = "TechGuild Beneficiary"
	}

	contactData := map[string]interface{}{
		"name":         name,
		"type":         "vendor",
		"reference_id": "tg_fa_" + shortID(),
	}

	contactResp, err := a.razorpayXPost("/contacts", contactData, nil)
	if err != nil {
		return nil, fmt.Errorf("razorpayx contact create failed: %w", err)
	}
	contactID := toStr(contactResp["id"])
	if contactID == "" {
		return nil, errors.New("razorpayx: contact id missing")
	}

	// 2. Create Fund Account under Contact
	faData := map[string]interface{}{
		"contact_id":   contactID,
		"account_type": req.Type,
	}

	switch req.Type {
	case "bank":
		if req.AccountNumber == "" || req.IFSC == "" {
			return nil, errors.New("razorpayx: bank requires account_number and ifsc")
		}
		faData["bank_account"] = map[string]interface{}{
			"name":           name,
			"ifsc":           req.IFSC,
			"account_number": req.AccountNumber,
		}
	case "upi":
		if req.VPA == "" {
			return nil, errors.New("razorpayx: upi requires vpa")
		}
		faData["vpa"] = map[string]interface{}{
			"address": req.VPA,
		}
	default:
		return nil, fmt.Errorf("razorpayx: unsupported fund account type %q", req.Type)
	}

	faResp, err := a.razorpayXPost("/fund_accounts", faData, nil)
	if err != nil {
		return nil, fmt.Errorf("razorpayx fund account create failed: %w", err)
	}

	fundAccountID := toStr(faResp["id"])
	if fundAccountID == "" {
		return nil, errors.New("razorpayx: fund account id missing")
	}

	rawStatus := toStr(faResp["status"])

	var masked string
	if req.Type == "bank" && req.AccountNumber != "" {
		masked = maskAccount(req.AccountNumber)
	} else if req.Type == "upi" && req.VPA != "" {
		masked = paymentprovider.MaskVPA(req.VPA)
	}

	return &paymentprovider.FundAccountResult{
		ProviderFundAccountID: fundAccountID,
		ProviderContactID:     contactID,
		Status:                normalizePayoutFundAccountStatus(rawStatus),
		RawStatus:             rawStatus,
		MaskedAccount:         masked,
	}, nil
}

// normalizePayoutFundAccountStatus maps a RazorpayX fund-account status onto our
// PayoutMethodStatus enum. Only an explicitly "active" account is verified —
// anything else (created, unset, unknown, failed) stays pending until the
// fund_account.validated webhook flips it, so an unvalidated beneficiary can
// never reach the withdrawal path.
func normalizePayoutFundAccountStatus(raw string) string {
	if raw == "active" {
		return string(models.PayoutMethodStatusVerified)
	}
	return string(models.PayoutMethodStatusPendingVerification)
}

func (a *Adapter) DeletePayoutFundAccount(providerFundAccountID string) error {
	// RazorpayX does not expose a delete API for fund accounts.
	return nil
}

func (a *Adapter) CreatePayout(req paymentprovider.PayoutRequest) (*paymentprovider.PayoutResult, error) {
	if a.accountNumber == "" {
		// No RazorpayX source account configured, so the request is refused here
		// and never reaches the provider. Typed as a rejection (nothing was sent)
		// so the withdrawal path compensates the reserved debit instead of parking
		// an idle payout in reconciliation_required until a human notices.
		return nil, &paymentprovider.ProviderRejectionError{
			Provider: "razorpay",
			Message:  apperrors.ErrProviderUnsupported.Error() + ": no RazorpayX source account configured",
		}
	}
	if req.Amount <= 0 {
		return nil, &paymentprovider.ProviderRejectionError{Provider: "razorpay", Message: "amount must be positive"}
	}
	if req.ProviderFundAccountID == "" {
		return nil, &paymentprovider.ProviderRejectionError{Provider: "razorpay", Message: "fund_account_id required"}
	}

	// reference_id is our own payout id: the provider echoes it back on the payout
	// entity, so a payout whose create response was lost can still be found by
	// the reconciliation lookup. Only a caller without a stable id falls back to
	// a random reference.
	referenceID := req.ReferenceID
	if referenceID == "" {
		referenceID = "tg_po_" + shortID()
	}

	payoutData := map[string]interface{}{
		"account_number":       a.accountNumber,
		"fund_account_id":      req.ProviderFundAccountID,
		"amount":               req.Amount,
		"currency":             req.Currency,
		"mode":                 "IMPS",
		"purpose":              "payout",
		"queue_if_low_balance": true,
		"reference_id":         referenceID,
		"narration":            req.Description,
		"notes": map[string]string{
			"techguild_user_id":         req.UserID,
			"techguild_idempotency_key": req.IdempotencyKey,
		},
	}

	headers := map[string]string{
		"X-Payout-Idempotency": req.IdempotencyKey,
	}

	body, err := a.razorpayXPost("/payouts", payoutData, headers)
	if err != nil {
		// Already classified as a definite rejection or an unknown outcome by
		// razorpayXPost; wrapping with %w keeps that classification intact for
		// the caller (compensate vs hold-for-reconciliation).
		return nil, fmt.Errorf("razorpayx payout create failed: %w", err)
	}

	payoutID := toStr(body["id"])
	status := toStr(body["status"])
	amt := toInt64(body["amount"])
	currency := toStr(body["currency"])

	status = normalizePayoutStatus(status)

	if payoutID == "" {
		// The provider accepted the request but returned no payout id, so the
		// payout may well exist: never let the caller treat this as a rejection.
		return nil, &paymentprovider.ProviderOutcomeUnknownError{
			Provider:    "razorpay",
			Reason:      "payout id missing from accepted response",
			RequestSent: true,
		}
	}
	if currency == "" {
		currency = "INR"
	}

	return &paymentprovider.PayoutResult{
		ProviderPayoutID: payoutID,
		Status:           status,
		Amount:           amt,
		Currency:         currency,
		FailureReason:    toStr(body["failure_reason"]),
	}, nil
}

// ============================================================
// razorpayXPost — direct HTTP POST to RazorpayX API.
// SDK v1.3.3 me Contact / FundAccount / Payout.Create nahi hain.
// ============================================================

func (a *Adapter) razorpayXPost(
	path string,
	body map[string]interface{},
	headers map[string]string,
) (map[string]interface{}, error) {
	jsonBody, err := json.Marshal(body)
	if err != nil {
		// Encoding happens before the request exists, so nothing reached the
		// provider: a definite rejection, never an unknown outcome. (For a payout
		// that means the caller may safely compensate.)
		return nil, &paymentprovider.ProviderRejectionError{
			Provider: "razorpay",
			Message:  "encode request body: " + err.Error(),
		}
	}

	reqURL := a.apiBaseURL() + path
	req, err := http.NewRequest("POST", reqURL, bytes.NewBuffer(jsonBody))
	if err != nil {
		// Nothing was sent — a local failure, not an unknown provider outcome.
		return nil, err
	}
	req.SetBasicAuth(a.client.KeyID(), a.client.KeySecret())
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	resp, err := a.shareHTTPClient().Do(req)
	if err != nil {
		// The request may have been accepted before the connection died: the
		// outcome is unknown, never a definite failure.
		return nil, classifyPayoutTransportError(err)
	}
	defer resp.Body.Close()

	respBody, readErr := io.ReadAll(resp.Body)

	if resp.StatusCode >= 500 {
		// A 5xx cannot tell us whether the payout was created.
		return nil, &paymentprovider.ProviderOutcomeUnknownError{
			Provider:    "razorpay",
			Reason:      fmt.Sprintf("HTTP %d: %s", resp.StatusCode, truncateBody(respBody)),
			RequestSent: true,
		}
	}
	if resp.StatusCode >= 400 {
		// The provider answered and refused: nothing was created.
		return nil, &paymentprovider.ProviderRejectionError{
			Provider:   "razorpay",
			StatusCode: resp.StatusCode,
			Message:    truncateBody(respBody),
		}
	}
	if readErr != nil {
		return nil, &paymentprovider.ProviderOutcomeUnknownError{
			Provider:    "razorpay",
			Reason:      "unreadable response body after a successful status",
			RequestSent: true,
			Err:         readErr,
		}
	}

	var result map[string]interface{}
	if err := json.Unmarshal(respBody, &result); err != nil {
		// 2xx but an unparseable body: the payout may exist.
		return nil, &paymentprovider.ProviderOutcomeUnknownError{
			Provider:    "razorpay",
			Reason:      "unparseable response body after a successful status",
			RequestSent: true,
			Err:         err,
		}
	}
	return result, nil
}

// razorpayXGet — direct HTTP GET against RazorpayX (no SDK method for payouts).
func (a *Adapter) razorpayXGet(path string, query map[string]string) (map[string]interface{}, error) {
	reqURL := a.apiBaseURL() + path
	if len(query) > 0 {
		q := url.Values{}
		for k, v := range query {
			q.Set(k, v)
		}
		reqURL += "?" + q.Encode()
	}

	req, err := http.NewRequest("GET", reqURL, nil)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(a.client.KeyID(), a.client.KeySecret())

	resp, err := a.shareHTTPClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("razorpayx lookup transport error: %w", err)
	}
	defer resp.Body.Close()

	respBody, readErr := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		// A failed lookup proves nothing about the payout: the caller must retry,
		// never compensate on this.
		return nil, fmt.Errorf("razorpayx HTTP %d: %s", resp.StatusCode, truncateBody(respBody))
	}
	if readErr != nil {
		return nil, fmt.Errorf("razorpayx lookup read response: %w", readErr)
	}

	var result map[string]interface{}
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("razorpayx lookup response parse: %w", err)
	}
	return result, nil
}

// GetPayoutByReference — GET /payouts?account_number=...&reference_id=...
// resolves the payout we created with that reference_id. RazorpayX scopes the
// list to one source account and answers 400 when account_number is missing, so
// both filters must travel together.
//
// An empty result set is the ONLY conclusive "this payout does not exist"
// answer; every other failure is returned as an error so reconciliation keeps
// the funds held.
func (a *Adapter) GetPayoutByReference(referenceID string) (*paymentprovider.PayoutResult, error) {
	if a.accountNumber == "" {
		return nil, apperrors.ErrProviderUnsupported
	}
	if referenceID == "" {
		return nil, errors.New("razorpayx: reference id required")
	}

	body, err := a.razorpayXGet("/payouts", map[string]string{
		"account_number": a.accountNumber,
		"reference_id":   referenceID,
	})
	if err != nil {
		return nil, fmt.Errorf("razorpayx payout lookup failed: %w", err)
	}

	items, _ := body["items"].([]interface{})
	if len(items) == 0 {
		return nil, apperrors.ErrProviderPayoutNotFound
	}

	// Never settle or re-credit a payout on the filter alone: verify the
	// reference the provider echoed back. Items exist but none carries our
	// reference_id means the provider's answer contradicts the filter — that
	// proves nothing, so it must not release funds (plain error, not NotFound).
	for _, item := range items {
		entity, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		if toStr(entity["reference_id"]) != referenceID {
			continue
		}

		currency := toStr(entity["currency"])
		if currency == "" {
			currency = "INR"
		}
		return &paymentprovider.PayoutResult{
			ProviderPayoutID: toStr(entity["id"]),
			Status:           normalizePayoutStatus(toStr(entity["status"])),
			Amount:           toInt64(entity["amount"]),
			Currency:         currency,
			FailureReason:    toStr(entity["failure_reason"]),
		}, nil
	}

	return nil, fmt.Errorf(
		"razorpayx: %d payout(s) returned for reference_id %q but none has that reference_id",
		len(items), referenceID)
}

// normalizePayoutStatus maps a RazorpayX payout status onto our PayoutStatus.
func normalizePayoutStatus(status string) string {
	switch status {
	case "processed":
		return "paid"
	case "queued", "pending":
		return "pending"
	case "processing":
		return "processing"
	case "failed", "cancelled", "reversed":
		return "failed"
	}
	return status
}

// classifyPayoutTransportError turns a net/http transport failure into an
// outcome-unknown error. A dial failure mean the request never left this process
// (safe to compensate); a timeout/reset after connect may have been accepted.
func classifyPayoutTransportError(err error) *paymentprovider.ProviderOutcomeUnknownError {
	requestSent := true

	var dnsErr *net.DNSError
	var opErr *net.OpError
	if errors.As(err, &dnsErr) {
		requestSent = false
	} else if errors.As(err, &opErr) && opErr.Op == "dial" {
		requestSent = false
	}

	return &paymentprovider.ProviderOutcomeUnknownError{
		Provider:    "razorpay",
		Reason:      "transport error",
		RequestSent: requestSent,
		Err:         err,
	}
}

// truncateBody keeps provider error bodies out of unbounded log lines.
func truncateBody(body []byte) string {
	const maxLen = 512
	if len(body) <= maxLen {
		return string(body)
	}
	return string(body[:maxLen]) + "...(truncated)"
}

// ============================================================
// Refunds
// ============================================================

func (a *Adapter) RefundPayment(req paymentprovider.RefundRequest) (*paymentprovider.RefundResult, error) {
	if req.Amount <= 0 {
		return nil, errors.New("razorpay: refund amount must be positive")
	}
	if req.ProviderPaymentID == "" {
		return nil, errors.New("razorpay: payment id required")
	}

	// SDK signature: Refund(paymentID string, amount int, data map, headers map)
	// Note: "amount" is passed separately, not inside data map
	data := map[string]interface{}{
		"notes": map[string]string{
			"reason":                    req.Reason,
			"techguild_idempotency_key": req.IdempotencyKey,
		},
	}

	headers := map[string]string{
		"X-Razorpay-Idempotency-Key": req.IdempotencyKey,
	}

	body, err := a.client.SDK().Payment.Refund(
		req.ProviderPaymentID,
		int(req.Amount),
		data,
		headers,
	)
	if err != nil {
		return nil, fmt.Errorf("razorpay refund failed: %w", err)
	}

	refundID := toStr(body["id"])
	status := toStr(body["status"])
	amt := toInt64(body["amount"])

	// Razorpay status: "pending" | "processed" | "failed"
	// We map "processed" to "completed" for our internal status.
	switch status {
	case "processed":
		status = "completed"
	case "pending":
		status = "processing"
	}

	return &paymentprovider.RefundResult{
		ProviderRefundID: refundID,
		Status:           status,
		Amount:           amt,
		Currency:         "INR",
	}, nil
}

func (a *Adapter) GetPayment(providerPaymentID string) (*paymentprovider.PaymentResult, error) {
	body, err := a.client.SDK().Payment.Fetch(providerPaymentID, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("razorpay fetch payment failed: %w", err)
	}

	status := toStr(body["status"])
	amt := toInt64(body["amount"])
	currency := toStr(body["currency"])

	if status == "captured" {
		return &paymentprovider.PaymentResult{
			ProviderPaymentID: providerPaymentID,
			OrderID:           toStr(body["order_id"]),
			Status:            "captured",
			Amount:            amt,
			Currency:          currency,
		}, nil
	}

	return nil, fmt.Errorf("%w: status=%s", apperrors.ErrPaymentNotCaptured, status)
}
