package utils

import (
	"regexp"
	"strings"
)

var (
	emailRegex = regexp.MustCompile(
		`(?i)\b[A-Z0-9._%+\-]+@[A-Z0-9.\-]+\.[A-Z]{2,}\b`,
	)

	urlRegex = regexp.MustCompile(
		`https?://[^\s"'<>]+`,
	)

	// Authorization is handled separately by bearerRegex.
	credentialRegex = regexp.MustCompile(
		`(?i)\b(access_token|refresh_token|token|api_key|secret)\s*[:=]\s*([^\s,;]+)`,
	)

	bearerRegex = regexp.MustCompile(
		`(?i)\bBearer\s+[A-Za-z0-9._~+/=-]+`,
	)

	jwtRegex = regexp.MustCompile(
		`\beyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\b`,
	)

	phoneRegex = regexp.MustCompile(
		`\+?\d[\d\s().-]{8,}\d`,
	)

	digitRegex = regexp.MustCompile(`\d`)
)

// RedactSensitiveData masks sensitive information before logging.
func RedactSensitiveData(input string) string {

	// 1. Redact document URLs.
	input = urlRegex.ReplaceAllStringFunc(input, func(url string) string {
		lowerURL := strings.ToLower(url)

		documentIndicators := []string{
			"/uploads/",
			"/documents/",
			"/document/",
			"/kyc/",
			"aadhaar",
			"identity",
			"verification",
			"x-amz-signature",
		}

		for _, indicator := range documentIndicators {
			if strings.Contains(lowerURL, indicator) {
				return "[REDACTED_DOCUMENT_URL]"
			}
		}

		return url
	})

	// 2. Redact Bearer tokens.
	input = bearerRegex.ReplaceAllString(
		input,
		"Bearer [REDACTED]",
	)

	// 3. Redact JWTs.
	input = jwtRegex.ReplaceAllString(
		input,
		"[REDACTED_TOKEN]",
	)

	// 4. Redact credential key-value pairs.
	input = credentialRegex.ReplaceAllString(
		input,
		"${1}=[REDACTED]",
	)

	// 5. Mask email addresses.
	input = emailRegex.ReplaceAllStringFunc(input, func(email string) string {
		parts := strings.SplitN(email, "@", 2)

		local := parts[0]
		if len(local) > 2 {
			local = local[:2]
		}

		return local + "***@" + parts[1]
	})

	// 6. Redact phone numbers.
	input = phoneRegex.ReplaceAllStringFunc(input, func(phone string) string {
		digits := digitRegex.FindAllString(phone, -1)

		if len(digits) < 10 || len(digits) > 15 {
			return phone
		}

		return "[REDACTED_PHONE]"
	})

	return input
}
