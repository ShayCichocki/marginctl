package auth

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func startTestFlow(t *testing.T, opts BrowserFlowOptions) *BrowserFlow {
	t.Helper()
	client, err := NewOAuthClient(OAuthConfig{Issuer: "https://issuer.example"})
	if err != nil {
		t.Fatal(err)
	}
	if opts.Ports == nil {
		opts.Ports = []int{0}
	}
	f, err := StartBrowserFlow(client, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.Close)
	return f
}

type waitResult struct {
	code string
	err  error
}

func waitAsync(f *BrowserFlow, ctx context.Context) <-chan waitResult {
	ch := make(chan waitResult, 1)
	go func() {
		code, err := f.Wait(ctx)
		ch <- waitResult{code, err}
	}()
	return ch
}

func get(t *testing.T, target string) (int, string) {
	t.Helper()
	resp, err := http.Get(target)
	if err != nil {
		t.Fatalf("GET %s: %v", target, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

func receive(t *testing.T, ch <-chan waitResult) waitResult {
	t.Helper()
	select {
	case r := <-ch:
		return r
	case <-time.After(5 * time.Second):
		t.Fatal("Wait did not return")
		return waitResult{}
	}
}

func assertPortClosed(t *testing.T, redirect string) {
	t.Helper()
	u, err := url.Parse(redirect)
	if err != nil {
		t.Fatal(err)
	}
	addr := net.JoinHostPort("127.0.0.1", u.Port())
	deadline := time.Now().Add(2 * time.Second)
	for {
		conn, err := net.DialTimeout("tcp", addr, 200*time.Millisecond)
		if err != nil {
			return
		}
		_ = conn.Close()
		if time.Now().After(deadline) {
			t.Fatalf("listener on %s still accepting", addr)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestBrowserFlowBuildsAuthorizeURLAndLaunchesBrowser(t *testing.T) {
	var opened string
	f := startTestFlow(t, BrowserFlowOptions{OpenBrowser: func(u string) error { opened = u; return nil }})
	if opened != f.URL() {
		t.Fatalf("opened %q, want %q", opened, f.URL())
	}
	if !strings.HasPrefix(f.RedirectURI(), "http://localhost:") || !strings.HasSuffix(f.RedirectURI(), BrowserCallbackPath) {
		t.Fatalf("redirect %q", f.RedirectURI())
	}
	q, err := url.Parse(f.URL())
	if err != nil {
		t.Fatal(err)
	}
	if q.Query().Get("state") != f.State() || q.Query().Get("redirect_uri") != f.RedirectURI() ||
		q.Query().Get("code_challenge_method") != "S256" || q.Query().Get("code_challenge") == "" {
		t.Fatalf("authorize query %v", q.Query())
	}
}

func TestBrowserFlowWaitReturnsCodeAndClosesListener_onSuccess(t *testing.T) {
	f := startTestFlow(t, BrowserFlowOptions{})
	ch := waitAsync(f, context.Background())
	status, body := get(t, f.RedirectURI()+"?code=abc&state="+url.QueryEscape(f.State()))
	if status != 200 || body != "marginctl connected. You can close this browser tab." {
		t.Fatalf("status %d body %q", status, body)
	}
	if r := receive(t, ch); r.err != nil || r.code != "abc" {
		t.Fatalf("result %+v", r)
	}
	assertPortClosed(t, f.RedirectURI())
}

func TestBrowserFlowWaitRejectsStateMismatch(t *testing.T) {
	f := startTestFlow(t, BrowserFlowOptions{})
	ch := waitAsync(f, context.Background())
	get(t, f.RedirectURI()+"?code=abc&state=wrong")
	r := receive(t, ch)
	if r.err == nil || !strings.Contains(r.err.Error(), "state mismatch") || r.code != "" {
		t.Fatalf("result %+v", r)
	}
	assertPortClosed(t, f.RedirectURI())
}

func TestBrowserFlowWaitReportsRedactedProviderError(t *testing.T) {
	f := startTestFlow(t, BrowserFlowOptions{})
	ch := waitAsync(f, context.Background())
	secret := "sk-abcdefghijklmnopqrstuvwxyz0123456789"
	_, body := get(t, f.RedirectURI()+"?error=access_denied+"+secret)
	if body != "marginctl received the failed sign-in. Return to the terminal." {
		t.Fatalf("body %q", body)
	}
	r := receive(t, ch)
	if r.err == nil || !strings.Contains(r.err.Error(), "OpenAI browser auth failed") || strings.Contains(r.err.Error(), secret) {
		t.Fatalf("result %+v", r)
	}
	assertPortClosed(t, f.RedirectURI())
}

func TestBrowserFlowWaitReportsMissingCode(t *testing.T) {
	f := startTestFlow(t, BrowserFlowOptions{})
	ch := waitAsync(f, context.Background())
	get(t, f.RedirectURI()+"?state="+url.QueryEscape(f.State()))
	if r := receive(t, ch); r.err == nil || !strings.Contains(r.err.Error(), "missing code") {
		t.Fatalf("result %+v", r)
	}
}

func TestBrowserFlowIgnoresOtherPaths(t *testing.T) {
	f := startTestFlow(t, BrowserFlowOptions{})
	ch := waitAsync(f, context.Background())
	base := strings.TrimSuffix(f.RedirectURI(), BrowserCallbackPath)
	if status, _ := get(t, base+"/other?code=abc&state="+f.State()); status != 404 {
		t.Fatalf("status %d", status)
	}
	select {
	case r := <-ch:
		t.Fatalf("Wait returned early: %+v", r)
	case <-time.After(100 * time.Millisecond):
	}
	get(t, f.RedirectURI()+"?code=abc&state="+url.QueryEscape(f.State()))
	if r := receive(t, ch); r.err != nil || r.code != "abc" {
		t.Fatalf("result %+v", r)
	}
}

func TestBrowserFlowWaitReturnsContextErrorAndClosesListener_onCancel(t *testing.T) {
	f := startTestFlow(t, BrowserFlowOptions{})
	ctx, cancel := context.WithCancel(context.Background())
	ch := waitAsync(f, ctx)
	time.Sleep(50 * time.Millisecond)
	cancel()
	if r := receive(t, ch); r.err != context.Canceled {
		t.Fatalf("result %+v", r)
	}
	assertPortClosed(t, f.RedirectURI())
}

func TestBrowserFlowSecondCallbackAfterCompletionIsRefused(t *testing.T) {
	f := startTestFlow(t, BrowserFlowOptions{})
	ch := waitAsync(f, context.Background())
	get(t, f.RedirectURI()+"?code=first&state="+url.QueryEscape(f.State()))
	if r := receive(t, ch); r.code != "first" {
		t.Fatalf("result %+v", r)
	}
	if resp, err := http.Get(f.RedirectURI() + "?code=second&state=" + url.QueryEscape(f.State())); err == nil {
		_ = resp.Body.Close()
		t.Fatal("second callback was served after completion")
	}
}

func TestBrowserFlowConcurrentSecondCallbackDoesNotBlockWait(t *testing.T) {
	f := startTestFlow(t, BrowserFlowOptions{})
	ch := waitAsync(f, context.Background())
	target := f.RedirectURI() + "?code=c&state=" + url.QueryEscape(f.State())
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// Either request may lose the race with shutdown; that is fine.
			if resp, err := http.Get(target); err == nil {
				_ = resp.Body.Close()
			}
		}()
	}
	wg.Wait()
	if r := receive(t, ch); r.code != "c" {
		t.Fatalf("result %+v", r)
	}
}

func TestBrowserFlowCloseReleasesPortWithoutWait(t *testing.T) {
	f := startTestFlow(t, BrowserFlowOptions{})
	f.Close()
	f.Close()
	assertPortClosed(t, f.RedirectURI())
}

func TestBrowserFlowWaitDoesNotLeakGoroutines(t *testing.T) {
	before := runtime.NumGoroutine()
	for range 5 {
		f := startTestFlow(t, BrowserFlowOptions{})
		ctx, cancel := context.WithCancel(context.Background())
		ch := waitAsync(f, ctx)
		get(t, f.RedirectURI()+"?code=a&state="+url.QueryEscape(f.State()))
		receive(t, ch)
		cancel()
	}
	http.DefaultClient.CloseIdleConnections()
	http.DefaultTransport.(*http.Transport).CloseIdleConnections()
	deadline := time.Now().Add(3 * time.Second)
	for runtime.NumGoroutine() > before+2 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if after := runtime.NumGoroutine(); after > before+2 {
		t.Fatalf("goroutines %d -> %d", before, after)
	}
}

func TestStartBrowserFlowReportsDeviceGuidance_whenPortTaken(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = taken.Close() }()
	client, _ := NewOAuthClient(OAuthConfig{})
	_, err = StartBrowserFlow(client, BrowserFlowOptions{Ports: []int{taken.Addr().(*net.TCPAddr).Port}})
	if err == nil || !strings.Contains(err.Error(), "use device code with :connect openai device") {
		t.Fatalf("err %v", err)
	}
}
