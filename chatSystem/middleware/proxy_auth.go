package middleware

import (
	"crypto/subtle"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
)

const CentrifugoProxySecretHeader = "X-Centrifugo-Proxy-Secret"

// CentrifugoProxyAuthHuma protects the internal subscribe-proxy endpoint used by Centrifugo.
func CentrifugoProxyAuthHuma(api huma.API, expectedSecret string) func(ctx huma.Context, next func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		if expectedSecret == "" {
			huma.WriteErr(api, ctx, http.StatusServiceUnavailable, "Service temporarily unavailable")
			return
		}
		provided := ctx.Header(CentrifugoProxySecretHeader)
		if subtle.ConstantTimeCompare([]byte(provided), []byte(expectedSecret)) != 1 {
			huma.WriteErr(api, ctx, http.StatusUnauthorized, "Unauthorized")
			return
		}
		next(ctx)
	}
}
