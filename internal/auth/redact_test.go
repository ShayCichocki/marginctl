package auth

import (
	"strings"
	"testing"
)

// leakedJWT is shaped like an OAuth access or ID token: base64url JSON header
// ({"alg":"RS256"}), payload ({"sub":"user"}), and signature.
const leakedJWT = "eyJhbGciOiJSUzI1NiJ9.eyJzdWIiOiJ1c2VyIn0.c2lnbmF0dXJlLXNlY3JldA"

// leakedJWE is a five-part compact JWE with an empty encrypted-key part ("dir").
const leakedJWE = "eyJhbGciOiJkaXIiLCJlbmMiOiJBMjU2R0NNIn0..48V1_ALb6US04U3b.5eym8TW_c8SuK0ltJ3rpYIzOeDQz.XFBoMYUZodetZdvTiFvSkQ"

// opaqueRefreshToken is shaped like an opaque, dotted OAuth refresh token.
const opaqueRefreshToken = "rt_abc123XYZ.def456UVWsecret.ghi789"

// redactionCase is one secret embedded in surrounding text. secret is what must
// not survive.
type redactionCase struct {
	name, text, secret string
}

// secretsForEveryPath must be redacted on both the LLM error path
// (RedactSecrets) and the OAuth error path (sanitizeOAuthErrorText).
var secretsForEveryPath = []redactionCase{
	{"anthropic key", "invalid key sk-ant-api03-abcdef123456 given", "sk-ant-api03-abcdef123456"},
	{"openai key", "invalid key sk-proj-AbCdEf123456789 given", "sk-proj-AbCdEf123456789"},
	{"vercel key", "invalid key vck_AbCdEf123456 given", "vck_AbCdEf123456"},
	{"google key", "invalid key AIzaSyAbcdefghijklmnopqrstuv given", "AIzaSyAbcdefghijklmnopqrstuv"},
	{"bearer opaque", "Authorization: Bearer opaque-token-123456 rejected", "opaque-token-123456"},
	{"jwt", "token " + leakedJWT + " expired", leakedJWT},
	{"jwt signature part", "token " + leakedJWT + " expired", "c2lnbmF0dXJlLXNlY3JldA"},
	{"jwe part four", "token " + leakedJWE + " expired", "5eym8TW_c8SuK0ltJ3rpYIzOeDQz"},
	{"jwe part five", "token " + leakedJWE + " expired", "XFBoMYUZodetZdvTiFvSkQ"},
	{"access_token compact", `{"access_token":"opaqueAccess123"}`, "opaqueAccess123"},
	{"refresh_token pretty", "{\n  \"refresh_token\" : \"opaqueRefresh456\"\n}", "opaqueRefresh456"},
	{"id_token", `{"id_token":"opaqueId789"}`, "opaqueId789"},
	{"pkce verifier field", `{"code_verifier":"verifier-AbC123dEf456"}`, "verifier-AbC123dEf456"},
	{"access_token in query", "GET https://cb.example/done?access_token=opaqueQ123&state=ok failed", "opaqueQ123"},
	{"refresh_token in query", "POST /oauth/token?refresh_token=opaqueQ456 failed", "opaqueQ456"},
}

// secretsForOAuthPath must be redacted in OAuth error text. They are left alone
// in LLM error bodies, where "code" is a provider's error code.
var secretsForOAuthPath = []redactionCase{
	{"opaque dotted refresh token", "revoked refresh token " + opaqueRefreshToken, opaqueRefreshToken},
	{"opaque dotted in error.message", `{"error":{"message":"revoked ` + opaqueRefreshToken + `"}}`, opaqueRefreshToken},
	{"authorization code field", `{"code":"ac_SecretCode123"}`, "ac_SecretCode123"},
	{"authorization field", `{"authorization":"opaque-auth-123"}`, "opaque-auth-123"},
	{"device auth id field", `{"device_auth_id":"deviceauth_AbC123"}`, "deviceauth_AbC123"},
	{"code in query", "redirect to https://localhost:1455/cb?code=ac_Secret456&state=s failed", "ac_Secret456"},
}

// benignForEveryPath must survive both paths unchanged.
var benignForEveryPath = []string{
	"could not save chapters/the-rain-in-spain-falls-mainly-on-the-plain.md",
	"maintainability-and-extensibility-review-notes",
	"renamed chapters/004_the-desk-drawer-letters.md",
	"task-management-and-planning",
	"usage_limit_reached",
	"lookup auth.openai.com: no such host",
	"https://backend-api.chatgpt.com/v1 refused",
	"dial ai-gateway.vercel.sh:443 failed",
	"open /Users/writer/.config/marginctl/config.toml: permission denied",
	"manuscript.md.compile.json does not match",
	"config.toml.bak-20261210T150405 written",
	"model gpt-5.6-sol not found",
	"model openai/gpt-5.6-sol not found",
	"model claude-sonnet-5 not found",
	"requires version 1.24.3 or v2.10.0-rc.1",
	"see docs.example.com/errors#rate-limits",
}

// benignForLLMPath must survive provider error bodies: their codes explain the
// failure.
var benignForLLMPath = []string{
	`{"detail":{"code":"deactivated_workspace"}}`,
	`{"error":{"code":"usage_limit_reached","type":"x"}}`,
}

func assertRedacted(t *testing.T, path string, redact func(string) string, cases []redactionCase) {
	t.Helper()
	for _, tc := range cases {
		got := redact(tc.text)
		if strings.Contains(got, tc.secret) || !strings.Contains(got, RedactionMarker) {
			t.Errorf("%s path, %s: %q left %q visible", path, tc.name, got, tc.secret)
		}
	}
}

func assertUnchanged(t *testing.T, path string, redact func(string) string, texts []string) {
	t.Helper()
	for _, text := range texts {
		if got := redact(text); got != text {
			t.Errorf("%s path redacted ordinary text: %q became %q", path, text, got)
		}
	}
}

func TestRedactionCorpusLLMPath(t *testing.T) {
	assertRedacted(t, "LLM", RedactSecrets, secretsForEveryPath)
	assertUnchanged(t, "LLM", RedactSecrets, benignForEveryPath)
	assertUnchanged(t, "LLM", RedactSecrets, benignForLLMPath)
}

func TestRedactionCorpusOAuthPath(t *testing.T) {
	assertRedacted(t, "OAuth", sanitizeOAuthErrorText, secretsForEveryPath)
	assertRedacted(t, "OAuth", sanitizeOAuthErrorText, secretsForOAuthPath)
	assertUnchanged(t, "OAuth", sanitizeOAuthErrorText, benignForEveryPath)
}

func TestRemoveSecretsCatchesEveryEncoding(t *testing.T) {
	secret := "rt/abc+123=XYZ.def456"
	for _, form := range []string{
		secret,
		"rt%2Fabc%2B123%3DXYZ.def456", // query-escaped
		"rt%2Fabc+123=XYZ.def456",     // path-escaped
		`rt\/abc+123=XYZ.def456`,      // JSON with escaped slash
	} {
		got := removeSecrets("echo "+form+" end", []string{secret})
		if strings.Contains(got, form) || !strings.Contains(got, RedactionMarker) {
			t.Errorf("removeSecrets left %q in %q", form, got)
		}
	}
	if got := removeSecrets("short abc", []string{"abc"}); got != "short abc" {
		t.Errorf("removeSecrets redacted a trivial value: %q", got)
	}
}
