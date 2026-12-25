package middleware

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"techguild-backend/database/postgres"
	"techguild-backend/models"
	"techguild-backend/utils"

	"github.com/danielgtaylor/huma/v2"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

type Claims struct {
	UserID    string `json:"user_id"`
	SessionID string `json:"session_id"`
	Type      string `json:"type"`
	jwt.RegisteredClaims
}

// accountRecoveryPaths lists endpoints a non-active account must still be able
// to reach with a valid token (account-recovery flows). Exact path match.
// The 2FA login-completion endpoints are currently public (temp-token auth),
// but they stay allow-listed in case they move behind this middleware.
var accountRecoveryPaths = map[string]struct{}{
	"/auth/2fa/verify-login":         {},
	"/auth/2fa/verify-recovery-code": {},
}

func authenticateRequest(ctx context.Context, authHeader string, path string) (*Claims, int, string) {
	if authHeader == "" {
		return nil, http.StatusUnauthorized, "Authorization header missing"
	}

	tokenString := strings.TrimPrefix(authHeader, "Bearer ")

	// Token blacklist check.
	if postgres.RedisDB != nil {
		tokenHash := utils.HashToken(tokenString)

		blacklisted, err := postgres.RedisDB.Exists(
			ctx,
			"blacklist:"+tokenHash,
		).Result()

		if err != nil {
			return nil, http.StatusServiceUnavailable, "Service temporarily unavailable"
		}

		if blacklisted > 0 {
			return nil, http.StatusUnauthorized, "Token has been revoked"
		}
	}

	// JWT validation.
	token, err := jwt.ParseWithClaims(
		tokenString,
		&Claims{},
		func(t *jwt.Token) (interface{}, error) {
			return utils.GetAccessSecret(), nil
		},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
	)

	if err != nil || !token.Valid {
		return nil, http.StatusUnauthorized, "Invalid or expired token"
	}

	claims, ok := token.Claims.(*Claims)
	if !ok || claims.Type != "access" ||
		claims.UserID == "" || claims.SessionID == "" {
		return nil, http.StatusUnauthorized, "Invalid token claims"
	}

	// Session and account revocation checks.
	if postgres.RedisDB != nil {
		revoked, err := postgres.RedisDB.Exists(
			ctx,
			"session_revoked:"+claims.SessionID,
		).Result()

		if err != nil {
			return nil, http.StatusServiceUnavailable, "Service temporarily unavailable"
		}

		if revoked > 0 {
			return nil, http.StatusUnauthorized, "Session has been revoked"
		}

		rawTS, err := postgres.RedisDB.Get(
			ctx,
			"user_revoked_before:"+claims.UserID,
		).Result()

		if err != nil && err != redis.Nil {
			return nil, http.StatusServiceUnavailable, "Service temporarily unavailable"
		}

		if err == nil {
			revokedBefore, convErr := strconv.ParseInt(rawTS, 10, 64)

			if convErr == nil &&
				(claims.IssuedAt == nil ||
					claims.IssuedAt.Time.Unix() <= revokedBefore) {
				return nil, http.StatusUnauthorized, "Session has been revoked"
			}
		}
	}

	// Authoritative user-status check.
	if _, recovery := accountRecoveryPaths[path]; !recovery {
		if postgres.DB == nil {
			return nil, http.StatusServiceUnavailable, "Service temporarily unavailable"
		}

		var user models.User

		if err := postgres.DB.
			Select("id", "status").
			Where("id = ?", claims.UserID).
			First(&user).Error; err != nil {

			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, http.StatusUnauthorized, "Account no longer exists"
			}

			return nil, http.StatusServiceUnavailable, "Service temporarily unavailable"
		}

		if user.Status != models.StatusActive {
			return nil, http.StatusForbidden, "Account is not active"
		}
	}

	return claims, 0, ""
}

func AuthMiddlewareHuma(api huma.API) func(ctx huma.Context, next func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		claims, status, message := authenticateRequest(
			ctx.Context(),
			ctx.Header("Authorization"),
			ctx.URL().Path,
		)

		if status != 0 {
			huma.WriteErr(api, ctx, status, message)
			return
		}

		newCtx := huma.WithValue(ctx, utils.UserIDKey, claims.UserID)
		newCtx = huma.WithValue(newCtx, utils.SessionIDKey, claims.SessionID)

		next(newCtx)
	}
}

func DocsAuthMiddlewareHuma(api huma.API) func(ctx huma.Context, next func(huma.Context)) {
	auth := AuthMiddlewareHuma(api)

	protectedPaths := map[string]bool{
		"/docs":             true,
		"/openapi.json":     true,
		"/openapi-3.0.json": true,
		"/openapi.yaml":     true,
		"/openapi-3.0.yaml": true,
	}

	return func(ctx huma.Context, next func(huma.Context)) {
		if protectedPaths[ctx.URL().Path] {
			auth(ctx, next)
			return
		}

		next(ctx)
	}
}

func AdminMiddlewareHuma(api huma.API) func(ctx huma.Context, next func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		userID, _ := ctx.Context().Value(utils.UserIDKey).(string)
		if userID == "" {
			huma.WriteErr(api, ctx, http.StatusUnauthorized, "Unauthorized: user ID missing")
			return
		}

		var user models.User
		if err := postgres.DB.Where("id = ?", userID).First(&user).Error; err != nil {
			huma.WriteErr(api, ctx, http.StatusUnauthorized, "Unauthorized: user not found")
			return
		}

		if user.AccountType == nil || *user.AccountType != models.AccountTypeAdmin {
			huma.WriteErr(api, ctx, http.StatusForbidden, "Forbidden: Admin access required")
			return
		}

		next(ctx)
	}
}

func ClientMiddlewareHuma(api huma.API) func(ctx huma.Context, next func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		userID, _ := ctx.Context().Value(utils.UserIDKey).(string)
		if userID == "" {
			huma.WriteErr(api, ctx, http.StatusUnauthorized, "Unauthorized: user ID missing")
			return
		}

		var user models.User
		if err := postgres.DB.Where("id = ?", userID).First(&user).Error; err != nil {
			huma.WriteErr(api, ctx, http.StatusUnauthorized, "Unauthorized: user not found")
			return
		}

		if user.AccountType == nil {
			huma.WriteErr(api, ctx, http.StatusForbidden, "Forbidden: Client access required")
			return
		}

		accType := string(*user.AccountType)
		if accType != string(models.AccountTypeClientAdmin) &&
			accType != string(models.AccountTypeClient) &&
			accType != string(models.AccountTypeClientOwner) &&
			accType != string(models.AccountTypeClientMember) {
			huma.WriteErr(api, ctx, http.StatusForbidden, "Forbidden: Client access required")
			return
		}

		next(ctx)
	}
}

func AuthMiddlewareGin() gin.HandlerFunc {
	return func(c *gin.Context) {
		claims, status, message := authenticateRequest(
			c.Request.Context(),
			c.GetHeader("Authorization"),
			c.Request.URL.Path,
		)

		if status != 0 {
			c.AbortWithStatusJSON(status, gin.H{
				"error": message,
			})
			return
		}

		c.Set(string(utils.UserIDKey), claims.UserID)
		c.Set(string(utils.SessionIDKey), claims.SessionID)

		c.Next()
	}
}

func ProtectedAssetsAuthGin() gin.HandlerFunc {
	auth := AuthMiddlewareGin()

	return func(c *gin.Context) {
		path := c.Request.URL.Path

		protected := path == "/postman.json" ||
			path == "/uploads" ||
			strings.HasPrefix(path, "/uploads/")

		if !protected {
			c.Next()
			return
		}

		auth(c)
	}
}
