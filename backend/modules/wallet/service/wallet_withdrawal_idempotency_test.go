package service

import (
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"techguild-backend/apperrors"
	"techguild-backend/config"
	"techguild-backend/database/postgres"
	"techguild-backend/integrations/paymentprovider"
	"techguild-backend/models"
	walletdto "techguild-backend/modules/wallet/dto"
)

// SEC-003 Part A regression: withdrawal idempotency lookups must be scoped to
// the calling user. A user presenting ANOTHER user's idempotency key must never
// receive that user's payout data (amount, status, provider IDs, wallet
// balance); the owner replaying their own key must still get the idempotent
// response.

func setupWithdrawalIdemTestDB(t *testing.T) {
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

func TestRequestWithdrawal_OwnerReplayReturnsIdempotentResponse(t *testing.T) {
	setupWithdrawalIdemTestDB(t)

	userA := uuid.New()
	payout := &models.Payout{
		UserID:             userA,
		Source:             models.PayoutSourceWalletWithdrawal,
		PayoutMethodID:     uuid.New(),
		Provider:           "mock",
		Amount:             5000000,
		Currency:           "INR",
		SettlementAmount:   5000000,
		SettlementCurrency: "INR",
		Status:             models.PayoutStatusPaid,
		IdempotencyKey:     "wd-shared-key-1",
	}
	if err := postgres.DB.Create(payout).Error; err != nil {
		t.Fatalf("seed payout: %v", err)
	}
	if err := postgres.DB.Create(&models.Wallet{
		UserID:                userA,
		AvailableBalanceMinor: 1234500,
		Currency:              "INR",
	}).Error; err != nil {
		t.Fatalf("seed wallet: %v", err)
	}

	svc := NewWalletWithdrawalService(&config.Config{}, nil)

	resp, err := svc.RequestWithdrawal(userA.String(), walletReqBody("wd-shared-key-1"))
	if err != nil {
		t.Fatalf("owner replay must return the idempotent response, got error: %v", err)
	}
	if resp == nil {
		t.Fatal("owner replay must return a response")
	}
	if resp.PayoutID != payout.ID.String() {
		t.Fatalf("owner replay must return the original payout, got %s want %s", resp.PayoutID, payout.ID)
	}
	if resp.AmountMinor != 5000000 {
		t.Fatalf("owner replay must return the original amount, got %d", resp.AmountMinor)
	}
}

func TestRequestWithdrawal_ForeignKeyReturnsNoOtherUsersData(t *testing.T) {
	setupWithdrawalIdemTestDB(t)

	userA := uuid.New()
	userB := uuid.New()
	payout := &models.Payout{
		UserID:             userA,
		Source:             models.PayoutSourceWalletWithdrawal,
		PayoutMethodID:     uuid.New(),
		Provider:           "mock",
		Amount:             5000000,
		Currency:           "INR",
		SettlementAmount:   5000000,
		SettlementCurrency: "INR",
		Status:             models.PayoutStatusPaid,
		IdempotencyKey:     "wd-shared-key-1",
	}
	if err := postgres.DB.Create(payout).Error; err != nil {
		t.Fatalf("seed payout: %v", err)
	}
	// A's wallet balance must never reach B through an idempotency-key lookup.
	if err := postgres.DB.Create(&models.Wallet{
		UserID:                userA,
		AvailableBalanceMinor: 1234500,
		Currency:              "INR",
	}).Error; err != nil {
		t.Fatalf("seed wallet: %v", err)
	}

	svc := NewWalletWithdrawalService(&config.Config{}, nil)

	resp, err := svc.RequestWithdrawal(userB.String(), walletReqBody("wd-shared-key-1"))

	if resp != nil {
		if resp.PayoutID == payout.ID.String() {
			t.Fatal("user B must not receive user A's payout id via a colliding idempotency key")
		}
		if resp.AmountMinor == 5000000 || resp.WalletAvailableBalanceMinor == 1234500 {
			t.Fatalf("user B must not receive user A's amounts/balance: %+v", resp)
		}
		t.Fatalf("user B presenting user A's key must be treated as a fresh request, got response: %+v", resp)
	}
	if err == nil {
		t.Fatal("user B presenting user A's key must not receive a response containing user A's data")
	}
	// Fresh-request behavior: user B has no wallet, so the flow must fail like
	// any fresh withdrawal for a wallet-less user — with no A data anywhere.
	if !errors.Is(err, apperrors.ErrWDWalletNotFound) {
		t.Fatalf("user B must get fresh-request behavior (wallet not found), got: %v", err)
	}
}

func walletReqBody(key string) walletdto.RequestWithdrawalBody {
	return walletdto.RequestWithdrawalBody{
		Amount:         500,
		PayoutMethodID: uuid.NewString(),
		IdempotencyKey: key,
	}
}

// SEC-003 Part A: idempotency_key is globally unique (uniq_payout_idem). When
// another user's flow actually reaches the insert with a colliding key, the
// service must return a safe conflict error — not a 500, and never any data
// belonging to the key's original owner.
func TestRequestWithdrawal_ForeignKeyCollisionReturnsSafeConflict(t *testing.T) {
	setupWithdrawalIdemTestDB(t)

	userA := uuid.New()
	if err := postgres.DB.Create(&models.Payout{
		UserID:             userA,
		Source:             models.PayoutSourceWalletWithdrawal,
		PayoutMethodID:     uuid.New(),
		Provider:           "mock",
		Amount:             5000000,
		Currency:           "INR",
		SettlementAmount:   5000000,
		SettlementCurrency: "INR",
		Status:             models.PayoutStatusPaid,
		IdempotencyKey:     "wd-shared-key-1",
	}).Error; err != nil {
		t.Fatalf("seed payout: %v", err)
	}

	userB := uuid.New()
	if err := postgres.DB.Create(&models.Wallet{
		UserID:                userB,
		AvailableBalanceMinor: 10000000,
		Currency:              "INR",
	}).Error; err != nil {
		t.Fatalf("seed wallet: %v", err)
	}
	providerMethodID := "mock_fa_B"
	method := &models.PayoutMethod{
		ID:               uuid.New(),
		UserID:           userB,
		Purpose:          models.PayoutMethodPurposePayout,
		Type:             "bank_account",
		Provider:         "mock",
		ProviderMethodID: &providerMethodID,
		Status:           models.PayoutMethodStatusVerified,
	}
	if err := postgres.DB.Create(method).Error; err != nil {
		t.Fatalf("seed payout method: %v", err)
	}

	svc := NewWalletWithdrawalService(&config.Config{}, paymentprovider.NewMockPaymentProvider())

	body := walletReqBody("wd-shared-key-1")
	body.PayoutMethodID = method.ID.String()
	resp, err := svc.RequestWithdrawal(userB.String(), body)

	if resp != nil {
		t.Fatalf("colliding key must not produce a response: %+v", resp)
	}
	if !errors.Is(err, apperrors.ErrIdempotencyKeyConflict) {
		t.Fatalf("colliding insert must return ErrIdempotencyKeyConflict, got: %v", err)
	}
}
