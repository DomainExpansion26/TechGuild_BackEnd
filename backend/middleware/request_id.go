package middleware

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"

	"github.com/gin-gonic/gin"
)

type contextKey string

const requestIDKey contextKey = "request_id"

func generateRequestID() (string, error) {
	id := make([]byte, 16)

	if _, err := rand.Read(id); err != nil {
		return "", err
	}

	return hex.EncodeToString(id), nil
}

func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		requestID, err := generateRequestID()
		if err != nil {
			slog.Error("Failed to generate request id : ", "error", err)
			c.AbortWithStatus(500)
			return
		}

		c.Header("X-Request-ID", requestID)

		ctx := context.WithValue(c.Request.Context(), requestIDKey, requestID)

		c.Request = c.Request.WithContext(ctx)

		c.Next()
	}
}

func RequestIDFromContext(ctx context.Context) string {
	requestID, _ := ctx.Value(requestIDKey).(string)
	return requestID
}

func LoggerFromContext(ctx context.Context) *slog.Logger {
	requestID := RequestIDFromContext(ctx)
	if requestID == "" {
		return slog.Default()
	}

	return slog.Default().With("request_id", requestID)
}
