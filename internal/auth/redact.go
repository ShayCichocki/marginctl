package auth

import (
	"regexp"
	"strings"
)

// RedactionMarker replaces every secret RedactSecrets removes.
const RedactionMarker = "[redacted]"

// secretPattern matches credential shapes that must never reach the UI: API keys
// (sk-…, Vercel vck_…, Google AI…), bearer tokens, and JWTs (OAuth access and ID
// tokens: a base64url JSON header, which always starts "eyJ", then a payload and
// an optional signature).
var secretPattern = regexp.MustCompile(`(?i)(sk-[A-Za-z0-9_-]{6,}|Bearer\s+[A-Za-z0-9._-]{6,}|vck_[A-Za-z0-9_-]{6,}|AI[A-Za-z0-9_-]{20,})` +
	`|eyJ[A-Za-z0-9_-]{6,}\.[A-Za-z0-9_-]{6,}\.[A-Za-z0-9_-]*`)

// secretJSONFieldPattern matches JSON string fields that hold OAuth secrets
// whatever their shape, as echoed in token and device-code error bodies.
var secretJSONFieldPattern = regexp.MustCompile(`(?i)"(code_verifier|access_token|refresh_token|id_token|authorization_code|authorization|code)"\s*:\s*"([^"\\]*(?:\\.[^"\\]*)*)"`)

// RedactSecrets collapses whitespace to single spaces and replaces every
// credential-shaped substring, and the value of every secret-named JSON field,
// with RedactionMarker. It is the one redactor for text that may reach the UI:
// provider and OAuth error bodies, auth-store errors, and notices.
func RedactSecrets(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	text = secretJSONFieldPattern.ReplaceAllString(text, `"$1":"`+RedactionMarker+`"`)
	text = secretPattern.ReplaceAllString(text, RedactionMarker)
	return strings.TrimSpace(text)
}
