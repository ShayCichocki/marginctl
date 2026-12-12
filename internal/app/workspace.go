package app

import (
	"github.com/ShayCichocki/marginctl/internal/editor"
	"github.com/ShayCichocki/marginctl/internal/fsutil"
	"github.com/ShayCichocki/marginctl/internal/outline"
	"github.com/ShayCichocki/marginctl/internal/project"
	"github.com/ShayCichocki/marginctl/internal/projectnav"
	"github.com/ShayCichocki/marginctl/internal/results"
	"github.com/ShayCichocki/marginctl/internal/state"
	"github.com/ShayCichocki/marginctl/internal/statenav"
	"github.com/ShayCichocki/marginctl/internal/theme"
)

// workspace is everything that belongs to the open project. Model embeds it,
// so its fields read as m.project, m.editor, and so on. OpenPath replaces it
// as a whole (newWorkspace), so a field added here can never leak from one
// project into the next.
type workspace struct {
	project *project.Project
	state   *state.Manager

	editor     editor.Model
	outline    outline.Model
	projectnav projectnav.Model
	statenav   statenav.Model
	results    results.Model

	leftPaneMode LeftPaneMode

	// loadedFingerprint is the on-disk identity and content state of CurrentFile
	// when it was last loaded or saved. Plain saves must still match it.
	loadedFingerprint fsutil.Fingerprint

	// Crash-recovery state is identity-bound so an offer can never be applied to
	// a subsequently opened buffer.
	lastSwapContent string
	lastSwapWritten bool
	recovery        recoveryState

	pendingAction *PendingAction
	// proposalReviewN is the 1-based proposal shown by :proposal-review (0 when
	// none). It only counts while the pane still shows that review (see
	// reviewingProposal), so a replaced pane can never resurrect the list.
	proposalReviewN int

	// llmReq is the state of the one in-flight (or last) LLM request. OpenPath
	// starts the new workspace from the old request's retired() successor, so a
	// late result of the old project's request is stale.
	llmReq llmRequest

	// pendingResultsFocus / pendingPaneFocus record that a pane holds content the
	// user should act on but the terminal was too narrow to render it, so focus was
	// kept off it (see reconcileFocus). When the pane fits again, focus returns to
	// it — so a diff/confirmation is never accepted sight-unseen, and never stranded.
	pendingResultsFocus bool
	pendingPaneFocus    bool
}

// newWorkspace is the workspace of a model with nothing opened yet.
func newWorkspace(styles theme.Styles) workspace {
	return workspace{
		project:      project.New(),
		editor:       editor.NewWithStyles(styles),
		outline:      outline.NewWithStyles(styles),
		projectnav:   projectnav.NewWithStyles(styles),
		statenav:     statenav.NewWithStyles(styles),
		results:      results.NewWithStyles(styles),
		leftPaneMode: PaneModeOutline,
	}
}
