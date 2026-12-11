package llm

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"testing"

	"github.com/ShayCichocki/marginctl/internal/config"
)

// A consumer that stops reading and cancels must not leave the producer
// goroutine (or its HTTP connection reader) behind, even with far more frames
// than the channel buffer holds.
func TestStreamAbandonedConsumerLeaksNoGoroutines(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for i := 0; i < 200; i++ {
			if _, err := fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"x\"}}]}\n\n"); err != nil {
				return
			}
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
		}
		<-r.Context().Done()
	}))
	client := NewClient(config.LLMConfig{Provider: config.ProviderOpenAI, APIKey: "k", Endpoint: srv.URL})
	srv.CloseClientConnections() // no-op warmup; keeps base measurement honest
	base := runtime.NumGoroutine()

	for i := 0; i < 5; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		ch := client.CompleteStream(ctx, "s", "u")
		<-ch // read one delta, then abandon
		cancel()
	}
	srv.Close()
	client.client.CloseIdleConnections()
	if tr, ok := http.DefaultTransport.(*http.Transport); ok {
		tr.CloseIdleConnections()
	}
	waitGoroutines(t, base)
}
