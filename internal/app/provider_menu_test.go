package app

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/ShayCichocki/marginctl/internal/config"
)

func fakeProviders() []config.ProviderSpec {
	return append(config.Providers(), config.ProviderSpec{
		ID: "mistral", Label: "Mistral", DefaultModel: "mistral-large", Credential: config.CredentialAPIKey,
	})
}

func TestSetupMenuTodaysProvidersKeepTheirWording(t *testing.T) {
	all := config.Providers()
	if got := setupMenu(all, " · "); got != "1 anthropic · 2 openai · 3 vercel" {
		t.Fatalf("menu = %q", got)
	}
	if got := setupProviderNames(all); got != "anthropic, openai, and vercel" {
		t.Fatalf("names = %q", got)
	}
	if _, ok := parseProviderChoice(all, "chatgpt"); ok {
		t.Fatal("the OAuth provider is not a setup choice")
	}
	if id, ok := parseProviderChoice(all, " Vercel "); !ok || id != config.ProviderVercel {
		t.Fatalf("name choice = %q, %v", id, ok)
	}
}

func TestSetupPicksUpANewProviderWithNoOtherEdit(t *testing.T) {
	all := fakeProviders()
	if got := setupMenu(all, " / "); got != "1 anthropic / 2 openai / 3 vercel / 4 mistral" {
		t.Fatalf("menu = %q", got)
	}
	for _, in := range []string{"4", "mistral"} {
		if id, ok := parseProviderChoice(all, in); !ok || id != "mistral" {
			t.Fatalf("parse(%q) = %q, %v", in, id, ok)
		}
	}
	if _, ok := parseProviderChoice(all, "5"); ok {
		t.Fatal("5 must not be accepted")
	}

	old := setupProviderSource
	setupProviderSource = fakeProviders
	t.Cleanup(func() { setupProviderSource = old })

	isolateConfigEnv(t)
	m := sizedModel(t)
	m = runColon(m, "setup")
	if v := m.View(); !strings.Contains(v, "4 mistral") {
		t.Fatalf("setup prompt does not offer the new provider:\n%s", lastRow(v))
	}
	m = update(m, keyRunes("9"))
	m = pressEnter(m)
	// The bottom row clips the long text, so check the rendered start and the full notice.
	if v := m.View(); !strings.Contains(v, "Choose a provider: 1 anthropic") || !strings.Contains(m.notice, "1 anthropic · 2 openai · 3 vercel · 4 mistral") {
		t.Fatalf("error notice lacks the menu: %q", lastRow(v))
	}
	m = update(m, keyRunes("4"))
	m = pressEnter(m)
	if m.prompt.setupProvider != "mistral" {
		t.Fatalf("provider = %q", m.prompt.setupProvider)
	}
	if v := m.View(); !strings.Contains(lastRow(v), "mistral API key") {
		t.Fatalf("key step row = %q", lastRow(v))
	}
	if h := m.helpText(); !strings.Contains(h, "anthropic, openai, vercel, and mistral") {
		t.Fatal("help does not list the new provider")
	}
}

// The README table of default models must agree with the provider table.
func TestREADMEProviderTableMatchesConfigProviders(t *testing.T) {
	data, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	row := regexp.MustCompile("(?m)^\\| `([a-z]+)`[^|]*\\| `([^`]+)` \\|$")
	got := map[string]string{}
	lines := strings.Split(string(data), "\n")
	start := -1
	for i, l := range lines {
		if strings.TrimSpace(l) == "| Provider | Default model |" {
			start = i
			break
		}
	}
	if start < 0 {
		t.Fatal("README has no '| Provider | Default model |' table")
	}
	// The table is the header, its separator, and the rows up to the first non-table line.
	for _, l := range lines[start+2:] {
		if !strings.HasPrefix(l, "|") {
			break
		}
		mm := row.FindStringSubmatch(l)
		if mm == nil {
			t.Fatalf("unparseable README provider row: %q", l)
		}
		got[mm[1]] = mm[2]
	}
	for _, p := range config.Providers() {
		if !p.UsesAPIKey() {
			continue
		}
		if got[p.ID] != p.DefaultModel {
			t.Errorf("README says %s defaults to %q; config.Providers says %q", p.ID, got[p.ID], p.DefaultModel)
		}
		delete(got, p.ID)
	}
	if len(got) != 0 {
		t.Errorf("README lists providers missing from the table: %v", got)
	}
}

// Each static help line is placed after the builtin row of a verb. Renaming that
// row's first verb must fail here instead of silently dropping the line.
func TestHelpAfterVerbAnchorsNameRealRows(t *testing.T) {
	rows := map[string]bool{}
	for _, h := range verbIndex.builtinHelp {
		rows[h.verb] = true
	}
	help := (&Model{}).helpText()
	for verb, text := range helpAfterVerb {
		if !rows[verb] {
			t.Errorf("helpAfterVerb anchors on %q, which is not the first verb of a builtin row with :help text", verb)
		}
		if !strings.Contains(help, text) {
			t.Errorf("static help line after %q is missing from :help", verb)
		}
	}
}
