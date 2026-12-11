package razorpay

import (
	"strings"
	"testing"
)

// PAY-103: Razorpay caps order receipts at 40 chars. The receipt must fit and
// stay unique per order (the previous 50-char format failed order creation).
func TestRazorpayReceipt_UnderLimitAndUnique(t *testing.T) {
	// Real callers pass a 36-char milestone UUID: the old
	// "ms_<uuid>_<10-digit-ts>" was 50 chars and got rejected.
	const ms1 = "550e8400-e29b-41d4-a716-446655440000"
	const ms2 = "550e8400-e29b-41d4-a716-446655440001"

	r1 := razorpayReceipt(ms1, "key-aaaa")
	r2 := razorpayReceipt(ms2, "key-bbbb")

	for name, r := range map[string]string{"r1": r1, "r2": r2} {
		if len(r) > 40 {
			t.Fatalf("%s receipt %q is %d chars, want <= 40", name, r, len(r))
		}
		if !strings.HasPrefix(r, "ms_") {
			t.Fatalf("%s receipt %q is missing the ms_ prefix", name, r)
		}
	}
	if r1 == r2 {
		t.Fatalf("two distinct orders produced the same receipt %q", r1)
	}

	// Stable for the same order so an idempotent retry reuses the same receipt.
	if again := razorpayReceipt(ms1, "key-aaaa"); again != r1 {
		t.Fatalf("receipt not stable for the same key: %q vs %q", again, r1)
	}

	// The empty-key fallback (milestone id + clock) still fits the limit.
	if got := razorpayReceipt(ms1, ""); len(got) > 40 {
		t.Fatalf("fallback receipt %q is %d chars, want <= 40", got, len(got))
	}
}
