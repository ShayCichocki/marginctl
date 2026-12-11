package config

import (
	"strings"
	"testing"
)

func TestProviderTableIsComplete(t *testing.T) {
	seenID := map[string]bool{}
	seenEnv := map[string]string{}
	var ids []string
	for _, p := range Providers() {
		ids = append(ids, p.ID)
		if p.ID == "" || p.ID != normalizeProvider(p.ID) || seenID[p.ID] {
			t.Errorf("provider ID %q is empty, not normalized, or repeated", p.ID)
		}
		seenID[p.ID] = true
		if p.Label == "" || p.DefaultModel == "" || !strings.HasPrefix(p.DefaultEndpoint, "https://") || p.Wire == 0 {
			t.Errorf("%s: incomplete spec %+v", p.ID, p)
		}
		switch p.Credential {
		case CredentialAPIKey:
			if len(p.EnvKeys) == 0 || !p.UsesAPIKey() {
				t.Errorf("%s: API-key provider without env keys", p.ID)
			}
		case CredentialOAuth:
			if len(p.EnvKeys) != 0 || p.UsesAPIKey() {
				t.Errorf("%s: OAuth provider must read no API-key variable", p.ID)
			}
		default:
			t.Errorf("%s: no credential kind", p.ID)
		}
		for _, k := range p.EnvKeys {
			if other, dup := seenEnv[k]; dup {
				t.Errorf("env key %s listed for both %s and %s", k, other, p.ID)
			}
			seenEnv[k] = p.ID
		}
	}
	// Menu order, which is also the order of provider inference from the environment.
	if got := strings.Join(ids, ","); got != "anthropic,openai,vercel,chatgpt" {
		t.Errorf("provider order = %s", got)
	}
}

func TestLookupProvider(t *testing.T) {
	if p, ok := LookupProvider("  OpenAI "); !ok || p.ID != ProviderOpenAI {
		t.Errorf("LookupProvider(OpenAI) = %+v, %v", p, ok)
	}
	if p, ok := LookupProvider(""); !ok || p.ID != DefaultProvider {
		t.Errorf("LookupProvider(\"\") = %+v, %v, want the default provider", p, ok)
	}
	if p, ok := LookupProvider("gemini"); ok || p.DefaultEndpoint != "" {
		t.Errorf("LookupProvider(gemini) = %+v, %v, want not found and no defaults", p, ok)
	}
	// The returned spec is a copy.
	p, _ := LookupProvider(ProviderVercel)
	p.EnvKeys[0] = "MUTATED"
	if q, _ := LookupProvider(ProviderVercel); q.EnvKeys[0] == "MUTATED" {
		t.Error("LookupProvider exposed the table's slice")
	}
}

// An unknown provider reads no API-key variable: it must not pick up a key
// meant for a provider in the table.
func TestUnknownProviderReadsNoEnvKey(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-should-not-leak")
	if got := providerAPIKey("gemini"); got != "" {
		t.Fatalf("providerAPIKey(gemini) = %q, want empty", got)
	}
}
