// Package auth implements ChatGPT sign-in for the chatgpt provider: the
// browser (PKCE, loopback callback) and device-code OAuth flows, the token
// store, provider activation, and the redaction and network rules that apply to
// any request carrying credentials.
//
// # Token store and activation
//
// Tokens live in marginctl's own auth store (AuthStorePath; the directory comes
// from package userdirs), written with owner-only permissions. Activation
// (ActivateChatGPT) writes only non-secret provider = "chatgpt" metadata to
// config.toml, through a ProviderMetadataWriter the caller supplies. Environment
// provider precedence still applies, so MARGINCTL_LLM_PROVIDER can block
// activation until it is unset.
//
// # Device-code polling
//
// PollDeviceWithOptions mirrors the Codex CLI: HTTP 403 and 404 from the token
// poll mean the user has not authorized yet and polling continues. This is
// unverified against the production service, so an RFC 8628 style answer (HTTP
// 400 with authorization_pending or slow_down) is accepted as well. The poll
// honors the server's interval and slow_down and never polls faster than the
// server asked. Every other non-2xx status is fatal. Polling stops after 15
// minutes or when the context is cancelled (Esc in the app).
//
// # Redaction
//
// Two layers keep secrets out of error text. RedactSecrets is the redactor for
// any text that may reach the UI (provider error bodies, store errors,
// notices): it collapses whitespace and replaces API keys, bearer tokens, JWTs,
// token-named JSON fields, and token query parameters with RedactionMarker, and
// it leaves provider error codes and types alone. OAuth request and response
// errors get the stricter sanitizeOAuthErrorText on top, which also removes
// authorization codes, device ids, and opaque dotted tokens, and OAuth requests
// strip the exact secret values they sent from any error text they report.
//
// # Network policy
//
// IsLoopbackHost, EffectivePort, and RefuseCrossOriginRedirect are the rules for
// every credentialed request, used here and by package llm. A redirect is
// followed only when scheme, host, and effective port are unchanged. The OAuth
// issuer must use HTTPS, except for a loopback host.
package auth
