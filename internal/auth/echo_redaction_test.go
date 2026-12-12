package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// echoedSecret has a slash and a plus, so its URL-encoded and JSON-escaped forms
// differ from the plain one, and it is opaque: no shape rule can recognize it.
const echoedSecret = "rt_abc/123+XYZ.def456UVW.ghi789"

// echoForms renders secret as a server might echo it: plain prose,
// URL-encoded, and JSON-escaped with "\/".
func echoForms(secret string) map[string]string {
	quoted, _ := json.Marshal(secret)
	escaped := strings.ReplaceAll(strings.Trim(string(quoted), `"`), "/", `\/`)
	return map[string]string{
		"plain":        secret,
		"url-encoded":  url.QueryEscape(secret),
		"json-escaped": escaped,
	}
}

func assertNoEcho(t *testing.T, err error, secret string) {
	t.Helper()
	if err == nil {
		t.Fatal("err = nil, want a failure")
	}
	for name, form := range echoForms(secret) {
		if strings.Contains(err.Error(), form) {
			t.Errorf("error leaked the %s echo %q: %v", name, form, err)
		}
	}
	if !strings.Contains(err.Error(), RedactionMarker) {
		t.Errorf("error %q should show the redaction marker", err)
	}
}

// An issuer that echoes the submitted opaque refresh token in prose, in every
// encoding, must not get it onto the screen.
func TestRefreshErrorNeverEchoesTheSubmittedRefreshToken(t *testing.T) {
	for name, form := range echoForms(echoedSecret) {
		t.Run(name, func(t *testing.T) {
			issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = r.ParseForm()
				if r.PostForm.Get("refresh_token") != echoedSecret {
					t.Errorf("refresh_token = %q", r.PostForm.Get("refresh_token"))
				}
				w.WriteHeader(http.StatusBadRequest)
				_, _ = fmt.Fprintf(w, `{"error":"invalid_grant","error_description":"refresh token %s was revoked"}`, form)
			}))
			defer issuer.Close()

			_, err := mustOAuthClient(t, issuer.URL).Refresh(context.Background(), echoedSecret)

			assertNoEcho(t, err, echoedSecret)
		})
	}
}

// The same holds for the device_auth_id a device token poll sends.
func TestDevicePollErrorNeverEchoesTheDeviceAuthID(t *testing.T) {
	for name, form := range echoForms(echoedSecret) {
		t.Run(name, func(t *testing.T) {
			issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = fmt.Fprintf(w, `{"error":"invalid_request","detail":"unknown device %s"}`, form)
			}))
			defer issuer.Close()
			start := DeviceStart{DeviceAuthID: echoedSecret, UserCode: "USER-CODE"}

			_, err := mustOAuthClient(t, issuer.URL).PollDeviceWithOptions(context.Background(), start,
				DevicePollOptions{InitialInterval: time.Second, Wait: instantDevicePollWait})

			assertNoEcho(t, err, echoedSecret)
		})
	}
}
