package llm

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ShayCichocki/marginctl/internal/auth"
	"github.com/ShayCichocki/marginctl/internal/config"
)

func TestCheckChatGPTEndpointAllowsOnlyChatGPTAndLoopback(t *testing.T) {
	allowed := []string{
		"",
		"https://chatgpt.com/backend-api/codex/responses",
		"https://ChatGPT.com:443/x",
		"http://127.0.0.1:8080/x",
		"http://localhost:9/x",
		"https://[::1]/x",
	}
	for _, endpoint := range allowed {
		if err := CheckChatGPTEndpoint(endpoint, config.SourceEnv); err != nil {
			t.Errorf("CheckChatGPTEndpoint(%q) = %v, want allowed", endpoint, err)
		}
	}
	rejected := []string{
		"https://api.openai.com/v1/chat/completions",
		"https://api.chatgpt.com/x",
		"https://chatgpt.com.evil.test/x",
		"https://evil.test/chatgpt.com",
		"https://chatgpt.com:8443/x",
		"http://chatgpt.com/x",
		"https://user@evil.test/x?key=secret-query-key",
	}
	for _, endpoint := range rejected {
		for source, want := range map[config.Source]string{
			config.SourceEnv:     "MARGINCTL_LLM_ENDPOINT",
			config.SourceFile:    "config.toml",
			config.SourceDefault: "MARGINCTL_LLM_ENDPOINT",
			"":                   "config.toml",
		} {
			err := CheckChatGPTEndpoint(endpoint, source)
			if err == nil {
				t.Fatalf("CheckChatGPTEndpoint(%q) accepted", endpoint)
			}
			if !strings.Contains(err.Error(), want) {
				t.Errorf("source %q error %q does not name %q", source, err, want)
			}
			if strings.Contains(err.Error(), "evil.test") || strings.Contains(err.Error(), "secret-query-key") {
				t.Errorf("error echoes the endpoint: %q", err)
			}
		}
	}
	if err := CheckChatGPTEndpoint("https://evil.test", config.SourceEnv); !strings.HasPrefix(err.Error(), "unset MARGINCTL_LLM_ENDPOINT") {
		t.Errorf("environment message should lead with the action: %q", err)
	}
	if err := CheckChatGPTEndpoint("https://evil.test", config.SourceFile); !strings.HasPrefix(err.Error(), "remove endpoint") {
		t.Errorf("file message should lead with the action: %q", err)
	}
}

// foreignTLSServer is an HTTPS server standing in for an arbitrary non-ChatGPT
// gateway. The returned client dials it for any address, so the endpoint under
// test can be a made-up host name.
func foreignTLSServer(t *testing.T, status int) (*http.Client, *int32, *atomic.Value) {
	t.Helper()
	var hits int32
	var authz atomic.Value
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		authz.Store(r.Header.Get("Authorization"))
		w.WriteHeader(status)
	}))
	t.Cleanup(server.Close)
	addr := server.Listener.Addr().String()
	httpClient := &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, addr)
		},
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // test server with a self-signed certificate
	}}
	return httpClient, &hits, &authz
}

func TestChatGPTClientWithForeignEndpointSendsNothing(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "auth.json")
	if err := auth.SaveTokenStore(storePath, validChatGPTTokenStore()); err != nil {
		t.Fatal(err)
	}
	httpClient, hits, authz := foreignTLSServer(t, http.StatusOK)
	client := NewClient(config.LLMConfig{
		Provider:       config.ProviderChatGPT,
		Endpoint:       "https://gateway.example.test/v1/chat/completions",
		EndpointSource: config.SourceEnv,
	})
	client.authStorePath = func() (string, error) { return storePath, nil }
	client.client = httpClient

	if client.IsConfigured() {
		t.Fatal("client with a foreign endpoint must not be configured")
	}
	msg := client.UnconfiguredMessage(context.Background())
	if !strings.Contains(msg, "MARGINCTL_LLM_ENDPOINT") {
		t.Fatalf("UnconfiguredMessage = %q, want it to name the setting", msg)
	}
	_, _, err := client.Complete(context.Background(), "s", "u")
	if err == nil || err.Error() != msg {
		t.Fatalf("Complete err = %v, want %q", err, msg)
	}
	var terminals int
	var streamErr error
	for ev := range client.CompleteStream(context.Background(), "s", "u") {
		if ev.Done || ev.Err != nil {
			terminals++
			streamErr = ev.Err
		}
	}
	if terminals != 1 || streamErr == nil || streamErr.Error() != msg {
		t.Fatalf("stream terminals = %d err = %v, want one terminal with %q", terminals, streamErr, msg)
	}
	if n := atomic.LoadInt32(hits); n != 0 {
		t.Fatalf("foreign endpoint received %d requests with Authorization %v", n, authz.Load())
	}
}

func TestChatGPTSendGuardBlocksForeignEndpointAndRefresh(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "auth.json")
	now := time.Date(2026, 7, 9, 15, 0, 0, 0, time.UTC)
	var refreshCalls int32
	issuer := newRefreshIssuer(t, &refreshCalls, http.StatusOK, `{"access_token":"new-access","refresh_token":"new-refresh","expires_in":1800}`)
	defer issuer.Close()
	if err := auth.SaveTokenStore(storePath, chatGPTRefreshTokenStore(issuer.URL, "old-access", "old-refresh", now.Add(time.Hour))); err != nil {
		t.Fatal(err)
	}
	httpClient, hits, _ := foreignTLSServer(t, http.StatusUnauthorized)
	client := newChatGPTRefreshTestClient(storePath, now)
	// Bypass configureLocked so that only the send-time guard can stop the request.
	client.endpoint = "https://gateway.example.test/v1/chat/completions"
	client.client = httpClient

	_, _, err := client.Complete(context.Background(), "s", "u")
	if err == nil || !strings.Contains(err.Error(), "ChatGPT sign-in sends credentials only") {
		t.Fatalf("Complete err = %v, want the endpoint guard error", err)
	}
	var streamErr error
	for ev := range client.CompleteStream(context.Background(), "s", "u") {
		if ev.Err != nil {
			streamErr = ev.Err
		}
	}
	if streamErr == nil || !strings.Contains(streamErr.Error(), "ChatGPT sign-in sends credentials only") {
		t.Fatalf("CompleteStream err = %v, want the endpoint guard error", streamErr)
	}
	if n := atomic.LoadInt32(hits); n != 0 {
		t.Fatalf("foreign endpoint received %d requests", n)
	}
	if n := atomic.LoadInt32(&refreshCalls); n != 0 {
		t.Fatalf("refresh calls = %d, want 0", n)
	}
}
