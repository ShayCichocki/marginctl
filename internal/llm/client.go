package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ShayCichocki/marginctl/internal/auth"
	"github.com/ShayCichocki/marginctl/internal/config"
)

// maxErrorBodyLen bounds how much of a provider error body reaches the results
// pane, so a giant HTML gateway page can't flood it.
const maxErrorBodyLen = 240

const (
	maxSuccessBodyBytes = 16 << 20
	maxErrorBodyBytes   = 64 << 10
)

// sanitizeErrorText collapses whitespace to single spaces, redacts secrets
// (auth.RedactSecrets), and rune-safely caps the length — used on any provider
// error text before display.
func sanitizeErrorText(s string) string {
	s = auth.RedactSecrets(s)
	if r := []rune(s); len(r) > maxErrorBodyLen {
		s = string(r[:maxErrorBodyLen]) + "…"
	}
	return s
}

// scrubErrorBody reduces a non-200 response body to a short, safe, single-line
// summary: it prefers the provider's structured error message, else a truncated
// snippet of the raw body — always secret-redacted and length-capped.
func scrubErrorBody(body []byte) string {
	var probe struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &probe) == nil && strings.TrimSpace(probe.Error.Message) != "" {
		return sanitizeErrorText(probe.Error.Message)
	}
	return sanitizeErrorText(string(body))
}

// Default endpoints and models live in the provider table, config.Providers.
const (
	apiVersion = "2023-06-01"
	// maxResponseTokens caps the completion length. Kept generous so prose
	// tasks (tighten, voice guide, continuity) rarely hit the ceiling; when
	// they do, the truncation guards below turn it into a visible error rather
	// than a silently half-finished sentence.
	maxResponseTokens = 8192
	// defaultTimeout bounds a single request when the config sets none.
	defaultTimeout = 60 * time.Second
	// maxRetries is the number of *additional* attempts after the first on a
	// retryable failure (429/5xx/529 or a connection error). All attempts share
	// the single per-call deadline from Complete, so retries can't outlive the
	// configured timeout.
	maxRetries = 2
	// defaultStreamDurationCap is the hard cap on one stream from start to
	// finish. The idle timeout bounds silence, not total time, so this and the
	// byte caps bound a stream that keeps trickling data.
	defaultStreamDurationCap = 10 * time.Minute
	// defaultTerminalGrace is how long, after the caller cancels, a stream's
	// producer still waits for a draining consumer to take the terminal event.
	defaultTerminalGrace = 500 * time.Millisecond
)

// defaultRetryBaseDelay is the base backoff between retries; exponential per
// attempt (base, 2×base, …). NewClient copies it into the client. It is a
// variable only so the package's TestMain can zero it before any test runs;
// tests that need another value set the client's own field.
var defaultRetryBaseDelay = 500 * time.Millisecond

// ErrEmptyResponse is returned when the model produces no usable text (e.g. a
// refusal rendered as empty content). Callers must never treat this as prose.
var ErrEmptyResponse = errors.New("model returned no text")

// ErrTruncated is returned when the model stopped because it hit its output
// limit, leaving a partial (often mid-sentence) completion.
var ErrTruncated = errors.New("model response was cut off at its output limit; try again with less text")

// ErrRefused is returned when the provider declined to answer — an explicit
// refusal (OpenAI `message.refusal`, Anthropic `stop_reason:"refusal"`) or a
// content-filter stop. Callers must never treat this as prose.
var ErrRefused = errors.New("model refused to respond")

// Client sends completion requests to the configured LLM provider.
type Client struct {
	mu       sync.RWMutex
	provider string
	// spec is the provider's table entry; zero when provider is unknown, in which
	// case configErr is set and no request is sent.
	spec     config.ProviderSpec
	apiKey   string
	model    string
	endpoint string
	timeout  time.Duration
	// retryBaseDelay, streamCap, and terminalGrace are fixed at NewClient. They
	// are per-client so tests can shorten them without touching shared state.
	retryBaseDelay time.Duration
	streamCap      time.Duration
	terminalGrace  time.Duration
	client         *http.Client
	credentials    credentialSource
	authStorePath  func() (string, error)
	chatGPTNow     func() time.Time
	configErr      error
	// idle is set only on the private snapshot inside one CompleteStream call; it
	// is nil for one-shot calls, which keep their single deadline.
	idle *idleWatchdog
}

type anthropicRequest struct {
	Model     string    `json:"model"`
	MaxTokens int       `json:"max_tokens"`
	System    string    `json:"system,omitempty"`
	Messages  []Message `json:"messages"`
	Stream    bool      `json:"stream,omitempty"`
}

// Message represents a conversation message. Refusal is response-only (OpenAI
// sets it when the model declines); omitempty keeps it out of outbound requests.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
	Refusal string `json:"refusal,omitempty"`
}

type anthropicResponse struct {
	ID         string         `json:"id"`
	Type       string         `json:"type"`
	Role       string         `json:"role"`
	Content    []ContentBlock `json:"content"`
	StopReason string         `json:"stop_reason"`
	Usage      Usage          `json:"usage"`
	Error      *APIError      `json:"error,omitempty"`
}

type openAIRequest struct {
	Model string `json:"model"`
	// Exactly one of these carries the output cap, chosen by model via
	// setMaxTokens: legacy chat models take max_tokens; GPT-5+/o-series reject it
	// and require max_completion_tokens. omitempty keeps the unused one off the wire.
	MaxTokens           int       `json:"max_tokens,omitempty"`
	MaxCompletionTokens int       `json:"max_completion_tokens,omitempty"`
	Messages            []Message `json:"messages"`
	Stream              bool      `json:"stream,omitempty"`
	// StreamOptions asks OpenAI-compatible providers to include a usage block in
	// the final chunk when streaming (they omit it otherwise).
	StreamOptions *streamOptions `json:"stream_options,omitempty"`
}

// setMaxTokens writes the output cap into the field the model accepts. The Chat
// Completions endpoint returns 400 "Unsupported parameter: 'max_tokens'" for
// GPT-5+/o-series models, which require max_completion_tokens instead, while
// gpt-4o/4.1/3.5-era models still take the legacy max_tokens.
func (r *openAIRequest) setMaxTokens(model string, n int) {
	if modelRequiresMaxCompletionTokens(model) {
		r.MaxCompletionTokens = n
	} else {
		r.MaxTokens = n
	}
}

// modelRequiresMaxCompletionTokens reports whether an OpenAI-compatible model id
// needs max_completion_tokens rather than the legacy max_tokens. It recognizes
// the o-series reasoning models and the gpt-N families with major version >= 5
// (gpt-5*, gpt-6*, …), tolerating a Vercel "openai/" namespace prefix and alias
// suffixes like "-chat-latest" or "-sol". Unknown ids fall back to legacy
// max_tokens, matching older self-hosted/compatible endpoints.
func modelRequiresMaxCompletionTokens(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	if i := strings.LastIndex(m, "/"); i >= 0 {
		m = m[i+1:] // strip a provider namespace (e.g. Vercel's "openai/")
	}
	if strings.HasPrefix(m, "o1") || strings.HasPrefix(m, "o3") || strings.HasPrefix(m, "o4") {
		return true
	}
	rest, ok := strings.CutPrefix(m, "gpt-")
	if !ok {
		return false
	}
	major := 0
	for _, ch := range rest {
		if ch < '0' || ch > '9' {
			break
		}
		major = major*10 + int(ch-'0')
	}
	return major >= 5
}

type streamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

type openAIResponse struct {
	Choices []openAIChoice `json:"choices"`
	Usage   *openAIUsage   `json:"usage,omitempty"`
	Error   *APIError      `json:"error,omitempty"`
}

// openAIUsage is the OpenAI-compatible token accounting; normalized to Usage.
type openAIUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
}

type openAIChoice struct {
	Message      Message `json:"message"`
	FinishReason string  `json:"finish_reason"`
}

// ContentBlock represents a content block in the response
type ContentBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// Usage represents token usage
type Usage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
}

// APIError represents an API error
type APIError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

type apiStatusError struct {
	statusCode int
	body       string
}

func (e apiStatusError) Error() string {
	return fmt.Sprintf("API returned status %d: %s", e.statusCode, e.body)
}

// NewClient creates a new LLM client from config
func NewClient(cfg config.LLMConfig) *Client {
	c := &Client{
		// No http.Client.Timeout: the per-call context deadline (applied in
		// Complete) is authoritative and, unlike the client timeout, is also
		// user-cancellable via the caller's context.
		client:         &http.Client{CheckRedirect: auth.RefuseCrossOriginRedirect},
		retryBaseDelay: defaultRetryBaseDelay,
		streamCap:      defaultStreamDurationCap,
		terminalGrace:  defaultTerminalGrace,
	}
	c.configure(cfg)
	return c
}

// configure (re)derives the client's provider/model/endpoint/timeout from cfg,
// substituting provider defaults for anything unset.
func (c *Client) configure(cfg config.LLMConfig) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.configureLocked(cfg)
}

func (c *Client) configureLocked(cfg config.LLMConfig) {
	if c.authStorePath == nil {
		c.authStorePath = auth.AuthStorePath
	}
	if c.chatGPTNow == nil {
		c.chatGPTNow = time.Now
	}
	provider := strings.ToLower(strings.TrimSpace(cfg.Provider))
	if provider == "" {
		provider = config.DefaultProvider
	}
	// An unknown provider has no defaults: it never falls back to another
	// provider's endpoint, which would send its key to the wrong host.
	spec, known := config.LookupProvider(provider)

	model := cfg.Model
	if model == "" {
		model = spec.DefaultModel
	}

	endpoint := cfg.Endpoint
	if endpoint == "" {
		endpoint = spec.DefaultEndpoint
	}

	timeout := time.Duration(cfg.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = defaultTimeout
	}

	c.provider = provider
	c.spec = spec
	c.apiKey = cfg.APIKey
	c.model = model
	c.endpoint = endpoint
	if known {
		c.configErr = validateEndpoint(endpoint)
	} else {
		c.configErr = config.UnknownProviderError(provider)
	}
	if c.configErr == nil && c.signIn() {
		c.configErr = CheckChatGPTEndpoint(cfg.Endpoint, cfg.EndpointSource)
	}
	c.timeout = timeout
	c.credentials = newCredentialSource(spec.Credential, cfg.APIKey, func() (string, error) {
		return c.authStorePath()
	}, func() time.Time {
		return c.chatGPTNow()
	}, c.newOAuthRefreshClient)
}

// Reconfigure re-points the client at a (possibly different) provider and key.
// The app keeps one *Client for the whole session, so the in-app setup and
// connect flows mutate it in place under the client's lock rather than swapping
// it out. A request already in flight holds a snapshot and finishes with the
// configuration it started with; requests started afterward use the new one.
func (c *Client) Reconfigure(cfg config.LLMConfig) {
	c.configure(cfg)
}

// IsConfigured returns whether the client has an API key
func (c *Client) IsConfigured() bool {
	return c.IsConfiguredContext(context.Background())
}

func (c *Client) IsConfiguredContext(ctx context.Context) bool {
	return c.configurationError(ctx) == nil
}

func (c *Client) configurationError(ctx context.Context) error {
	s := c.snapshot()
	if s.configErr != nil {
		return s.configErr
	}
	_, err := s.requestCredentials(ctx)
	return err
}

// UnconfiguredMessage returns a user-facing explanation when the client is not
// usable, or the empty string when it is configured. Exported for llmcmd.
func (c *Client) UnconfiguredMessage(ctx context.Context) string {
	if err := c.configurationError(ctx); err != nil {
		return err.Error()
	}
	return ""
}

func (c *Client) requestCredentials(ctx context.Context) (requestCredentials, error) {
	source := c.credentials
	if source == nil {
		return requestCredentials{}, errAPIKeyNotConfigured
	}
	return source.Credentials(ctx)
}

// refreshCredentials returns credentials to retry with after the provider
// rejected rejected.
func (c *Client) refreshCredentials(ctx context.Context, rejected requestCredentials) (requestCredentials, error) {
	if !c.signIn() {
		return c.requestCredentials(ctx)
	}
	if c.credentials == nil {
		return requestCredentials{}, errAPIKeyNotConfigured
	}
	return c.credentials.Refresh(ctx, rejected)
}

func (c *Client) newOAuthRefreshClient(config auth.OAuthConfig) (oauthRefresher, error) {
	client, err := auth.NewOAuthClient(config)
	if err != nil {
		return nil, err
	}
	return client, nil
}

// Model returns the model ID the client sends requests with.
func (c *Client) Model() string {
	return c.snapshot().model
}

// SetModel changes the model ID for subsequent requests (the in-app model
// picker). Blank input is ignored.
func (c *Client) SetModel(model string) {
	if m := strings.TrimSpace(model); m != "" {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.model = m
	}
}

// Provider returns the client's provider ID (see config.Providers).
func (c *Client) Provider() string {
	return c.snapshot().provider
}

// signIn reports whether the provider authenticates with the ChatGPT sign-in
// rather than an API key. Such requests pass CheckChatGPTEndpoint before every
// send and retry once with refreshed credentials after a 401.
func (c *Client) signIn() bool {
	return c.spec.Credential == config.CredentialOAuth
}

func (c *Client) snapshot() *Client {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return &Client{provider: c.provider, spec: c.spec, apiKey: c.apiKey, model: c.model, endpoint: c.endpoint,
		timeout: c.timeout, retryBaseDelay: c.retryBaseDelay, streamCap: c.streamCap, terminalGrace: c.terminalGrace,
		client: c.client, credentials: c.credentials, authStorePath: c.authStorePath,
		chatGPTNow: c.chatGPTNow, configErr: c.configErr}
}

// Complete sends a completion request to the API and returns the text plus token
// usage. It applies the client's configured timeout as a deadline on top of ctx,
// so an unresponsive provider fails fast; ctx itself may also be cancelled by the
// caller to abort early. The ChatGPT backend only streams, so its one-shot call
// reads a stream under the same idle timeout and duration cap as CompleteStream.
func (c *Client) Complete(ctx context.Context, systemPrompt, userPrompt string) (string, Usage, error) {
	c = c.snapshot()
	if c.configErr != nil {
		return "", Usage{}, c.configErr
	}
	switch c.spec.Wire {
	case config.WireResponses:
		return c.completeChatGPT(ctx, systemPrompt, userPrompt)
	case config.WireAnthropicMessages, config.WireChatCompletions:
	default:
		return "", Usage{}, config.UnknownProviderError(c.provider)
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	respBody, err := sendRequest(ctx, c, systemPrompt, userPrompt, false, func(body []byte, headers map[string]string) ([]byte, error) {
		return c.send(ctx, body, headers)
	})
	if err != nil {
		return "", Usage{}, err
	}
	if c.spec.Wire == config.WireAnthropicMessages {
		return parseAnthropicResponse(respBody)
	}
	return parseChatCompletionsResponse(respBody)
}

// requestBody builds the request body for the client's wire family; this is the
// only place each family's request is built. stream selects the streaming form.
// The ChatGPT Responses backend accepts only streaming requests and ignores it.
func (c *Client) requestBody(systemPrompt, userPrompt string, stream bool) ([]byte, error) {
	var req any
	switch c.spec.Wire {
	case config.WireAnthropicMessages:
		req = anthropicRequest{
			Model:     c.model,
			MaxTokens: maxResponseTokens,
			System:    systemPrompt,
			Messages:  []Message{{Role: "user", Content: userPrompt}},
			Stream:    stream,
		}
	case config.WireChatCompletions:
		r := openAIRequest{
			Model:    c.model,
			Messages: []Message{{Role: "system", Content: systemPrompt}, {Role: "user", Content: userPrompt}},
			Stream:   stream,
		}
		if stream {
			// Ask for a usage block in the final chunk (omitted by default when streaming).
			r.StreamOptions = &streamOptions{IncludeUsage: true}
		}
		r.setMaxTokens(c.model, maxResponseTokens)
		req = r
	case config.WireResponses:
		req = c.newResponsesRequest(systemPrompt, userPrompt)
	default:
		return nil, config.UnknownProviderError(c.provider)
	}
	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}
	return body, nil
}

// requestHeaders returns the headers for the client's wire family.
func (c *Client) requestHeaders(creds requestCredentials) map[string]string {
	if c.spec.Wire == config.WireAnthropicMessages {
		return map[string]string{
			"Content-Type":      "application/json",
			"x-api-key":         creds.APIKey,
			"anthropic-version": apiVersion,
		}
	}
	headers := map[string]string{
		"Content-Type":  "application/json",
		"Authorization": "Bearer " + creds.BearerToken,
	}
	if c.signIn() && strings.TrimSpace(creds.AccountID) != "" {
		headers["ChatGPT-Account-Id"] = strings.TrimSpace(creds.AccountID)
	}
	return headers
}

// sendRequest builds the request and hands it to transmit with the provider's
// credentials, under withChatGPTRefresh's endpoint check and 401 retry.
func sendRequest[T any](ctx context.Context, c *Client, systemPrompt, userPrompt string, stream bool,
	transmit func(body []byte, headers map[string]string) (T, error)) (T, error) {
	var zero T
	creds, err := c.requestCredentials(ctx)
	if err != nil {
		return zero, err
	}
	body, err := c.requestBody(systemPrompt, userPrompt, stream)
	if err != nil {
		return zero, err
	}
	return withChatGPTRefresh(ctx, c, creds, func(creds requestCredentials) (T, error) {
		return transmit(body, c.requestHeaders(creds))
	})
}

func parseAnthropicResponse(respBody []byte) (string, Usage, error) {
	var apiResp anthropicResponse
	if err := json.Unmarshal(respBody, &apiResp); err != nil {
		return "", Usage{}, fmt.Errorf("failed to parse response: %w", err)
	}

	if apiResp.Error != nil {
		return "", Usage{}, fmt.Errorf("API error: %s", sanitizeErrorText(apiResp.Error.Message))
	}

	var result string
	for _, block := range apiResp.Content {
		if block.Type == "text" {
			result += block.Text
		}
	}

	// A refusal, a cut-off, or any other abnormal stop_reason fails here, ahead of
	// the emptiness check, whatever partial text came with it.
	if err := finishCompletion(result, false, stopError(anthropicStops, apiResp.StopReason)); err != nil {
		return "", Usage{}, err
	}

	return result, apiResp.Usage, nil
}

func parseChatCompletionsResponse(respBody []byte) (string, Usage, error) {
	var apiResp openAIResponse
	if err := json.Unmarshal(respBody, &apiResp); err != nil {
		return "", Usage{}, fmt.Errorf("failed to parse response: %w", err)
	}

	if apiResp.Error != nil {
		return "", Usage{}, fmt.Errorf("API error: %s", sanitizeErrorText(apiResp.Error.Message))
	}
	if len(apiResp.Choices) == 0 {
		return "", Usage{}, errors.New("API returned no choices")
	}

	choice := apiResp.Choices[0]
	// A refusal or content filter carries empty or partial content but means
	// "declined", not "here is prose"; a cut-off or unknown finish_reason fails
	// before the emptiness check.
	refused := strings.TrimSpace(choice.Message.Refusal) != ""
	if err := finishCompletion(choice.Message.Content, refused, stopError(chatCompletionsStops, choice.FinishReason)); err != nil {
		return "", Usage{}, err
	}

	var usage Usage
	if apiResp.Usage != nil {
		usage = Usage{InputTokens: apiResp.Usage.PromptTokens, OutputTokens: apiResp.Usage.CompletionTokens}
	}
	return choice.Message.Content, usage, nil
}

// withChatGPTRefresh runs attempt with creds. For the chatgpt provider it first
// enforces CheckChatGPTEndpoint, so no attempt (and no refresh retry, which reuses
// the endpoint) can send the sign-in to a foreign host, and after a 401 it
// refreshes the credentials once and runs attempt again. Every other provider gets
// exactly one attempt: an API key rejected with 401 is not retried.
func withChatGPTRefresh[T any](ctx context.Context, c *Client, creds requestCredentials, attempt func(requestCredentials) (T, error)) (T, error) {
	var zero T
	if !c.signIn() {
		return attempt(creds)
	}
	if err := CheckChatGPTEndpoint(c.endpoint, ""); err != nil {
		return zero, err
	}
	result, err := attempt(creds)
	if err == nil {
		return result, nil
	}
	var statusErr apiStatusError
	if !errors.As(err, &statusErr) || statusErr.statusCode != http.StatusUnauthorized {
		return zero, err
	}
	refreshed, refreshErr := c.refreshCredentials(ctx, creds)
	if refreshErr != nil {
		return zero, refreshErr
	}
	return attempt(refreshed)
}

// send POSTs body to the client's endpoint with the given headers and returns
// the 200 response body. Transient failures (429/500/502/503/529 or a
// connection error) are retried up to maxRetries with exponential backoff,
// honoring a server-sent Retry-After. Context cancellation and timeout are never
// retried: a cancel is returned as context.Canceled and a timeout as an error
// that matches context.DeadlineExceeded, so ClassifyStreamError tells them apart.
func (c *Client) send(ctx context.Context, body []byte, headers map[string]string) ([]byte, error) {
	var lastErr error
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, "POST", c.endpoint, bytes.NewReader(body))
		if err != nil {
			return nil, fmt.Errorf("failed to create request: %w", err)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}

		resp, err := c.client.Do(req)
		if err != nil {
			switch {
			case errors.Is(err, context.Canceled):
				return nil, context.Canceled
			case errors.Is(err, context.DeadlineExceeded):
				return nil, requestTimeoutError(c.timeout)
			}
			// Connection-level failure: retryable.
			lastErr = fmt.Errorf("request failed: %w", err)
			if attempt < maxRetries {
				if c.backoff(ctx, attempt, 0) {
					continue
				}
				// Backoff aborted because ctx ended: report the cancel/timeout, not
				// the connection error that triggered the (now-abandoned) retry.
				return nil, ctxError(ctx, c.timeout)
			}
			return nil, lastErr
		}

		limit := int64(maxErrorBodyBytes)
		if resp.StatusCode == http.StatusOK {
			limit = maxSuccessBodyBytes
		}
		respBody, readErr := readLimited(resp.Body, limit)
		_ = resp.Body.Close()
		if readErr != nil {
			return nil, fmt.Errorf("failed to read response: %w", readErr)
		}

		if resp.StatusCode == http.StatusOK {
			return respBody, nil
		}

		lastErr = apiStatusError{statusCode: resp.StatusCode, body: scrubErrorBody(respBody)}
		if isRetryableStatus(resp.StatusCode) && attempt < maxRetries {
			if c.backoff(ctx, attempt, retryAfter(resp.Header)) {
				continue
			}
			// Backoff aborted because ctx ended (cancel, or a Retry-After longer
			// than the remaining deadline): report that, not the last HTTP status.
			return nil, ctxError(ctx, c.timeout)
		}
		return nil, lastErr
	}
}

// ctxError maps a finished request context to context.Canceled or a timeout
// error (requestTimeoutError), so a cancel/timeout that ends a retry backoff is
// reported as such rather than as the last provider status (e.g. a stale 429).
func ctxError(ctx context.Context, timeout time.Duration) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return requestTimeoutError(timeout)
	}
	return context.Canceled
}

// requestTimeoutError reports a request that ran out of its timeout. It wraps
// context.DeadlineExceeded so every path classifies it as a timeout.
func requestTimeoutError(timeout time.Duration) error {
	return fmt.Errorf("LLM request timed out after %s: %w", timeout, context.DeadlineExceeded)
}

func readLimited(r io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("provider response exceeds %d byte limit", limit)
	}
	return b, nil
}

func validateEndpoint(endpoint string) error {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		return fmt.Errorf("invalid LLM endpoint")
	}
	if u.Scheme == "https" {
		return nil
	}
	if u.Scheme == "http" && auth.IsLoopbackHost(u.Hostname()) {
		return nil
	}
	return fmt.Errorf("LLM endpoint must use HTTPS (HTTP is allowed only for loopback development endpoints)")
}

// backoff waits before the next retry, preferring a server-supplied Retry-After
// over the exponential default. It returns false if ctx is cancelled/expires
// while waiting, so the caller stops retrying and surfaces the last error.
func (c *Client) backoff(ctx context.Context, attempt int, retryAfter time.Duration) bool {
	delay := retryAfter
	if delay <= 0 {
		delay = c.retryBaseDelay << attempt // base, 2×base, 4×base, …
	}
	if delay <= 0 {
		return true
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// isRetryableStatus reports whether an HTTP status is a transient provider
// condition worth retrying: rate limits (429), overload (529, Anthropic), and
// the retryable 5xx family.
func isRetryableStatus(code int) bool {
	switch code {
	case http.StatusTooManyRequests, // 429
		http.StatusInternalServerError, // 500
		http.StatusBadGateway,          // 502
		http.StatusServiceUnavailable,  // 503
		529:                            // overloaded (Anthropic)
		return true
	}
	return false
}

// retryAfter parses a Retry-After header expressed as a non-negative number of
// seconds (the form both providers use) or an HTTP-date; malformed values return
// 0 so the caller falls back to exponential backoff.
func retryAfter(h http.Header) time.Duration {
	v := strings.TrimSpace(h.Get("Retry-After"))
	if v == "" {
		return 0
	}
	if secs, err := strconv.Atoi(v); err == nil {
		if secs < 0 {
			return 0
		}
		return time.Duration(secs) * time.Second
	}
	// HTTP-date form. A past date yields 0; backoff bounds the wait by ctx, so
	// an oversized value cannot outlive the per-call timeout.
	if t, err := http.ParseTime(v); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}
