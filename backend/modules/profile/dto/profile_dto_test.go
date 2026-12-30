package dto

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"
)

type individualCreateEcho struct {
	LinkedinURL string   `json:"linkedin_url"`
	Bio         string   `json:"bio"`
	Skills      []string `json:"skills"`
	Hours       int      `json:"hours_per_week"`
	AvatarSet   bool     `json:"avatar_set"`
	ResumeSet   bool     `json:"resume_set"`
}

type individualCreateEchoOutput struct {
	Body individualCreateEcho
}

func newIndividualDTOAPI(t *testing.T) humatest.TestAPI {
	t.Helper()
	_, api := humatest.New(t)

	huma.Register(api, huma.Operation{
		OperationID:  "dto-test-create-individual",
		Method:       http.MethodPost,
		Path:         "/v1/profile/individual",
		MaxBodyBytes: 6 * 1024 * 1024,
	}, func(_ context.Context, input *IndividualProfileInput) (*individualCreateEchoOutput, error) {
		form := input.RawBody.Data()
		return &individualCreateEchoOutput{Body: individualCreateEcho{
			LinkedinURL: form.LinkedinURL,
			Bio:         form.Bio,
			Skills:      form.Skills,
			Hours:       form.HoursPerWeek,
			AvatarSet:   form.Avatar.File != nil && form.Avatar.IsSet,
			ResumeSet:   form.Resume.File != nil && form.Resume.IsSet,
		}}, nil
	})

	return api
}

type multipartTestFile struct {
	field string
	name  string
	data  []byte
}

func buildIndividualMultipart(t *testing.T, fields map[string][]string, files []multipartTestFile) (*bytes.Buffer, string) {
	t.Helper()

	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	for key, values := range fields {
		for _, value := range values {
			if err := writer.WriteField(key, value); err != nil {
				t.Fatalf("write multipart field %s: %v", key, err)
			}
		}
	}
	for _, file := range files {
		part, err := writer.CreateFormFile(file.field, file.name)
		if err != nil {
			t.Fatalf("create multipart file %s: %v", file.field, err)
		}
		if _, err := part.Write(file.data); err != nil {
			t.Fatalf("write multipart file %s: %v", file.field, err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}
	return &buf, writer.FormDataContentType()
}

func postIndividualForm(api humatest.TestAPI, t *testing.T, fields map[string][]string, files []multipartTestFile) *httptest.ResponseRecorder {
	t.Helper()
	body, contentType := buildIndividualMultipart(t, fields, files)
	return api.Do(http.MethodPost, "/v1/profile/individual", "Content-Type: "+contentType, body)
}

func TestCreateIndividualProfileFormDTO(t *testing.T) {
	api := newIndividualDTOAPI(t)
	baseFields := map[string][]string{
		"linkedin_url":   {"https://linkedin.com/in/kash"},
		"bio":            {"Backend engineer"},
		"skills":         {"Go", "React"},
		"hours_per_week": {"40"},
	}
	resume := multipartTestFile{field: "resume", name: "resume.pdf", data: []byte("%PDF-1.4")}
	avatar := multipartTestFile{field: "avatar", name: "avatar.png", data: []byte("\x89PNG\r\n\x1a\n")}

	t.Run("valid with avatar and resume", func(t *testing.T) {
		rec := postIndividualForm(api, t, baseFields, []multipartTestFile{resume, avatar})
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
		}
		for _, want := range []string{
			`"linkedin_url":"https://linkedin.com/in/kash"`,
			`"bio":"Backend engineer"`,
			`"skills":["Go","React"]`,
			`"hours_per_week":40`,
			`"avatar_set":true`,
			`"resume_set":true`,
		} {
			if !bytes.Contains(rec.Body.Bytes(), []byte(want)) {
				t.Errorf("response body %s does not contain %s", rec.Body.String(), want)
			}
		}
	})

	t.Run("valid with resume only", func(t *testing.T) {
		rec := postIndividualForm(api, t, baseFields, []multipartTestFile{resume})
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
		}
		if !bytes.Contains(rec.Body.Bytes(), []byte(`"resume_set":true`)) ||
			!bytes.Contains(rec.Body.Bytes(), []byte(`"avatar_set":false`)) {
			t.Fatalf("unexpected response body: %s", rec.Body.String())
		}
	})

	t.Run("minimal required form fields", func(t *testing.T) {
		fields := map[string][]string{"linkedin_url": {"https://linkedin.com/in/kash"}}
		rec := postIndividualForm(api, t, fields, []multipartTestFile{resume})
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("empty optional text fields", func(t *testing.T) {
		fields := map[string][]string{
			"linkedin_url":       {"https://linkedin.com/in/kash"},
			"phone":              {""},
			"date_of_birth":      {""},
			"gender":             {""},
			"cover_url":          {""},
			"bio":                {""},
			"country":            {""},
			"city":               {""},
			"headline":           {""},
			"preferred_language": {""},
			"timezone":           {""},
			"experience_level":   {""},
			"availability":       {""},
			"hours_per_week":     {""},
			"portfolio_url":      {""},
			"github_url":         {""},
			"skills":             {""},
		}
		rec := postIndividualForm(api, t, fields, []multipartTestFile{resume})
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("missing resume file", func(t *testing.T) {
		rec := postIndividualForm(api, t, baseFields, nil)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422; body: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("missing linkedin", func(t *testing.T) {
		fields := map[string][]string{"bio": {"Backend engineer"}}
		rec := postIndividualForm(api, t, fields, []multipartTestFile{resume})
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422; body: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("invalid enum", func(t *testing.T) {
		fields := map[string][]string{
			"linkedin_url": {"https://linkedin.com/in/kash"},
			"gender":       {"unknown"},
		}
		rec := postIndividualForm(api, t, fields, []multipartTestFile{resume})
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422; body: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("hours below minimum", func(t *testing.T) {
		fields := map[string][]string{
			"linkedin_url":   {"https://linkedin.com/in/kash"},
			"hours_per_week": {"0"},
		}
		rec := postIndividualForm(api, t, fields, []multipartTestFile{resume})
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422; body: %s", rec.Code, rec.Body.String())
		}
	})
}
