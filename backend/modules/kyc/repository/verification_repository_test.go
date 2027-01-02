package repository

import (
	"errors"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func TestVerificationTokenRotationAndDelete(t *testing.T) {
	mr := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	repo := NewVerificationRepository(client)

	if err := repo.SaveVerificationToken("user-1", "token-1"); err != nil {
		t.Fatalf("save first token: %v", err)
	}
	if err := repo.SaveVerificationToken("user-1", "token-2"); err != nil {
		t.Fatalf("save rotated token: %v", err)
	}

	if _, err := repo.GetVerificationToken("token-1"); !errors.Is(err, redis.Nil) {
		t.Fatalf("old token lookup err = %v, want redis.Nil", err)
	}
	gotUser, err := repo.GetVerificationToken("token-2")
	if err != nil {
		t.Fatalf("new token lookup: %v", err)
	}
	if gotUser != "user-1" {
		t.Fatalf("new token user = %q, want user-1", gotUser)
	}

	// Deleting an already-rotated token must not unlink the active mapping.
	if err := repo.DeleteVerificationToken("token-1"); err != nil {
		t.Fatalf("delete stale token: %v", err)
	}
	if got, err := client.Get(t.Context(), "verify:user:user-1").Result(); err != nil || got != "token-2" {
		t.Fatalf("active reverse index = %q, %v; want token-2", got, err)
	}

	if err := repo.DeleteVerificationToken("token-2"); err != nil {
		t.Fatalf("delete active token: %v", err)
	}
	if mr.Exists("verify:token-2") || mr.Exists("verify:user:user-1") {
		t.Fatalf("active token and reverse index should be deleted")
	}
}
