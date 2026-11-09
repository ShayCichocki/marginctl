package auth

import (
	"testing"
	"time"
)

func TestTokenSetExpiresAt(t *testing.T) {
	now := time.Date(2026, 7, 9, 15, 0, 0, 0, time.UTC)
	if got := (TokenSet{ExpiresIn: 1800}).ExpiresAt(now); !got.Equal(now.Add(30 * time.Minute)) {
		t.Fatalf("ExpiresAt = %s, want now + 30m", got)
	}
	for _, expiresIn := range []int{0, -5} {
		if got := (TokenSet{ExpiresIn: expiresIn}).ExpiresAt(now); !got.IsZero() {
			t.Fatalf("expires_in %d: ExpiresAt = %s, want the zero time", expiresIn, got)
		}
	}
}
