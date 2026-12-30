package services

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestNormalizeMessageDirection(t *testing.T) {
	if direction, err := normalizeMessageDirection(""); err != nil || direction != "before" {
		t.Fatalf("expected default before, got %q, %v", direction, err)
	}
	if direction, err := normalizeMessageDirection("AFTER"); err != nil || direction != "after" {
		t.Fatalf("expected after, got %q, %v", direction, err)
	}
	if _, err := normalizeMessageDirection("sideways"); !errors.Is(err, ErrInvalidDirection) {
		t.Fatalf("expected ErrInvalidDirection, got %v", err)
	}
}

func TestValidateMessageText(t *testing.T) {
	if _, err := validateMessageText("   "); !errors.Is(err, ErrEmptyMessage) {
		t.Fatalf("expected ErrEmptyMessage, got %v", err)
	}
	if _, err := validateMessageText(strings.Repeat("a", maxMessageContentLength+1)); !errors.Is(err, ErrMessageTooLong) {
		t.Fatalf("expected ErrMessageTooLong, got %v", err)
	}
	if text, err := validateMessageText("  hello  "); err != nil || text != "hello" {
		t.Fatalf("expected trimmed text, got %q, %v", text, err)
	}
}

func TestEscapeLikePattern(t *testing.T) {
	got := escapeLikePattern(`100%_done\path`)
	want := `100\%\_done\\path`
	if got != want {
		t.Fatalf("expected %q, got %q", want, got)
	}
}

func TestDMChannelKeyIsOrderIndependent(t *testing.T) {
	a := uuid.MustParse("11111111-1111-1111-1111-111111111111")
	b := uuid.MustParse("22222222-2222-2222-2222-222222222222")
	if dmChannelKey(a, b) != dmChannelKey(b, a) {
		t.Fatal("expected symmetric DM key")
	}
}

