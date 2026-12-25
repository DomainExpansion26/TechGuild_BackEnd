package service

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"

	"github.com/redis/go-redis/v9"

	"techguild-backend/apperrors"
)

const (
	accountLockoutMaxAttempts = 5
	accountLockoutWindow      = 5 * time.Minute
	accountLockoutDuration    = 15 * time.Minute
)

// One Redis key per normalized account identifier.
// The email itself is never stored in the key.
func (s *AuthService) accountLockoutKeys(email string) (string, string) {
	mac := hmac.New(sha256.New, []byte(s.cfg.AccountLockoutPepper))
	mac.Write([]byte(email))
	hash := hex.EncodeToString(mac.Sum(nil))

	base := "auth:account_lockout:v1:" + hash
	return base + ":attempts", base + ":locked"
}

var checkAccountLockoutScript = redis.NewScript(`
local exists = redis.call("EXISTS", KEYS[1])

if exists == 0 then
    return 0
end

local ttl = redis.call("PTTL", KEYS[1])

if ttl == -1 then
    return -1
end

if ttl > 0 then
    return ttl
end

return 0
`)

var recordFailedAccountLoginScript = redis.NewScript(`
if redis.call("EXISTS", KEYS[2]) == 1 then
    return 0
end

local count = redis.call("INCR", KEYS[1])

if count == 1 then
    redis.call("EXPIRE", KEYS[1], ARGV[1])
end

if count >= tonumber(ARGV[2]) then
    redis.call("SET", KEYS[2], "1", "EX", ARGV[3])
    redis.call("DEL", KEYS[1])
    return 1
end

return 0
`)

var resetAccountLockoutScript = redis.NewScript(`
redis.call("DEL", KEYS[1], KEYS[2])
return 1
`)

func (s *AuthService) checkAccountLockout(email string) error {
	if s.verificationRepo.Redis == nil {
		return errors.New("login temporarily unavailable")
	}

	_, lockKey := s.accountLockoutKeys(email)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	result, err := checkAccountLockoutScript.Run(
		ctx,
		s.verificationRepo.Redis,
		[]string{lockKey},
	).Int64()

	if err != nil {
		return errors.New("login temporarily unavailable")
	}

	if result > 0 {
		return apperrors.ErrTooManyFailedAttempts
	}

	return nil
}

func (s *AuthService) recordFailedAccountLogin(email string) error {
	if s.verificationRepo.Redis == nil {
		return errors.New("login temporarily unavailable")
	}

	attemptsKey, lockKey := s.accountLockoutKeys(email)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	_, err := recordFailedAccountLoginScript.Run(
		ctx,
		s.verificationRepo.Redis,
		[]string{attemptsKey, lockKey},
		int(accountLockoutWindow.Seconds()),
		accountLockoutMaxAttempts,
		int(accountLockoutDuration.Seconds()),
	).Int64()

	if err != nil {
		return errors.New("login temporarily unavailable")
	}

	return nil
}

func (s *AuthService) clearAccountLockout(email string) error {
	if s.verificationRepo.Redis == nil {
		return errors.New("login temporarily unavailable")
	}

	attemptsKey, lockKey := s.accountLockoutKeys(email)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	return resetAccountLockoutScript.Run(
		ctx,
		s.verificationRepo.Redis,
		[]string{attemptsKey, lockKey},
	).Err()
}
