package auth

import (
	"net/http"
	"net/url"
	"testing"
)

func mustReq(t *testing.T, raw string) *http.Request {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Request{URL: u, Header: http.Header{}}
}

func TestRefuseCrossOriginRedirectDecisionTable(t *testing.T) {
	cases := []struct {
		name     string
		from, to string
		refused  bool
	}{
		{"same host and path change", "https://api.example.com/v1/a", "https://api.example.com/v1/b", false},
		{"same host case-insensitive", "https://API.example.com/a", "https://api.EXAMPLE.com/b", false},
		{"explicit default port equals implicit", "https://api.example.com/a", "https://api.example.com:443/b", false},
		{"cross host", "https://api.example.com/a", "https://evil.example.net/a", true},
		{"subdomain is cross host", "https://api.example.com/a", "https://x.api.example.com/a", true},
		{"cross port", "http://127.0.0.1:8000/a", "http://127.0.0.1:9000/a", true},
		{"https to http downgrade same host", "https://api.example.com/a", "http://api.example.com/a", true},
		{"http to https upgrade changes scheme", "http://localhost/a", "https://localhost/a", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := RefuseCrossOriginRedirect(mustReq(t, tc.to), []*http.Request{mustReq(t, tc.from)})
			if (err != nil) != tc.refused {
				t.Fatalf("RefuseCrossOriginRedirect(%s -> %s) = %v, refused want %v", tc.from, tc.to, err, tc.refused)
			}
		})
	}
	if err := RefuseCrossOriginRedirect(mustReq(t, "https://a/"), nil); err != nil {
		t.Fatalf("no via must be allowed: %v", err)
	}
}

func TestIsLoopbackHost(t *testing.T) {
	for host, want := range map[string]bool{
		"localhost": true, "127.0.0.1": true, "127.8.9.10": true, "::1": true,
		"example.com": false, "10.0.0.1": false, "localhost.example.com": false, "": false,
	} {
		if got := IsLoopbackHost(host); got != want {
			t.Errorf("IsLoopbackHost(%q) = %v, want %v", host, got, want)
		}
	}
}
