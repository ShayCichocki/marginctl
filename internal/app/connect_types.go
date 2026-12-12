package app

import (
	"context"

	"github.com/ShayCichocki/marginctl/internal/auth"
	"github.com/ShayCichocki/marginctl/internal/config"
)

// connectStep is where the :connect flow stands.
type connectStep uint8

const (
	connectStepIdle        connectStep = iota
	connectStepProvider                // picking a provider (prompt)
	connectStepMethod                  // picking browser or device (prompt)
	connectStepBrowserWait             // waiting for the browser sign-in
	connectStepDeviceWait              // waiting for the device code to be entered
)

const (
	connectProviderOpenAI = "openai"
	connectMethodBrowser  = "browser"
	connectMethodDevice   = "device"
)

// connectState is the :connect flow. attemptID and cancelFn belong to the
// attempt started by begin; the attempt id survives every reset, so a message
// from an earlier attempt can never match a later one.
type connectState struct {
	step            connectStep
	provider        string
	method          string
	authorizeURL    string
	deviceCode      string
	verificationURL string

	// attemptID identifies the current attempt; messages carry it and are
	// dropped unless it matches. cancelFn aborts the attempt's auth work.
	attemptID int
	cancelFn  context.CancelFunc
}

// begin starts an attempt with method and returns its context and id.
func (s *connectState) begin(method string) (context.Context, int) {
	s.method = method
	s.attemptID++
	ctx, cancel := context.WithCancel(context.Background())
	s.cancelFn = cancel
	return ctx, s.attemptID
}

// current reports whether a message of attempt id belongs to the current attempt.
func (s connectState) current(id int) bool { return id == s.attemptID }

// finished ends the flow after the current attempt delivered its result.
func (s *connectState) finished() {
	*s = connectState{attemptID: s.attemptID}
}

// cancel aborts the flow and any attempt in progress; a late message of that
// attempt no longer matches.
func (s *connectState) cancel() {
	if s.cancelFn != nil {
		s.cancelFn()
	}
	*s = connectState{attemptID: s.attemptID + 1}
}

type connectDeps struct {
	newOAuthClient    func(auth.OAuthConfig) (*auth.OAuthClient, error)
	authStorePath     func() (string, error)
	writeProvider     auth.ProviderMetadataWriter
	openBrowser       func(string) error
	oauthConfig       auth.OAuthConfig
	devicePollOptions auth.DevicePollOptions
}

type connectBrowserReadyMsg struct {
	attemptID   int
	ctx         context.Context
	flow        *auth.BrowserFlow
	redirectURI string
	state       string
	url         string
	err         error
}

type connectDeviceReadyMsg struct {
	attemptID int
	ctx       context.Context
	client    *auth.OAuthClient
	start     auth.DeviceStart
	err       error
}

type connectResultMsg struct {
	attemptID int
	provider  string
	result    auth.ActivationResult
	storePath string
	err       error
}

func defaultConnectDeps() connectDeps {
	return connectDeps{
		newOAuthClient: auth.NewOAuthClient,
		authStorePath:  auth.AuthStorePath,
		writeProvider:  config.SaveProviderMetadataResult,
		openBrowser:    auth.OpenBrowser,
	}
}

func (s connectState) active() bool {
	return s.step != connectStepIdle
}

func (s connectState) prompting() bool {
	return s.step == connectStepProvider || s.step == connectStepMethod
}

func (s connectState) waiting() bool {
	return s.step == connectStepBrowserWait || s.step == connectStepDeviceWait
}
