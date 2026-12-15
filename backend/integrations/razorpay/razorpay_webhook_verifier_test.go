package razorpay

import "testing"

// PAY-003 regression: the provider event ID must be stable for a given payload.
// Razorpay payloads can carry more than one entity block (payment + order,
// refund + payment, ...). The old extractor ranged over the payload map, whose
// iteration order is randomised by Go, so the same delivery could be deduped
// under different IDs on retry and processed twice.
func TestExtractRazorpayEventID_IsDeterministic(t *testing.T) {
	payload := map[string]any{
		"event":      "payment.captured",
		"created_at": float64(1700000000),
		"payload": map[string]any{
			"payment":      map[string]any{"entity": map[string]any{"id": "pay_1"}},
			"order":        map[string]any{"entity": map[string]any{"id": "order_1"}},
			"refund":       map[string]any{"entity": map[string]any{"id": "rfnd_1"}},
			"payout":       map[string]any{"entity": map[string]any{"id": "pout_1"}},
			"fund_account": map[string]any{"entity": map[string]any{"id": "fa_1"}},
			"settlement":   map[string]any{"entity": map[string]any{"id": "set_1"}},
			"dispute":      map[string]any{"entity": map[string]any{"id": "disp_1"}},
			"item":         map[string]any{"entity": map[string]any{"id": "item_1"}},
		},
	}

	first := extractRazorpayEventID(payload)
	if first == "" {
		t.Fatal("expected a non-empty event id")
	}

	for i := 0; i < 200; i++ {
		if got := extractRazorpayEventID(payload); got != first {
			t.Fatalf("event id is not deterministic (map-order dependent): first=%q got=%q", first, got)
		}
	}
}
