package service

import (
	"fmt"
	"testing"

	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"techguild-backend/config"
	"techguild-backend/database/postgres"
	"techguild-backend/integrations/paymentprovider"
	"techguild-backend/models"
	walletdto "techguild-backend/modules/wallet/dto"
)

// PAY-102: AddPayoutMethod must not drop result.FailureReason. When the
// provider reports a failed validation, the reason is persisted on the row.

func setupPay102DB(t *testing.T) {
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

	if err := db.AutoMigrate(&models.PayoutMethod{}); err != nil {
		t.Fatalf("auto-migrate test schema: %v", err)
	}

	previous := postgres.DB
	postgres.DB = db
	t.Cleanup(func() { postgres.DB = previous })
}

func TestAddPayoutMethod_PersistsProviderFailureReason(t *testing.T) {
	setupPay102DB(t)

	userID := uuid.New().String()
	holder := "Ananya Sharma"
	// The mock provider fails validation for accounts starting with "9999"
	// and returns FailureReason "mock: account validation failed".
	accountNumber := "999912345678"
	ifsc := "HDFC0001234"

	req := walletdto.AddPayoutMethodRequest{
		Provider:      "razorpay",
		Type:          "bank",
		Purpose:       "payout",
		AccountHolder: &holder,
		AccountNumber: &accountNumber,
		IFSC:          &ifsc,
	}

	svc := NewPayoutMethodService(&config.Config{}, paymentprovider.NewMockPaymentProvider())
	if _, err := svc.AddPayoutMethod(userID, req); err != nil {
		t.Fatalf("AddPayoutMethod: %v", err)
	}

	var stored models.PayoutMethod
	if err := postgres.DB.Where("user_id = ?", userID).First(&stored).Error; err != nil {
		t.Fatalf("load payout method: %v", err)
	}
	if stored.Status != models.PayoutMethodStatusFailed {
		t.Errorf("status = %q, want %q", stored.Status, models.PayoutMethodStatusFailed)
	}
	if stored.FailureReason == nil || *stored.FailureReason == "" {
		t.Fatalf("FailureReason was dropped: %v, want the provider reason", stored.FailureReason)
	}
}

func TestAddPayoutMethod_VerifiedKeepsFailureReasonEmpty(t *testing.T) {
	setupPay102DB(t)

	userID := uuid.New().String()
	holder := "Ananya Sharma"
	accountNumber := "50100234567891"
	ifsc := "HDFC0001234"

	req := walletdto.AddPayoutMethodRequest{
		Provider:      "razorpay",
		Type:          "bank",
		Purpose:       "payout",
		AccountHolder: &holder,
		AccountNumber: &accountNumber,
		IFSC:          &ifsc,
	}

	svc := NewPayoutMethodService(&config.Config{}, paymentprovider.NewMockPaymentProvider())
	if _, err := svc.AddPayoutMethod(userID, req); err != nil {
		t.Fatalf("AddPayoutMethod: %v", err)
	}

	var stored models.PayoutMethod
	if err := postgres.DB.Where("user_id = ?", userID).First(&stored).Error; err != nil {
		t.Fatalf("load payout method: %v", err)
	}
	if stored.Status != models.PayoutMethodStatusVerified {
		t.Errorf("status = %q, want %q", stored.Status, models.PayoutMethodStatusVerified)
	}
	if stored.FailureReason != nil && *stored.FailureReason != "" {
		t.Errorf("FailureReason = %q, want empty for a verified method", *stored.FailureReason)
	}
}
