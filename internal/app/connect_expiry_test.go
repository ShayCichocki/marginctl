package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ShayCichocki/marginctl/internal/auth"
)

// newNoExpiryDeviceOAuthIssuer is a device-flow issuer whose token response omits
// expires_in.
func newNoExpiryDeviceOAuthIssuer(t *testing.T) fakeOAuthIssuer {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/accounts/deviceauth/usercode":
			_ = json.NewEncoder(w).Encode(map[string]string{"device_auth_id": "device-1", "user_code": "USER-CODE"})
		case "/api/accounts/deviceauth/token":
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "authorized", "authorization_code": "device-code", "code_verifier": "device-verifier"})
		case "/oauth/token":
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "fake-access-token-device", "refresh_token": "fake-refresh-token-device", "id_token": "fake-id-token"})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return fakeOAuthIssuer{server: server}
}

func TestConnectStoresNoExpiry_whenTokenResponseOmitsExpiresIn(t *testing.T) {
	m, authPath, _ := newConnectTestModel(t, newNoExpiryDeviceOAuthIssuer(t))
	m.connectDeps.devicePollOptions = auth.DevicePollOptions{
		InitialInterval: time.Second,
		Wait:            func(context.Context, time.Duration) error { return nil },
	}

	m, cmd := enterConnectCommand(m, "connect openai --device")
	ready := runCmd[connectDeviceReadyMsg](t, cmd)
	m, waitCmd := updateCmd(m, ready)
	result := runCmd[connectResultMsg](t, waitCmd)
	_ = update(m, result)

	if result.err != nil {
		t.Fatal(result.err)
	}
	store := readTokenStore(t, authPath)
	if !store.ExpiresAt.IsZero() {
		t.Fatalf("ExpiresAt = %s, want zero when the response gave no expires_in", store.ExpiresAt)
	}
}
