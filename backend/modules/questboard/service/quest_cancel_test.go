package service

import (
	"errors"
	"fmt"
	"techguild-backend/apperrors"
	"testing"
)

// Guards the branch that decides whether a failed milestone refund blocks the
// whole quest cancel. A real provider failure must abort; "nothing to refund
// here" must not.
func TestSkippableCancelRefundError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"refund already in progress", apperrors.ErrRefStateRace, true},
		{"already refunded", apperrors.ErrRefAlreadyRefunded, true},
		{"state moved on concurrently", apperrors.ErrRefInvalidState, true},
		{"escrow never created", apperrors.ErrRefEscrowNotFound, true},
		{"only failed funding attempts", apperrors.ErrRefPaymentNotFound, true},
		{"escrow not held", apperrors.ErrRefEscrowNotHeld, true},
		{"wrapped race still skippable", fmt.Errorf("milestone x: %w", apperrors.ErrRefStateRace), true},
		{"provider failure must abort", apperrors.ErrRefProviderFailed, false},
		{"unknown error must abort", errors.New("boom"), false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := skippableCancelRefundError(tc.err); got != tc.want {
				t.Fatalf("skippableCancelRefundError(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}
