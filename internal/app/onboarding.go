package app

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ShayCichocki/marginctl/internal/config"
)

// Setup steps: choose a provider, then paste its API key.
const (
	setupStepProvider = iota
	setupStepKey
)

// startSetup begins the interactive LLM provider setup (:setup, the
// "Configure LLM Provider" command, or the first-run hint). It refuses to overwrite an
// existing config file unless forced (:setup!), so a hand-maintained config
// can't be clobbered by muscle memory.
func (m *Model) startSetup(force bool) tea.Cmd {
	if config.FileExists() && !force {
		m.setErrorNotice("config already exists at " + config.Path() + " — :setup! to overwrite, or edit the file directly")
		return nil
	}
	m.openPrompt(promptSetup)
	m.prompt.setupStep = setupStepProvider
	m.prompt.setupProvider = ""
	return nil
}

func (m *Model) resetSetup() {
	m.closePrompt()
	m.prompt.setupStep = setupStepProvider
	m.prompt.setupProvider = ""
}

// setupProviderSource lists the providers :setup offers. It is a seam so a test
// can add a provider without touching this file.
var setupProviderSource = config.Providers

// setupProviders returns the API-key providers, in menu order. OAuth providers
// are connected with :connect, not :setup.
func setupProviders(all []config.ProviderSpec) []config.ProviderSpec {
	var out []config.ProviderSpec
	for _, p := range all {
		if p.UsesAPIKey() {
			out = append(out, p)
		}
	}
	return out
}

// setupMenu joins the numbered provider choices with sep: "1 anthropic<sep>2 openai...".
func setupMenu(all []config.ProviderSpec, sep string) string {
	parts := make([]string, 0, len(all))
	for i, p := range setupProviders(all) {
		parts = append(parts, fmt.Sprintf("%d %s", i+1, p.ID))
	}
	return strings.Join(parts, sep)
}

// setupProviderNames lists the API-key provider IDs for prose: "a, b, and c".
func setupProviderNames(all []config.ProviderSpec) string {
	var ids []string
	for _, p := range setupProviders(all) {
		ids = append(ids, p.ID)
	}
	switch len(ids) {
	case 0:
		return ""
	case 1:
		return ids[0]
	case 2:
		return ids[0] + " and " + ids[1]
	}
	return strings.Join(ids[:len(ids)-1], ", ") + ", and " + ids[len(ids)-1]
}

// parseProviderChoice maps setup input (a menu number or a provider name) to a
// canonical provider ID.
func parseProviderChoice(all []config.ProviderSpec, s string) (string, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	for i, p := range setupProviders(all) {
		if s == fmt.Sprint(i+1) || s == p.ID {
			return p.ID, true
		}
	}
	return "", false
}

func (m *Model) handleSetupInput(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEscape:
		m.resetSetup()
		m.setNotice("Setup cancelled")
		return m, nil

	case tea.KeyEnter:
		if m.prompt.setupStep == setupStepProvider {
			provider, ok := parseProviderChoice(setupProviderSource(), m.prompt.input.Value())
			if !ok {
				m.prompt.input.SetValue("")
				m.setErrorNotice("Choose a provider: " + setupMenu(setupProviderSource(), " · ") + " (esc to cancel)")
				return m, nil
			}
			m.prompt.setupProvider = provider
			m.prompt.setupStep = setupStepKey
			m.prompt.input.Reset()
			return m, nil
		}
		key := strings.TrimSpace(m.prompt.input.Value())
		if key == "" {
			m.setErrorNotice("API key required (esc to cancel)")
			return m, nil
		}
		provider := m.prompt.setupProvider
		m.resetSetup()
		return m, m.finishSetup(provider, key)

	default:
		m.editPrompt(msg)
		return m, nil
	}
}

// finishSetup persists the chosen provider + key (0600, file-sourced values
// only) and reconfigures the live client so LLM commands work immediately —
// no restart, no hand-edited TOML.
func (m *Model) finishSetup(provider, key string) tea.Cmd {
	res, err := config.SaveSetupResult(provider, key)
	if err != nil {
		m.err = err
		return nil
	}
	// Mirror SaveSetup's semantics on the in-memory config: a provider switch
	// invalidates the old provider's model/endpoint.
	if m.config.LLM.Provider != provider {
		m.config.LLM.Model = ""
		m.config.LLM.Endpoint = ""
	}
	m.config.LLM.Provider = provider
	m.config.LLM.APIKey = key
	m.llmClient.Reconfigure(m.config.LLM)
	msg := fmt.Sprintf("LLM configured: %s (%s) — saved to %s", provider, m.llmClient.Model(), res.Path)
	// If the file could not be edited in place it was rewritten; the user must
	// learn that their original (comments, unknown keys) is in Backup. The bar
	// is one row, so that message leads instead of trailing the success line.
	if !m.reportConfigRewrite(res.Backup, res.Notice, msg) {
		m.setNotice(msg)
	}
	return nil
}

// setupPromptLine renders the bottom-bar prompt for the current setup step in a
// row width columns wide.
// The API key is masked; only its length shows.
func (m *Model) setupPromptLine(width int) string {
	in := m.prompt.input
	in.SetWidth(m.promptInputWidth(width))
	if m.prompt.setupStep == setupStepProvider {
		return "LLM provider - " + setupMenu(setupProviderSource(), " / ") + ": " + in.View()
	}
	in.SetMasked(true)
	return fmt.Sprintf("%s API key (enter to save / esc to cancel): %s", m.prompt.setupProvider, in.View())
}
