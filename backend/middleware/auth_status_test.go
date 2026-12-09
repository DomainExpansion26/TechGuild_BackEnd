package middleware_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"techguild-backend/database/postgres"
	"techguild-backend/middleware"
	"techguild-backend/models"
	"techguild-backend/utils"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/humatest"
	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// newStatusTestAPI spins up a throwaway huma API with two probe endpoints
// guarded by AuthMiddlewareHuma: a generic protected endpoint and one that
// matches an account-recovery allow-list path.
func newStatusTestAPI(t *testing.T) humatest.TestAPI {
	t.Helper()

	_, api := humatest.New(t)

	huma.Register(api, huma.Operation{
		OperationID: "probe-protected",
		Method:      http.MethodGet,
		Path:        "/probe",
		Security:    []map[string][]string{{"BearerAuth": {}}},
		Middlewares: huma.Middlewares{middleware.AuthMiddlewareHuma(api)},
	}, func(ctx context.Context, input *struct{}) (*struct{}, error) {
		return nil, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "probe-recovery",
		Method:      http.MethodPost,
		Path:        "/auth/2fa/verify-recovery-code",
		Security:    []map[string][]string{{"BearerAuth": {}}},
		Middlewares: huma.Middlewares{middleware.AuthMiddlewareHuma(api)},
	}, func(ctx context.Context, input *struct{}) (*struct{}, error) {
		return nil, nil
	})

	return api
}

func setupStatusTestDB(t *testing.T) *gorm.DB {
	t.Helper()

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", uuid.NewString())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite test database: %v", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get underlying sql.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })

	if err := db.AutoMigrate(&models.User{}); err != nil {
		t.Fatalf("auto-migrate test schema: %v", err)
	}

	prevDB, prevRedis := postgres.DB, postgres.RedisDB
	postgres.DB, postgres.RedisDB = db, nil
	t.Cleanup(func() {
		postgres.DB, postgres.RedisDB = prevDB, prevRedis
	})

	return db
}

func seedUserWithStatus(t *testing.T, db *gorm.DB, status models.UserStatus) *models.User {
	t.Helper()

	user := &models.User{
		FirstName: "Test",
		LastName:  "User",
		Email:     fmt.Sprintf("%s@example.com", uuid.NewString()),
		Status:    status,
	}
	if err := db.Create(user).Error; err != nil {
		t.Fatalf("seed user: %v", err)
	}
	return user
}

func mintAccessToken(t *testing.T, userID string) string {
	t.Helper()

	t.Setenv("JWT_ACCESS_SECRET", "unit-test-jwt-secret-0123456789abcdef0123456789abcdef")

	token, err := utils.GenerateAccessToken(userID, "session-"+userID)
	if err != nil {
		t.Fatalf("mint access token: %v", err)
	}
	return token
}

func TestActiveUserWithValidTokenAllowed(t *testing.T) {
	db := setupStatusTestDB(t)
	api := newStatusTestAPI(t)
	user := seedUserWithStatus(t, db, models.StatusActive)

	resp := api.Get("/probe", "Authorization: Bearer "+mintAccessToken(t, user.ID.String()))
	if resp.Code != http.StatusNoContent {
		t.Fatalf("active user should pass middleware: got %d, want %d, body=%s", resp.Code, http.StatusNoContent, resp.Body.String())
	}
}

func TestNonActiveUserTokensRejected(t *testing.T) {
	statuses := []models.UserStatus{
		models.StatusSuspended,
		models.StatusDeactivated,
		models.StatusPendingDeletion,
		models.StatusDeleted,
		models.StatusRejected,
		models.StatusPendingVerification,
	}

	for _, status := range statuses {
		t.Run(string(status), func(t *testing.T) {
			db := setupStatusTestDB(t)
			api := newStatusTestAPI(t)
			user := seedUserWithStatus(t, db, status)

			resp := api.Get("/probe", "Authorization: Bearer "+mintAccessToken(t, user.ID.String()))
			if resp.Code != http.StatusForbidden {
				t.Fatalf("user with status %q must be rejected: got %d, want %d, body=%s", status, resp.Code, http.StatusForbidden, resp.Body.String())
			}
		})
	}
}

func TestUnknownUserIDTokenRejected(t *testing.T) {
	setupStatusTestDB(t)
	api := newStatusTestAPI(t)

	resp := api.Get("/probe", "Authorization: Bearer "+mintAccessToken(t, uuid.NewString()))
	if resp.Code != http.StatusUnauthorized {
		t.Fatalf("token for unknown user must be rejected: got %d, want %d, body=%s", resp.Code, http.StatusUnauthorized, resp.Body.String())
	}
}

func TestMissingDBFailsClosed(t *testing.T) {
	db := setupStatusTestDB(t)
	api := newStatusTestAPI(t)
	user := seedUserWithStatus(t, db, models.StatusSuspended)

	prev := postgres.DB
	postgres.DB = nil
	t.Cleanup(func() { postgres.DB = prev })

	resp := api.Get("/probe", "Authorization: Bearer "+mintAccessToken(t, user.ID.String()))
	if resp.Code != http.StatusServiceUnavailable {
		t.Fatalf("nil DB must fail closed: got %d, want %d, body=%s", resp.Code, http.StatusServiceUnavailable, resp.Body.String())
	}
}

func TestAccountRecoveryPathBypassesStatusCheck(t *testing.T) {
	db := setupStatusTestDB(t)
	api := newStatusTestAPI(t)
	user := seedUserWithStatus(t, db, models.StatusSuspended)

	resp := api.Post("/auth/2fa/verify-recovery-code", "Authorization: Bearer "+mintAccessToken(t, user.ID.String()))
	if resp.Code != http.StatusNoContent {
		t.Fatalf("account-recovery path must stay reachable: got %d, want %d, body=%s", resp.Code, http.StatusNoContent, resp.Body.String())
	}
}
