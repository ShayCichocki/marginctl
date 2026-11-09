package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ShayCichocki/marginctl/internal/auth"
)

// newForbiddenThenDeviceOAuthIssuer answers the first device token poll with
// HTTP 403, the way the Codex CLI flow reports "not authorized yet".
func newForbiddenThenDeviceOAuthIssuer(t *testing.T) fakeOAuthIssuer {
	t.Helper()
	var polls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/accounts/deviceauth/usercode":
			_ = json.NewEncoder(w).Encode(map[string]string{"device_auth_id": "device-1", "user_code": "USER-CODE"})
		case "/api/accounts/deviceauth/token":
			if atomic.AddInt32(&polls, 1) == 1 {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":{"message":"Device authorization is pending","code":"deviceauth_pending"}}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "authorized", "authorization_code": "device-code", "code_verifier": "device-verifier"})
		case "/oauth/token":
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "fake-access-token-device", "refresh_token": "fake-refresh-token-device", "id_token": "fake-id-token", "expires_in": 3600})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return fakeOAuthIssuer{server: server}
}

func TestConnectDeviceShowsCodeWhilePollReturns403(t *testing.T) {
	m, authPath, _ := newConnectTestModel(t, newForbiddenThenDeviceOAuthIssuer(t))
	m.width, m.height = 120, 30
	m.updateLayout()
	m.connectDeps.devicePollOptions = auth.DevicePollOptions{
		InitialInterval: time.Second,
		Wait:            func(context.Context, time.Duration) error { return nil },
	}

	m, cmd := enterConnectCommand(m, "connect openai --device")
	ready := runCmd[connectDeviceReadyMsg](t, cmd)
	m, waitCmd := updateCmd(m, ready)
	view := m.View()
	result := runCmd[connectResultMsg](t, waitCmd)
	m = update(m, result)

	if !strings.Contains(view, "USER-CODE") {
		t.Fatalf("view while waiting does not show the device code:\n%s", view)
	}
	if result.err != nil || m.noticeIsErr {
		t.Fatalf("connect failed: err=%v notice=%q", result.err, m.notice)
	}
	store := readTokenStore(t, authPath)
	if store.AccessToken != "fake-access-token-device" || store.RefreshToken != "fake-refresh-token-device" {
		t.Fatalf("store = %+v, want device tokens after the 403 poll", store)
	}
}
