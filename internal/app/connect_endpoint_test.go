package app

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ShayCichocki/marginctl/internal/config"
)

// newCountingIssuer is an OAuth issuer that records how often it is contacted.
func newCountingIssuer(t *testing.T) (fakeOAuthIssuer, *int32) {
	t.Helper()
	var hits int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		http.NotFound(w, r)
	}))
	t.Cleanup(server.Close)
	return fakeOAuthIssuer{server: server}, &hits
}

func assertConnectRefused(t *testing.T, m Model, cmdIsNil bool, authPath string, hits *int32, want string) {
	t.Helper()
	if !cmdIsNil {
		t.Fatal("connect must not start a command while the endpoint would receive the sign-in")
	}
	if m.connect.active() {
		t.Fatal("connect state must be cleared")
	}
	if !m.noticeIsErr {
		t.Fatalf("notice %q should be an error", m.notice)
	}
	if view := m.View(); !strings.Contains(view, want) {
		t.Fatalf("view does not name %q:\n%s", want, view)
	}
	if n := atomic.LoadInt32(hits); n != 0 {
		t.Fatalf("issuer contacted %d times", n)
	}
	if _, err := os.Stat(authPath); !os.IsNotExist(err) {
		t.Fatalf("auth store written: stat err=%v", err)
	}
}

func TestConnectRefusesForeignEndpointFromEnvironment(t *testing.T) {
	issuer, hits := newCountingIssuer(t)
	m, authPath, _ := newConnectTestModel(t, issuer)
	t.Setenv("MARGINCTL_LLM_ENDPOINT", "https://gateway.example.test/v1/chat/completions")
	m.width, m.height = 120, 30
	m.updateLayout()

	m, cmd := enterConnectCommand(m, "connect openai device")

	assertConnectRefused(t, m, cmd == nil, authPath, hits, "MARGINCTL_LLM_ENDPOINT")
}

func TestConnectRefusesForeignEndpointFromConfigFile(t *testing.T) {
	issuer, hits := newCountingIssuer(t)
	m, authPath, _ := newConnectTestModel(t, issuer)
	m.config.LLM = config.LLMConfig{
		Provider:       config.ProviderChatGPT,
		ProviderSource: config.SourceFile,
		Endpoint:       "https://gateway.example.test/v1",
		EndpointSource: config.SourceFile,
	}
	m.width, m.height = 120, 30
	m.updateLayout()

	m, cmd := enterConnectCommand(m, "connect openai device")

	assertConnectRefused(t, m, cmd == nil, authPath, hits, "config.toml")
}

func TestConnectIgnoresFileEndpointWhenProviderIsNotAlreadyChatGPT(t *testing.T) {
	// Activation drops a file endpoint on a provider switch, so it is not a
	// reason to refuse.
	m, _, _ := newConnectTestModel(t, newFakeOAuthIssuer(t))
	m.config.LLM = config.LLMConfig{
		Provider:       config.ProviderOpenAI,
		ProviderSource: config.SourceFile,
		Endpoint:       "https://gateway.example.test/v1",
		EndpointSource: config.SourceFile,
	}

	_, cmd := enterConnectCommand(m, "connect openai device")

	if cmd == nil {
		t.Fatal("connect should start")
	}
}
