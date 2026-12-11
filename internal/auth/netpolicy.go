package auth

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// Network rules for any request that carries credentials: the OAuth client here
// and the LLM client in internal/llm both use them.

// IsLoopbackHost reports whether host is "localhost" or a loopback IP literal.
func IsLoopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// EffectivePort returns the URL's explicit port or the scheme default.
func EffectivePort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return "443"
	case "http":
		return "80"
	}
	return ""
}

// RefuseCrossOriginRedirect is an http.Client CheckRedirect policy for
// credentialed requests: it follows a redirect only when scheme, host, and
// effective port are unchanged. The scheme must match too: an https -> http
// redirect on the same host has the same hostname and implicit port, yet would
// send credentials in clear.
func RefuseCrossOriginRedirect(req *http.Request, via []*http.Request) error {
	if len(via) == 0 {
		return nil
	}
	prev := via[len(via)-1].URL
	if !strings.EqualFold(req.URL.Scheme, prev.Scheme) ||
		!strings.EqualFold(req.URL.Hostname(), prev.Hostname()) ||
		EffectivePort(req.URL) != EffectivePort(prev) {
		return errors.New("credentialed redirect refused: scheme/host/port changed")
	}
	return nil
}
