package config

import (
	"fmt"
	"os"
)

const (
	ProviderAnthropic = "anthropic"
	ProviderOpenAI    = "openai"
	ProviderVercel    = "vercel"
	ProviderChatGPT   = "chatgpt"

	// DefaultProvider is the provider used when none is configured.
	DefaultProvider = ProviderAnthropic
)

// Credential says how a provider authenticates.
type Credential uint8

const (
	// CredentialAPIKey is a key from config.toml or the environment.
	CredentialAPIKey Credential = iota + 1
	// CredentialOAuth is a sign-in kept in marginctl's auth store (:connect).
	CredentialOAuth
)

// Wire names the request and response format a provider speaks.
type Wire uint8

const (
	// WireAnthropicMessages is Anthropic's /v1/messages API.
	WireAnthropicMessages Wire = iota + 1
	// WireChatCompletions is the OpenAI-compatible /v1/chat/completions API.
	WireChatCompletions
	// WireResponses is the ChatGPT codex backend's Responses API (stream only).
	WireResponses
)

// ProviderSpec describes one LLM provider. The providers table below is the only
// place providers are listed: configuration, the LLM client, and the setup menu
// all read it.
type ProviderSpec struct {
	// ID is the value of provider in config.toml and MARGINCTL_LLM_PROVIDER.
	ID string
	// Label is the name shown to the user.
	Label string
	// EnvKeys are the provider's own API-key variables, in the order they are
	// tried. They are read only for this provider, or to infer a provider when
	// none was chosen.
	EnvKeys []string
	// DefaultEndpoint is the full POST URL used when no endpoint is configured.
	DefaultEndpoint string
	// DefaultModel is the model used when none is configured. Keep these
	// current: a stale ID means a fresh install fails out of the box.
	DefaultModel string
	Credential   Credential
	Wire         Wire
}

// UsesAPIKey reports whether the provider authenticates with an API key (as
// opposed to an OAuth sign-in).
func (s ProviderSpec) UsesAPIKey() bool { return s.Credential == CredentialAPIKey }

// providers is ordered: the setup menu lists them in this order, and provider
// inference from the environment tries their keys in this order.
var providers = []ProviderSpec{
	{
		ID:              ProviderAnthropic,
		Label:           "Anthropic",
		EnvKeys:         []string{"ANTHROPIC_API_KEY"},
		DefaultEndpoint: "https://api.anthropic.com/v1/messages",
		DefaultModel:    "claude-sonnet-5",
		Credential:      CredentialAPIKey,
		Wire:            WireAnthropicMessages,
	},
	{
		ID:              ProviderOpenAI,
		Label:           "OpenAI",
		EnvKeys:         []string{"OPENAI_API_KEY"},
		DefaultEndpoint: "https://api.openai.com/v1/chat/completions",
		DefaultModel:    "gpt-5.6-sol",
		Credential:      CredentialAPIKey,
		Wire:            WireChatCompletions,
	},
	{
		ID:              ProviderVercel,
		Label:           "Vercel AI Gateway",
		EnvKeys:         []string{"AI_GATEWAY_API_KEY", "VERCEL_AI_GATEWAY_API_KEY"},
		DefaultEndpoint: "https://ai-gateway.vercel.sh/v1/chat/completions",
		DefaultModel:    "openai/gpt-5.6-sol",
		Credential:      CredentialAPIKey,
		Wire:            WireChatCompletions,
	},
	{
		ID:              ProviderChatGPT,
		Label:           "ChatGPT sign-in",
		DefaultEndpoint: "https://chatgpt.com/backend-api/codex/responses",
		DefaultModel:    "gpt-5.6-sol",
		Credential:      CredentialOAuth,
		Wire:            WireResponses,
	},
}

// Providers returns every provider, in menu order. The result is a copy.
func Providers() []ProviderSpec {
	out := make([]ProviderSpec, len(providers))
	for i, p := range providers {
		p.EnvKeys = append([]string(nil), p.EnvKeys...)
		out[i] = p
	}
	return out
}

// LookupProvider returns the provider with the given ID (case and surrounding
// space ignored). An empty ID means DefaultProvider.
func LookupProvider(id string) (ProviderSpec, bool) {
	id = normalizeProvider(id)
	if id == "" {
		id = DefaultProvider
	}
	for _, p := range providers {
		if p.ID == id {
			p.EnvKeys = append([]string(nil), p.EnvKeys...)
			return p, true
		}
	}
	return ProviderSpec{}, false
}

// UnknownProviderError reports a provider name that is not in the table.
func UnknownProviderError(id string) error {
	return fmt.Errorf("unknown LLM provider %q (choose one of %s)", normalizeProvider(id), providerIDList())
}

func providerIDList() string {
	s := ""
	for i, p := range providers {
		if i > 0 {
			s += ", "
		}
		s += p.ID
	}
	return s
}

// envAPIKey returns the first non-empty value among the provider's own API-key
// variables. It never reads another provider's variables.
func (s ProviderSpec) envAPIKey() string {
	for _, name := range s.EnvKeys {
		if v := os.Getenv(name); v != "" {
			return v
		}
	}
	return ""
}
