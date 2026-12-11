package auth

import (
	"strings"
	"testing"
)

// leakedJWT is shaped like an OAuth access or ID token: base64url JSON header
// ({"alg":"RS256"}), payload ({"sub":"user"}), and signature.
const leakedJWT = "eyJhbGciOiJSUzI1NiJ9.eyJzdWIiOiJ1c2VyIn0.c2lnbmF0dXJlLXNlY3JldA"

func TestRedactSecretsCoversEveryCredentialShape(t *testing.T) {
	for _, secret := range []string{
		"sk-ant-api03-abcdef123456",
		"sk-proj-abcdef123456",
		"vck_abcdef123456",
		"AIzaSyAbcdefghijklmnopqrstuv",
		leakedJWT,
		"eyJhbGciOiJub25lIn0.eyJzdWIiOiJ4In0.", // unsigned JWT
	} {
		got := RedactSecrets("rejected " + secret + " here")
		if strings.Contains(got, secret) || !strings.Contains(got, RedactionMarker) {
			t.Errorf("RedactSecrets left %q in %q", secret, got)
		}
	}
	if got := RedactSecrets("Authorization: Bearer opaque-token-123456"); strings.Contains(got, "opaque-token-123456") {
		t.Errorf("bearer token leaked: %q", got)
	}
	// Secret-named JSON fields are redacted whatever the value's shape.
	got := RedactSecrets(`{"refresh_token":"rt-opaque","access_token":"at","code":"c0de","error":"invalid_grant"}`)
	for _, v := range []string{"rt-opaque", `"at"`, "c0de"} {
		if strings.Contains(got, v) {
			t.Errorf("JSON secret field %q leaked: %q", v, got)
		}
	}
	if !strings.Contains(got, "invalid_grant") {
		t.Errorf("non-secret field lost: %q", got)
	}
}

func TestRedactSecretsKeepsOrdinaryText(t *testing.T) {
	for _, text := range []string{
		"open /Users/writer/.config/marginctl/config.toml: permission denied",
		"manuscript.md.compile.json does not match",
		"lookup ai-gateway.vercel.sh: no such host",
		"https://backend-api.chatgpt.com/v1 refused",
	} {
		if got := RedactSecrets(text); got != text {
			t.Errorf("RedactSecrets(%q) = %q, want it unchanged", text, got)
		}
	}
}
