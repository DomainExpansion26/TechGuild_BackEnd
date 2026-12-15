package service

import (
	"testing"

	"github.com/google/uuid"

	"techguild-backend/config"
	"techguild-backend/database/postgres"
	"techguild-backend/integrations/paymentprovider"
	"techguild-backend/models"
	paymentsdto "techguild-backend/modules/payments/dto"
)

// PAY-103: an unset rate keeps the 500 bps default; an explicit 0% stays 0.
func TestResolveProcessingFeeBps(t *testing.T) {
	zero := int64(0)
	sixHundred := int64(600)

	cases := []struct {
		name string
		in   *int64
		want int64
	}{
		{"unset keeps the 500 bps default", nil, 500},
		{"explicit 0% is preserved", &zero, 0},
		{"configured value is used", &sixHundred, 600},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolveProcessingFeeBps(tc.in); got != tc.want {
				t.Fatalf("resolveProcessingFeeBps(%v) = %d, want %d", tc.in, got, tc.want)
			}
		})
	}
}

func seedFundingPaymentMethod(t *testing.T, userID uuid.UUID) {
	t.Helper()
	if err := postgres.DB.Create(&models.ClientPaymentMethod{
		ID:                uuid.New(),
		UserID:            userID,
		PaymentCustomerID: uuid.New(),
		Provider:          "mock",
		ProviderMethodID:  "pm_" + uuid.NewString(),
		Type:              models.ClientPaymentMethodTypeCard,
		Status:            models.ClientPaymentMethodStatusActive,
	}).Error; err != nil {
		t.Fatalf("seed payment method: %v", err)
	}
}

// fundMilestoneWithRates funds one agreed milestone through the mock provider
// and returns the persisted fee split.
func fundMilestoneWithRates(t *testing.T, cfg *config.Config, clientID uuid.UUID) *models.MilestonePayment {
	t.Helper()

	quest, ms := seedFundingQuestWithMilestone(t, clientID)
	seedFundingPaymentMethod(t, clientID)

	svc := NewMilestoneFundingService(cfg, paymentprovider.NewMockPaymentProvider())
	if _, err := svc.FundMilestone(clientID.String(), quest.ID.String(), ms.ID.String(),
		paymentsdto.FundMilestoneBody{IdempotencyKey: "fund-" + uuid.NewString()}); err != nil {
		t.Fatalf("FundMilestone: %v", err)
	}

	var mp models.MilestonePayment
	if err := postgres.DB.Where("quest_milestone_id = ?", ms.ID).First(&mp).Error; err != nil {
		t.Fatalf("load milestone payment: %v", err)
	}
	return &mp
}

func TestFundMilestone_FeeRateDefaultsAndExplicitZero(t *testing.T) {
	setupFundingIdemTestDB(t)
	// The activity log is best-effort; provide its table so the success path runs fully.
	if err := postgres.DB.AutoMigrate(&models.QuestActivity{}); err != nil {
		t.Fatalf("migrate quest activity: %v", err)
	}

	// Unset (nil) keeps the historical 5% + 5% default — the default path is unchanged.
	unset := fundMilestoneWithRates(t, &config.Config{}, uuid.New())
	if unset.ClientFeeRateBps != 500 || unset.FreelancerFeeRateBps != 500 {
		t.Fatalf("unset rates = (%d, %d), want (500, 500)", unset.ClientFeeRateBps, unset.FreelancerFeeRateBps)
	}
	if unset.ClientChargedMinor != 1_050_000 || unset.FreelancerNetMinor != 950_000 {
		t.Fatalf("unset split = (charged %d, net %d), want (1050000, 950000)",
			unset.ClientChargedMinor, unset.FreelancerNetMinor)
	}

	// A deliberate 0% is preserved on both sides.
	zero := int64(0)
	explicit := fundMilestoneWithRates(t,
		&config.Config{ClientProcessingFeeBps: &zero, FreelancerProcessingFeeBps: &zero}, uuid.New())
	if explicit.ClientFeeRateBps != 0 || explicit.FreelancerFeeRateBps != 0 {
		t.Fatalf("explicit 0 rates = (%d, %d), want (0, 0)", explicit.ClientFeeRateBps, explicit.FreelancerFeeRateBps)
	}
	if explicit.ClientFeeMinor != 0 || explicit.FreelancerFeeMinor != 0 {
		t.Fatalf("explicit 0 fees = (%d, %d), want (0, 0)", explicit.ClientFeeMinor, explicit.FreelancerFeeMinor)
	}
	if explicit.ClientChargedMinor != 1_000_000 || explicit.FreelancerNetMinor != 1_000_000 {
		t.Fatalf("explicit 0 split = (charged %d, net %d), want (1000000, 1000000)",
			explicit.ClientChargedMinor, explicit.FreelancerNetMinor)
	}
}
