package repository

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"
)

// saveVerificationTokenScript atomically rotates a user's verification token:
// drop the previous reverse-index entry (if any), then write both mappings.
var saveVerificationTokenScript = redis.NewScript(`
local old = redis.call('GET', KEYS[1])
if old and old ~= '' then
  redis.call('DEL', 'verify:' .. old)
end
redis.call('SET', KEYS[2], ARGV[1], 'EX', ARGV[2])
redis.call('SET', KEYS[1], ARGV[3], 'EX', ARGV[2])
return 1
`)

// deleteVerificationTokenScript atomically removes a token and its reverse
// index entry, but only when the token still exists (a stale delete must not
// unlink a newer token).
var deleteVerificationTokenScript = redis.NewScript(`
local userID = redis.call('GET', KEYS[1])
if not userID then
  return 0
end
redis.call('DEL', 'verify:user:' .. userID)
redis.call('DEL', KEYS[1])
return 1
`)

type VerificationRepository struct {
	Redis *redis.Client
}

func NewVerificationRepository(redisClient *redis.Client) *VerificationRepository {
	return &VerificationRepository{
		Redis: redisClient,
	}
}

func (r *VerificationRepository) SaveVerificationToken(userID string, token string) error {

	ctx := context.Background()

	return saveVerificationTokenScript.Run(
		ctx,
		r.Redis,
		[]string{"verify:user:" + userID, "verify:" + token},
		userID,
		int((24 * time.Hour).Seconds()),
		token,
	).Err()
}

func (r *VerificationRepository) GetVerificationToken(token string) (string, error) {

	ctx := context.Background()

	return r.Redis.Get(
		ctx,
		"verify:"+token,
	).Result()
}

func (r *VerificationRepository) SaveConsumedVerificationToken(token string, userID string) error {
	ctx := context.Background()

	return r.Redis.Set(
		ctx,
		"verify:consumed:"+token,
		userID,
		10*time.Minute,
	).Err()
}

func (r *VerificationRepository) GoConsumeVerificationToken(token string) (string, error) {
	ctx := context.Background()

	return r.Redis.Get(
		ctx,
		"verify:consumed:"+token,
	).Result()
}

func (r *VerificationRepository) DeleteVerificationToken(token string) error {

	ctx := context.Background()

	return deleteVerificationTokenScript.Run(
		ctx,
		r.Redis,
		[]string{"verify:" + token},
	).Err()
}
