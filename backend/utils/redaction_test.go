package utils

import (
	"strings"
	"testing"
)

func TestRedactSensitiveData(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected []string
	}{
		{
			name:  "email masking",
			input: "user email is shiva@gmail.com",
			expected: []string{
				"sh***@gmail.com",
			},
		},
		{
			name:  "phone masking",
			input: "Contact: +91 98765 43210",
			expected: []string{
				"[REDACTED_PHONE]",
			},
		},
		{
			name:  "bearer token masking",
			input: "Authorization: Bearer abc123.xyz456",
			expected: []string{
				"Bearer [REDACTED]",
			},
		},
		{
			name:  "document URL masking",
			input: "Document: https://example.com/uploads/abc.pdf",
			expected: []string{
				"[REDACTED_DOCUMENT_URL]",
			},
		},
		{
			name:  "credential masking",
			input: "access_token=secret123",
			expected: []string{
				"access_token=[REDACTED]",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := RedactSensitiveData(tt.input)

			for _, expected := range tt.expected {
				if !strings.Contains(result, expected) {
					t.Errorf(
						"expected %q in result %q",
						expected,
						result,
					)
				}
			}
		})
	}
}
