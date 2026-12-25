package middleware

import (
	"context"
	"fmt"
	"net/http"
	"net/netip"
	"strconv"
	"techguild-backend/database/postgres"
	"techguild-backend/utils"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

type RateLimitRoute struct {
	Method     string
	Path       string
	Capacity   int64
	RefillRate float64
}

type TokenBucketConfig struct {
	Pepper   []byte
	Resolver *utils.IPResolver
	Routes   []RateLimitRoute
}

var tokenBucketScript = redis.NewScript(`
local capacity = tonumber(ARGV[1])
local refill_rate = tonumber(ARGV[2])

local time = redis.call("TIME")
local now = tonumber(time[1]) + tonumber(time[2]) / 1000000

local data = redis.call("HMGET", KEYS[1], "tokens", "last_refill")

local tokens = tonumber(data[1])
local last_refill = tonumber(data[2])

if tokens == nil then
    tokens = capacity
    last_refill = now
end

local elapsed = math.max(0, now - last_refill)
tokens = math.min(capacity, tokens + elapsed * refill_rate)

local allowed = 0
local retry_after = 0

if tokens >= 1 then
    tokens = tokens - 1
    allowed = 1
else
    retry_after = math.ceil((1 - tokens) / refill_rate)
end

redis.call("HSET", KEYS[1],
    "tokens", tokens,
    "last_refill", now
)

local ttl = math.ceil(capacity / refill_rate) + 60
redis.call("EXPIRE", KEYS[1], ttl)

return {allowed, retry_after}
`)

func TokenBucketMiddleware(cfg TokenBucketConfig) gin.HandlerFunc {
	return func(c *gin.Context) {
		// only apply to configured routes
		var matchedRoute *RateLimitRoute

		for i := range cfg.Routes {
			route := &cfg.Routes[i]

			if c.Request.Method == route.Method && c.Request.URL.Path == route.Path {
				matchedRoute = route
				break
			}
		}

		if matchedRoute == nil {
			c.Next()
			return
		}

		if matchedRoute.Capacity <= 0 || matchedRoute.RefillRate <= 0 || len(cfg.Pepper) == 0 || cfg.Resolver == nil {
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": "Rate limiter configuration error"})
			return
		}

		clientIp, ok := utils.GetClientIPFromContext(c.Request.Context())
		if !ok {
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": "Client IP Unavailable"})
			return
		}

		// Hash the IP before using it in Redis keys.
		// Do not store raw client IP addresses.
		addr, err := netip.ParseAddr(clientIp)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": "Invalid Client IP"})
			return
		}

		ipHash := cfg.Resolver.Hash(addr, cfg.Pepper)
		key := "rate_limit:ip:" + matchedRoute.Method + ":" + matchedRoute.Path + ":" + ipHash

		ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		defer cancel()

		if postgres.RedisDB == nil {
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "Rate limiter unavailable"})
			return
		}

		result, err := tokenBucketScript.Run(ctx, postgres.RedisDB, []string{key}, matchedRoute.Capacity, matchedRoute.RefillRate).Slice()
		if err != nil {
			// Fail closed: do not bypass auth rate limiting
			// when Redis is unavailable.
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "Rate limiter temporary unavailable"})
			return
		}

		if len(result) != 2 {
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "Invalid Rate Limiter Response"})
			return
		}

		allowed, err := redisInt(result[0])
		if err != nil {
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "Invalid Rate limiter Response"})
			return
		}

		retryAfter, err := redisInt(result[1])
		if err != nil {
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "Invalid Rate Limiter Response"})
			return
		}

		if allowed == 0 {
			c.Header("Retry-After", strconv.FormatInt(retryAfter, 10))
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": "Too many requests"})
			return
		}

		c.Next()
	}
}

func redisInt(value interface{}) (int64, error) {
	switch v := value.(type) {
	case int64:
		return v, nil
	case string:
		return strconv.ParseInt(v, 10, 64)
	case []byte:
		return strconv.ParseInt(string(v), 10, 64)
	case float64:
		return int64(v), nil
	default:
		return 0, fmt.Errorf("Unexpected redis value type : %T", value)
	}
}
