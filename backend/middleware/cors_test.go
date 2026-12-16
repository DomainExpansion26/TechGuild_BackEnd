package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"techguild-backend/config"

	"github.com/gin-gonic/gin"
)

func TestCORSPreviewOrigin(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cfg := &config.Config{
		FrontendURL: "https://techguild.vercel.app",
	}

	tests := []struct {
		name            string
		appEnv          string
		ginMode         string
		origin          string
		wantAllowOrigin bool
	}{
		{
			name:            "preview origin allowed in development",
			appEnv:          "development",
			origin:          "https://techguild-feature123-techguild-staging.vercel.app",
			wantAllowOrigin: true,
		},
		{
			name:            "preview origin rejected in production",
			appEnv:          "production",
			origin:          "https://techguild-feature123-techguild-staging.vercel.app",
			wantAllowOrigin: false,
		},
		{
			name:            "preview origin rejected in release mode",
			ginMode:         "release",
			origin:          "https://techguild-feature123-techguild-staging.vercel.app",
			wantAllowOrigin: false,
		},
		{
			name:            "configured frontend allowed in production",
			appEnv:          "production",
			origin:          "https://techguild.vercel.app",
			wantAllowOrigin: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("APP_ENV", tt.appEnv)
			t.Setenv("GIN_MODE", tt.ginMode)

			router := gin.New()
			router.Use(CORS(cfg))
			router.GET("/test", func(c *gin.Context) {
				c.Status(http.StatusOK)
			})

			req := httptest.NewRequest(http.MethodGet, "/test", nil)
			req.Header.Set("Origin", tt.origin)

			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			got := rec.Header().Get("Access-Control-Allow-Origin") == tt.origin

			if got != tt.wantAllowOrigin {
				t.Errorf("origin allowed = %v, want %v", got, tt.wantAllowOrigin)
			}
		})
	}
}
