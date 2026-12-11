package llmcmd

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/ShayCichocki/marginctl/internal/llm"
	"github.com/ShayCichocki/marginctl/internal/testenv"
)

// TestMain keeps user-level directories (config, auth store) off the real home.
func TestMain(m *testing.M) {
	cleanup, err := testenv.Isolate()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := m.Run()
	cleanup()
	os.Exit(code)
}

// respondWith returns a server that always responds with body.
func respondWith(body string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
}

// sseServer replies to any request with the given SSE data frames.
func sseServer(frames ...string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, f := range frames {
			_, _ = fmt.Fprintf(w, "data: %s\n\n", f)
		}
	}))
}

// drain reads a stream to its terminal event and returns the accumulated text.
func drain(ch <-chan llm.StreamEvent) string {
	var b strings.Builder
	for ev := range ch {
		if ev.Done || ev.Err != nil {
			break
		}
		b.WriteString(ev.Delta)
	}
	return b.String()
}

// respondWithStatus returns a server that always replies with the status and body.
func respondWithStatus(status int, body string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
}
