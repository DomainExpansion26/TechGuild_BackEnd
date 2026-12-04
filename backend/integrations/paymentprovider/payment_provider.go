package paymentprovider

import (
	"errors"
	"fmt"
)

// ErrNotSupported — return by adapters for capabilities they don't have.
var (

// apperrors.ErrPaymentNotCaptured — the provider knows this payment but it is not
// captured yet. A sentinel (not a plain error) so callers can tell "try
// CapturePayment" apart from an actual provider/network failure.
)

type PaymentProvider interface {
	Name() string

	// ---------- Customer + payment methods ----------
	CreateCustomer(userID, email, phone string) (string, error)
	AttachPaymentMethod(providerCustomerID, providerMethodID string) error
	DetachPaymentMethod(providerMethodID string) error

	// ---------- Payout methods (money OUT destination) ----------
	CreatePayoutFundAccount(req FundAccountRequest) (*FundAccountResult, error)
	DeletePayoutFundAccount(providerFundAccountID string) error

	// ---------- Milestone funding (money IN) ----------
	CreatePayment(req CreatePaymentRequest) (*PaymentResult, error)
	CapturePayment(providerPaymentID string, amount int64) (*PaymentResult, error)
	GetPayment(providerPaymentID string) (*PaymentResult, error)

	// ---------- Escrow ----------
	CreateEscrowHold(req EscrowHoldRequest) (*EscrowResult, error)
	ReleaseEscrow(req EscrowReleaseRequest) (*EscrowResult, error)

	// ---------- Payouts (money OUT) ----------
	CreatePayout(req PayoutRequest) (*PayoutResult, error)

	// GetPayoutByReference resolves a payout by the reference_id sent on create.
	// Returns apperrors.ErrProviderPayoutNotFound when the provider has no payout
	// for that reference. Callers must be able to tell that answer apart from a
	// lookup failure (timeout/5xx), because only "not found" proves the payout was
	// never created and the reserved debit may be returned.
	GetPayoutByReference(referenceID string) (*PayoutResult, error)

	// ---------- Refunds ----------
	RefundPayment(req RefundRequest) (*RefundResult, error)
}

// ============================================================
// Request/result types — Quest-based
// ============================================================

// CreatePaymentRequest — amount = TOTAL client charged (milestone + client fee)
type CreatePaymentRequest struct {
	UserID           string
	QuestID          string
	QuestMilestoneID string
	Amount           int64 // minor units (milestone + client fee)
	Currency         string
	Description      string
	IdempotencyKey   string
}

type PaymentResult struct {
	ProviderPaymentID string

	// OrderID — the provider order this payment belongs to. Used to prove a
	// client-supplied payment id belongs to OUR order, not somebody else's.
	OrderID string

	Status   string // pending / authorized / captured / failed
	Amount   int64
	Currency string

	// RequiresConfirmation — if true, the client must complete a checkout
	// flow (e.g. Razorpay Checkout) and call back with payment confirmation.
	// Mock returns false (already captured).
	// Razorpay returns true (order created, awaiting payment).
	RequiresConfirmation bool

	// ClientKeyID — provider public key for frontend checkout (optional).
	ClientKeyID string
}

type EscrowHoldRequest struct {
	ProviderPaymentID string
	Amount            int64 // milestone amount only
	Currency          string
	IdempotencyKey    string
}

type EscrowReleaseRequest struct {
	ProviderEscrowID string
	Amount           int64
	Currency         string
	IdempotencyKey   string
}

type EscrowResult struct {
	ProviderEscrowID string
	Status           string // held / released / failed
	Amount           int64
	Currency         string
}

type PayoutRequest struct {
	UserID                string
	Amount                int64
	Currency              string
	ProviderFundAccountID string
	IdempotencyKey        string
	Description           string

	// ReferenceID — our own stable payout id, sent to the provider as
	// reference_id. The provider keeps it on the payout entity, so it is the key
	// reconciliation uses to find a payout whose create call had an unknown
	// outcome. Adapters generate a random reference only when it is empty.
	ReferenceID string
}

type PayoutResult struct {
	ProviderPayoutID string
	Status           string // pending / processing / paid / failed
	Amount           int64
	Currency         string
	FailureReason    string
}

type RefundRequest struct {
	ProviderPaymentID string
	Amount            int64
	Currency          string
	Reason            string
	IdempotencyKey    string
}

type RefundResult struct {
	ProviderRefundID string
	Status           string // pending / processing / completed / failed
	Amount           int64
	Currency         string
}

// Existing types (fund account — client PM + payout methods)
type FundAccountRequest struct {
	Type          string // bank, upi, card, wallet
	AccountHolder string
	AccountNumber string
	IFSC          string
	VPA           string
	Last4         string
	Brand         string
}

type FundAccountResult struct {
	ProviderFundAccountID string
	ProviderContactID     string
	Status                string // normalized PayoutMethodStatus value
	RawStatus             string // provider's untouched status, for debugging
	MaskedAccount         string
	FailureReason         string
}

// ============================================================
// Payout failure classification (PAY-001)
// ============================================================
//
// A payout create call can fail in two very different ways, and the difference
// decides whether the reserved money may be returned to the user:
//
//   - ProviderRejectionError — the provider ANSWERED and refused (HTTP 4xx), or
//     the request was refused before it could be sent. Nothing was created
//     downstream, so compensation is safe.
//   - ProviderOutcomeUnknownError — the request may have been accepted but we
//     never saw the answer (timeout, reset, 5xx, unreadable body). Compensating
//     here can pay the user twice, so the money must stay reserved until the
//     payout is reconciled against the provider.
//
// Adapters must return errors wrapped in one of these types for every
// money-moving payout call.

// ProviderRejectionError — the provider answered and refused the request.
type ProviderRejectionError struct {
	Provider   string
	StatusCode int // 0 when the request was refused before it was sent
	Message    string
}

func (e *ProviderRejectionError) Error() string {
	if e.StatusCode > 0 {
		return fmt.Sprintf("%s: provider rejected the request (HTTP %d): %s", e.Provider, e.StatusCode, e.Message)
	}
	return fmt.Sprintf("%s: request rejected before it was sent: %s", e.Provider, e.Message)
}

// ProviderOutcomeUnknownError — the request may have reached the provider, but
// its outcome is unknown. RequestSent says whether the request provably left our
// process: false only when the failure happened before the request could be
// transmitted (e.g. a TCP dial failure), which makes compensation safe.
type ProviderOutcomeUnknownError struct {
	Provider    string
	Reason      string
	RequestSent bool
	Err         error
}

func (e *ProviderOutcomeUnknownError) Error() string {
	where := "after the request was sent"
	if !e.RequestSent {
		where = "before the request was sent"
	}
	if e.Err != nil {
		return fmt.Sprintf("%s: payout outcome unknown %s: %s: %v", e.Provider, where, e.Reason, e.Err)
	}
	return fmt.Sprintf("%s: payout outcome unknown %s: %s", e.Provider, where, e.Reason)
}

func (e *ProviderOutcomeUnknownError) Unwrap() error { return e.Err }

// IsProviderRejection reports whether err is a definite provider refusal.
func IsProviderRejection(err error) bool {
	var target *ProviderRejectionError
	return errors.As(err, &target)
}

// IsOutcomeUnknown reports whether err left the provider outcome unknown.
func IsOutcomeUnknown(err error) bool {
	var target *ProviderOutcomeUnknownError
	return errors.As(err, &target)
}

// OutcomeUnknownRequestSent reports whether an outcome-unknown failure happened
// after the request left our process. Money-safety rule for callers:
// compensate only when this is false.
func OutcomeUnknownRequestSent(err error) bool {
	var target *ProviderOutcomeUnknownError
	if errors.As(err, &target) {
		return target.RequestSent
	}
	return false
}
