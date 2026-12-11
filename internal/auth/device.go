package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	defaultDevicePollInterval          = 5 * time.Second
	defaultDevicePollSlowDownIncrement = 5 * time.Second
	defaultDevicePollTimeout           = 15 * time.Minute

	devicePollStatusAuthorized = "authorized"
	devicePollStatusPending    = "pending"
	devicePollStatusSlowDown   = "slow_down"
)

type DeviceStart struct {
	DeviceAuthID    string
	UserCode        string
	VerificationURI string
	// Interval is the polling interval the server asked for, or zero when it
	// named none. Polling never goes faster than this.
	Interval time.Duration
}

// deviceInterval decodes the server's polling interval: a JSON number or a
// numeric string of seconds. It never fails the decode; anything absent,
// non-numeric, or not positive means zero (use the client default). Values above
// defaultDevicePollTimeout are clamped to it so the conversion cannot overflow.
type deviceInterval time.Duration

func (d *deviceInterval) UnmarshalJSON(data []byte) error {
	*d = 0
	text := strings.TrimSpace(string(data))
	if unquoted, err := strconv.Unquote(text); err == nil {
		text = strings.TrimSpace(unquoted)
	}
	seconds, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsNaN(seconds) || seconds <= 0 {
		return nil
	}
	limit := defaultDevicePollTimeout.Seconds()
	if seconds > limit {
		seconds = limit
	}
	*d = deviceInterval(time.Duration(seconds * float64(time.Second)))
	return nil
}

// deviceStatusError is a non-2xx answer from a device endpoint. Error keeps the
// redacted text a fatal failure shows the user.
type deviceStatusError struct {
	action string
	status int
	body   []byte
	// sent holds the secrets the request carried (device_auth_id), removed from
	// the error text in any encoding.
	sent []string
}

func (e *deviceStatusError) Error() string {
	return fmt.Sprintf("%s failed: HTTP %d: %s", e.action, e.status, sanitizeOAuthErrorText(removeSecrets(string(e.body), e.sent)))
}

// deviceBodyCode extracts the status or error code a device endpoint put in a
// JSON body: "status", a string "error", or "error": {"code": ...}. It returns
// the empty string for anything else, including non-JSON bodies.
func deviceBodyCode(body []byte) string {
	var parsed struct {
		Status string          `json:"status"`
		Error  json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return ""
	}
	if len(parsed.Error) > 0 {
		var text string
		if json.Unmarshal(parsed.Error, &text) == nil && text != "" {
			return text
		}
		var detail struct {
			Code string `json:"code"`
		}
		if json.Unmarshal(parsed.Error, &detail) == nil && detail.Code != "" {
			return detail.Code
		}
	}
	return parsed.Status
}

type DeviceAuthorization struct {
	AuthorizationCode string
	CodeVerifier      string
	CodeChallenge     string
}

type DevicePollOptions struct {
	InitialInterval   time.Duration
	SlowDownIncrement time.Duration
	Timeout           time.Duration
	Wait              func(context.Context, time.Duration) error
}

type deviceJSONRequest struct {
	Path    string
	Action  string
	Payload map[string]string
}

func (c *OAuthClient) StartDevice(ctx context.Context) (DeviceStart, error) {
	var response struct {
		DeviceAuthID string         `json:"device_auth_id"`
		UserCode     string         `json:"user_code"`
		Interval     deviceInterval `json:"interval"`
	}
	responseBody, err := c.postDeviceJSON(ctx, deviceJSONRequest{
		Path:    deviceUserCodePath,
		Action:  "device user code",
		Payload: map[string]string{"client_id": c.clientID},
	})
	if err != nil {
		return DeviceStart{}, err
	}
	if err := json.Unmarshal(responseBody, &response); err != nil {
		return DeviceStart{}, fmt.Errorf("decode device user code response: %w", err)
	}
	if strings.TrimSpace(response.DeviceAuthID) == "" || strings.TrimSpace(response.UserCode) == "" {
		return DeviceStart{}, errors.New("device user code response missing device_auth_id or user_code; restart :connect openai")
	}
	return DeviceStart{
		DeviceAuthID:    response.DeviceAuthID,
		UserCode:        response.UserCode,
		VerificationURI: c.endpointString("/codex/device"),
		Interval:        time.Duration(response.Interval),
	}, nil
}

func (c *OAuthClient) PollDevice(ctx context.Context, start DeviceStart) (DeviceAuthorization, error) {
	return c.PollDeviceWithOptions(ctx, start, DevicePollOptions{})
}

func (c *OAuthClient) PollDeviceWithOptions(ctx context.Context, start DeviceStart, options DevicePollOptions) (DeviceAuthorization, error) {
	options = options.withDefaults()
	pollCtx, cancel := context.WithTimeout(ctx, options.Timeout)
	defer cancel()
	interval := options.InitialInterval
	if start.Interval > interval {
		interval = start.Interval // never poll faster than the server asked
	}
	for {
		if err := pollCtx.Err(); err != nil {
			return DeviceAuthorization{}, fmt.Errorf("device authorization polling stopped: %w", err)
		}
		authorization, status, err := c.pollDeviceOnce(pollCtx, start)
		if err != nil {
			return DeviceAuthorization{}, err
		}
		switch status {
		case devicePollStatusAuthorized:
			return authorization, nil
		case devicePollStatusSlowDown:
			interval += options.SlowDownIncrement
			if err := options.Wait(pollCtx, interval); err != nil {
				return DeviceAuthorization{}, fmt.Errorf("device authorization polling stopped: %w", err)
			}
		case devicePollStatusPending:
			if err := options.Wait(pollCtx, interval); err != nil {
				return DeviceAuthorization{}, fmt.Errorf("device authorization polling stopped: %w", err)
			}
		default:
			return DeviceAuthorization{}, fmt.Errorf("device authorization returned status %q; restart :connect openai", sanitizeOAuthErrorText(status))
		}
	}
}

func (options DevicePollOptions) withDefaults() DevicePollOptions {
	if options.InitialInterval <= 0 {
		options.InitialInterval = defaultDevicePollInterval
	}
	if options.SlowDownIncrement <= 0 {
		options.SlowDownIncrement = defaultDevicePollSlowDownIncrement
	}
	if options.Timeout <= 0 {
		options.Timeout = defaultDevicePollTimeout
	}
	if options.Wait == nil {
		options.Wait = waitDevicePollInterval
	}
	return options
}

func waitDevicePollInterval(ctx context.Context, interval time.Duration) error {
	timer := time.NewTimer(interval)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *OAuthClient) pollDeviceOnce(ctx context.Context, start DeviceStart) (DeviceAuthorization, string, error) {
	var response struct {
		Status            string `json:"status"`
		AuthorizationCode string `json:"authorization_code"`
		CodeVerifier      string `json:"code_verifier"`
		CodeChallenge     string `json:"code_challenge"`
	}
	responseBody, err := c.postDeviceJSON(ctx, deviceJSONRequest{
		Path:    deviceTokenPath,
		Action:  "device token poll",
		Payload: map[string]string{"device_auth_id": start.DeviceAuthID, "user_code": start.UserCode},
	})
	if err != nil {
		var statusErr *deviceStatusError
		if errors.As(err, &statusErr) {
			if status, pending := devicePollPendingStatus(statusErr); pending {
				return DeviceAuthorization{}, status, nil
			}
		}
		return DeviceAuthorization{}, "", err
	}
	if err := json.Unmarshal(responseBody, &response); err != nil {
		return DeviceAuthorization{}, "", fmt.Errorf("decode device token poll response: %w", err)
	}
	switch response.Status {
	case "authorized", "success", "complete", "":
		if response.AuthorizationCode == "" {
			return DeviceAuthorization{}, "", fmt.Errorf("device token poll missing authorization_code; restart :connect openai")
		}
		if response.CodeVerifier == "" {
			return DeviceAuthorization{}, "", fmt.Errorf("device token poll missing code_verifier; restart :connect openai")
		}
		return DeviceAuthorization{
			AuthorizationCode: response.AuthorizationCode,
			CodeVerifier:      response.CodeVerifier,
			CodeChallenge:     response.CodeChallenge,
		}, devicePollStatusAuthorized, nil
	case "pending", "authorization_pending":
		return DeviceAuthorization{}, devicePollStatusPending, nil
	case "slow_down":
		return DeviceAuthorization{}, devicePollStatusSlowDown, nil
	case "denied", "declined", "expired", "access_denied":
		return DeviceAuthorization{}, "", fmt.Errorf("device authorization denied or expired; restart :connect openai")
	default:
		return DeviceAuthorization{}, "", fmt.Errorf("device authorization returned status %q; restart :connect openai", sanitizeOAuthErrorText(removeSecrets(response.Status, []string{start.DeviceAuthID})))
	}
}

// devicePollPendingStatus reports whether a non-2xx poll answer means "the user
// has not authorized yet", and whether the server also asked to slow down.
//
// The Codex CLI device flow treats HTTP 403 and 404 from the token poll as "the
// user has not authorized yet" and keeps polling. marginctl mirrors that
// behavior; it has not been verified against the production service. An RFC 8628
// style answer (HTTP 400 with error authorization_pending or slow_down) is
// accepted too because the production contract is unverified. Every other
// status stays fatal.
func devicePollPendingStatus(err *deviceStatusError) (string, bool) {
	code := deviceBodyCode(err.body)
	switch err.status {
	case http.StatusForbidden, http.StatusNotFound:
		if code == devicePollStatusSlowDown {
			return devicePollStatusSlowDown, true
		}
		return devicePollStatusPending, true
	case http.StatusBadRequest:
		switch code {
		case devicePollStatusSlowDown:
			return devicePollStatusSlowDown, true
		case "authorization_pending":
			return devicePollStatusPending, true
		}
	}
	return "", false
}

func (c *OAuthClient) CompleteDevice(ctx context.Context, authorization DeviceAuthorization) (TokenSet, error) {
	form := c.codeExchangeForm(CodeExchange{
		Code:        authorization.AuthorizationCode,
		RedirectURI: c.endpointString("/deviceauth/callback"),
		Verifier:    authorization.CodeVerifier,
	})
	return c.postTokenForm(ctx, form, "device token exchange")
}

func (c *OAuthClient) postDeviceJSON(ctx context.Context, request deviceJSONRequest) ([]byte, error) {
	body, err := json.Marshal(request.Payload)
	if err != nil {
		return nil, fmt.Errorf("encode %s request: %w", request.Action, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpointString(request.Path), bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("build %s request: %w", request.Action, err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s request: %w", request.Action, err)
	}
	defer func() { _ = resp.Body.Close() }()
	responseBody, err := readOAuthBody(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read %s response: %w", request.Action, err)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, &deviceStatusError{action: request.Action, status: resp.StatusCode, body: responseBody,
			sent: []string{request.Payload["device_auth_id"]}}
	}
	return responseBody, nil
}
