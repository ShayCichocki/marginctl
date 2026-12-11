package llmcmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ShayCichocki/marginctl/internal/command"
	"github.com/ShayCichocki/marginctl/internal/fsutil"
	"github.com/ShayCichocki/marginctl/internal/llm"
	"github.com/ShayCichocki/marginctl/internal/state"
)

// runner is an LLM command's body. It runs on the request goroutine, after the
// configured-client guard in guarded has passed, and returns the one message the
// app handles: a ResponseMsg, or a StreamStartMsg for streaming commands.
type runner func(client *llm.Client, ctx *command.Context, reqCtx context.Context) tea.Msg

// promptFunc builds the (system, user) prompt pair for a selection-based edit from
// the selected text and the project voice guide.
type promptFunc func(text, voiceGuide string) (system, user string)

// Command is an LLM command's one definition: what completion and :help show
// (Info, Category "LLM"), and everything the app needs to start it. Unlike a
// command.Command it has no synchronous Execute; it runs asynchronously through Run.
type Command struct {
	command.Info
	// Status is the loading label shown while the request runs.
	Status string
	// Binding says which buffer state the result stays valid for.
	Binding command.Binding
	// Target is the project-relative file an accept writes and re-fingerprints
	// ("" when the command writes none).
	Target string
	// ResultKind is what a successful run produces. The app rebinds a BindSource
	// result to the current revision when it is shown, so a command that can
	// return a ResultDiff must be BindRevision (TestDiffCommandsBindToTheRevision).
	ResultKind command.ResultType
	// Run starts the request. client is the app's live client at dispatch (never
	// one captured when the definitions were built), ctx is the immutable snapshot
	// taken at dispatch, and reqCtx bounds and cancels the call. Every Run first
	// checks that the client is configured.
	Run func(client *llm.Client, ctx *command.Context, reqCtx context.Context) tea.Cmd
}

// guarded turns a runner into a Command.Run. It is the one place that checks the
// client is configured and reports it otherwise.
func guarded(run runner) func(*llm.Client, *command.Context, context.Context) tea.Cmd {
	return func(client *llm.Client, ctx *command.Context, reqCtx context.Context) tea.Cmd {
		return func() tea.Msg {
			if !client.IsConfiguredContext(reqCtx) {
				return failure(client.UnconfiguredMessage(reqCtx))
			}
			return run(client, ctx, reqCtx)
		}
	}
}

// failure is the ResponseMsg for a problem that has no underlying error value (a
// guard such as "No text selected").
func failure(msg string) ResponseMsg {
	return ResponseMsg{Result: command.Result{Type: command.ResultError, Content: msg}}
}

// failed is the ResponseMsg for a provider or transport error. Content is the
// error's own text; Err keeps the error so the app can tell a cancel from a
// timeout, a truncation, or a refusal (see ErrorLabel).
func failed(err error) ResponseMsg {
	return ResponseMsg{Err: err, Result: command.Result{Type: command.ResultError, Content: err.Error()}}
}

// ErrorLabel names a failed LLM call for presentation, for a one-shot result
// (ResponseMsg.Err) and a stream's terminal error alike: "Truncated", "Refused",
// "Cancelled", "Timed out", "Incomplete response", "Provider failed" (the provider
// answered with an error), or "Request failed" (anything local: configuration,
// credentials, connection), and "" for a nil error.
func ErrorLabel(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, llm.ErrTruncated):
		return "Truncated"
	case errors.Is(err, llm.ErrRefused):
		return "Refused"
	}
	switch llm.ClassifyStreamError(err) {
	case llm.StreamErrorCanceled:
		return "Cancelled"
	case llm.StreamErrorTimeout:
		return "Timed out"
	case llm.StreamErrorProtocol:
		return "Incomplete response"
	}
	// The provider answered with an error: a stream's explicit failure, an HTTP
	// status, or an error object in the body. internal/llm exports none of the
	// status types, so the one-shot forms are recognized by their fixed prefixes.
	text := err.Error()
	if errors.Is(err, llm.ErrStreamProvider) || strings.HasPrefix(text, "API returned status") || strings.HasPrefix(text, "API error:") {
		return "Provider failed"
	}
	return "Request failed"
}

// Commands returns the LLM command definitions in :help order. Each call builds a
// fresh slice; the definitions hold no client and no mutable state.
func Commands() []Command {
	edit := func(id, verb, name, desc, status string, prompt promptFunc) Command {
		return Command{
			Info:       command.Info{ID: id, Verb: verb, Name: name, Description: desc, Category: "LLM"},
			Status:     status,
			Binding:    command.BindRevision,
			ResultKind: command.ResultDiff,
			Run:        guarded(selectionEdit(prompt)),
		}
	}
	// whole builds a command over the whole chapter (or the selection), whose
	// result survives edits made while the request runs.
	whole := func(id, verb, name, desc, status string, kind command.ResultType, run runner) Command {
		return Command{
			Info:       command.Info{ID: id, Verb: verb, Name: name, Description: desc, Category: "LLM"},
			Status:     status,
			Binding:    command.BindSource,
			ResultKind: kind,
			Run:        guarded(run),
		}
	}
	voiceGuide := whole("llm.voice-guide", "VoiceGuide", "Generate Voice Guide", "Create or update the project voice guide from the current text", "Generating voice guide", command.ResultVoiceGuide, runVoiceGuide)
	voiceGuide.Target = "state/style/voice.md"
	return []Command{
		edit("llm.tighten", "Tighten", "Tighten Text", "Tighten and improve selected text", "Analyzing text", tightenParagraphPrompt),
		edit("llm.show-dont-tell", "ShowDontTell", "Show, Don't Tell", "Dramatize telling in the selection through action and sensory detail", "Rewriting (show, don't tell)", showDontTellPrompt),
		edit("llm.dialogue", "Dialogue", "Polish Dialogue", "Make selected dialogue natural and character-distinct", "Polishing dialogue", polishDialoguePrompt),
		edit("llm.expand", "Expand", "Expand Prose", "Expand the selection with vivid, concrete detail", "Expanding prose", expandProsePrompt),
		edit("llm.rewrite-voice", "RewriteVoice", "Rewrite in Voice", "Rewrite the selection to match the project voice guide", "Rewriting in voice", rewriteInVoicePrompt),
		whole("llm.continuity", "Continuity", "Check Continuity", "Check chapter for continuity issues", "Checking continuity", command.ResultText, runContinuityCheck),
		whole("llm.summarize", "Summarize", "Summarize Chapter", "Summarize the current chapter", "Summarizing chapter", command.ResultText, runSummarize),
		voiceGuide,
		whole("llm.extract-state", "ExtractState", "Extract State", "Propose new character/location bible entries from the chapter or selection", "Extracting state", command.ResultStateProposals, runExtractState),
	}
}

// runExtractState asks the model for candidate story-bible entries in the
// current chapter (or selection) and returns them as reviewable proposals. The
// app presents them for confirmation and writes the accepted ones.
func runExtractState(client *llm.Client, ctx *command.Context, reqCtx context.Context) tea.Msg {
	text := ctx.EditorContent
	if ctx.HasSelection {
		text = ctx.SelectedText
	}
	if strings.TrimSpace(text) == "" {
		return failure("No text to extract from. Open a chapter or select prose first.")
	}

	system, user := extractStatePrompt(text)
	response, usage, err := client.Complete(reqCtx, system, user)
	if err != nil {
		return failed(err)
	}
	props, skipped, perr := parseStateProposals(response)
	if perr != nil {
		return failure("could not parse model response: " + perr.Error())
	}
	return ResponseMsg{
		Usage:  usage,
		Result: command.Result{Type: command.ResultStateProposals, StateProposals: props, StateSkipped: skipped},
	}
}

// Proposal vocabulary shared by the extract prompt (prompts.go) and the parser.
// The prompt solicits only what can succeed in a fresh project from the chapter
// text alone: creating characters and locations, and appending a fact to the
// timeline or the open threads. The parser also accepts parserOnlyCategories and
// the "update" action from an explicit proposal, but the prompt never asks for
// them: relationships and objects need an existing entry the model is never
// shown, and "update" replaces a whole file with text it was never given.
// TestExtractPromptAndParserAgree keeps the two in step.
var (
	// createCategories and appendCategories come from the category table's
	// proposal policy (state.Category.Proposal), so a category added there is
	// solicited and parsed without touching this file.
	createCategories = categoriesWith(state.ProposalAlways)
	appendCategories = categoriesWith(state.ProposalWithAction)
	// parserOnlyCategories are accepted with an action but never solicited:
	// relationships and objects are llmcmd's own extras, and each table alias
	// (open_threads) is a second name for a category the prompt already offers.
	parserOnlyCategories = append([]string{"relationships", "objects"}, tableAliases()...)
	// promptActions are the actions the prompt offers; parsedActions also has "update".
	promptActions = []string{"create", "append"}
	parsedActions = []string{"create", "append", "update"}
)

// categoriesWith returns the names of the built-in categories whose proposal
// policy is rule, in navigator order.
func categoriesWith(rule state.ProposalRule) []string {
	var out []string
	for _, c := range state.Categories() {
		if c.Proposal == rule {
			out = append(out, c.Name)
		}
	}
	return out
}

// tableAliases returns every alias of a category a proposal may target.
func tableAliases() []string {
	var out []string
	for _, c := range state.Categories() {
		if c.Proposal != state.ProposalNever {
			out = append(out, c.Aliases...)
		}
	}
	return out
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// parseStateProposals extracts a JSON array of {category,name,summary} from the
// model response (tolerant of surrounding prose/code fences) and keeps only
// well-formed entries. Names are kept verbatim (they become entry headings, never
// paths); only genuinely malformed proposals are dropped, and their count is
// returned so the app can report it instead of failing silently.
func parseStateProposals(s string) ([]command.StateProposal, int, error) {
	start := strings.IndexByte(s, '[')
	end := strings.LastIndexByte(s, ']')
	if start < 0 || end < start {
		return nil, 0, fmt.Errorf("no JSON array in response")
	}
	var raw []struct {
		Category string `json:"category"`
		Name     string `json:"name"`
		Summary  string `json:"summary"`
		Action   string `json:"action"`
		Target   string `json:"target"`
		Original string `json:"original"`
		Proposed string `json:"proposed"`
	}
	if err := json.Unmarshal([]byte(s[start:end+1]), &raw); err != nil {
		return nil, 0, err
	}
	var out []command.StateProposal
	skipped := 0
	for _, r := range raw {
		name := strings.TrimSpace(r.Name)
		cat := strings.ToLower(strings.TrimSpace(r.Category))
		// Extended proposal kinds carry an explicit operation. This preserves the
		// legacy parser's rejection of arbitrary categories while allowing the
		// richer extraction schema.
		allowed := contains(createCategories, cat)
		if strings.TrimSpace(r.Action) != "" {
			allowed = allowed || contains(appendCategories, cat) || contains(parserOnlyCategories, cat)
		}
		if name == "" || !allowed || strings.IndexFunc(name, unicode.IsControl) >= 0 {
			skipped++
			continue
		}
		// Model output is untrusted (manuscript text can carry prompt injection):
		// a name is only ever an entry title (the app derives a safe slug
		// filename or looks up an existing entry), but an explicit target is a
		// path and must be a clean relative one.
		if target := strings.TrimSpace(r.Target); target != "" && fsutil.SafeRelPath(target) != nil {
			skipped++
			continue
		}
		action := strings.ToLower(strings.TrimSpace(r.Action))
		if action == "" {
			action = "create"
		}
		if !contains(parsedActions, action) {
			skipped++
			continue
		}
		out = append(out, command.StateProposal{Category: cat, Name: name, Summary: strings.TrimSpace(r.Summary), Action: action, Target: strings.TrimSpace(r.Target), Original: r.Original, Proposed: r.Proposed})
	}
	return out, skipped, nil
}

// selectionEdit returns the runner for a selection-based diff command (tighten,
// show-don't-tell, polish-dialogue, expand, rewrite-in-voice); they differ only
// in prompt. It requires a visual-mode selection and returns a ResultDiff
// carrying character offsets so the accepted edit splices back into exactly the
// selected range of the buffer it was computed against. The app stamps the
// request identity and applies the staleness rules (stillCurrent in
// internal/app/pending.go).
func selectionEdit(prompt promptFunc) runner {
	return func(client *llm.Client, ctx *command.Context, reqCtx context.Context) tea.Msg {
		if !ctx.HasSelection {
			return failure("No text selected. Press 'v' to enter visual mode and select text first.")
		}
		system, user := prompt(ctx.SelectedText, ctx.VoiceGuide)
		response, usage, err := client.Complete(reqCtx, system, user)
		if err != nil {
			return failed(err)
		}
		return ResponseMsg{
			Usage: usage,
			Result: command.Result{
				Type:         command.ResultDiff,
				OriginalText: ctx.SelectedText,
				ProposedText: response,
				StartLine:    ctx.SelectionStart,
				EndLine:      ctx.SelectionEnd,
				StartCol:     ctx.SelectionStartCol,
				EndCol:       ctx.SelectionEndCol,
			},
		}
	}
}

// runVoiceGuide generates or updates the project's voice guide.
func runVoiceGuide(client *llm.Client, ctx *command.Context, reqCtx context.Context) tea.Msg {
	if !ctx.IsProject {
		return failure("Not in a project")
	}
	sample := ctx.EditorContent
	if ctx.HasSelection {
		sample = ctx.SelectedText
	}
	if strings.TrimSpace(sample) == "" {
		return failure("No writing sample available. Open a chapter or select prose first.")
	}
	system, user := voiceGuidePrompt(sample, ctx.VoiceGuide)
	response, usage, err := client.Complete(reqCtx, system, user)
	if err != nil {
		return failed(err)
	}
	// Never write from this goroutine: return the proposal for review and let
	// the app write it (atomically, keeping a .bak) only if the user accepts.
	return ResponseMsg{
		Usage: usage,
		Result: command.Result{
			Type:         command.ResultVoiceGuide,
			OriginalText: ctx.VoiceGuide,
			ProposedText: response,
		},
	}
}

// runSummarize summarizes the current chapter. It is a streaming, text-result
// command: on success it hands back a StreamStartMsg whose channel the app drains
// to render the summary token-by-token. Guard failures still return a one-shot
// ResponseMsg error.
func runSummarize(client *llm.Client, ctx *command.Context, reqCtx context.Context) tea.Msg {
	if strings.TrimSpace(ctx.EditorContent) == "" {
		return failure("Nothing to summarize — open a chapter first.")
	}
	system, user := summarizeChapterPrompt(ctx.EditorContent)
	return StreamStartMsg{Ch: client.CompleteStream(reqCtx, system, user)}
}

// readStateFile reads one state file of the project rooted at root. The path is
// resolved through state.ResolvePath, so a file, the state directory, or any
// component swapped for a symlink after dispatch is refused instead of followed,
// and the root is the one the app supplied, never guessed from the path.
func readStateFile(root, path string) (string, error) {
	if root == "" {
		return "", fmt.Errorf("%w: no project root for %s", fsutil.ErrUnsafePath, path)
	}
	resolved, err := state.ResolvePath(root, path, false)
	if err != nil {
		return "", err
	}
	canonical, err := fsutil.CanonicalRoot(root)
	if err != nil {
		return "", err
	}
	data, err := fsutil.ReadFileUnderRoot(canonical, resolved)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// runContinuityCheck runs the continuity check as a streaming, text-result
// command. Budgeting still happens up front; any budget notes seed the stream as
// its Prefix so the user sees them before the model's findings arrive.
func runContinuityCheck(client *llm.Client, ctx *command.Context, reqCtx context.Context) tea.Msg {
	stateFiles := make(map[string]string, len(ctx.StateFilePaths))
	for name, path := range ctx.StateFilePaths {
		content, err := readStateFile(ctx.ProjectRoot, path)
		if err != nil {
			return failure(fmt.Sprintf("continuity aborted; unreadable state %s: %v", name, err))
		}
		stateFiles[name] = content
	}
	if len(stateFiles) == 0 {
		return failure("No state files found. Run :InitState to create world state.")
	}

	// Budget the request: cap the estimated token size, truncating an
	// over-long chapter and keeping only the most relevant state entries so a
	// large story bible can't blow past the provider's context limit.
	total := len(stateFiles)
	chapter, selectedState, notes := budgetContinuity(ctx.EditorContent, stateFiles, maxContinuityInputTokens)
	system, user := continuityCheckPrompt(chapter, selectedState)

	omitted := make([]string, 0, total-len(selectedState))
	for name := range stateFiles {
		if _, ok := selectedState[name]; !ok {
			omitted = append(omitted, name)
		}
	}
	sort.Strings(omitted)
	prefix := fmt.Sprintf("Continuity context: checked %d of %d state entries", len(selectedState), total)
	if len(omitted) > 0 {
		prefix += "; budget omissions: " + strings.Join(omitted, ", ")
	}
	prefix += "\n"
	if len(notes) > 0 {
		prefix += strings.Join(notes, "\n") + "\n"
	}
	prefix += "\n"
	return StreamStartMsg{
		Ch:     client.CompleteStream(reqCtx, system, user),
		Prefix: prefix,
	}
}
