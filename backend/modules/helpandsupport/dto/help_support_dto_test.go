package dto

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"
)

func newHelpDTOAPI(t *testing.T) humatest.TestAPI {
	t.Helper()
	_, api := humatest.New(t)

	huma.Register(api, huma.Operation{
		OperationID:  "dto-test-create-ticket",
		Method:       http.MethodPost,
		Path:         "/v1/help/ticket",
		MaxBodyBytes: 12 * 1024 * 1024,
	}, func(_ context.Context, input *CreateHelpTicketInput) (*CreateHelpTicketOutput, error) {
		form := input.RawBody.Data()
		return &CreateHelpTicketOutput{
			Status: http.StatusCreated,
			Body: CreateHelpTicketResponse{
				Message:     "ok",
				Subject:     form.Subject,
				Description: form.Description,
				Status:      HelpTicketStatusPending,
			},
		}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "dto-test-list-tickets",
		Method:      http.MethodGet,
		Path:        "/v1/help/tickets",
	}, func(_ context.Context, input *ListHelpTicketsInput) (*ListHelpTicketsOutput, error) {
		return &ListHelpTicketsOutput{Body: ListHelpTicketsResponse{
			Tickets: []HelpTicketListItem{},
			Page:    input.Page,
			Limit:   input.Limit,
		}}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "dto-test-get-ticket",
		Method:      http.MethodGet,
		Path:        "/v1/help/ticket/{tid}",
	}, func(_ context.Context, input *GetHelpTicketInput) (*GetHelpTicketOutput, error) {
		return &GetHelpTicketOutput{Body: GetHelpTicketResponse{Description: input.TID}}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "dto-test-feedback",
		Method:      http.MethodPost,
		Path:        "/v1/help/feedback",
	}, func(_ context.Context, input *CreateHelpFeedbackInput) (*CreateHelpFeedbackOutput, error) {
		return &CreateHelpFeedbackOutput{
			Status: http.StatusCreated,
			Body: CreateHelpFeedbackResponse{
				Message:  "ok",
				Stars:    input.Body.Stars,
				Feedback: input.Body.Feedback,
			},
		}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "dto-test-admin-feedback",
		Method:      http.MethodGet,
		Path:        "/v1/admin/help/feedback",
	}, func(_ context.Context, input *AdminListHelpFeedbackInput) (*AdminListHelpFeedbackOutput, error) {
		return &AdminListHelpFeedbackOutput{Body: AdminListHelpFeedbackResponse{
			Feedback: []AdminHelpFeedbackItem{},
			Page:     input.Page,
			Limit:    input.Limit,
		}}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "dto-test-admin-list-tickets",
		Method:      http.MethodGet,
		Path:        "/v1/admin/help/tickets",
	}, func(_ context.Context, input *AdminListHelpTicketsInput) (*AdminListHelpTicketsOutput, error) {
		return &AdminListHelpTicketsOutput{Body: AdminListHelpTicketsResponse{
			Tickets: []HelpTicketListItem{},
			Page:    input.Page,
			Limit:   input.Limit,
		}}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "dto-test-admin-get-ticket",
		Method:      http.MethodGet,
		Path:        "/v1/admin/help/ticket/{tid}",
	}, func(_ context.Context, input *AdminGetHelpTicketInput) (*AdminGetHelpTicketOutput, error) {
		return &AdminGetHelpTicketOutput{Body: AdminGetHelpTicketResponse{Description: input.TID}}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "dto-test-admin-status",
		Method:      http.MethodPost,
		Path:        "/v1/admin/help/ticket/{tid}/status",
	}, func(_ context.Context, input *UpdateHelpTicketStatusInput) (*UpdateHelpTicketStatusOutput, error) {
		return &UpdateHelpTicketStatusOutput{Body: UpdateHelpTicketStatusResponse{
			Message: "ok",
			Status:  input.Body.Status,
		}}, nil
	})

	return api
}

func ticketMultipartRequest(t *testing.T, fields map[string]string) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	for key, value := range fields {
		if err := writer.WriteField(key, value); err != nil {
			t.Fatalf("write multipart field %s: %v", key, err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}
	return &buf, writer.FormDataContentType()
}

func postTicketForm(api humatest.TestAPI, t *testing.T, fields map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	body, contentType := ticketMultipartRequest(t, fields)
	return api.Do(http.MethodPost, "/v1/help/ticket", "Content-Type: "+contentType, body)
}

func assertHTTPStatus(t *testing.T, rec *httptest.ResponseRecorder, want int, label string) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("%s status = %d, want %d; body: %s", label, rec.Code, want, rec.Body.String())
	}
}

func TestCreateHelpTicketFormDTOValidation(t *testing.T) {
	api := newHelpDTOAPI(t)

	validPunctuation := "Hello? (world) \"x\" 'y'! 100% & @ [z]: + - / * ."
	assertHTTPStatus(t, postTicketForm(api, t, map[string]string{
		"subject":     "  " + validPunctuation + "  ",
		"description": strings.Repeat("क", 200),
	}), http.StatusCreated, "valid punctuation/unicode form")

	for _, tc := range []struct {
		name   string
		fields map[string]string
	}{
		{"missing subject", map[string]string{"description": "Valid description"}},
		{"missing description", map[string]string{"subject": "Valid subject"}},
		{"blank subject", map[string]string{"subject": "   ", "description": "Valid description"}},
		{"blank description", map[string]string{"subject": "Valid subject", "description": "   "}},
		{"subject too long", map[string]string{"subject": strings.Repeat("a", 51), "description": "Valid description"}},
		{"description too long", map[string]string{"subject": "Valid subject", "description": strings.Repeat("a", 201)}},
		{"invalid subject character", map[string]string{"subject": "Bad#subject", "description": "Valid description"}},
		{"invalid description character", map[string]string{"subject": "Valid subject", "description": "line one\nline two"}},
		{"emoji rejected", map[string]string{"subject": "Valid subject", "description": "bad emoji 😀"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertHTTPStatus(t, postTicketForm(api, t, tc.fields), http.StatusUnprocessableEntity, tc.name)
		})
	}
}

func TestCreateHelpFeedbackBodyDTOValidation(t *testing.T) {
	api := newHelpDTOAPI(t)

	validPunctuation := "Great support? (really) \"good\" 'work'! 100% & @ [team]: + - / * ."
	for _, stars := range []float64{0, 0.5, 4.5, 5} {
		assertHTTPStatus(t, api.Do(http.MethodPost, "/v1/help/feedback", map[string]any{
			"stars":    stars,
			"feedback": "  " + validPunctuation + "  ",
		}), http.StatusCreated, "valid feedback")
	}

	for _, tc := range []struct {
		name string
		body map[string]any
	}{
		{"missing stars", map[string]any{"feedback": "Great support"}},
		{"missing feedback", map[string]any{"stars": 4.5}},
		{"stars below range", map[string]any{"stars": -0.5, "feedback": "Great support"}},
		{"stars above range", map[string]any{"stars": 5.5, "feedback": "Great support"}},
		{"stars wrong increment", map[string]any{"stars": 0.3, "feedback": "Great support"}},
		{"stars non half step", map[string]any{"stars": 4.7, "feedback": "Great support"}},
		{"blank feedback", map[string]any{"stars": 4.5, "feedback": "   "}},
		{"feedback too long", map[string]any{"stars": 4.5, "feedback": strings.Repeat("a", 201)}},
		{"invalid feedback character", map[string]any{"stars": 4.5, "feedback": "bad\nfeedback"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertHTTPStatus(t, api.Do(http.MethodPost, "/v1/help/feedback", tc.body), http.StatusUnprocessableEntity, tc.name)
		})
	}
}

func TestHelpTicketStatusAndSerialDTOValidation(t *testing.T) {
	api := newHelpDTOAPI(t)

	for _, status := range []string{"Resolved", "Pending", "Closed"} {
		assertHTTPStatus(t, api.Do(http.MethodPost, "/v1/admin/help/ticket/12/status", map[string]string{
			"status": status,
		}), http.StatusOK, "valid status "+status)
	}
	for _, tc := range []struct {
		name string
		path string
		body any
	}{
		{"missing status", "/v1/admin/help/ticket/12/status", map[string]string{}},
		{"lowercase status", "/v1/admin/help/ticket/12/status", map[string]string{"status": "resolved"}},
		{"unknown status", "/v1/admin/help/ticket/12/status", map[string]string{"status": "Open"}},
		{"zero serial", "/v1/admin/help/ticket/0/status", map[string]string{"status": "Resolved"}},
		{"non numeric serial", "/v1/admin/help/ticket/abc/status", map[string]string{"status": "Resolved"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertHTTPStatus(t, api.Do(http.MethodPost, tc.path, tc.body), http.StatusUnprocessableEntity, tc.name)
		})
	}

	assertHTTPStatus(t, api.Get("/v1/help/ticket/12"), http.StatusOK, "valid client serial")
	assertHTTPStatus(t, api.Get("/v1/help/ticket/0"), http.StatusUnprocessableEntity, "zero client serial")
	assertHTTPStatus(t, api.Get("/v1/help/ticket/abc"), http.StatusUnprocessableEntity, "invalid client serial")
	assertHTTPStatus(t, api.Get("/v1/admin/help/ticket/12"), http.StatusOK, "valid admin serial")
	assertHTTPStatus(t, api.Get("/v1/admin/help/ticket/not-a-number"), http.StatusUnprocessableEntity, "invalid admin serial")
}

func TestHelpPaginationDTOValidation(t *testing.T) {
	api := newHelpDTOAPI(t)

	assertHTTPStatus(t, api.Get("/v1/help/tickets"), http.StatusOK, "default ticket pagination")
	assertHTTPStatus(t, api.Get("/v1/help/tickets?page=1&limit=6"), http.StatusOK, "max ticket pagination")
	assertHTTPStatus(t, api.Get("/v1/help/tickets?limit=7"), http.StatusUnprocessableEntity, "ticket limit above max")
	assertHTTPStatus(t, api.Get("/v1/help/tickets?limit=0"), http.StatusUnprocessableEntity, "ticket limit below min")
	assertHTTPStatus(t, api.Get("/v1/help/tickets?page=0"), http.StatusUnprocessableEntity, "ticket page below min")

	assertHTTPStatus(t, api.Get("/v1/admin/help/tickets?limit=6"), http.StatusOK, "max admin ticket pagination")
	assertHTTPStatus(t, api.Get("/v1/admin/help/tickets?limit=7"), http.StatusUnprocessableEntity, "admin ticket limit above max")

	assertHTTPStatus(t, api.Get("/v1/admin/help/feedback?limit=10"), http.StatusOK, "max feedback pagination")
	assertHTTPStatus(t, api.Get("/v1/admin/help/feedback?limit=11"), http.StatusUnprocessableEntity, "feedback limit above max")
}
