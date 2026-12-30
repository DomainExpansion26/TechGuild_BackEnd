package controllers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"techguild-chat/dto"
	"techguild-chat/services"
	"techguild-chat/utils"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humagin"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type stubTemporaryChannelService struct {
	gotApplicationID uuid.UUID
	gotChannelID     string
	startRes         *dto.ChannelDetailResponse
	startErr         error
	endRes           *dto.EndTemporaryChatResponse
	endErr           error
}

func (s *stubTemporaryChannelService) StartTemporaryChat(_ context.Context, _ uuid.UUID, applicationID uuid.UUID) (*dto.ChannelDetailResponse, error) {
	s.gotApplicationID = applicationID
	return s.startRes, s.startErr
}

func (s *stubTemporaryChannelService) EndTemporaryChat(_ context.Context, _ uuid.UUID, channelID string) (*dto.EndTemporaryChatResponse, error) {
	s.gotChannelID = channelID
	return s.endRes, s.endErr
}

func newTemporaryChatTestRouter(ctrl *TemporaryChannelController, userID uuid.UUID) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	api := humagin.New(r, huma.DefaultConfig("test", "1.0.0"))
	auth := huma.Middlewares{
		func(ctx huma.Context, next func(huma.Context)) {
			next(huma.WithValue(ctx, utils.UserIDKey, userID.String()))
		},
	}
	huma.Register(api, huma.Operation{
		OperationID: "start-temp-test",
		Method:      http.MethodPost,
		Path:        "/v1/communication/temporary-chats",
		Middlewares: auth,
	}, ctrl.StartTemporaryChatHandler)
	huma.Register(api, huma.Operation{
		OperationID: "end-temp-test",
		Method:      http.MethodPost,
		Path:        "/v1/communication/channels/{id}/end",
		Middlewares: auth,
	}, ctrl.EndTemporaryChatHandler)
	return r
}

func TestTemporaryChannelController_Start(t *testing.T) {
	appID := uuid.New()
	svc := &stubTemporaryChannelService{startRes: &dto.ChannelDetailResponse{ID: "temp-" + appID.String()}}
	ctrl := NewTemporaryChannelController(svc)
	r := newTemporaryChatTestRouter(ctrl, uuid.New())

	body := `{"application_id":"` + appID.String() + `"}`
	req := httptest.NewRequest(http.MethodPost, "/v1/communication/temporary-chats", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if svc.gotApplicationID != appID {
		t.Fatalf("expected app %s, got %s", appID, svc.gotApplicationID)
	}
	var got dto.ChannelDetailResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got.ID != "temp-"+appID.String() {
		t.Fatalf("unexpected channel id %q", got.ID)
	}
}

func TestTemporaryChannelController_StartInvalidUUID(t *testing.T) {
	svc := &stubTemporaryChannelService{}
	ctrl := NewTemporaryChannelController(svc)
	r := newTemporaryChatTestRouter(ctrl, uuid.New())

	req := httptest.NewRequest(http.MethodPost, "/v1/communication/temporary-chats", bytes.NewBufferString(`{"application_id":"bad"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", rec.Code, rec.Body.String())
	}
	if svc.gotApplicationID != uuid.Nil {
		t.Fatal("service must not be called for invalid UUID")
	}
}

func TestTemporaryChannelController_ErrorMapping(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want int
	}{
		{"forbidden", services.ErrTemporaryChatForbidden, http.StatusForbidden},
		{"not-found", services.ErrTemporaryChatNotFound, http.StatusNotFound},
		{"not-eligible", services.ErrTemporaryChatNotEligible, http.StatusConflict},
		{"ended", services.ErrTemporaryChatEnded, http.StatusConflict},
	}
	for _, tc := range cases {
		t.Run("start-"+tc.name, func(t *testing.T) {
			svc := &stubTemporaryChannelService{startErr: tc.err}
			r := newTemporaryChatTestRouter(NewTemporaryChannelController(svc), uuid.New())
			req := httptest.NewRequest(http.MethodPost, "/v1/communication/temporary-chats", bytes.NewBufferString(`{"application_id":"`+uuid.NewString()+`"}`))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("expected %d, got %d: %s", tc.want, rec.Code, rec.Body.String())
			}
		})
		t.Run("end-"+tc.name, func(t *testing.T) {
			svc := &stubTemporaryChannelService{endErr: tc.err}
			r := newTemporaryChatTestRouter(NewTemporaryChannelController(svc), uuid.New())
			req := httptest.NewRequest(http.MethodPost, "/v1/communication/channels/temp-1/end", nil)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("expected %d, got %d: %s", tc.want, rec.Code, rec.Body.String())
			}
		})
	}
}

func TestTemporaryChannelController_End(t *testing.T) {
	svc := &stubTemporaryChannelService{endRes: &dto.EndTemporaryChatResponse{ChannelID: "temp-1", Message: "Temporary chat ended"}}
	r := newTemporaryChatTestRouter(NewTemporaryChannelController(svc), uuid.New())
	req := httptest.NewRequest(http.MethodPost, "/v1/communication/channels/temp-1/end", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if svc.gotChannelID != "temp-1" {
		t.Fatalf("expected channel id temp-1, got %q", svc.gotChannelID)
	}
}
