package llm

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/ShayCichocki/marginctl/internal/config"
)

// The redirect decision table lives with the policy, in internal/auth
// (TestRefuseCrossOriginRedirectDecisionTable); the tests here pin that the LLM
// client uses it.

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
