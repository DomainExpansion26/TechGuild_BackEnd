package models

import (
	"errors"
	"strings"
	"testing"
)

func TestCreateIndexesWithExec_ReturnsErrorOnFailure(t *testing.T) {
	sentinel := errors.New("duplicate key violates unique constraint")
	calls := 0
	err := createIndexesWithExec(func(query string) error {
		calls++
		if strings.Contains(query, "idx_chat_channels_dm_key") {
			return sentinel
		}
		return nil
	})
	if err == nil {
		t.Fatal("expected createIndexesWithExec to return an error on index failure")
	}
	if !errors.Is(err, sentinel) {
		t.Fatalf("expected sentinel error %v, got %v", sentinel, err)
	}
	if calls != 3 {
		t.Fatalf("expected stop at 3rd index (idx_chat_channels_dm_key), got %d calls", calls)
	}
}
