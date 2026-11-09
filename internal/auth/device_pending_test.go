package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const devicePendingBody = `{"error":{"message":"Device authorization is pending","code":"deviceauth_pending"}}`

const deviceAuthorizedBody = `{"status":"authorized","authorization_code":"device-code","code_verifier":"device-verifier"}`

func deviceStartForTest() DeviceStart {
	return DeviceStart{DeviceAuthID: "device-1", UserCode: "USER-CODE"}
}

// pollIssuer answers each token poll with the next scripted (status, body)
// pair, repeating the last pair once the script runs out, and counts polls.
func pollIssuer(t *testing.T, polls *int32, script ...[2]string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := int(atomic.AddInt32(polls, 1))
		if n > len(script) {
			n = len(script)
		}
		step := script[n-1]
		var status int
		_, _ = fmt.Sscanf(step[0], "%d", &status)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(step[1]))
	}))
	t.Cleanup(server.Close)
	return server
}

func TestDevicePollKeepsPolling_when403Or404Pending(t *testing.T) {
	for _, status := range []string{"403", "404"} {
		t.Run(status, func(t *testing.T) {
			var polls int32
			issuer := pollIssuer(t, &polls,
				[2]string{status, devicePendingBody},
				[2]string{status, devicePendingBody},
				[2]string{"200", deviceAuthorizedBody},
			)
			client := mustOAuthClient(t, issuer.URL)
			waits := 0
			options := DevicePollOptions{InitialInterval: time.Second, Wait: func(context.Context, time.Duration) error {
				waits++
				return nil
			}}

			authorization, err := client.PollDeviceWithOptions(context.Background(), deviceStartForTest(), options)

			if err != nil {
				t.Fatal(err)
			}
			if authorization.AuthorizationCode != "device-code" {
				t.Fatalf("authorization = %+v", authorization)
			}
			if polls != 3 || waits != 2 {
				t.Fatalf("polls=%d waits=%d, want 3 polls and 2 waits", polls, waits)
			}
		})
	}
}

func TestDevicePollKeepsPolling_whenRFC8628PendingOnBadRequest(t *testing.T) {
	for _, body := range []string{
		`{"error":"authorization_pending"}`,
		`{"error":{"code":"authorization_pending"}}`,
		`{"error":"slow_down"}`,
	} {
		t.Run(body, func(t *testing.T) {
			var polls int32
			issuer := pollIssuer(t, &polls, [2]string{"400", body}, [2]string{"200", deviceAuthorizedBody})
			client := mustOAuthClient(t, issuer.URL)

			_, err := client.PollDeviceWithOptions(context.Background(), deviceStartForTest(),
				DevicePollOptions{InitialInterval: time.Second, Wait: instantDevicePollWait})

			if err != nil || polls != 2 {
				t.Fatalf("err=%v polls=%d, want success after one pending answer", err, polls)
			}
		})
	}
}

func TestDevicePollStopsOnOtherErrorStatuses(t *testing.T) {
	leaky := `{"error":"access_denied","detail":"token fake-access-token-abcdef123456 rejected"}`
	cases := []struct {
		status string
		body   string
	}{
		{"400", leaky},
		{"400", `{"error":"invalid_request"}`},
		{"401", leaky},
		{"410", leaky},
		{"500", leaky},
	}
	for _, tc := range cases {
		t.Run(tc.status+tc.body, func(t *testing.T) {
			var polls int32
			issuer := pollIssuer(t, &polls, [2]string{tc.status, tc.body})
			client := mustOAuthClient(t, issuer.URL)

			_, err := client.PollDeviceWithOptions(context.Background(), deviceStartForTest(),
				DevicePollOptions{InitialInterval: time.Second, Wait: instantDevicePollWait})

			if err == nil || !strings.Contains(err.Error(), "HTTP "+tc.status) {
				t.Fatalf("err = %v, want HTTP %s", err, tc.status)
			}
			if strings.Contains(err.Error(), "fake-access-token-abcdef123456") {
				t.Fatalf("error leaks the token: %v", err)
			}
			if strings.Contains(tc.body, "fake-access-token") && !strings.Contains(err.Error(), "[redacted]") {
				t.Fatalf("error %q should show the redaction marker", err)
			}
			if polls != 1 {
				t.Fatalf("polls = %d, want exactly 1", polls)
			}
		})
	}
}

func TestDevicePollPendingEndsOnTimeoutOrCancel(t *testing.T) {
	var polls int32
	issuer := pollIssuer(t, &polls, [2]string{"403", devicePendingBody})
	client := mustOAuthClient(t, issuer.URL)

	t.Run("timeout", func(t *testing.T) {
		_, err := client.PollDeviceWithOptions(context.Background(), deviceStartForTest(), DevicePollOptions{
			Timeout:         time.Nanosecond,
			InitialInterval: time.Second,
			Wait: func(ctx context.Context, _ time.Duration) error {
				<-ctx.Done()
				return ctx.Err()
			},
		})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want deadline exceeded", err)
		}
	})
	t.Run("cancel", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		_, err := client.PollDeviceWithOptions(ctx, deviceStartForTest(), DevicePollOptions{
			InitialInterval: time.Second,
			Wait: func(ctx context.Context, _ time.Duration) error {
				cancel()
				<-ctx.Done()
				return ctx.Err()
			},
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want canceled", err)
		}
	})
}

func TestDeviceStartReadsServerInterval(t *testing.T) {
	cases := []struct {
		name string
		body string
		want time.Duration
	}{
		{"numeric string", `{"device_auth_id":"d","user_code":"U","interval":"7"}`, 7 * time.Second},
		{"number", `{"device_auth_id":"d","user_code":"U","interval":7}`, 7 * time.Second},
		{"absent", `{"device_auth_id":"d","user_code":"U"}`, 0},
		{"null", `{"device_auth_id":"d","user_code":"U","interval":null}`, 0},
		{"non-numeric", `{"device_auth_id":"d","user_code":"U","interval":"soon"}`, 0},
		{"negative", `{"device_auth_id":"d","user_code":"U","interval":-3}`, 0},
		{"zero", `{"device_auth_id":"d","user_code":"U","interval":0}`, 0},
		{"huge", `{"device_auth_id":"d","user_code":"U","interval":1e30}`, defaultDevicePollTimeout},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(tc.body))
			}))
			defer issuer.Close()

			start, err := mustOAuthClient(t, issuer.URL).StartDevice(context.Background())

			if err != nil {
				t.Fatal(err)
			}
			if start.Interval != tc.want {
				t.Fatalf("Interval = %v, want %v", start.Interval, tc.want)
			}
		})
	}
}

func TestDevicePollNeverFasterThanServerInterval(t *testing.T) {
	t.Run("server interval above client default", func(t *testing.T) {
		var polls int32
		issuer := pollIssuer(t, &polls, [2]string{"403", devicePendingBody}, [2]string{"200", deviceAuthorizedBody})
		var waits []time.Duration
		start := deviceStartForTest()
		start.Interval = 7 * time.Second

		_, err := mustOAuthClient(t, issuer.URL).PollDeviceWithOptions(context.Background(), start, DevicePollOptions{
			InitialInterval: time.Second,
			Wait: func(_ context.Context, d time.Duration) error {
				waits = append(waits, d)
				return nil
			},
		})

		if err != nil || len(waits) != 1 || waits[0] != 7*time.Second {
			t.Fatalf("err=%v waits=%v, want one 7s wait", err, waits)
		}
	})
	t.Run("slow_down on a 403 adds the increment", func(t *testing.T) {
		var polls int32
		issuer := pollIssuer(t, &polls, [2]string{"403", `{"error":{"code":"slow_down"}}`}, [2]string{"200", deviceAuthorizedBody})
		var waits []time.Duration

		_, err := mustOAuthClient(t, issuer.URL).PollDeviceWithOptions(context.Background(), deviceStartForTest(), DevicePollOptions{
			InitialInterval:   4 * time.Second,
			SlowDownIncrement: 3 * time.Second,
			Wait: func(_ context.Context, d time.Duration) error {
				waits = append(waits, d)
				return nil
			},
		})

		if err != nil || len(waits) != 1 || waits[0] != 7*time.Second {
			t.Fatalf("err=%v waits=%v, want one 7s wait", err, waits)
		}
	})
}

func TestDeviceStartRejectsMissingCodeOrID(t *testing.T) {
	for _, body := range []string{
		`{}`,
		`{"device_auth_id":"d"}`,
		`{"user_code":"U"}`,
		`{"device_auth_id":" ","user_code":"U"}`,
	} {
		t.Run(body, func(t *testing.T) {
			issuer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(body))
			}))
			defer issuer.Close()

			start, err := mustOAuthClient(t, issuer.URL).StartDevice(context.Background())

			if err == nil || !strings.Contains(err.Error(), "restart :connect openai") {
				t.Fatalf("start=%+v err=%v, want a restart error", start, err)
			}
		})
	}
}
