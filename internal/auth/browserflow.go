package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os/exec"
	"runtime"
	"sync"
	"time"
)

// BrowserCallbackPath is the redirect path registered for the browser flow.
const BrowserCallbackPath = "/auth/callback"

// DefaultBrowserPorts are the loopback ports the browser flow may listen on.
var DefaultBrowserPorts = []int{1455}

// BrowserFlowOptions configures StartBrowserFlow. The zero value listens on
// DefaultBrowserPorts and does not launch a browser.
type BrowserFlowOptions struct {
	// Ports to try, in order, on 127.0.0.1. Empty means DefaultBrowserPorts.
	Ports []int
	// OpenBrowser is called with the authorize URL once the listener is up.
	// Its error is ignored: the URL is also shown to the user.
	OpenBrowser func(url string) error
}

// BrowserFlow is one browser sign-in attempt: a loopback listener for the
// redirect, the OAuth state and the PKCE pair. Create it with StartBrowserFlow;
// call Wait to receive the callback and Close when abandoning the attempt.
type BrowserFlow struct {
	client   *OAuthClient
	listener net.Listener
	redirect string
	state    string
	pkce     PKCE
	url      string

	closeOnce sync.Once
}

// StartBrowserFlow listens on a loopback port, builds the authorize URL with a
// fresh state and PKCE pair, and launches the browser. The listener is closed
// on every error path; on success the caller owns it through Wait or Close.
func StartBrowserFlow(client *OAuthClient, opts BrowserFlowOptions) (*BrowserFlow, error) {
	ports := opts.Ports
	if len(ports) == 0 {
		ports = DefaultBrowserPorts
	}
	listener, port, err := listenLoopback(ports)
	if err != nil {
		return nil, err
	}
	f := &BrowserFlow{client: client, listener: listener}
	fail := func(err error) (*BrowserFlow, error) {
		f.Close()
		return nil, err
	}
	if f.pkce, err = client.GeneratePKCE(); err != nil {
		return fail(err)
	}
	if f.state, err = randomState(); err != nil {
		return fail(err)
	}
	f.redirect = fmt.Sprintf("http://localhost:%d%s", port, BrowserCallbackPath)
	if f.url, err = client.AuthorizeURL(f.redirect, f.state, f.pkce); err != nil {
		return fail(err)
	}
	if opts.OpenBrowser != nil {
		_ = opts.OpenBrowser(f.url)
	}
	return f, nil
}

// URL is the authorize URL the user visits.
func (f *BrowserFlow) URL() string { return f.url }

// RedirectURI is the redirect URI sent with the authorize and token requests.
func (f *BrowserFlow) RedirectURI() string { return f.redirect }

// State is the OAuth state the callback must echo.
func (f *BrowserFlow) State() string { return f.state }

// Close releases the listener. It is safe to call more than once and after Wait.
func (f *BrowserFlow) Close() {
	f.closeOnce.Do(func() {
		if f.listener != nil {
			_ = f.listener.Close()
		}
	})
}

// Exchange trades the authorization code for tokens, using the flow's redirect
// URI and PKCE verifier.
func (f *BrowserFlow) Exchange(ctx context.Context, code string) (TokenSet, error) {
	return f.client.ExchangeCode(ctx, CodeExchange{Code: code, RedirectURI: f.redirect, Verifier: f.pkce.Verifier})
}

// Wait serves the loopback callback until the first request to the callback
// path arrives or ctx ends, then returns the authorization code after checking
// the returned state. It closes the listener before returning, whatever the
// outcome. A cancelled ctx returns ctx.Err().
func (f *BrowserFlow) Wait(ctx context.Context) (string, error) {
	defer f.Close()
	result := make(chan browserCallbackResult, 1)
	server := &http.Server{Handler: browserCallbackHandler(result), ReadHeaderTimeout: 5 * time.Second}
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		select {
		case <-ctx.Done():
			shutdownServer(server)
		case <-stop:
		}
	}()
	serveErr := make(chan error, 1)
	go func() {
		if err := server.Serve(f.listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
			return
		}
		serveErr <- nil
	}()
	select {
	case got := <-result:
		shutdownServer(server)
		if got.err != nil {
			return "", got.err
		}
		if err := f.client.ValidateCallbackState(f.state, got.state); err != nil {
			return "", err
		}
		return got.code, nil
	case err := <-serveErr:
		if err != nil {
			return "", fmt.Errorf("OpenAI browser callback server: %w", err)
		}
		return "", context.Canceled
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func shutdownServer(server *http.Server) {
	shutdownCtx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = server.Shutdown(shutdownCtx)
}

func listenLoopback(ports []int) (net.Listener, int, error) {
	for _, port := range ports {
		listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
		if err == nil {
			// Port 0 asks the system for a free one; report what it chose.
			if tcp, ok := listener.Addr().(*net.TCPAddr); ok {
				port = tcp.Port
			}
			return listener, port, nil
		}
	}
	return nil, 0, errors.New("OpenAI browser auth port unavailable; use device code with :connect openai device")
}

type browserCallbackResult struct {
	code  string
	state string
	err   error
}

func browserCallbackHandler(result chan<- browserCallbackResult) http.Handler {
	// Only the first callback counts; later ones are answered and dropped
	// rather than blocking the handler.
	send := func(r browserCallbackResult) {
		select {
		case result <- r:
		default:
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != BrowserCallbackPath {
			http.NotFound(w, r)
			return
		}
		query := r.URL.Query()
		if oauthErr := query.Get("error"); oauthErr != "" {
			send(browserCallbackResult{err: fmt.Errorf("OpenAI browser auth failed: %s", RedactSecrets(oauthErr))})
			_, _ = w.Write([]byte("marginctl received the failed sign-in. Return to the terminal."))
			return
		}
		code := query.Get("code")
		if code == "" {
			send(browserCallbackResult{err: errors.New("OpenAI browser callback missing code; restart :connect openai")})
			_, _ = w.Write([]byte("marginctl could not complete sign-in. Return to the terminal."))
			return
		}
		send(browserCallbackResult{code: code, state: query.Get("state")})
		_, _ = w.Write([]byte("marginctl connected. You can close this browser tab."))
	})
}

func randomState() (string, error) {
	raw := make([]byte, 18)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate OAuth state: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// OpenBrowser launches the system browser at target without waiting for it.
func OpenBrowser(target string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", target)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", target)
	default:
		cmd = exec.Command("xdg-open", target)
	}
	return cmd.Start()
}
