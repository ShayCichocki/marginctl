package llm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/ShayCichocki/marginctl/internal/config"
)

type failingTransport struct{ t *testing.T }

func (f failingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	f.t.Errorf("request sent to %s for an unknown provider", r.URL)
	return nil, errors.New("no network in tests")
}

// An unknown provider is a configuration error. It never borrows another
// provider's defaults, which would send its API key to that provider's host.
func TestUnknownProviderIsAnErrorNotAnAnthropicFallback(t *testing.T) {
	client := NewClient(config.LLMConfig{Provider: "gemini", APIKey: "sk-gemini-key-123456"})
	client.client = &http.Client{Transport: failingTransport{t}}

	if client.IsConfigured() {
		t.Fatal("IsConfigured = true for an unknown provider")
	}
	if msg := client.UnconfiguredMessage(context.Background()); !strings.Contains(msg, `unknown LLM provider "gemini"`) {
		t.Fatalf("UnconfiguredMessage = %q, want it to name the unknown provider", msg)
	}
	if strings.Contains(client.endpoint, "anthropic") || client.Model() != "" {
		t.Fatalf("endpoint %q / model %q borrowed another provider's defaults", client.endpoint, client.Model())
	}
	if _, _, err := client.Complete(context.Background(), "s", "u"); err == nil || !strings.Contains(err.Error(), "unknown LLM provider") {
		t.Fatalf("Complete err = %v, want unknown provider", err)
	}
	_, term := drainEvents(client.CompleteStream(context.Background(), "s", "u"))
	if term.Err == nil || !strings.Contains(term.Err.Error(), "unknown LLM provider") {
		t.Fatalf("CompleteStream err = %v, want unknown provider", term.Err)
	}
}

// Every provider in the table gets a working client with its own defaults.
func TestEveryTableProviderConfiguresFromItsSpec(t *testing.T) {
	for _, spec := range config.Providers() {
		client := NewClient(config.LLMConfig{Provider: spec.ID, APIKey: "k"})
		if client.endpoint != spec.DefaultEndpoint || client.Model() != spec.DefaultModel {
			t.Errorf("%s: endpoint %q model %q, want %q %q", spec.ID, client.endpoint, client.Model(), spec.DefaultEndpoint, spec.DefaultModel)
		}
		if client.configErr != nil {
			t.Errorf("%s: configErr = %v", spec.ID, client.configErr)
		}
	}
}

type capturedRequest struct {
	body    map[string]any
	headers http.Header
}

// The one-shot and streaming requests of each API-key wire family come from one
// builder: they differ only in the stream fields.
func TestOneShotAndStreamRequestsShareOneBuilder(t *testing.T) {
	for _, provider := range []string{config.ProviderAnthropic, config.ProviderOpenAI, config.ProviderVercel} {
		var mu sync.Mutex
		var got []capturedRequest
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			var body map[string]any
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Errorf("%s: body: %v", provider, err)
			}
			mu.Lock()
			got = append(got, capturedRequest{body: body, headers: r.Header.Clone()})
			mu.Unlock()
			w.WriteHeader(http.StatusBadRequest) // the request is all this test needs
		}))
		client := NewClient(config.LLMConfig{Provider: provider, APIKey: "k", Model: "gpt-5.6-sol", Endpoint: srv.URL})
		_, _, _ = client.Complete(context.Background(), "sys", "user")
		drainEvents(client.CompleteStream(context.Background(), "sys", "user"))
		srv.Close()

		if len(got) != 2 {
			t.Fatalf("%s: captured %d requests, want 2", provider, len(got))
		}
		oneShot, stream := got[0], got[1]
		if stream.body["stream"] != true {
			t.Errorf("%s: stream request has stream=%v", provider, stream.body["stream"])
		}
		if _, ok := oneShot.body["stream"]; ok {
			t.Errorf("%s: one-shot request carries stream", provider)
		}
		wantOptions := provider != config.ProviderAnthropic
		if _, ok := stream.body["stream_options"]; ok != wantOptions {
			t.Errorf("%s: stream_options present = %v, want %v", provider, ok, wantOptions)
		}
		delete(stream.body, "stream")
		delete(stream.body, "stream_options")
		if !reflect.DeepEqual(oneShot.body, stream.body) {
			t.Errorf("%s: bodies differ beyond the stream fields:\none-shot %v\nstream   %v", provider, oneShot.body, stream.body)
		}
		for _, h := range []string{"Content-Type", "Authorization", "X-Api-Key", "Anthropic-Version"} {
			if oneShot.headers.Get(h) != stream.headers.Get(h) {
				t.Errorf("%s: header %s differs: %q vs %q", provider, h, oneShot.headers.Get(h), stream.headers.Get(h))
			}
		}
	}
}

// A provider's error code is the word that explains the failure; the LLM error
// path must keep it while still redacting tokens in the same body.
func TestProviderErrorCodesSurviveRedaction(t *testing.T) {
	for _, tc := range []struct{ body, keep string }{
		{`{"detail":{"code":"deactivated_workspace"}}`, `"code":"deactivated_workspace"`},
		{`{"error":{"code":"usage_limit_reached","type":"x"}}`, `"code":"usage_limit_reached"`},
		{`{"error":{"code":"invalid_api_key","access_token":"opaqueAccess123"}}`, `"code":"invalid_api_key"`},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, tc.body)
		}))
		client := NewClient(config.LLMConfig{Provider: config.ProviderOpenAI, APIKey: "k", Endpoint: srv.URL})
		_, _, err := client.Complete(context.Background(), "s", "u")
		srv.Close()
		if err == nil || !strings.Contains(err.Error(), tc.keep) {
			t.Errorf("body %s: err = %v, want it to keep %s", tc.body, err, tc.keep)
		}
		if err != nil && strings.Contains(err.Error(), "opaqueAccess123") {
			t.Errorf("body %s: err leaked the access token: %v", tc.body, err)
		}
	}
}

func TestSanitizeErrorTextRedactsJWT(t *testing.T) {
	if got := sanitizeErrorText("token " + testJWT + " expired"); strings.Contains(got, testJWT) {
		t.Fatalf("sanitizeErrorText leaked a JWT: %q", got)
	}
}
