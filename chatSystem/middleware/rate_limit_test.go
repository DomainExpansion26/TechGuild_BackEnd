package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"techguild-chat/utils"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humagin"
	"github.com/gin-gonic/gin"
)

type memoryRateLimitStore struct {
	mu     sync.Mutex
	counts map[string]int64
	ttl    time.Duration
}

func (m *memoryRateLimitStore) Increment(_ context.Context, key string, window time.Duration) (int64, time.Duration, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.counts[key]++
	ttl := m.ttl
	if ttl == 0 {
		ttl = window
	}
	return m.counts[key], ttl, nil
}

func TestRateLimitWithStoreHuma_EnforcesPerUserAndRetryAfter(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	api := humagin.New(r, huma.DefaultConfig("test", "1.0.0"))
	store := &memoryRateLimitStore{counts: make(map[string]int64), ttl: 42 * time.Second}

	huma.Register(api, huma.Operation{
		OperationID: "rl-test",
		Method:      http.MethodGet,
		Path:        "/rl",
		Middlewares: huma.Middlewares{
			func(ctx huma.Context, next func(huma.Context)) {
				userID := ctx.Header("X-Test-User")
				next(huma.WithValue(ctx, utils.UserIDKey, userID))
			},
			RateLimitWithStoreHuma(api, store, "messages", 2, time.Minute),
		},
	}, func(_ context.Context, _ *struct{}) (*struct{}, error) {
		return &struct{}{}, nil
	})

	doReq := func(user string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/rl", nil)
		req.Header.Set("X-Test-User", user)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}

	if rec := doReq("user-1"); rec.Code != http.StatusNoContent {
		t.Fatalf("req 1 expected 204, got %d", rec.Code)
	}
	if rec := doReq("user-1"); rec.Code != http.StatusNoContent {
		t.Fatalf("req 2 expected 204, got %d", rec.Code)
	}
	rec3 := doReq("user-1")
	if rec3.Code != http.StatusTooManyRequests {
		t.Fatalf("req 3 expected 429, got %d", rec3.Code)
	}
	if got := rec3.Header().Get("Retry-After"); got != "42" {
		t.Fatalf("expected Retry-After=42, got %q", got)
	}

	// Different user has its own bucket.
	if rec := doReq("user-2"); rec.Code != http.StatusNoContent {
		t.Fatalf("user-2 req 1 expected 204, got %d", rec.Code)
	}
}

type failingRateLimitStore struct{}

func (failingRateLimitStore) Increment(_ context.Context, _ string, _ time.Duration) (int64, time.Duration, error) {
	return 0, 0, context.DeadlineExceeded
}

func TestRateLimitWithStoreHuma_FailClosedOnStoreError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	api := humagin.New(r, huma.DefaultConfig("test", "1.0.0"))

	huma.Register(api, huma.Operation{
		OperationID: "rl-fail-test",
		Method:      http.MethodGet,
		Path:        "/rl-fail",
		Middlewares: huma.Middlewares{
			func(ctx huma.Context, next func(huma.Context)) {
				next(huma.WithValue(ctx, utils.UserIDKey, "user-1"))
			},
			RateLimitWithStoreHuma(api, failingRateLimitStore{}, "messages", 2, time.Minute),
		},
	}, func(_ context.Context, _ *struct{}) (*struct{}, error) {
		return &struct{}{}, nil
	})

	req := httptest.NewRequest(http.MethodGet, "/rl-fail", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 on store error, got %d", rec.Code)
	}
}
