package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"techguild-backend/apperrors"
	"techguild-backend/config"
	"techguild-backend/database/postgres"
	"techguild-backend/integrations/paymentprovider"
	"techguild-backend/integrations/razorpay"
	"techguild-backend/models"
	walletdto "techguild-backend/modules/wallet/dto"
)

// PAY-001 regression suite: a payout whose provider outcome is UNKNOWN (timeout,
// connection reset, 5xx, unreadable body) must never re-credit the wallet. The
// debit stays reserved and the payout is parked in RECONCILIATION_REQUIRED until
// the reconciliation job (provider lookup by reference_id) or a confirmed
// payout.failed/reversed webhook proves the payout did not happen.

const fakeProviderName = "fake"

// fakePayoutProvider is a controllable PaymentProvider: only the three calls the
// withdrawal/reconciliation paths make are implemented.
type fakePayoutProvider struct {
	paymentprovider.PaymentProvider // nil — unused methods must never be called

	createErr    error
	createResult *paymentprovider.PayoutResult

	lookupErr    error
	lookupResult *paymentprovider.PayoutResult

	createCalls    int
	lookupCalls    int
	lastCreateReq  paymentprovider.PayoutRequest
	lastLookupRefs []string
}

func (f *fakePayoutProvider) Name() string { return fakeProviderName }

func (f *fakePayoutProvider) CreatePayout(req paymentprovider.PayoutRequest) (*paymentprovider.PayoutResult, error) {
	f.createCalls++
	f.lastCreateReq = req
	if f.createErr != nil {
		return nil, f.createErr
	}
	if f.createResult != nil {
		return f.createResult, nil
	}
	return &paymentprovider.PayoutResult{
		ProviderPayoutID: "fake_po_1",
		Status:           "processing",
		Amount:           req.Amount,
		Currency:         req.Currency,
	}, nil
}

func (f *fakePayoutProvider) GetPayoutByReference(referenceID string) (*paymentprovider.PayoutResult, error) {
	f.lookupCalls++
	f.lastLookupRefs = append(f.lastLookupRefs, referenceID)
	if f.lookupErr != nil {
		return nil, f.lookupErr
	}
	if f.lookupResult != nil {
		return f.lookupResult, nil
	}
	return nil, apperrors.ErrProviderPayoutNotFound
}

func setupPayoutReconciliationDB(t *testing.T) {
	t.Helper()

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", uuid.NewString())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatalf("open sqlite test database: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get underlying sql.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })

	if err := db.AutoMigrate(
		&models.Wallet{},
		&models.WalletTransaction{},
		&models.Payout{},
		&models.PaymentTransaction{},
		&models.PayoutMethod{},
	); err != nil {
		t.Fatalf("auto-migrate test schema: %v", err)
	}

	previous := postgres.DB
	postgres.DB = db
	t.Cleanup(func() { postgres.DB = previous })
}

// seedWithdrawableUser creates a user wallet with balanceMinor reserved-free
// balance plus one verified payout method for the fake provider.
func seedWithdrawableUser(t *testing.T, balanceMinor int64) (uuid.UUID, uuid.UUID) {
	t.Helper()

	userID := uuid.New()
	if err := postgres.DB.Create(&models.Wallet{
		UserID:                userID,
		AvailableBalanceMinor: balanceMinor,
		Currency:              "INR",
	}).Error; err != nil {
		t.Fatalf("seed wallet: %v", err)
	}

	providerMethodID := "fake_fa_" + userID.String()[:8]
	method := &models.PayoutMethod{
		UserID:           userID,
		Purpose:          models.PayoutMethodPurposePayout,
		Type:             "bank_account",
		Provider:         fakeProviderName,
		ProviderMethodID: &providerMethodID,
		Status:           models.PayoutMethodStatusVerified,
	}
	if err := postgres.DB.Create(method).Error; err != nil {
		t.Fatalf("seed payout method: %v", err)
	}
	return userID, method.ID
}

// seedHeldPayout reproduces the state the sync path leaves behind after an
// unknown provider outcome: debit committed, payout parked, no re-credit.
func seedHeldPayout(t *testing.T, userID uuid.UUID, amountMinor int64, age time.Duration) *models.Payout {
	t.Helper()

	wallet := onlyWallet(t, userID)
	if err := postgres.DB.Model(&models.Wallet{}).Where("id = ?", wallet.ID).
		Updates(map[string]interface{}{
			"available_balance_minor": wallet.AvailableBalanceMinor - amountMinor,
			"total_withdrawn_minor":   wallet.TotalWithdrawnMinor + amountMinor,
		}).Error; err != nil {
		t.Fatalf("debit wallet: %v", err)
	}
	if err := postgres.DB.Create(&models.WalletTransaction{
		WalletID:          wallet.ID,
		UserID:            userID,
		Type:              models.WalletTxTypeDebit,
		AmountMinor:       -amountMinor,
		BalanceAfterMinor: wallet.AvailableBalanceMinor - amountMinor,
		Currency:          "INR",
		Description:       "Wallet withdrawal",
		IdempotencyKey:    "held-debit-" + uuid.NewString(),
	}).Error; err != nil {
		t.Fatalf("seed debit ledger row: %v", err)
	}

	payout := &models.Payout{
		UserID:             userID,
		Source:             models.PayoutSourceWalletWithdrawal,
		PayoutMethodID:     uuid.New(),
		Provider:           fakeProviderName,
		Amount:             amountMinor,
		Currency:           "INR",
		SettlementAmount:   amountMinor,
		SettlementCurrency: "INR",
		Status:             models.PayoutStatusReconciliationRequired,
		FailureReason:      "provider outcome unknown: timeout",
		IdempotencyKey:     "held-" + uuid.NewString(),
		CreatedAt:          time.Now().Add(-age),
	}
	if err := postgres.DB.Create(payout).Error; err != nil {
		t.Fatalf("seed held payout: %v", err)
	}
	return payout
}

func withdrawalBody(amountRupees float64, methodID uuid.UUID, key string) walletdto.RequestWithdrawalBody {
	return walletdto.RequestWithdrawalBody{
		Amount:         amountRupees,
		PayoutMethodID: methodID.String(),
		IdempotencyKey: key,
	}
}

func onlyWallet(t *testing.T, userID uuid.UUID) models.Wallet {
	t.Helper()
	var w models.Wallet
	if err := postgres.DB.Where("user_id = ?", userID).First(&w).Error; err != nil {
		t.Fatalf("load wallet: %v", err)
	}
	return w
}

func onlyPayout(t *testing.T, userID uuid.UUID) models.Payout {
	t.Helper()
	var payouts []models.Payout
	if err := postgres.DB.Where("user_id = ?", userID).Find(&payouts).Error; err != nil {
		t.Fatalf("load payouts: %v", err)
	}
	if len(payouts) != 1 {
		t.Fatalf("expected exactly 1 payout for user, got %d", len(payouts))
	}
	return payouts[0]
}

func countPayouts(t *testing.T, userID uuid.UUID) int64 {
	t.Helper()
	var n int64
	if err := postgres.DB.Model(&models.Payout{}).Where("user_id = ?", userID).Count(&n).Error; err != nil {
		t.Fatalf("count payouts: %v", err)
	}
	return n
}

func countReversalEntries(t *testing.T, userID uuid.UUID) int64 {
	t.Helper()
	var n int64
	if err := postgres.DB.Model(&models.WalletTransaction{}).
		Where("user_id = ? AND type = ?", userID, models.WalletTxTypeWithdrawalFailed).
		Count(&n).Error; err != nil {
		t.Fatalf("count reversal entries: %v", err)
	}
	return n
}

// ---------------------------------------------------------------------------
// (a) timeout / transport error after the request was sent
// ---------------------------------------------------------------------------

func TestRequestWithdrawal_UnknownOutcomeParksPayoutAndHoldsFunds(t *testing.T) {
	setupPayoutReconciliationDB(t)

	const amountMinor int64 = 5000000
	userID, methodID := seedWithdrawableUser(t, amountMinor)

	fake := &fakePayoutProvider{
		createErr: &paymentprovider.ProviderOutcomeUnknownError{
			Provider:    fakeProviderName,
			Reason:      "timeout waiting for response",
			RequestSent: true,
			Err:         context.DeadlineExceeded,
		},
	}
	svc := NewWalletWithdrawalService(&config.Config{}, fake)

	resp, err := svc.RequestWithdrawal(userID.String(), withdrawalBody(50000, methodID, "wd-timeout-1"))

	if resp != nil {
		t.Fatalf("unknown provider outcome must not return a success response: %+v", resp)
	}
	if !errors.Is(err, apperrors.ErrWDReconciliationRequired) {
		t.Fatalf("unknown outcome must surface ErrWDReconciliationRequired, got: %v", err)
	}

	payout := onlyPayout(t, userID)
	if payout.Status != models.PayoutStatusReconciliationRequired {
		t.Fatalf("payout status = %s, want %s", payout.Status, models.PayoutStatusReconciliationRequired)
	}
	if payout.FailureReason == "" {
		t.Fatal("payout must record why it needs reconciliation")
	}

	wallet := onlyWallet(t, userID)
	if wallet.AvailableBalanceMinor != 0 {
		t.Fatalf("wallet must stay debited (available=%d), a re-credit here is a double payout",
			wallet.AvailableBalanceMinor)
	}
	if wallet.TotalWithdrawnMinor != amountMinor {
		t.Fatalf("total_withdrawn_minor = %d, want %d", wallet.TotalWithdrawnMinor, amountMinor)
	}
	if n := countReversalEntries(t, userID); n != 0 {
		t.Fatalf("unknown outcome must not write a withdrawal_failed entry, got %d", n)
	}
}

// An unknown outcome that provably never left our process (dial failure) is
// safe to compensate: nothing reached the provider.
func TestRequestWithdrawal_UnknownOutcomeNeverSentCompensates(t *testing.T) {
	setupPayoutReconciliationDB(t)

	const amountMinor int64 = 5000000
	userID, methodID := seedWithdrawableUser(t, amountMinor)

	fake := &fakePayoutProvider{
		createErr: &paymentprovider.ProviderOutcomeUnknownError{
			Provider:    fakeProviderName,
			Reason:      "dial tcp: connection refused",
			RequestSent: false,
			Err:         errors.New("connection refused"),
		},
	}
	svc := NewWalletWithdrawalService(&config.Config{}, fake)

	if _, err := svc.RequestWithdrawal(userID.String(), withdrawalBody(50000, methodID, "wd-never-sent-1")); err == nil {
		t.Fatal("withdrawal must report a failure when the provider call fails")
	}

	payout := onlyPayout(t, userID)
	if payout.Status != models.PayoutStatusFailed {
		t.Fatalf("payout status = %s, want failed (nothing was sent)", payout.Status)
	}
	wallet := onlyWallet(t, userID)
	if wallet.AvailableBalanceMinor != amountMinor {
		t.Fatalf("available balance = %d, want %d refunded", wallet.AvailableBalanceMinor, amountMinor)
	}
	if wallet.TotalWithdrawnMinor != 0 {
		t.Fatalf("total_withdrawn_minor = %d, want 0", wallet.TotalWithdrawnMinor)
	}
	if n := countReversalEntries(t, userID); n != 1 {
		t.Fatalf("want exactly 1 reversal entry, got %d", n)
	}
}

// ---------------------------------------------------------------------------
// (b) definite rejection (provider answered 4xx) → compensate as before
// ---------------------------------------------------------------------------

func TestRequestWithdrawal_DefiniteRejectionCompensates(t *testing.T) {
	setupPayoutReconciliationDB(t)

	const amountMinor int64 = 5000000
	userID, methodID := seedWithdrawableUser(t, amountMinor)

	fake := &fakePayoutProvider{
		createErr: &paymentprovider.ProviderRejectionError{
			Provider:   fakeProviderName,
			StatusCode: 400,
			Message:    `{"error":{"description":"insufficient funds in source account"}}`,
		},
	}
	svc := NewWalletWithdrawalService(&config.Config{}, fake)

	resp, err := svc.RequestWithdrawal(userID.String(), withdrawalBody(50000, methodID, "wd-rejected-1"))

	if resp != nil {
		t.Fatalf("rejected withdrawal must not return a response: %+v", resp)
	}
	if !errors.Is(err, apperrors.ErrWDProviderFailed) {
		t.Fatalf("definite rejection must surface ErrWDProviderFailed, got: %v", err)
	}

	payout := onlyPayout(t, userID)
	if payout.Status != models.PayoutStatusFailed {
		t.Fatalf("payout status = %s, want failed", payout.Status)
	}
	wallet := onlyWallet(t, userID)
	if wallet.AvailableBalanceMinor != amountMinor {
		t.Fatalf("available balance = %d, want %d after compensation", wallet.AvailableBalanceMinor, amountMinor)
	}
	if wallet.TotalWithdrawnMinor != 0 {
		t.Fatalf("total_withdrawn_minor = %d, want 0", wallet.TotalWithdrawnMinor)
	}
	if n := countReversalEntries(t, userID); n != 1 {
		t.Fatalf("want exactly 1 reversal entry, got %d", n)
	}
}

// ---------------------------------------------------------------------------
// (c) reconciliation by provider lookup
// ---------------------------------------------------------------------------

func TestReconcileUnknownPayouts_ProviderHasNoPayoutCompensatesOnce(t *testing.T) {
	setupPayoutReconciliationDB(t)

	const amountMinor int64 = 5000000
	userID, _ := seedWithdrawableUser(t, amountMinor)
	payout := seedHeldPayout(t, userID, amountMinor, 20*time.Minute)

	fake := &fakePayoutProvider{lookupErr: apperrors.ErrProviderPayoutNotFound}
	svc := NewPayoutReconciliationService(fake)

	resolved, err := svc.ReconcileUnknownPayouts(10 * time.Minute)
	if err != nil {
		t.Fatalf("reconcile must not fail on a conclusive 'no payout' answer: %v", err)
	}
	if resolved != 1 {
		t.Fatalf("resolved = %d, want 1", resolved)
	}
	if len(fake.lastLookupRefs) != 1 || fake.lastLookupRefs[0] != payout.ID.String() {
		t.Fatalf("lookup must use our payout id as reference_id, got %v", fake.lastLookupRefs)
	}

	var got models.Payout
	if err := postgres.DB.Where("id = ?", payout.ID).First(&got).Error; err != nil {
		t.Fatalf("reload payout: %v", err)
	}
	if got.Status != models.PayoutStatusFailed {
		t.Fatalf("payout status = %s, want failed", got.Status)
	}
	wallet := onlyWallet(t, userID)
	if wallet.AvailableBalanceMinor != amountMinor {
		t.Fatalf("available balance = %d, want %d refunded", wallet.AvailableBalanceMinor, amountMinor)
	}

	// Second run: the payout is no longer reconciliation_required → no new credit.
	if _, err := svc.ReconcileUnknownPayouts(10 * time.Minute); err != nil {
		t.Fatalf("second reconcile: %v", err)
	}
	if w := onlyWallet(t, userID); w.AvailableBalanceMinor != amountMinor {
		t.Fatalf("second reconcile re-credited the wallet: available=%d", w.AvailableBalanceMinor)
	}
	if n := countReversalEntries(t, userID); n != 1 {
		t.Fatalf("want exactly 1 reversal entry after two reconciliations, got %d", n)
	}
}

func TestReconcileUnknownPayouts_ProviderProcessedMarksPaidWithoutCredit(t *testing.T) {
	setupPayoutReconciliationDB(t)

	const amountMinor int64 = 5000000
	userID, _ := seedWithdrawableUser(t, amountMinor)
	payout := seedHeldPayout(t, userID, amountMinor, 20*time.Minute)

	fake := &fakePayoutProvider{lookupResult: &paymentprovider.PayoutResult{
		ProviderPayoutID: "fake_po_processed",
		Status:           "paid",
		Amount:           amountMinor,
		Currency:         "INR",
	}}

	resolved, err := NewPayoutReconciliationService(fake).ReconcileUnknownPayouts(10 * time.Minute)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if resolved != 1 {
		t.Fatalf("resolved = %d, want 1", resolved)
	}

	var got models.Payout
	if err := postgres.DB.Where("id = ?", payout.ID).First(&got).Error; err != nil {
		t.Fatalf("reload payout: %v", err)
	}
	if got.Status != models.PayoutStatusPaid {
		t.Fatalf("payout status = %s, want paid", got.Status)
	}
	if got.ProviderPayoutID == nil || *got.ProviderPayoutID != "fake_po_processed" {
		t.Fatalf("reconciliation must store the provider payout id, got %v", got.ProviderPayoutID)
	}
	wallet := onlyWallet(t, userID)
	if wallet.AvailableBalanceMinor != 0 {
		t.Fatalf("processed payout must NOT be re-credited, available=%d", wallet.AvailableBalanceMinor)
	}
	if n := countReversalEntries(t, userID); n != 0 {
		t.Fatalf("processed payout must not write a reversal entry, got %d", n)
	}
}

func TestReconcileUnknownPayouts_ProviderStillProcessingKeepsFundsHeld(t *testing.T) {
	setupPayoutReconciliationDB(t)

	const amountMinor int64 = 5000000
	userID, _ := seedWithdrawableUser(t, amountMinor)
	payout := seedHeldPayout(t, userID, amountMinor, 20*time.Minute)

	fake := &fakePayoutProvider{lookupResult: &paymentprovider.PayoutResult{
		ProviderPayoutID: "fake_po_inflight",
		Status:           "processing",
		Amount:           amountMinor,
		Currency:         "INR",
	}}

	if _, err := NewPayoutReconciliationService(fake).ReconcileUnknownPayouts(10 * time.Minute); err != nil {
		t.Fatalf("reconcile: %v", err)
	}

	var got models.Payout
	if err := postgres.DB.Where("id = ?", payout.ID).First(&got).Error; err != nil {
		t.Fatalf("reload payout: %v", err)
	}
	if got.Status != models.PayoutStatusProcessing {
		t.Fatalf("payout status = %s, want processing", got.Status)
	}
	if w := onlyWallet(t, userID); w.AvailableBalanceMinor != 0 {
		t.Fatalf("in-flight payout must stay reserved, available=%d", w.AvailableBalanceMinor)
	}
}

func TestReconcileUnknownPayouts_LookupFailureDoesNotCompensate(t *testing.T) {
	setupPayoutReconciliationDB(t)

	const amountMinor int64 = 5000000
	userID, _ := seedWithdrawableUser(t, amountMinor)
	payout := seedHeldPayout(t, userID, amountMinor, 20*time.Minute)

	fake := &fakePayoutProvider{lookupErr: errors.New("razorpayx HTTP 503: unavailable")}

	resolved, err := NewPayoutReconciliationService(fake).ReconcileUnknownPayouts(10 * time.Minute)
	if err != nil {
		t.Fatalf("reconcile must swallow transient lookup failures, got: %v", err)
	}
	if resolved != 0 {
		t.Fatalf("resolved = %d, want 0", resolved)
	}

	var got models.Payout
	if err := postgres.DB.Where("id = ?", payout.ID).First(&got).Error; err != nil {
		t.Fatalf("reload payout: %v", err)
	}
	if got.Status != models.PayoutStatusReconciliationRequired {
		t.Fatalf("payout must stay reconciliation_required on a lookup failure, got %s", got.Status)
	}
	if w := onlyWallet(t, userID); w.AvailableBalanceMinor != 0 {
		t.Fatalf("lookup failure must not re-credit the wallet, available=%d", w.AvailableBalanceMinor)
	}
}

func TestReconcileUnknownPayouts_SkipsPayoutsYoungerThanWindow(t *testing.T) {
	setupPayoutReconciliationDB(t)

	const amountMinor int64 = 5000000
	userID, _ := seedWithdrawableUser(t, amountMinor)
	payout := seedHeldPayout(t, userID, amountMinor, time.Minute)

	fake := &fakePayoutProvider{lookupErr: apperrors.ErrProviderPayoutNotFound}

	resolved, err := NewPayoutReconciliationService(fake).ReconcileUnknownPayouts(10 * time.Minute)
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if resolved != 0 {
		t.Fatalf("resolved = %d, want 0 (payout is younger than the window)", resolved)
	}
	if fake.lookupCalls != 0 {
		t.Fatalf("young payouts must not be looked up yet, lookup calls = %d", fake.lookupCalls)
	}
	if w := onlyWallet(t, userID); w.AvailableBalanceMinor != 0 {
		t.Fatalf("young payout must stay reserved, available=%d", w.AvailableBalanceMinor)
	}
	_ = payout
}

// ---------------------------------------------------------------------------
// (e) no double-spend while a payout is RECONCILIATION_REQUIRED
// ---------------------------------------------------------------------------

func TestRequestWithdrawal_CannotDoubleSpendWhileReconciliationPending(t *testing.T) {
	setupPayoutReconciliationDB(t)

	const amountMinor int64 = 5000000
	userID, methodID := seedWithdrawableUser(t, amountMinor)

	fake := &fakePayoutProvider{createErr: &paymentprovider.ProviderOutcomeUnknownError{
		Provider:    fakeProviderName,
		Reason:      "timeout waiting for response",
		RequestSent: true,
	}}
	svc := NewWalletWithdrawalService(&config.Config{}, fake)

	if _, err := svc.RequestWithdrawal(userID.String(), withdrawalBody(50000, methodID, "wd-hold-1")); !errors.Is(err, apperrors.ErrWDReconciliationRequired) {
		t.Fatalf("first withdrawal must park for reconciliation, got: %v", err)
	}

	// A second withdrawal for the same money, with a fresh idempotency key, must
	// not be able to spend the reserved (possibly already paid out) funds.
	resp, err := svc.RequestWithdrawal(userID.String(), withdrawalBody(50000, methodID, "wd-hold-2"))
	if resp != nil {
		t.Fatalf("second withdrawal must not succeed while a payout is unreconciled: %+v", resp)
	}
	if !errors.Is(err, apperrors.ErrWDInsufficient) {
		t.Fatalf("second withdrawal must fail with ErrWDInsufficient, got: %v", err)
	}
	if n := countPayouts(t, userID); n != 1 {
		t.Fatalf("payout rows = %d, want 1 (no second payout row)", n)
	}
	if w := onlyWallet(t, userID); w.AvailableBalanceMinor != 0 {
		t.Fatalf("available balance = %d, want 0", w.AvailableBalanceMinor)
	}
}

// The compensation helper must refuse to reverse a payout the provider already
// paid: a late "failed" signal for a paid payout is still a paid payout.
func TestCompensatePayoutDebit_RefusesToReversePaidPayout(t *testing.T) {
	setupPayoutReconciliationDB(t)

	const amountMinor int64 = 5000000
	userID := uuid.New()
	if err := postgres.DB.Create(&models.Wallet{
		UserID:                userID,
		AvailableBalanceMinor: 0,
		TotalWithdrawnMinor:   amountMinor,
		Currency:              "INR",
	}).Error; err != nil {
		t.Fatalf("seed wallet: %v", err)
	}

	payout := &models.Payout{
		UserID:             userID,
		Source:             models.PayoutSourceWalletWithdrawal,
		PayoutMethodID:     uuid.New(),
		Provider:           fakeProviderName,
		Amount:             amountMinor,
		Currency:           "INR",
		SettlementAmount:   amountMinor,
		SettlementCurrency: "INR",
		Status:             models.PayoutStatusPaid,
		IdempotencyKey:     "paid-" + uuid.NewString(),
	}
	if err := postgres.DB.Create(payout).Error; err != nil {
		t.Fatalf("seed paid payout: %v", err)
	}

	if err := compensatePayoutDebit(payout.ID, "provider reported failure late"); err != nil {
		t.Fatalf("compensation of a paid payout must be a no-op, got error: %v", err)
	}

	if w := onlyWallet(t, userID); w.AvailableBalanceMinor != 0 {
		t.Fatalf("paid payout was re-credited: available=%d", w.AvailableBalanceMinor)
	}
	var got models.Payout
	if err := postgres.DB.Where("id = ?", payout.ID).First(&got).Error; err != nil {
		t.Fatalf("reload payout: %v", err)
	}
	if got.Status != models.PayoutStatusPaid {
		t.Fatalf("paid payout status = %s, want paid", got.Status)
	}
	if n := countReversalEntries(t, userID); n != 0 {
		t.Fatalf("paid payout must not get a reversal entry, got %d", n)
	}
}

// ---------------------------------------------------------------------------
// (d) adapter without a RazorpayX source account → compensate, never park
// ---------------------------------------------------------------------------

// PAY-001 follow-up: with no RazorpayX account number the adapter refuses the
// payout locally and nothing reaches the provider. The withdrawal must therefore
// return the reserved debit to the wallet instead of parking the payout in
// reconciliation_required (where only a human would ever clear it).
func TestRequestWithdrawal_UnconfiguredRazorpayXAccountCompensates(t *testing.T) {
	setupPayoutReconciliationDB(t)

	const amountMinor int64 = 5000000
	userID, methodID := seedWithdrawableUser(t, amountMinor)

	client, err := razorpay.NewClient("rzp_test_key", "rzp_test_secret")
	if err != nil {
		t.Fatalf("new razorpay client: %v", err)
	}
	// NewAdapter (not NewAdapterWithPayouts): no RazorpayX source account configured.
	adapter := razorpay.NewAdapter(client)
	_, unconfiguredErr := adapter.CreatePayout(paymentprovider.PayoutRequest{
		Amount:                amountMinor,
		Currency:              "INR",
		ProviderFundAccountID: "fa_1",
	})
	if unconfiguredErr == nil {
		t.Fatal("unconfigured razorpay adapter must refuse the payout")
	}

	svc := NewWalletWithdrawalService(&config.Config{}, &fakePayoutProvider{createErr: unconfiguredErr})

	resp, err := svc.RequestWithdrawal(userID.String(), withdrawalBody(50000, methodID, "wd-unconfigured-1"))
	if resp != nil {
		t.Fatalf("refused withdrawal must not return a response: %+v", resp)
	}
	if !errors.Is(err, apperrors.ErrWDProviderFailed) {
		t.Fatalf("unconfigured provider must compensate (ErrWDProviderFailed), got: %v", err)
	}
	if errors.Is(err, apperrors.ErrWDReconciliationRequired) {
		t.Fatal("a request that was never sent must not be parked for reconciliation")
	}

	payout := onlyPayout(t, userID)
	if payout.Status != models.PayoutStatusFailed {
		t.Fatalf("payout status = %s, want failed (nothing was sent)", payout.Status)
	}
	wallet := onlyWallet(t, userID)
	if wallet.AvailableBalanceMinor != amountMinor {
		t.Fatalf("available balance = %d, want %d refunded", wallet.AvailableBalanceMinor, amountMinor)
	}
	if wallet.TotalWithdrawnMinor != 0 {
		t.Fatalf("total_withdrawn_minor = %d, want 0", wallet.TotalWithdrawnMinor)
	}
	if n := countReversalEntries(t, userID); n != 1 {
		t.Fatalf("want exactly 1 reversal entry, got %d", n)
	}
}

// ---------------------------------------------------------------------------
// (e) stuck-payout alerting
// ---------------------------------------------------------------------------

// PAY-001 follow-up: a payout the reconciliation lookup cannot settle for over
// 24h must shout in the log so alerting can fire; a fresh one must stay quiet.
func TestAlertStuckPayouts_LogsCriticalForPayoutsStuckOver24h(t *testing.T) {
	setupPayoutReconciliationDB(t)

	const amountMinor int64 = 5000000
	userID, _ := seedWithdrawableUser(t, 2*amountMinor)
	stuck := seedHeldPayout(t, userID, amountMinor, 25*time.Hour)
	fresh := seedHeldPayout(t, userID, amountMinor, time.Hour)

	var buf bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(previous) })

	NewPayoutReconciliationService(&fakePayoutProvider{}).AlertStuckPayouts()

	out := buf.String()
	if !strings.Contains(out, "CRITICAL") || !strings.Contains(out, stuck.ID.String()) {
		t.Fatalf("payout stuck over 24h must produce a CRITICAL line containing its id, log was:\n%s", out)
	}
	if strings.Contains(out, fresh.ID.String()) {
		t.Fatalf("a payout younger than 24h must not be alerted on, log was:\n%s", out)
	}
}
