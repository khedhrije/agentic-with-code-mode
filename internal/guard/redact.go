package guard

import (
	"regexp"
	"strings"
)

// RedactionResult reports what was masked.
type RedactionResult struct {
	Counts map[string]int // type -> count
	Output []byte
}

var (
	// Credit card: 13-19 digits with optional separators, Luhn-validated by caller.
	cardPattern = regexp.MustCompile(`\b(?:\d[ -]?){13,19}\b`)

	// IBAN: 2 letters + 2 digits + up to 30 alphanumeric.
	ibanPattern = regexp.MustCompile(`\b[A-Z]{2}\d{2}[A-Z0-9]{10,30}\b`)

	// JWT: three base64url segments separated by dots.
	jwtPattern = regexp.MustCompile(`eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}`)

	// API keys and tokens.
	apiKeyPatterns = []*regexp.Regexp{
		regexp.MustCompile(`\bsk_live_[A-Za-z0-9]{20,}\b`),
		regexp.MustCompile(`\bsk_test_[A-Za-z0-9]{20,}\b`),
		regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),
		regexp.MustCompile(`\bghp_[A-Za-z0-9]{36}\b`),
		regexp.MustCompile(`\bxox[bp]-[A-Za-z0-9-]{10,}\b`),
		regexp.MustCompile(`\bapikey_[A-Za-z0-9_]{30,}\b`),
	}

	// PEM private key blocks.
	pemPattern = regexp.MustCompile(`-----BEGIN\s+(?:RSA\s+)?PRIVATE\s+KEY-----[\s\S]*?-----END\s+(?:RSA\s+)?PRIVATE\s+KEY-----`)

	// JSON fields whose values should be masked.
	sensitiveFieldPattern = regexp.MustCompile(`(?i)"(?:password|passwd|secret|token|api_key|apikey|private_key|cvv|cvc)":"[^"]*"`)
)

// Redact masks secrets in the given bytes, returning the cleaned output
// and the counts per type.
func Redact(data []byte) RedactionResult {
	text := string(data)
	counts := make(map[string]int)

	// 1. PEM private keys (do first to avoid double-masking).
	matches := pemPattern.FindAllStringIndex(text, -1)
	for _, m := range matches {
		text = text[:m[0]] + "[masqué:pem]" + text[m[1]:]
		counts["pem"]++
	}

	// 2. JWTs.
	matches = jwtPattern.FindAllStringIndex(text, -1)
	for _, m := range matches {
		text = text[:m[0]] + "[masqué:jwt]" + text[m[1]:]
		counts["jwt"]++
	}

	// 3. API keys.
	for _, pattern := range apiKeyPatterns {
		matches = pattern.FindAllStringIndex(text, -1)
		for _, m := range matches {
			text = text[:m[0]] + "[masqué:api_key]" + text[m[1]:]
			counts["api_key"]++
		}
	}

	// 4. Credit cards (with Luhn validation).
	matches = cardPattern.FindAllStringIndex(text, -1)
	for _, m := range matches {
		digits := regexp.MustCompile(`\d`).FindAllString(text[m[0]:m[1]], -1)
		if len(digits) >= 13 && len(digits) <= 19 && luhnValid(strings.Join(digits, "")) {
			text = text[:m[0]] + "[masqué:card]" + text[m[1]:]
			counts["card"]++
		}
	}

	// 5. IBANs.
	matches = ibanPattern.FindAllStringIndex(text, -1)
	for _, m := range matches {
		text = text[:m[0]] + "[masqué:iban]" + text[m[1]:]
		counts["iban"]++
	}

	// 6. Sensitive JSON fields.
	matches = sensitiveFieldPattern.FindAllStringIndex(text, -1)
	for _, m := range matches {
		text = text[:m[0]] + `"[masqué:field]"` + text[m[1]:]
		counts["field"]++
	}

	return RedactionResult{Counts: counts, Output: []byte(text)}
}

// luhnValid checks the Luhn checksum of a digit string.
func luhnValid(digits string) bool {
	if len(digits) < 13 {
		return false
	}
	sum := 0
	double := false
	for i := len(digits) - 1; i >= 0; i-- {
		d := int(digits[i] - '0')
		if d < 0 || d > 9 {
			return false
		}
		if double {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
		double = !double
	}
	return sum%10 == 0
}

// HasSecrets reports whether the data contains detectable secrets.
func HasSecrets(data []byte) bool {
	result := Redact(data)
	return len(result.Counts) > 0
}
