package service

import (
	"errors"
	"strings"
	"testing"

	"techguild-backend/apperrors"
	"techguild-backend/config"
	"techguild-backend/database/postgres"
	"techguild-backend/models"
)

func seedSlugUpdateUser(t *testing.T, accountType *models.AccountType, email string) models.User {
	t.Helper()
	user := models.User{
		FirstName:   "Slug",
		LastName:    "Tester",
		Email:       email,
		Status:      models.StatusActive,
		AccountType: accountType,
	}
	if err := postgres.DB.Create(&user).Error; err != nil {
		t.Fatalf("seed user %s: %v", email, err)
	}
	return user
}

func seedSlugUpdateProfile(t *testing.T, user models.User, slug string) {
	t.Helper()
	if user.AccountType == nil {
		t.Fatalf("cannot seed profile for user without account type")
	}
	var profile any
	switch *user.AccountType {
	case models.AccountTypeIndividual:
		profile = &models.IndividualProfile{
			UserID:            user.ID,
			PublicUrlSlug:     slug,
			ProfileVisibility: "public",
		}
	case models.AccountTypeAgencyAdmin:
		profile = &models.AgencyProfile{
			UserID:            user.ID,
			AgencyName:        "Slug Agency",
			PublicUrlSlug:     slug,
			ProfileVisibility: "public",
		}
	case models.AccountTypeClientAdmin:
		profile = &models.ClientProfile{
			UserID:            user.ID,
			CompanyName:       "Slug Client",
			PublicUrlSlug:     slug,
			ProfileVisibility: "public",
		}
	default:
		t.Fatalf("unsupported account type %q", *user.AccountType)
	}
	if err := postgres.DB.Create(profile).Error; err != nil {
		t.Fatalf("seed profile %s: %v", slug, err)
	}
}

func TestUpdateSlugUpdatesAllProfileTypes(t *testing.T) {
	setupIndividualCreateTestDB(t)
	svc := NewProfileService(&config.Config{})

	cases := []struct {
		name        string
		accountType models.AccountType
		oldSlug     string
		newSlug     string
	}{
		{name: "individual", accountType: models.AccountTypeIndividual, oldSlug: "old-individual", newSlug: "custom-individual"},
		{name: "agency", accountType: models.AccountTypeAgencyAdmin, oldSlug: "old-agency", newSlug: "custom-agency"},
		{name: "client", accountType: models.AccountTypeClientAdmin, oldSlug: "old-client", newSlug: "custom-client"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			accountType := tc.accountType
			user := seedSlugUpdateUser(t, &accountType, "slug-update-"+tc.name+"@example.com")
			seedSlugUpdateProfile(t, user, tc.oldSlug)

			got, err := svc.UpdateSlug(user.ID.String(), tc.newSlug)
			if err != nil {
				t.Fatalf("UpdateSlug() error = %v", err)
			}
			if got != tc.newSlug {
				t.Fatalf("UpdateSlug() = %q, want %q", got, tc.newSlug)
			}

			myProfile, err := svc.GetMyProfile(user.ID.String())
			if err != nil {
				t.Fatalf("GetMyProfile() error = %v", err)
			}
			var storedSlug string
			switch tc.accountType {
			case models.AccountTypeIndividual:
				if myProfile.Individual == nil {
					t.Fatal("GetMyProfile() individual profile is nil")
				}
				storedSlug = myProfile.Individual.PublicUrlSlug
			case models.AccountTypeAgencyAdmin:
				if myProfile.Agency == nil {
					t.Fatal("GetMyProfile() agency profile is nil")
				}
				storedSlug = myProfile.Agency.PublicUrlSlug
			case models.AccountTypeClientAdmin:
				if myProfile.Client == nil {
					t.Fatal("GetMyProfile() client profile is nil")
				}
				storedSlug = myProfile.Client.PublicUrlSlug
			}
			if storedSlug != tc.newSlug {
				t.Fatalf("stored slug = %q, want %q", storedSlug, tc.newSlug)
			}

			publicProfile, err := svc.GetPublicProfile(tc.newSlug)
			if err != nil {
				t.Fatalf("GetPublicProfile(%q) error = %v", tc.newSlug, err)
			}
			if publicProfile.AccountType != string(tc.accountType) {
				t.Fatalf("public account type = %q, want %q", publicProfile.AccountType, tc.accountType)
			}

			if _, err := svc.GetPublicProfile(tc.oldSlug); !errors.Is(err, apperrors.ErrProfileNotFound) {
				t.Fatalf("GetPublicProfile(old slug %q) error = %v, want ErrProfileNotFound", tc.oldSlug, err)
			}

			check, err := svc.CheckSlugAvailability(tc.oldSlug)
			if err != nil {
				t.Fatalf("CheckSlugAvailability(old slug) error = %v", err)
			}
			if !check.Available {
				t.Fatalf("old slug %q still reported unavailable", tc.oldSlug)
			}
			check, err = svc.CheckSlugAvailability(tc.newSlug)
			if err != nil {
				t.Fatalf("CheckSlugAvailability(new slug) error = %v", err)
			}
			if check.Available {
				t.Fatalf("new slug %q reported available", tc.newSlug)
			}
		})
	}
}

func TestUpdateSlugRejectsTakenSlugAcrossProfileTypes(t *testing.T) {
	setupIndividualCreateTestDB(t)
	svc := NewProfileService(&config.Config{})

	individualType := models.AccountTypeIndividual
	individual := seedSlugUpdateUser(t, &individualType, "taken-owner@example.com")
	seedSlugUpdateProfile(t, individual, "taken-slug")

	clientType := models.AccountTypeClientAdmin
	client := seedSlugUpdateUser(t, &clientType, "client-owner@example.com")
	seedSlugUpdateProfile(t, client, "client-slug")

	if _, err := svc.UpdateSlug(client.ID.String(), "taken-slug"); !errors.Is(err, apperrors.ErrSlugTaken) {
		t.Fatalf("UpdateSlug(taken) error = %v, want ErrSlugTaken", err)
	}

	var clientProfile models.ClientProfile
	if err := postgres.DB.Where("user_id = ?", client.ID).First(&clientProfile).Error; err != nil {
		t.Fatalf("reload client profile: %v", err)
	}
	if clientProfile.PublicUrlSlug != "client-slug" {
		t.Fatalf("client slug = %q, want unchanged client-slug", clientProfile.PublicUrlSlug)
	}

	// Re-submitting the caller's own current slug is a no-op success.
	got, err := svc.UpdateSlug(client.ID.String(), "client-slug")
	if err != nil {
		t.Fatalf("UpdateSlug(current slug) error = %v", err)
	}
	if got != "client-slug" {
		t.Fatalf("UpdateSlug(current slug) = %q, want client-slug", got)
	}
}

func TestUpdateSlugRejectsInvalidSlugAndMissingProfile(t *testing.T) {
	setupIndividualCreateTestDB(t)
	svc := NewProfileService(&config.Config{})

	clientType := models.AccountTypeClientAdmin
	client := seedSlugUpdateUser(t, &clientType, "invalid-slug@example.com")
	seedSlugUpdateProfile(t, client, "valid-client")

	invalidSlugs := map[string]string{
		"empty":       "",
		"too short":   "ab",
		"too long":    strings.Repeat("a", 51),
		"uppercase":   "Upper-Case",
		"space":       "has space",
		"underscore":  "has_underscore",
		"slash":       "has/slash",
		"leading dot": ".dot",
	}
	for name, slug := range invalidSlugs {
		t.Run(name, func(t *testing.T) {
			if _, err := svc.UpdateSlug(client.ID.String(), slug); !errors.Is(err, apperrors.ErrValidation) {
				t.Fatalf("UpdateSlug(%q) error = %v, want ErrValidation", slug, err)
			}
		})
	}

	var clientProfile models.ClientProfile
	if err := postgres.DB.Where("user_id = ?", client.ID).First(&clientProfile).Error; err != nil {
		t.Fatalf("reload client profile: %v", err)
	}
	if clientProfile.PublicUrlSlug != "valid-client" {
		t.Fatalf("client slug = %q, want unchanged valid-client", clientProfile.PublicUrlSlug)
	}

	noProfileType := models.AccountTypeAgencyAdmin
	noProfileUser := seedSlugUpdateUser(t, &noProfileType, "no-profile@example.com")
	if _, err := svc.UpdateSlug(noProfileUser.ID.String(), "new-slug"); !errors.Is(err, apperrors.ErrProfileNotFound) {
		t.Fatalf("UpdateSlug(missing profile) error = %v, want ErrProfileNotFound", err)
	}

	noAccountUser := seedSlugUpdateUser(t, nil, "no-account-type@example.com")
	if _, err := svc.UpdateSlug(noAccountUser.ID.String(), "new-slug"); !errors.Is(err, apperrors.ErrAccountTypeNotSet) {
		t.Fatalf("UpdateSlug(no account type) error = %v, want ErrAccountTypeNotSet", err)
	}

	adminType := models.AccountTypeAdmin
	adminUser := seedSlugUpdateUser(t, &adminType, "admin-slug@example.com")
	if _, err := svc.UpdateSlug(adminUser.ID.String(), "new-slug"); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("UpdateSlug(admin) error = %v, want ErrForbidden", err)
	}
}
