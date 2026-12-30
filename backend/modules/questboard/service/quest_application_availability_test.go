package service

import (
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"techguild-backend/apperrors"
	"techguild-backend/models"
	questboardrepo "techguild-backend/modules/questboard/repository"
)

func TestNormalizeApplicationAvailability(t *testing.T) {
	cases := []struct {
		raw  string
		want models.ApplicationAvailability
	}{
		{"", models.ApplicationAvailabilityAvailableNow},
		{"available_now", models.ApplicationAvailabilityAvailableNow},
		{"Available now", models.ApplicationAvailabilityAvailableNow},
		{"available-now", models.ApplicationAvailabilityAvailableNow},
		{"within_7_days", models.ApplicationAvailabilityWithin7Days},
		{"Within 7 days", models.ApplicationAvailabilityWithin7Days},
		{"within_14_days", models.ApplicationAvailabilityWithin14Days},
		{"Within 14 days", models.ApplicationAvailabilityWithin14Days},
	}

	for _, tc := range cases {
		got, err := normalizeApplicationAvailability(tc.raw)
		if err != nil {
			t.Fatalf("normalizeApplicationAvailability(%q) error = %v", tc.raw, err)
		}
		if got != tc.want {
			t.Errorf("normalizeApplicationAvailability(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	if _, err := normalizeApplicationAvailability("next month"); !errors.Is(err, apperrors.ErrInvalidAvailability) {
		t.Errorf("invalid availability error = %v, want ErrInvalidAvailability", err)
	}
}

func TestApplicationAvailabilityLabel(t *testing.T) {
	cases := map[models.ApplicationAvailability]string{
		"": "Available now",
		models.ApplicationAvailabilityAvailableNow: "Available now",
		models.ApplicationAvailabilityWithin7Days:  "Within 7 days",
		models.ApplicationAvailabilityWithin14Days: "Within 14 days",
	}

	for value, want := range cases {
		if got := applicationAvailabilityLabel(value); got != want {
			t.Errorf("applicationAvailabilityLabel(%q) = %q, want %q", value, got, want)
		}
	}
}

func TestBuildApplicationItemUsesApplicationAvailability(t *testing.T) {
	userID := uuid.New()
	app := &models.QuestApplication{
		ID:           uuid.New(),
		FreelancerID: userID,
		Availability: models.ApplicationAvailabilityWithin7Days,
		Freelancer: models.User{
			FirstName: "Asha",
			LastName:  "Freelancer",
			Rank:      "F",
			Email:     "asha@example.com",
		},
	}
	profiles := map[uuid.UUID]models.IndividualProfile{
		userID: {
			UserID:       userID,
			Availability: "full-time",
			Skills:       pq.StringArray{"Figma"},
		},
	}

	item := buildApplicationItem(app, nil, profiles, nil, map[uuid.UUID]questboardrepo.FreelancerStats{})

	if item.Availability != "Within 7 days" {
		t.Errorf("item.Availability = %q, want %q", item.Availability, "Within 7 days")
	}
	if item.FreelancerAvailability != "full-time" {
		t.Errorf("item.FreelancerAvailability = %q, want %q", item.FreelancerAvailability, "full-time")
	}
}
