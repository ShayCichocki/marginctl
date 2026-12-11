package llm

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ShayCichocki/marginctl/internal/config"
)

func TestRetryAfterParsing(t *testing.T) {
	h := http.Header{}
	h.Set("Retry-After", "7")
	if got := retryAfter(h); got != 7*time.Second {
		t.Fatalf("retryAfter(7) = %v, want 7s", got)
	}
	h.Set("Retry-After", "Wed, 21 Oct 2026 07:28:00 GMT") // HTTP-date form: ignored
	if got := retryAfter(h); got != 0 {
		t.Fatalf("retryAfter(date) = %v, want 0", got)
	}
	if got := retryAfter(http.Header{}); got != 0 {
		t.Fatalf("retryAfter(absent) = %v, want 0", got)
	}
}

// A cancel while waiting out a retry backoff must be reported as a cancellation,
// not as the last HTTP status (a spurious 429) that triggered the retry.
func TestCancelDuringBackoffReportsCancellation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "30") // long enough that the cancel wins the wait
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"message":"slow down"}}`))
	}))
	defer server.Close()

	client := NewClient(config.LLMConfig{Provider: config.ProviderOpenAI, APIKey: "k", Endpoint: server.URL})
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(20 * time.Millisecond); cancel() }()

	_, _, err := client.Complete(ctx, "s", "u")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled (not the stale 429)", err)
	}
	var statusErr apiStatusError
	if errors.As(err, &statusErr) {
		t.Fatalf("err must not surface the HTTP status: %v", err)
	}
}

func TestRetryAfterHTTPDateAndEdgeValues(t *testing.T) {
	h := http.Header{}
	h.Set("Retry-After", time.Now().Add(30*time.Second).UTC().Format(http.TimeFormat))
	if d := retryAfter(h); d <= 20*time.Second || d > 30*time.Second {
		t.Fatalf("future HTTP-date = %v, want ~30s", d)
	}
	h.Set("Retry-After", time.Now().Add(-time.Hour).UTC().Format(http.TimeFormat))
	if d := retryAfter(h); d != 0 {
		t.Fatalf("past HTTP-date = %v, want 0", d)
	}
	for _, v := range []string{"-5", "abc", "1.5", ""} {
		h.Set("Retry-After", v)
		if d := retryAfter(h); d != 0 {
			t.Errorf("Retry-After %q = %v, want 0", v, d)
		}
	}
	h.Set("Retry-After", " 3 ")
	if d := retryAfter(h); d != 3*time.Second {
		t.Errorf("padded numeric = %v", d)
	}
}

// A Retry-After HTTP-date further out than the per-call timeout is clamped by
// the context: the caller sees a timeout, not the stale 429, and does not wait.
func TestRetryAfterHTTPDateBeyondTimeoutReportsTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", time.Now().Add(time.Hour).UTC().Format(http.TimeFormat))
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	client := NewClient(config.LLMConfig{Provider: config.ProviderOpenAI, APIKey: "k", Endpoint: srv.URL})
	client.timeout = 100 * time.Millisecond
	start := time.Now()
	_, _, err := client.Complete(context.Background(), "s", "u")
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("err = %v, want timeout", err)
	}
	var se apiStatusError
	if errors.As(err, &se) {
		t.Fatalf("must not surface HTTP status: %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("waited %v", time.Since(start))
	}
}

func TestRetryAfterNumericIsHonored(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
	}))
	defer srv.Close()
	client := NewClient(config.LLMConfig{Provider: config.ProviderOpenAI, APIKey: "k", Endpoint: srv.URL})
	start := time.Now()
	if _, _, err := client.Complete(context.Background(), "s", "u"); err != nil {
		t.Fatal(err)
	}
	if el := time.Since(start); el < 900*time.Millisecond {
		t.Fatalf("Retry-After: 1 not honored, elapsed %v", el)
	}
}

func TestCtxErrorMapping(t *testing.T) {
	c, cancel := context.WithCancel(context.Background())
	cancel()
	if err := ctxError(c, time.Second); !errors.Is(err, context.Canceled) {
		t.Errorf("cancel => %v", err)
	}
	d, cancel2 := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel2()
	<-d.Done()
	err := ctxError(d, 3*time.Second)
	if err == nil || !strings.Contains(err.Error(), "timed out after 3s") {
		t.Errorf("deadline => %v", err)
	}
	if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || ClassifyStreamError(err) != StreamErrorTimeout {
		t.Errorf("deadline => %v, want it to match context.DeadlineExceeded and classify as a timeout", err)
	}
}

// A one-shot request whose provider never answers fails with an error that
// matches context.DeadlineExceeded (not a bare string), on every provider path.
func TestCompleteTimeoutMatchesDeadlineExceeded(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Read the body first: the server only notices the client went away once
		// it has consumed it.
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}))
	defer srv.Close()
	for _, provider := range []string{config.ProviderAnthropic, config.ProviderOpenAI, config.ProviderVercel} {
		client := NewClient(config.LLMConfig{Provider: provider, APIKey: "k", Endpoint: srv.URL})
		client.timeout = 50 * time.Millisecond
		_, _, err := client.Complete(context.Background(), "s", "u")
		if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			t.Fatalf("%s: err = %v, want a timeout matching context.DeadlineExceeded", provider, err)
		}
		if ClassifyStreamError(err) != StreamErrorTimeout {
			t.Fatalf("%s: class = %v, want StreamErrorTimeout", provider, ClassifyStreamError(err))
		}
	}
}

func TestConnectionErrorBackoffCancelReportsCancellation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	endpoint := srv.URL
	srv.Close() // connection refused from here on
	client := NewClient(config.LLMConfig{Provider: config.ProviderOpenAI, APIKey: "k", Endpoint: endpoint})
	client.retryBaseDelay = 5 * time.Second
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(30 * time.Millisecond); cancel() }()
	_, _, err := client.Complete(ctx, "s", "u")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}
