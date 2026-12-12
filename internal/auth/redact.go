package auth

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

// RedactionMarker replaces every secret RedactSecrets removes.
const RedactionMarker = "[redacted]"

// secretPattern matches credential shapes that must never reach the UI: API keys
// (sk-…, Vercel vck_…, Google AIza…; the prefixes are anchored so a file name
// such as "desk-drawer-notes" or a long word containing "ai" survives),
// bearer tokens, and JWTs and JWEs (OAuth
// access and ID tokens: a base64url JSON header, which always starts "eyJ",
// followed by two dot-separated parts for a JWT or four for a JWE, any of which
// may be empty).
var secretPattern = regexp.MustCompile(`(?i)\bsk-[A-Za-z0-9_-]{6,}|Bearer\s+[A-Za-z0-9._-]{6,}|\bvck_[A-Za-z0-9_-]{6,}|(?-i:AIza)[A-Za-z0-9_-]{20,}` +
	`|eyJ[A-Za-z0-9_-]{6,}(?:\.[A-Za-z0-9_-]*){2,}`)

// secretJSONFieldPattern matches JSON string fields that hold a token whatever
// its shape. It names only fields no provider uses for anything but a secret,
// so a provider's error "code" or "type" survives.
var secretJSONFieldPattern = regexp.MustCompile(`(?i)"(access_token|refresh_token|id_token|code_verifier)"\s*:\s*"(?:[^"\\]*(?:\\.[^"\\]*)*)"`)

// secretQueryPattern matches token-bearing query parameters, e.g. a callback
// or endpoint URL echoed in an error.
var secretQueryPattern = regexp.MustCompile(`(?i)([?&](?:access_token|refresh_token|id_token|code_verifier|api_key)=)[^&\s"'#]+`)

// RedactSecrets collapses whitespace to single spaces and replaces every
// credential-shaped substring, every token-named JSON field value, and every
// token query parameter with RedactionMarker. It is the redactor for text that
// may reach the UI: provider error bodies, auth-store errors, and notices. OAuth
// error text gets the stricter sanitizeOAuthErrorText on top of it.
func RedactSecrets(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	text = secretJSONFieldPattern.ReplaceAllString(text, `"$1":"`+RedactionMarker+`"`)
	text = secretQueryPattern.ReplaceAllString(text, "${1}"+RedactionMarker)
	text = secretPattern.ReplaceAllString(text, RedactionMarker)
	return strings.TrimSpace(text)
}

// oauthJSONFieldPattern adds the fields that are secret in OAuth and device-code
// bodies but can be harmless elsewhere (a provider's error "code").
var oauthJSONFieldPattern = regexp.MustCompile(`(?i)"(code|authorization|authorization_code|device_auth_id)"\s*:\s*"(?:[^"\\]*(?:\\.[^"\\]*)*)"`)

var oauthQueryPattern = regexp.MustCompile(`(?i)([?&](?:code|device_auth_id)=)[^&\s"'#]+`)

// opaqueDottedCandidate matches three or more dot-separated base64url-ish
// segments of at least six characters each, the shape of opaque OAuth tokens
// (e.g. "rt_abc123XYZ.def456UVW.ghi789"). redactOpaqueTokens keeps only those
// that also mix letters and digits, so hostnames and file names survive.
var opaqueDottedCandidate = regexp.MustCompile(`[A-Za-z0-9_-]{6,}(?:\.[A-Za-z0-9_-]{6,}){2,}`)

func redactOpaqueTokens(text string) string {
	return opaqueDottedCandidate.ReplaceAllStringFunc(text, func(m string) string {
		var letter, digit bool
		for _, r := range m {
			letter = letter || unicode.IsLetter(r)
			digit = digit || unicode.IsDigit(r)
		}
		if letter && digit {
			return RedactionMarker
		}
		return m
	})
}

// redactOAuthText is RedactSecrets plus the OAuth-only rules: code and
// authorization fields and query parameters, and opaque dotted tokens.
func redactOAuthText(text string) string {
	text = RedactSecrets(text)
	text = oauthJSONFieldPattern.ReplaceAllString(text, `"$1":"`+RedactionMarker+`"`)
	text = oauthQueryPattern.ReplaceAllString(text, "${1}"+RedactionMarker)
	return redactOpaqueTokens(text)
}

// removeSecrets replaces each non-trivial secret in s with RedactionMarker,
// whatever its shape: verbatim, URL-encoded, or JSON-escaped (including the
// "\/" form some encoders emit).
func removeSecrets(s string, secrets []string) string {
	for _, secret := range secrets {
		if len(strings.TrimSpace(secret)) < 6 {
			continue
		}
		quoted, _ := json.Marshal(secret)
		jsonEscaped := strings.Trim(string(quoted), `"`)
		for _, form := range []string{
			secret,
			url.QueryEscape(secret),
			url.PathEscape(secret),
			jsonEscaped,
			strings.ReplaceAll(jsonEscaped, "/", `\/`),
		} {
			s = strings.ReplaceAll(s, form, RedactionMarker)
		}
	}
	return s
}
