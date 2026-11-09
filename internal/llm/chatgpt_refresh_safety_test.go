package llm

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ShayCichocki/marginctl/internal/auth"
	"github.com/ShayCichocki/marginctl/internal/config"
)

// waitForRefreshFlight blocks until no refresh is in flight, so a detached
// refresh cannot write into a TempDir that the test is about to remove.
func waitForRefreshFlight(t *testing.T, c *Client) {
	t.Helper()
	source, ok := c.credentials.(*chatGPTCredentialSource)
	if !ok {
		t.Fatalf("credential source is %T, want *chatGPTCredentialSource", c.credentials)
	}
	deadline := time.After(5 * time.Second)
	for {
		source.mu.Lock()
		flight := source.inFlight
		source.mu.Unlock()
		if flight == nil {
			return
		}
		select {
		case <-flight.done:
		case <-deadline:
			t.Fatal("a token refresh is still in flight after 5s")
		}
	}
}

// rotatingIssuer is a single-use refresh token endpoint: the first request that
// presents firstRefresh gets a new pair, any later request that presents it gets
// invalid_grant. When gate is non-nil the first request announces itself on
// arrived and waits for gate to close before answering.
type rotatingIssuer struct {
	server       *httptest.Server
	firstRefresh string
	calls        int32
	arrived      chan struct{}
	gate         chan struct{}
	arrivedOnce  sync.Once
	used         atomic.Bool
}

func newRotatingIssuer(t *testing.T, firstRefresh string, gated bool) *rotatingIssuer {
	t.Helper()
	issuer := &rotatingIssuer{firstRefresh: firstRefresh, arrived: make(chan struct{})}
	if gated {
		issuer.gate = make(chan struct{})
	}
	issuer.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		atomic.AddInt32(&issuer.calls, 1)
		issuer.arrivedOnce.Do(func() { close(issuer.arrived) })
		if issuer.gate != nil {
			select {
			case <-issuer.gate:
			case <-r.Context().Done():
				return
			}
		}
		if r.PostForm.Get("refresh_token") == issuer.firstRefresh && !issuer.used.CompareAndSwap(false, true) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"refresh token already used"}`))
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"fake-access-token-A2","refresh_token":"fake-refresh-token-R2","expires_in":1800}`))
	}))
	t.Cleanup(issuer.server.Close)
	return issuer
}

func (i *rotatingIssuer) refreshCalls() int { return int(atomic.LoadInt32(&i.calls)) }

func mustLoadStore(t *testing.T, path string) auth.TokenStore {
	t.Helper()
	store, err := auth.LoadTokenStore(path)
	if err != nil {
		t.Fatalf("store should still exist: %v", err)
	}
	return store
}

func refreshTestBase() time.Time { return time.Date(2026, 7, 9, 15, 0, 0, 0, time.UTC) }

func TestChatGPTRefreshPersistsAfterCallerCancels(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "auth.json")
	now := refreshTestBase()
	issuer := newRotatingIssuer(t, "fake-refresh-token-R1", true)
	if err := auth.SaveTokenStore(storePath, chatGPTRefreshTokenStore(issuer.server.URL, "fake-access-token-A1", "fake-refresh-token-R1", now.Add(time.Minute))); err != nil {
		t.Fatal(err)
	}
	client := newChatGPTRefreshTestClient(storePath, now)
	defer waitForRefreshFlight(t, client)
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		_, err := client.requestCredentials(ctx)
		errCh <- err
	}()
	<-issuer.arrived
	cancel()

	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled caller err = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("cancelled caller did not return promptly")
	}
	close(issuer.gate) // the server now completes the rotation the cancelled caller started

	creds, err := client.requestCredentials(context.Background())
	if err != nil || creds.BearerToken != "fake-access-token-A2" {
		t.Fatalf("next caller = %+v, %v; want the refreshed token", creds, err)
	}
	if n := issuer.refreshCalls(); n != 1 {
		t.Fatalf("issuer saw %d refreshes, want exactly 1", n)
	}
	if store := mustLoadStore(t, storePath); store.AccessToken != "fake-access-token-A2" || store.RefreshToken != "fake-refresh-token-R2" {
		t.Fatalf("store = %q/%q, want the rotated pair", store.AccessToken, store.RefreshToken)
	}
}

func TestChatGPTRefreshWaiterKeepsLiveContext(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "auth.json")
	now := refreshTestBase()
	issuer := newRotatingIssuer(t, "fake-refresh-token-R1", true)
	if err := auth.SaveTokenStore(storePath, chatGPTRefreshTokenStore(issuer.server.URL, "fake-access-token-A1", "fake-refresh-token-R1", now.Add(time.Minute))); err != nil {
		t.Fatal(err)
	}
	client := newChatGPTRefreshTestClient(storePath, now)
	defer waitForRefreshFlight(t, client)
	leaderCtx, cancelLeader := context.WithCancel(context.Background())
	leaderErr := make(chan error, 1)
	go func() {
		_, err := client.requestCredentials(leaderCtx)
		leaderErr <- err
	}()
	<-issuer.arrived
	type outcome struct {
		creds requestCredentials
		err   error
	}
	followerDone := make(chan outcome, 1)
	go func() {
		creds, err := client.requestCredentials(context.Background())
		followerDone <- outcome{creds, err}
	}()
	time.Sleep(50 * time.Millisecond) // let the follower reach the in-flight refresh
	cancelLeader()
	if err := <-leaderErr; !errors.Is(err, context.Canceled) {
		t.Fatalf("leader err = %v, want context.Canceled", err)
	}
	close(issuer.gate)

	select {
	case got := <-followerDone:
		if got.err != nil || got.creds.BearerToken != "fake-access-token-A2" {
			t.Fatalf("follower = %+v, %v; want the refreshed token", got.creds, got.err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("follower did not finish")
	}
	if n := issuer.refreshCalls(); n != 1 {
		t.Fatalf("issuer saw %d refreshes, want 1", n)
	}
}

func TestChatGPTRefreshRereadsStoreBeforeRefreshing(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "auth.json")
	base := refreshTestBase()
	issuer := newRotatingIssuer(t, "fake-refresh-token-R1", false)
	if err := auth.SaveTokenStore(storePath, chatGPTRefreshTokenStore(issuer.server.URL, "fake-access-token-A1", "fake-refresh-token-R1", base.Add(time.Minute))); err != nil {
		t.Fatal(err)
	}
	client := NewClient(config.LLMConfig{Provider: config.ProviderChatGPT})
	client.authStorePath = func() (string, error) { return storePath, nil }
	gate := make(chan struct{})
	bLoaded := make(chan struct{})
	var nowCalls int32
	client.chatGPTNow = func() time.Time {
		if atomic.AddInt32(&nowCalls, 1) == 1 { // caller B has loaded A1/R1 and pauses before refreshing
			close(bLoaded)
			<-gate
		}
		return base
	}
	defer waitForRefreshFlight(t, client)
	type outcome struct {
		creds requestCredentials
		err   error
	}
	bDone := make(chan outcome, 1)
	go func() {
		creds, err := client.requestCredentials(context.Background())
		bDone <- outcome{creds, err}
	}()
	<-bLoaded
	if creds, err := client.requestCredentials(context.Background()); err != nil || creds.BearerToken != "fake-access-token-A2" {
		t.Fatalf("caller A = %+v, %v", creds, err)
	}
	close(gate)

	got := <-bDone
	if got.err != nil || got.creds.BearerToken != "fake-access-token-A2" {
		t.Fatalf("caller B = %+v, %v; want A's refreshed token", got.creds, got.err)
	}
	if n := issuer.refreshCalls(); n != 1 {
		t.Fatalf("issuer saw %d refreshes, want 1 (B must not present the consumed token)", n)
	}
	if store := mustLoadStore(t, storePath); store.RefreshToken != "fake-refresh-token-R2" {
		t.Fatalf("store refresh token = %q, want R2", store.RefreshToken)
	}
}

func TestChatGPTRefreshAfter401UsesNewerStoredToken(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "auth.json")
	now := refreshTestBase()
	var refreshCalls int32
	issuer := newRefreshIssuer(t, &refreshCalls, http.StatusOK, `{"access_token":"never","refresh_token":"never","expires_in":1800}`)
	defer issuer.Close()
	if err := auth.SaveTokenStore(storePath, chatGPTRefreshTokenStore(issuer.URL, "fake-access-token-A2", "fake-refresh-token-R2", now.Add(time.Hour))); err != nil {
		t.Fatal(err)
	}
	client := newChatGPTRefreshTestClient(storePath, now)

	creds, err := client.refreshCredentials(context.Background(), requestCredentials{BearerToken: "fake-access-token-A1"})

	if err != nil || creds.BearerToken != "fake-access-token-A2" {
		t.Fatalf("creds = %+v, %v; want the newer stored token", creds, err)
	}
	if n := atomic.LoadInt32(&refreshCalls); n != 0 {
		t.Fatalf("refresh calls = %d, want 0", n)
	}
}

func TestChatGPTInvalidGrantKeepsRotatedStore(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "auth.json")
	now := refreshTestBase()
	var issuerURL string
	issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Another process won the race and stored a newer pair first.
		rotated := chatGPTRefreshTokenStore(issuerURL, "fake-access-token-A2", "fake-refresh-token-R2", now.Add(time.Hour))
		if err := auth.SaveTokenStore(storePath, rotated); err != nil {
			t.Errorf("SaveTokenStore: %v", err)
		}
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
	}))
	defer issuer.Close()
	issuerURL = issuer.URL
	if err := auth.SaveTokenStore(storePath, chatGPTRefreshTokenStore(issuer.URL, "fake-access-token-A1", "fake-refresh-token-R1", now.Add(time.Minute))); err != nil {
		t.Fatal(err)
	}
	client := newChatGPTRefreshTestClient(storePath, now)
	defer waitForRefreshFlight(t, client)

	creds, err := client.requestCredentials(context.Background())

	if err != nil || creds.BearerToken != "fake-access-token-A2" {
		t.Fatalf("creds = %+v, %v; want the newer stored credentials", creds, err)
	}
	if store := mustLoadStore(t, storePath); store.RefreshToken != "fake-refresh-token-R2" {
		t.Fatalf("store refresh token = %q, want R2", store.RefreshToken)
	}
}

func TestChatGPTRefreshLeavesStoreAloneWhenReplacedDuringRefresh(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "auth.json")
	now := refreshTestBase()
	var issuerURL string
	issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A newer sign-in replaces the credentials while this refresh is in flight.
		signedIn := chatGPTRefreshTokenStore(issuerURL, "fake-access-token-signin", "fake-refresh-token-signin", now.Add(time.Hour))
		if err := auth.SaveTokenStore(storePath, signedIn); err != nil {
			t.Errorf("SaveTokenStore: %v", err)
		}
		_, _ = w.Write([]byte(`{"access_token":"fake-access-token-A2","refresh_token":"fake-refresh-token-R2","expires_in":1800}`))
	}))
	defer issuer.Close()
	issuerURL = issuer.URL
	if err := auth.SaveTokenStore(storePath, chatGPTRefreshTokenStore(issuer.URL, "fake-access-token-A1", "fake-refresh-token-R1", now.Add(time.Minute))); err != nil {
		t.Fatal(err)
	}
	client := newChatGPTRefreshTestClient(storePath, now)
	defer waitForRefreshFlight(t, client)

	creds, err := client.requestCredentials(context.Background())

	if err != nil || creds.BearerToken != "fake-access-token-signin" {
		t.Fatalf("creds = %+v, %v; want what the store holds now", creds, err)
	}
	if store := mustLoadStore(t, storePath); store.RefreshToken != "fake-refresh-token-signin" {
		t.Fatalf("store refresh token = %q, want the newer sign-in untouched", store.RefreshToken)
	}
}

func TestChatGPTRefreshDoesNotRecreateStoreDeletedDuringRefresh(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "auth.json")
	now := refreshTestBase()
	issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = auth.DeleteTokenStore(storePath) // the user ran :disconnect meanwhile
		_, _ = w.Write([]byte(`{"access_token":"fake-access-token-A2","refresh_token":"fake-refresh-token-R2","expires_in":1800}`))
	}))
	defer issuer.Close()
	if err := auth.SaveTokenStore(storePath, chatGPTRefreshTokenStore(issuer.URL, "fake-access-token-A1", "fake-refresh-token-R1", now.Add(time.Minute))); err != nil {
		t.Fatal(err)
	}
	client := newChatGPTRefreshTestClient(storePath, now)
	defer waitForRefreshFlight(t, client)

	_, err := client.requestCredentials(context.Background())

	if err == nil || !strings.Contains(err.Error(), "disconnected") {
		t.Fatalf("err = %v, want a disconnected error", err)
	}
	if _, statErr := os.Stat(storePath); !os.IsNotExist(statErr) {
		t.Fatalf("store was recreated after :disconnect: %v", statErr)
	}
}

func TestChatGPTRefreshWithoutExpiresInDoesNotRepeat(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "auth.json")
	now := refreshTestBase()
	var calls int32
	issuer := newRefreshIssuer(t, &calls, http.StatusOK, `{"access_token":"fake-access-token-refreshed","refresh_token":"fake-refresh-token-refreshed"}`)
	defer issuer.Close()
	if err := auth.SaveTokenStore(storePath, chatGPTRefreshTokenStore(issuer.URL, "fake-access-token-old", "fake-refresh-token-old", now)); err != nil {
		t.Fatal(err)
	}
	client := newChatGPTRefreshTestClient(storePath, now)
	defer waitForRefreshFlight(t, client)

	for i := 0; i < 4; i++ {
		if !client.IsConfiguredContext(context.Background()) {
			t.Fatalf("check %d: client should be configured", i)
		}
	}

	if n := atomic.LoadInt32(&calls); n != 1 {
		t.Fatalf("refresh calls = %d after 4 checks, want 1", n)
	}
	if store := mustLoadStore(t, storePath); !store.ExpiresAt.IsZero() {
		t.Fatalf("ExpiresAt = %s, want zero when the response gave no expires_in", store.ExpiresAt)
	}
}

func TestChatGPTRefreshIsBoundedByItsOwnTimeout(t *testing.T) {
	storePath := filepath.Join(t.TempDir(), "auth.json")
	now := refreshTestBase()
	issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm() // reading the body is what lets the server notice the client hanging up
		<-r.Context().Done()
	}))
	defer issuer.Close()
	if err := auth.SaveTokenStore(storePath, chatGPTRefreshTokenStore(issuer.URL, "fake-access-token-A1", "fake-refresh-token-R1", now.Add(time.Minute))); err != nil {
		t.Fatal(err)
	}
	client := newChatGPTRefreshTestClient(storePath, now)
	client.credentials.(*chatGPTCredentialSource).refreshTimeout = 100 * time.Millisecond
	defer waitForRefreshFlight(t, client)

	start := time.Now()
	_, err := client.requestCredentials(context.Background())

	if err == nil || !strings.Contains(err.Error(), "refresh failed") {
		t.Fatalf("err = %v, want a refresh failure", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("refresh took %v, want it bounded by its own timeout", elapsed)
	}
	if store := mustLoadStore(t, storePath); store.RefreshToken != "fake-refresh-token-R1" {
		t.Fatalf("store refresh token = %q, want unchanged", store.RefreshToken)
	}
}
