package repository

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

const pendingRegistrationTTL = 30 * time.Minute

var ErrPendingRegistrationNotFound = errors.New("pending registration not found")

type PendingRegistration struct {
	ID           string `json:"id"`
	FirstName    string `json:"first_name"`
	LastName     string `json:"last_name"`
	Email        string `json:"email"`
	PasswordHash string `json:"password_hash"`
	Token        string `json:"token"`
}

type PendingRegistrationRepository struct {
	Redis *redis.Client
}

func NewPendingRegistrationRepository(redisClient *redis.Client) *PendingRegistrationRepository {
	return &PendingRegistrationRepository{Redis: redisClient}
}

func pendingRegistrationKey(id string) string {
	return "pending_registration:" + id
}

func pendingRegistrationEmailKey(email string) string {
	return "pending_registration:email:" + email
}

func pendingVerificationTokenKey(token string) string {
	return "pending_verify:" + token
}

func pendingVerificationUserKey(id string) string {
	return "pending_verify:user:" + id
}

func (r *PendingRegistrationRepository) Save(reg *PendingRegistration) error {
	if r.Redis == nil {
		return errors.New("redis unavailable")
	}

	ctx := context.Background()
	emailKey := pendingRegistrationEmailKey(reg.Email)

	existingID, err := r.Redis.Get(ctx, emailKey).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return err
	}
	if existingID != "" {
		reg.ID = existingID
	} else if reg.ID == "" {
		reg.ID = uuid.NewString()
	}

	payload, err := json.Marshal(reg)
	if err != nil {
		return err
	}

	oldToken, _ := r.Redis.Get(ctx, pendingVerificationUserKey(reg.ID)).Result()

	pipe := r.Redis.TxPipeline()
	if oldToken != "" && oldToken != reg.Token {
		pipe.Del(ctx, pendingVerificationTokenKey(oldToken))
	}
	pipe.Set(ctx, pendingRegistrationKey(reg.ID), payload, pendingRegistrationTTL)
	pipe.Set(ctx, emailKey, reg.ID, pendingRegistrationTTL)
	pipe.Set(ctx, pendingVerificationTokenKey(reg.Token), reg.ID, pendingRegistrationTTL)
	pipe.Set(ctx, pendingVerificationUserKey(reg.ID), reg.Token, pendingRegistrationTTL)

	_, err = pipe.Exec(ctx)
	return err
}

func (r *PendingRegistrationRepository) GetByToken(token string) (*PendingRegistration, error) {
	if r.Redis == nil {
		return nil, errors.New("redis unavailable")
	}

	ctx := context.Background()

	id, err := r.Redis.Get(ctx, pendingVerificationTokenKey(token)).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return nil, ErrPendingRegistrationNotFound
		}
		return nil, err
	}

	raw, err := r.Redis.Get(ctx, pendingRegistrationKey(id)).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return nil, ErrPendingRegistrationNotFound
		}
		return nil, err
	}

	var reg PendingRegistration
	if err := json.Unmarshal([]byte(raw), &reg); err != nil {
		return nil, err
	}
	reg.ID = id

	if reg.Token != token {
		_ = r.Redis.Del(ctx, pendingVerificationTokenKey(token)).Err()
		return nil, ErrPendingRegistrationNotFound
	}

	currentID, err := r.Redis.Get(ctx, pendingRegistrationEmailKey(reg.Email)).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			_ = r.Redis.Del(ctx, pendingVerificationTokenKey(token)).Err()
			return nil, ErrPendingRegistrationNotFound
		}
		return nil, err
	}
	if currentID != id {
		_ = r.Redis.Del(ctx, pendingVerificationTokenKey(token)).Err()
		return nil, ErrPendingRegistrationNotFound
	}

	return &reg, nil
}

func (r *PendingRegistrationRepository) GetByEmail(email string) (*PendingRegistration, error) {
	if r.Redis == nil {
		return nil, errors.New("redis unavailable")
	}

	ctx := context.Background()
	emailKey := pendingRegistrationEmailKey(email)

	id, err := r.Redis.Get(ctx, emailKey).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return nil, ErrPendingRegistrationNotFound
		}
		return nil, err
	}

	raw, err := r.Redis.Get(ctx, pendingRegistrationKey(id)).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			_ = r.Redis.Del(ctx, emailKey).Err()
			return nil, ErrPendingRegistrationNotFound
		}
		return nil, err
	}

	var reg PendingRegistration
	if err := json.Unmarshal([]byte(raw), &reg); err != nil {
		return nil, err
	}
	reg.ID = id

	return &reg, nil
}

func (r *PendingRegistrationRepository) Delete(token string) error {
	if r.Redis == nil {
		return nil
	}

	ctx := context.Background()

	id, err := r.Redis.Get(ctx, pendingVerificationTokenKey(token)).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return nil
		}
		return err
	}

	raw, err := r.Redis.Get(ctx, pendingRegistrationKey(id)).Result()
	if err == nil {
		var reg PendingRegistration
		if json.Unmarshal([]byte(raw), &reg) == nil && reg.Token == token {
			emailKey := pendingRegistrationEmailKey(reg.Email)
			currentID, _ := r.Redis.Get(ctx, emailKey).Result()

			pipe := r.Redis.TxPipeline()
			pipe.Del(ctx, pendingRegistrationKey(id))
			pipe.Del(ctx, pendingVerificationUserKey(id))
			pipe.Del(ctx, pendingVerificationTokenKey(token))
			if currentID == "" || currentID == id {
				pipe.Del(ctx, emailKey)
			}
			_, err = pipe.Exec(ctx)
			return err
		}
	}

	return r.Redis.Del(ctx, pendingVerificationTokenKey(token)).Err()
}
