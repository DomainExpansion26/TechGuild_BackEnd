package middleware

import (
	"context"
	"net/http"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"
)

func TestCentrifugoProxyAuthHuma(t *testing.T) {
	tests := []struct {
		name   string
		secret string
		header string
		want   int
	}{
		{name: "unset secret fails closed", secret: "", header: "", want: http.StatusServiceUnavailable},
		{name: "missing header rejected", secret: "proxy-secret", header: "", want: http.StatusUnauthorized},
		{name: "wrong header rejected", secret: "proxy-secret", header: "wrong", want: http.StatusUnauthorized},
		{name: "correct header accepted", secret: "proxy-secret", header: "proxy-secret", want: http.StatusNoContent},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, api := humatest.New(t)
			huma.Register(api, huma.Operation{
				OperationID: "proxy-probe",
				Method:      http.MethodGet,
				Path:        "/proxy",
				Middlewares: huma.Middlewares{CentrifugoProxyAuthHuma(api, tc.secret)},
			}, func(ctx context.Context, input *struct{}) (*struct{}, error) {
				return nil, nil
			})

			args := []any{}
			if tc.header != "" {
				args = append(args, CentrifugoProxySecretHeader+": "+tc.header)
			}
			resp := api.Get("/proxy", args...)
			if resp.Code != tc.want {
				t.Fatalf("got status %d, want %d, body=%s", resp.Code, tc.want, resp.Body.String())
			}
		})
	}
}
