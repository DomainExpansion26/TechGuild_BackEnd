package service

import (
	"testing"

	"github.com/google/uuid"

	"techguild-backend/database/postgres"
	"techguild-backend/integrations/paymentprovider"
	"techguild-backend/models"
	walletrepo "techguild-backend/modules/wallet/repository"
)

// PAY-102: a failed fund-account verification must persist the provider's
// failure reason on the payout_method row so support/ops can see why the
// destination was rejected. The success path must leave it empty.

func seedPay102PayoutMethod(t *testing.T, providerMethodID string, status models.PayoutMethodStatus) *models.PayoutMethod {
	t.Helper()

	method := &models.PayoutMethod{
		UserID:           uuid.New(),
		Purpose:          models.PayoutMethodPurposePayout,
		Type:             models.PayoutMethodTypeBank,
		Provider:         "razorpay",
		ProviderMethodID: &providerMethodID,
		Status:           status,
	}
	if err := postgres.DB.Create(method).Error; err != nil {
		t.Fatalf("seed payout method: %v", err)
	}
	return method
}

func pay102FundAccountEvent(eventType, fundAccountID, failureReason string) *paymentprovider.WebhookEvent {
	entity := map[string]any{"id": fundAccountID, "status": "failed"}
	if failureReason != "" {
		entity["failure_reason"] = failureReason
	}
	return &paymentprovider.WebhookEvent{
		Provider:  "razorpay",
		EventType: eventType,
		Raw: map[string]any{
			"payload": map[string]any{
				"fund_account": map[string]any{"entity": entity},
			},
		},
	}
}

func reloadPay102PayoutMethod(t *testing.T, id uuid.UUID) models.PayoutMethod {
	t.Helper()

	var reloaded models.PayoutMethod
	if err := postgres.DB.Where("id = ?", id).First(&reloaded).Error; err != nil {
		t.Fatalf("reload payout method: %v", err)
	}
	return reloaded
}

func TestFundAccountFailedWebhook_PersistsFailureReason(t *testing.T) {
	setupPayoutWebhookDB(t)
	method := seedPay102PayoutMethod(t, "fa_pay102_fail", models.PayoutMethodStatusPendingVerification)

	svc := NewWebhookService(nil, walletrepo.NewPayoutMethodRepository(), nil)
	event := pay102FundAccountEvent(
		"fund_account.validation.failed",
		"fa_pay102_fail",
		"account validation failed: beneficiary name mismatch",
	)
	if err := svc.handleFundAccountFailed(event); err != nil {
		t.Fatalf("handleFundAccountFailed: %v", err)
	}

	got := reloadPay102PayoutMethod(t, method.ID)
	if got.Status != models.PayoutMethodStatusFailed {
		t.Errorf("status = %q, want %q", got.Status, models.PayoutMethodStatusFailed)
	}
	if got.FailureReason == nil || *got.FailureReason != "account validation failed: beneficiary name mismatch" {
		t.Errorf("FailureReason = %v, want the provider reason persisted", got.FailureReason)
	}
}

func TestFundAccountVerifiedWebhook_LeavesFailureReasonEmpty(t *testing.T) {
	setupPayoutWebhookDB(t)
	method := seedPay102PayoutMethod(t, "fa_pay102_ok", models.PayoutMethodStatusPendingVerification)

	svc := NewWebhookService(nil, walletrepo.NewPayoutMethodRepository(), nil)
	event := pay102FundAccountEvent("fund_account.validation.completed", "fa_pay102_ok", "")
	if err := svc.handleFundAccountVerified(event); err != nil {
		t.Fatalf("handleFundAccountVerified: %v", err)
	}

	got := reloadPay102PayoutMethod(t, method.ID)
	if got.Status != models.PayoutMethodStatusVerified {
		t.Errorf("status = %q, want %q", got.Status, models.PayoutMethodStatusVerified)
	}
	if got.FailureReason != nil && *got.FailureReason != "" {
		t.Errorf("FailureReason = %q, want empty on the success path", *got.FailureReason)
	}
}
