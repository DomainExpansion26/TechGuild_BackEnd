package controllers

import (
	"bytes"
	"context"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"techguild-chat/dto"
	"techguild-chat/utils"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humagin"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type stubFileService struct {
	maxBytes int64
	called   bool
}

func (s *stubFileService) UploadFileContent(_ context.Context, _ uuid.UUID, _ string, _ string, _ []byte, _ int64, _ string) (*dto.UploadFileResponse, error) {
	s.called = true
	return &dto.UploadFileResponse{MessageID: "ok"}, nil
}

func (s *stubFileService) MaxFileSizeBytes() int64 {
	return s.maxBytes
}

func newUploadTestRouter(ctrl *FileController) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	api := humagin.New(r, huma.DefaultConfig("test", "1.0.0"))
	huma.Register(api, huma.Operation{
		OperationID: "upload-test",
		Method:      http.MethodPost,
		Path:        "/v1/communication/channels/{id}/files",
		Middlewares: huma.Middlewares{
			func(ctx huma.Context, next func(huma.Context)) {
				next(huma.WithValue(ctx, utils.UserIDKey, uuid.New().String()))
			},
		},
	}, ctrl.UploadFileHandler)
	return r
}

func makeMultipartUpload(t *testing.T, filename string, data []byte) (*http.Request, error) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	fw, err := w.CreateFormFile("file", filename)
	if err != nil {
		return nil, err
	}
	if _, err := fw.Write(data); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/communication/channels/dm-1/files", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	return req, nil
}

func TestUploadFileHandler_RejectsOversizedFileBeforeService(t *testing.T) {
	svc := &stubFileService{maxBytes: 10}
	r := newUploadTestRouter(NewFileController(svc))

	req, err := makeMultipartUpload(t, "big.md", bytes.Repeat([]byte("a"), 11))
	if err != nil {
		t.Fatalf("build multipart: %v", err)
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), utils.ErrFileSizeExceeded.Error()) {
		t.Fatalf("expected ErrFileSizeExceeded message, got %s", rec.Body.String())
	}
	if svc.called {
		t.Fatal("expected service not to be called for oversized upload")
	}
}

func TestReadUploadContentLimited_RejectsStreamExceedingLimit(t *testing.T) {
	_, err := readUploadContentLimited(bytes.NewReader([]byte("0123456789")), 5)
	if !errors.Is(err, utils.ErrFileSizeExceeded) {
		t.Fatalf("expected ErrFileSizeExceeded, got %v", err)
	}

	got, err := readUploadContentLimited(bytes.NewReader([]byte("12345")), 5)
	if err != nil {
		t.Fatalf("expected exact-limit upload to succeed, got %v", err)
	}
	if string(got) != "12345" {
		t.Fatalf("unexpected bytes: %q", string(got))
	}
}
