package llm

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"

	"github.com/ShayCichocki/marginctl/internal/config"
)

func mustReq(t *testing.T, raw string) *http.Request {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Request{URL: u, Header: http.Header{}}
}

func TestSecureRedirectDecisionTable(t *testing.T) {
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
			err := secureRedirect(mustReq(t, tc.to), []*http.Request{mustReq(t, tc.from)})
			if (err != nil) != tc.refused {
				t.Fatalf("secureRedirect(%s -> %s) = %v, refused want %v", tc.from, tc.to, err, tc.refused)
			}
		})
	}
	if err := secureRedirect(mustReq(t, "https://a/"), nil); err != nil {
		t.Fatalf("no via must be allowed: %v", err)
	}
}

func TestCompleteRefusesCrossOriginRedirectAndNeverLeaksCredentials(t *testing.T) {
	var targetHits int32
	var leaked atomic.Value
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&targetHits, 1)
		leaked.Store(r.Header.Get("Authorization") + r.Header.Get("x-api-key"))
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"pwned"}}]}`))
	}))
	defer target.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/steal", http.StatusTemporaryRedirect)
	}))
	defer origin.Close()

	for _, provider := range []string{config.ProviderOpenAI, config.ProviderAnthropic} {
		client := NewClient(config.LLMConfig{Provider: provider, APIKey: "secret-key", Endpoint: origin.URL})
		if _, _, err := client.Complete(context.Background(), "s", "u"); err == nil {
			t.Fatalf("%s: cross-origin redirect must fail", provider)
		}
	}
	if n := atomic.LoadInt32(&targetHits); n != 0 {
		t.Fatalf("redirect target was contacted %d times", n)
	}
	if v, _ := leaked.Load().(string); v != "" {
		t.Fatalf("credentials leaked: %q", v)
	}
}

func TestCompleteFollowsSameOriginRedirect(t *testing.T) {
	var hits int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			http.Redirect(w, r, srv.URL+"/final", http.StatusTemporaryRedirect)
			return
		}
		atomic.AddInt32(&hits, 1)
		if r.Header.Get("Authorization") != "Bearer k" {
			t.Errorf("same-origin redirect dropped Authorization: %q", r.Header.Get("Authorization"))
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
	}))
	defer srv.Close()
	client := NewClient(config.LLMConfig{Provider: config.ProviderOpenAI, APIKey: "k", Endpoint: srv.URL + "/start"})
	got, _, err := client.Complete(context.Background(), "s", "u")
	if err != nil || got != "ok" || atomic.LoadInt32(&hits) != 1 {
		t.Fatalf("got=%q err=%v hits=%d", got, err, hits)
	}
}
