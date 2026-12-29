package middleware

import (
	"context"
	"fmt"
	"log"
	"math"
	"net/http"
	"strconv"
	"time"

	"techguild-chat/utils"

	"github.com/danielgtaylor/huma/v2"
	"github.com/redis/go-redis/v9"
)

// RateLimitStore increments a fixed-window counter and returns (count, ttl, err).
type RateLimitStore interface {
	Increment(ctx context.Context, key string, window time.Duration) (int64, time.Duration, error)
}

type redisRateLimitStore struct {
	client *redis.Client
}

func (s *redisRateLimitStore) Increment(ctx context.Context, key string, window time.Duration) (int64, time.Duration, error) {
	count, err := s.client.Incr(ctx, key).Result()
	if err != nil {
		return 0, 0, err
	}
	if count == 1 {
		if err := s.client.Expire(ctx, key, window).Err(); err != nil {
			return count, window, err
		}
		return count, window, nil
	}
	ttl, err := s.client.TTL(ctx, key).Result()
	if err != nil || ttl <= 0 {
		_ = s.client.Expire(ctx, key, window).Err()
		return count, window, nil
	}
	return count, ttl, nil
}

// RateLimitHuma enforces a per-user fixed-window rate limit using Redis.
// When redisClient is nil or limit <= 0, the middleware is a no-op.
func RateLimitHuma(api huma.API, redisClient *redis.Client, bucket string, limit int, window time.Duration) func(ctx huma.Context, next func(huma.Context)) {
	if redisClient == nil || limit <= 0 || window <= 0 {
		return func(ctx huma.Context, next func(huma.Context)) { next(ctx) }
	}
	return RateLimitWithStoreHuma(api, &redisRateLimitStore{client: redisClient}, bucket, limit, window)
}

// RateLimitWithStoreHuma enforces a per-user fixed-window rate limit backed by RateLimitStore.
func RateLimitWithStoreHuma(api huma.API, store RateLimitStore, bucket string, limit int, window time.Duration) func(ctx huma.Context, next func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		if store == nil || limit <= 0 || window <= 0 {
			next(ctx)
			return
		}
		userID, err := utils.GetUserIDFromContext(ctx.Context())
		if err != nil || userID == "" {
			huma.WriteErr(api, ctx, http.StatusUnauthorized, "Unauthorized")
			return
		}

		key := fmt.Sprintf("chat:ratelimit:%s:%s", bucket, userID)
		count, ttl, err := store.Increment(ctx.Context(), key, window)
		if err != nil {
			log.Printf("[ChatRateLimit] Redis error for bucket=%s user=%s: %v", bucket, userID, err)
			huma.WriteErr(api, ctx, http.StatusServiceUnavailable, "Service temporarily unavailable")
			return
		}

		if count > int64(limit) {
			retryAfter := int(math.Ceil(ttl.Seconds()))
			if retryAfter < 1 {
				retryAfter = 1
			}
			ctx.SetHeader("Retry-After", strconv.Itoa(retryAfter))
			huma.WriteErr(api, ctx, http.StatusTooManyRequests, "Rate limit exceeded. Please retry later.")
			return
		}

		next(ctx)
	}
}
