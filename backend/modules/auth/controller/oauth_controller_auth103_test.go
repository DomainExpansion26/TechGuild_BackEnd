package controller

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"techguild-backend/database/postgres"
)

// AUTH-103: when Redis Set fails, storeExchangeCode must fall back to the
// in-memory cache so the exchange code is still redeemable exactly once.
func TestStoreExchangeCode_FallsBackToLocalCacheOnRedisFailure(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("start miniredis: %v", err)
	}
	addr := mr.Addr()
	mr.Close() // Redis is now unreachable; the client still has a non-nil handle.

	client := redis.NewClient(&redis.Options{Addr: addr, DialTimeout: 100 * time.Millisecond, MaxRetries: -1})
	t.Cleanup(func() { _ = client.Close() })

	prev := postgres.RedisDB
	postgres.RedisDB = client
	t.Cleanup(func() { postgres.RedisDB = prev })

	c := NewOAuthController(nil)
	ctx := context.Background()

	c.storeExchangeCode(ctx, "exchange-1", &OAuthExchangeData{Message: "hello", AccessToken: "tok"})

	got, ok := c.consumeExchangeCode(ctx, "exchange-1")
	if !ok || got == nil {
		t.Fatal("exchange code must be redeemable after a Redis Set failure")
	}
	if got.Message != "hello" || got.AccessToken != "tok" {
		t.Fatalf("redeemed payload = %+v", got)
	}

	if _, ok := c.consumeExchangeCode(ctx, "exchange-1"); ok {
		t.Fatal("exchange code must be single-use")
	}
}
