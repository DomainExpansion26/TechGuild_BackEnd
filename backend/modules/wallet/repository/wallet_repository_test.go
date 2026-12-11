package repository

import (
	"fmt"
	"sync"
	"testing"

	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"techguild-backend/database/postgres"
	"techguild-backend/models"
)

func setupWalletRepoTestDB(t *testing.T) {
	t.Helper()

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", uuid.NewString())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatalf("open sqlite test database: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get underlying sql.DB: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })

	if err := db.AutoMigrate(&models.Wallet{}); err != nil {
		t.Fatalf("auto-migrate wallet schema: %v", err)
	}

	previous := postgres.DB
	postgres.DB = db
	t.Cleanup(func() { postgres.DB = previous })
}

// PAY-104: a second Create for the same UserID must not surface a duplicate-key
// error; it must return the existing wallet.
func TestWalletCreate_SecondCreateReturnsExisting(t *testing.T) {
	setupWalletRepoTestDB(t)
	repo := NewWalletRepository()
	userID := uuid.New()

	first := &models.Wallet{UserID: userID, Currency: "INR"}
	if err := repo.Create(first); err != nil {
		t.Fatalf("first create: %v", err)
	}

	second := &models.Wallet{UserID: userID, Currency: "INR"}
	if err := repo.Create(second); err != nil {
		t.Fatalf("second create for same UserID must not error, got: %v", err)
	}
	if second.ID != first.ID {
		t.Fatalf("second create must return existing wallet: got id %s want %s", second.ID, first.ID)
	}

	var count int64
	if err := postgres.DB.Model(&models.Wallet{}).Where("user_id = ?", userID).Count(&count).Error; err != nil {
		t.Fatalf("count wallets: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected exactly one wallet row, got %d", count)
	}
}

// PAY-104: concurrent first-use creates must all succeed and resolve to the
// single wallet row (no duplicate-key errors).
func TestWalletCreate_ConcurrentReturnsExisting(t *testing.T) {
	setupWalletRepoTestDB(t)
	repo := NewWalletRepository()
	userID := uuid.New()

	const goroutines = 8
	var wg sync.WaitGroup
	ids := make([]uuid.UUID, goroutines)
	errs := make([]error, goroutines)
	wg.Add(goroutines)
	for i := 0; i < goroutines; i++ {
		go func(i int) {
			defer wg.Done()
			w := &models.Wallet{UserID: userID, Currency: "INR"}
			errs[i] = repo.Create(w)
			ids[i] = w.ID
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("goroutine %d create failed: %v", i, err)
		}
	}
	for i := 1; i < goroutines; i++ {
		if ids[i] != ids[0] {
			t.Fatalf("concurrent create %d resolved to id %s, want %s", i, ids[i], ids[0])
		}
	}

	var count int64
	if err := postgres.DB.Model(&models.Wallet{}).Where("user_id = ?", userID).Count(&count).Error; err != nil {
		t.Fatalf("count wallets: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected exactly one wallet row after concurrent creates, got %d", count)
	}
}
