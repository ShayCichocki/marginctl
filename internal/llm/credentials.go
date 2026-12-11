package llm

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/ShayCichocki/marginctl/internal/auth"
	"github.com/ShayCichocki/marginctl/internal/config"
)

var errAPIKeyNotConfigured = errors.New("API key not configured. Set MARGINCTL_LLM_API_KEY or configure in ~/.config/marginctl/config.toml")

const (
	chatGPTRefreshSafetyWindow = 5 * time.Minute
	// chatGPTRefreshTimeout bounds one token refresh, which runs on its own
	// context so a cancelled request cannot abort a refresh the server may
	// already have completed.
	chatGPTRefreshTimeout = 30 * time.Second
)

type credentialSource interface {
	Credentials(context.Context) (requestCredentials, error)
	// Refresh returns usable credentials after the provider rejected rejected
	// (an HTTP 401). A source that holds newer credentials returns those.
	Refresh(ctx context.Context, rejected requestCredentials) (requestCredentials, error)
}

type requestCredentials struct {
	APIKey      string
	BearerToken string
	AccountID   string
}

type apiKeyCredentialSource struct {
	apiKey string
}

func (s apiKeyCredentialSource) Credentials(context.Context) (requestCredentials, error) {
	apiKey := strings.TrimSpace(s.apiKey)
	if apiKey == "" {
		return requestCredentials{}, errAPIKeyNotConfigured
	}
	return requestCredentials{APIKey: apiKey, BearerToken: apiKey}, nil
}

func (s apiKeyCredentialSource) Refresh(ctx context.Context, _ requestCredentials) (requestCredentials, error) {
	return s.Credentials(ctx)
}

type oauthRefresher interface {
	Refresh(context.Context, string) (auth.TokenSet, error)
}

type oauthRefreshClientFactory func(auth.OAuthConfig) (oauthRefresher, error)

// chatGPTCredentialSource serves ChatGPT sign-in credentials from the auth store.
// Refreshes are single-flight: one goroutine at a time refreshes, on its own
// bounded context, and every caller waits on only its own context.
type chatGPTCredentialSource struct {
	authStorePath  func() (string, error)
	now            func() time.Time
	oauthClient    oauthRefreshClientFactory
	refreshWindow  time.Duration
	refreshTimeout time.Duration
	mu             sync.Mutex
	inFlight       *refreshFlight
}

// refreshFlight is one in-progress refresh. result is written (under mu) before
// done is closed and read only after <-done.
type refreshFlight struct {
	done   chan struct{}
	result refreshResult
}

type refreshResult struct {
	credentials requestCredentials
	err         error
}

func (s *chatGPTCredentialSource) Credentials(ctx context.Context) (requestCredentials, error) {
	return s.credentials(ctx, "")
}

func (s *chatGPTCredentialSource) Refresh(ctx context.Context, rejected requestCredentials) (requestCredentials, error) {
	return s.credentials(ctx, strings.TrimSpace(rejected.BearerToken))
}

// credentials returns the stored credentials, refreshing first when they are about
// to expire or (rejectedAccess != "") the provider rejected rejectedAccess.
func (s *chatGPTCredentialSource) credentials(ctx context.Context, rejectedAccess string) (requestCredentials, error) {
	path, err := s.authStorePath()
	if err != nil {
		return requestCredentials{}, fmt.Errorf("chatgpt auth unavailable; run :connect openai: %w", err)
	}
	token, err := loadUsableChatGPTToken(path)
	if err != nil {
		return requestCredentials{}, err
	}
	seen := strings.TrimSpace(token.AccessToken)
	if rejectedAccess == "" {
		if !s.shouldRefresh(token) {
			return chatGPTCredentials(token), nil
		}
	} else {
		seen = rejectedAccess
	}
	return s.joinRefresh(ctx, path, seen)
}

func loadUsableChatGPTToken(path string) (auth.TokenStore, error) {
	token, err := auth.LoadTokenStore(path)
	if err != nil {
		return auth.TokenStore{}, fmt.Errorf("chatgpt auth unavailable: %w", err)
	}
	if token.AuthMode != auth.AuthModeChatGPT || strings.TrimSpace(token.AccessToken) == "" {
		return auth.TokenStore{}, errors.New("chatgpt auth store is not usable; run :connect openai")
	}
	return token, nil
}

func chatGPTCredentials(token auth.TokenStore) requestCredentials {
	return requestCredentials{BearerToken: strings.TrimSpace(token.AccessToken), AccountID: strings.TrimSpace(token.AccountID)}
}

func (s *chatGPTCredentialSource) shouldRefresh(token auth.TokenStore) bool {
	if token.ExpiresAt.IsZero() {
		return false
	}
	return !token.ExpiresAt.After(s.now().Add(s.refreshWindow))
}

// joinRefresh waits for the refresh in flight, starting one if none is. The
// refresh runs detached from every caller, so a caller whose context ends
// returns at once without aborting the refresh or failing the other waiters.
func (s *chatGPTCredentialSource) joinRefresh(ctx context.Context, path, seen string) (requestCredentials, error) {
	s.mu.Lock()
	flight := s.inFlight
	if flight == nil {
		flight = &refreshFlight{done: make(chan struct{})}
		s.inFlight = flight
		go s.runRefresh(flight, path, seen)
	}
	s.mu.Unlock()
	select {
	case <-flight.done:
		return flight.result.credentials, flight.result.err
	case <-ctx.Done():
		return requestCredentials{}, ctx.Err()
	}
}

func (s *chatGPTCredentialSource) runRefresh(flight *refreshFlight, path, seen string) {
	timeout := s.refreshTimeout
	if timeout <= 0 {
		timeout = chatGPTRefreshTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	result := s.refresh(ctx, path, seen)
	s.mu.Lock()
	flight.result = result
	s.inFlight = nil
	s.mu.Unlock()
	close(flight.done)
}

// refresh runs inside the single flight. It reads the store itself so it never
// refreshes with a token another refresh already rotated. seen is the access
// token the caller found stale or had rejected.
func (s *chatGPTCredentialSource) refresh(ctx context.Context, path, seen string) refreshResult {
	token, err := loadUsableChatGPTToken(path)
	if err != nil {
		return refreshResult{err: err}
	}
	if strings.TrimSpace(token.AccessToken) != seen && !s.shouldRefresh(token) {
		// Someone already replaced the credentials with usable ones.
		return refreshResult{credentials: chatGPTCredentials(token)}
	}
	if strings.TrimSpace(token.RefreshToken) == "" {
		return refreshResult{err: errors.New("chatgpt auth expired and cannot refresh; run :connect openai")}
	}
	client, err := s.oauthClient(auth.OAuthConfig{Issuer: token.Issuer})
	if err != nil {
		return refreshResult{err: fmt.Errorf("chatgpt auth refresh unavailable: %w", err)}
	}
	tokens, err := client.Refresh(ctx, token.RefreshToken)
	if err != nil {
		if errors.Is(err, auth.ErrOAuthInvalidGrant) {
			// Another writer may have rotated the tokens while this refresh was in
			// flight; if so the presented token was already consumed, not revoked.
			if current, loadErr := loadUsableChatGPTToken(path); loadErr == nil && current.RefreshToken != token.RefreshToken {
				return refreshResult{credentials: chatGPTCredentials(current)}
			}
			if deleteErr := auth.DeleteTokenStore(path); deleteErr != nil {
				return refreshResult{err: fmt.Errorf("chatgpt auth refresh revoked; run :connect openai: %w", deleteErr)}
			}
			return refreshResult{err: errors.New("chatgpt auth refresh revoked; run :connect openai")}
		}
		return refreshResult{err: fmt.Errorf("chatgpt auth refresh failed: %w", err)}
	}
	// The server answered, so the old refresh token may be consumed: persist the
	// result whatever has become of the request that asked for it.
	accessToken := strings.TrimSpace(tokens.AccessToken)
	if accessToken == "" {
		return refreshResult{err: errors.New("chatgpt auth refresh returned no access token; run :connect openai")}
	}
	if current, loadErr := loadUsableChatGPTToken(path); loadErr == nil {
		if current.RefreshToken != token.RefreshToken {
			// A newer sign-in or refresh replaced the credentials this refresh
			// started from; leave them alone and use what the store holds.
			return refreshResult{credentials: chatGPTCredentials(current)}
		}
		token = current
	} else if _, statErr := os.Stat(path); errors.Is(statErr, fs.ErrNotExist) {
		// :disconnect ran while the refresh was in flight; honor it.
		return refreshResult{err: errors.New("chatgpt auth was disconnected during refresh; run :connect openai")}
	}
	now := s.now().UTC()
	updated := token
	updated.AccessToken = accessToken
	if refreshToken := strings.TrimSpace(tokens.RefreshToken); refreshToken != "" {
		updated.RefreshToken = refreshToken
	}
	updated.ExpiresAt = tokens.ExpiresAt(now)
	updated.LastRefresh = now
	if strings.TrimSpace(tokens.AccountID) != "" {
		updated.AccountID = tokens.AccountID
	}
	if err := auth.SaveTokenStore(path, updated); err != nil {
		return refreshResult{err: fmt.Errorf("persist refreshed chatgpt auth: %w", err)}
	}
	return refreshResult{credentials: chatGPTCredentials(updated)}
}

func newCredentialSource(credential config.Credential, apiKey string, authStorePath func() (string, error), now func() time.Time, oauthClient oauthRefreshClientFactory) credentialSource {
	if credential == config.CredentialOAuth {
		return &chatGPTCredentialSource{
			authStorePath:  authStorePath,
			now:            now,
			oauthClient:    oauthClient,
			refreshWindow:  chatGPTRefreshSafetyWindow,
			refreshTimeout: chatGPTRefreshTimeout,
		}
	}
	return apiKeyCredentialSource{apiKey: apiKey}
}
