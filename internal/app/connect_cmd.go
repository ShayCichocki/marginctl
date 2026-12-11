package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ShayCichocki/marginctl/internal/auth"
	"github.com/ShayCichocki/marginctl/internal/config"
)

func (m *Model) startBrowserConnectCmd(ctx context.Context, attemptID int) tea.Cmd {
	deps := m.connectDeps
	return func() tea.Msg {
		client, err := deps.newOAuthClient(deps.oauthConfig)
		if err != nil {
			return connectBrowserReadyMsg{attemptID: attemptID, err: fmt.Errorf("start OpenAI browser auth: %w", err)}
		}
		flow, err := auth.StartBrowserFlow(client, auth.BrowserFlowOptions{OpenBrowser: deps.openBrowser})
		if err != nil {
			return connectBrowserReadyMsg{attemptID: attemptID, err: err}
		}
		return connectBrowserReadyMsg{attemptID: attemptID, ctx: ctx, flow: flow, redirectURI: flow.RedirectURI(), state: flow.State(), url: flow.URL()}
	}
}

func (m *Model) waitBrowserConnectCmd(ready connectBrowserReadyMsg) tea.Cmd {
	deps := m.connectDeps
	return func() tea.Msg {
		code, err := ready.flow.Wait(ready.ctx)
		if err != nil {
			return connectResultMsg{attemptID: ready.attemptID, err: err}
		}
		tokens, err := ready.flow.Exchange(ready.ctx, code)
		if err != nil {
			return connectResultMsg{attemptID: ready.attemptID, err: err}
		}
		return finishConnectAuth(ready.ctx, deps, ready.attemptID, tokens)
	}
}

func (m *Model) startDeviceConnectCmd(ctx context.Context, attemptID int) tea.Cmd {
	deps := m.connectDeps
	return func() tea.Msg {
		client, err := deps.newOAuthClient(deps.oauthConfig)
		if err != nil {
			return connectDeviceReadyMsg{attemptID: attemptID, err: fmt.Errorf("start OpenAI device auth: %w", err)}
		}
		start, err := client.StartDevice(ctx)
		if err != nil {
			return connectDeviceReadyMsg{attemptID: attemptID, err: err}
		}
		return connectDeviceReadyMsg{attemptID: attemptID, ctx: ctx, client: client, start: start}
	}
}

func (m *Model) waitDeviceConnectCmd(ready connectDeviceReadyMsg) tea.Cmd {
	deps := m.connectDeps
	return func() tea.Msg {
		authorization, err := ready.client.PollDeviceWithOptions(ready.ctx, ready.start, deps.devicePollOptions)
		if err != nil {
			return connectResultMsg{attemptID: ready.attemptID, err: err}
		}
		tokens, err := ready.client.CompleteDevice(ready.ctx, authorization)
		if err != nil {
			return connectResultMsg{attemptID: ready.attemptID, err: err}
		}
		return finishConnectAuth(ready.ctx, deps, ready.attemptID, tokens)
	}
}

func finishConnectAuth(ctx context.Context, deps connectDeps, attemptID int, tokens auth.TokenSet) tea.Msg {
	if err := ctx.Err(); err != nil {
		return connectResultMsg{attemptID: attemptID, err: err}
	}
	storePath, err := deps.authStorePath()
	if err != nil {
		return connectResultMsg{attemptID: attemptID, err: err}
	}
	if err := ctx.Err(); err != nil {
		return connectResultMsg{attemptID: attemptID, err: err}
	}
	now := time.Now().UTC()
	store := auth.TokenStore{
		AuthMode:     auth.AuthModeChatGPT,
		Issuer:       connectIssuer(deps.oauthConfig),
		AccessToken:  tokens.AccessToken,
		RefreshToken: tokens.RefreshToken,
		ExpiresAt:    tokens.ExpiresAt(now),
		LastRefresh:  now,
		AccountID:    tokens.AccountID,
	}
	if err := auth.SaveTokenStore(storePath, store); err != nil {
		return connectResultMsg{attemptID: attemptID, err: err}
	}
	if err := ctx.Err(); err != nil {
		return connectResultMsg{attemptID: attemptID, err: err}
	}
	envProvider, _ := config.EnvProviderOverride()
	activation, err := auth.ActivateChatGPT(deps.writeProvider, envProvider)
	if err != nil {
		return connectResultMsg{attemptID: attemptID, err: err}
	}
	return connectResultMsg{attemptID: attemptID, provider: config.ProviderChatGPT, result: activation, storePath: storePath}
}

func connectIssuer(oauthConfig auth.OAuthConfig) string {
	if strings.TrimSpace(oauthConfig.Issuer) == "" {
		return auth.DefaultOAuthIssuer
	}
	return strings.TrimRight(oauthConfig.Issuer, "/")
}
