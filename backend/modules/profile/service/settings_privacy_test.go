package service

import (
	"testing"

	"techguild-backend/config"
	"techguild-backend/database/postgres"
	"techguild-backend/models"
	profiledto "techguild-backend/modules/profile/dto"
	"techguild-backend/utils"
)

func TestUpdatePrivacySettingsPersistsClientFlagsAndVisibility(t *testing.T) {
	setupIndividualCreateTestDB(t)

	accountType := models.AccountTypeClientAdmin
	user := models.User{
		FirstName:   "Client",
		LastName:    "Owner",
		Email:       "privacy-client@example.com",
		Status:      models.StatusActive,
		AccountType: &accountType,
	}
	if err := postgres.DB.Create(&user).Error; err != nil {
		t.Fatalf("seed client user: %v", err)
	}
	profile := models.ClientProfile{
		UserID:            user.ID,
		CompanyName:       "Privacy Client",
		PublicUrlSlug:     "privacy-client",
		ProfileVisibility: "public",
	}
	if err := postgres.DB.Create(&profile).Error; err != nil {
		t.Fatalf("seed client profile: %v", err)
	}

	svc := NewProfileService(&config.Config{})
	err := svc.UpdatePrivacySettings(user.ID.String(), profiledto.UpdatePrivacyRequest{
		ProfileVisibility:           "private",
		ShowReviewCount:             utils.Ptr(false),
		ShowCompanyDetails:          utils.Ptr(false),
		ShowProjectHistory:          utils.Ptr(false),
		FinancialDataVisibility:     utils.Ptr(false),
		AppearInSearch:              utils.Ptr(false),
		AnalyticsUsageData:          utils.Ptr(false),
		PersonalisedRecommendations: utils.Ptr(false),
	})
	if err != nil {
		t.Fatalf("UpdatePrivacySettings() error = %v", err)
	}

	settings, err := svc.GetPrivacySettings(user.ID.String())
	if err != nil {
		t.Fatalf("GetPrivacySettings() error = %v", err)
	}
	if settings.ProfileVisibility != "private" {
		t.Errorf("ProfileVisibility = %q, want private", settings.ProfileVisibility)
	}
	if settings.ShowReviewCount {
		t.Error("ShowReviewCount = true, want false")
	}
	if settings.ShowCompanyDetails {
		t.Error("ShowCompanyDetails = true, want false")
	}
	if settings.ShowProjectHistory {
		t.Error("ShowProjectHistory = true, want false")
	}
	if settings.FinancialDataVisibility {
		t.Error("FinancialDataVisibility = true, want false")
	}
	if settings.AppearInSearch {
		t.Error("AppearInSearch = true, want false")
	}
	if settings.AnalyticsUsageData {
		t.Error("AnalyticsUsageData = true, want false")
	}
	if settings.PersonalisedRecommendations {
		t.Error("PersonalisedRecommendations = true, want false")
	}
	if !settings.ShowEarnings || !settings.ShowOnlineStatus {
		t.Errorf("unpatched defaults were not preserved: %+v", settings)
	}

	var savedProfile models.ClientProfile
	if err := postgres.DB.Where("user_id = ?", user.ID).First(&savedProfile).Error; err != nil {
		t.Fatalf("reload client profile: %v", err)
	}
	if savedProfile.ProfileVisibility != "private" {
		t.Errorf("saved client ProfileVisibility = %q, want private", savedProfile.ProfileVisibility)
	}

	// A follow-up PATCH with one field must preserve the other stored flags.
	if err := svc.UpdatePrivacySettings(user.ID.String(), profiledto.UpdatePrivacyRequest{
		ShowProjectHistory: utils.Ptr(true),
	}); err != nil {
		t.Fatalf("second UpdatePrivacySettings() error = %v", err)
	}
	updated, err := svc.GetPrivacySettings(user.ID.String())
	if err != nil {
		t.Fatalf("second GetPrivacySettings() error = %v", err)
	}
	if !updated.ShowProjectHistory {
		t.Error("ShowProjectHistory = false, want true after partial patch")
	}
	if updated.ShowReviewCount || updated.ShowCompanyDetails || updated.FinancialDataVisibility ||
		updated.AppearInSearch || updated.ProfileVisibility != "private" {
		t.Errorf("partial patch overwrote unrelated settings: %+v", updated)
	}
}
