package controller

import (
	"reflect"
	"testing"

	profiledto "techguild-backend/modules/profile/dto"
)

func TestIndividualCreateRequestFromForm(t *testing.T) {
	form := &profiledto.CreateIndividualProfileForm{
		Phone:             "+919812345678",
		DateOfBirth:       "1990-01-15",
		Gender:            "female",
		CoverURL:          "https://cdn.techguild.in/covers/kash.png",
		Bio:               "Backend engineer",
		Country:           "India",
		City:              "Bengaluru",
		Headline:          "Lead Backend Engineer",
		PreferredLanguage: "en",
		TimeZone:          "Asia/Kolkata",
		ExperienceLevel:   "senior",
		Availability:      "full-time",
		HoursPerWeek:      40,
		Skills:            []string{"Go,React", "PostgreSQL"},
		ToolsTechnologies: []string{"Docker", "Kubernetes"},
		ServiceCategories: []string{"Web Development", "Backend Development"},
		PortfolioURL:      "https://cdn.techguild.in/portfolio/kash",
		GithubURL:         "https://github.com/kash",
		LinkedinURL:       "https://linkedin.com/in/kash",
		TermsConfirmed:    true,
	}

	req := individualCreateRequestFromForm(form)

	if req.LinkedinURL != form.LinkedinURL {
		t.Fatalf("LinkedinURL = %q, want %q", req.LinkedinURL, form.LinkedinURL)
	}
	if req.Phone == nil || *req.Phone != form.Phone {
		t.Fatalf("Phone = %v, want %q", req.Phone, form.Phone)
	}
	if req.DateOfBirth == nil || *req.DateOfBirth != form.DateOfBirth {
		t.Fatalf("DateOfBirth = %v, want %q", req.DateOfBirth, form.DateOfBirth)
	}
	if req.HoursPerWeek == nil || *req.HoursPerWeek != 40 {
		t.Fatalf("HoursPerWeek = %v, want 40", req.HoursPerWeek)
	}
	wantSkills := []string{"Go", "React", "PostgreSQL"}
	if req.Skills == nil || !reflect.DeepEqual(*req.Skills, wantSkills) {
		t.Fatalf("Skills = %v, want %v", req.Skills, wantSkills)
	}
	if req.ToolsTechnologies == nil || !reflect.DeepEqual(*req.ToolsTechnologies, form.ToolsTechnologies) {
		t.Fatalf("ToolsTechnologies = %v, want %v", req.ToolsTechnologies, form.ToolsTechnologies)
	}
	if req.TermsConfirmed == nil || !*req.TermsConfirmed {
		t.Fatalf("TermsConfirmed = %v, want true", req.TermsConfirmed)
	}
}

func TestIndividualCreateRequestFromEmptyOptionalFormFields(t *testing.T) {
	form := &profiledto.CreateIndividualProfileForm{
		LinkedinURL: "https://linkedin.com/in/kash",
		Skills:      []string{" , "},
	}

	req := individualCreateRequestFromForm(form)

	if req.Phone != nil || req.DateOfBirth != nil || req.Gender != nil ||
		req.CoverURL != nil || req.Bio != nil || req.Country != nil ||
		req.City != nil || req.Headline != nil || req.PreferredLanguage != nil ||
		req.TimeZone != nil || req.ExperienceLevel != nil || req.Availability != nil ||
		req.HoursPerWeek != nil || req.Skills != nil || req.ToolsTechnologies != nil ||
		req.ServiceCategories != nil || req.PortfolioURL != nil || req.GithubURL != nil {
		t.Fatalf("expected optional form fields to map to nil, got %+v", req)
	}
	if req.TermsConfirmed == nil || *req.TermsConfirmed {
		t.Fatalf("TermsConfirmed = %v, want false", req.TermsConfirmed)
	}
}

func TestNormalizeFormStringList(t *testing.T) {
	cases := []struct {
		name   string
		values []string
		want   []string
	}{
		{name: "repeated fields", values: []string{"Go", "React"}, want: []string{"Go", "React"}},
		{name: "comma separated", values: []string{"Go, React"}, want: []string{"Go", "React"}},
		{name: "json array", values: []string{`["Go","React"]`}, want: []string{"Go", "React"}},
		{name: "mixed and blank", values: []string{" Go,React ", ``}, want: []string{"Go", "React"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := normalizeFormStringList(tc.values)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("normalizeFormStringList(%v) = %v, want %v", tc.values, got, tc.want)
			}
		})
	}
}
