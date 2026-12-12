// Package app is the root Bubbletea model. It owns the pane sub-models, routes
// tea.Msg values to them, and coordinates layout, persistence, prompts, pending
// actions, and generation-checked asynchronous work. Leaf packages never import
// app; panes talk to it by returning typed messages.
//
// # Files
//
// The package is split one concept per file: update.go (message routing),
// keys.go, commands.go and colon.go (the ":" verbs), prompts.go, pending.go,
// proposals.go, chapters.go, focus.go, leftpane.go, llm_request.go,
// bottombar.go, workspace.go, view.go, and coordinator.go.
//
// # State owned by the model
//
// workspace is everything that belongs to the open project (the project, the
// state manager, every pane, the loaded fingerprint, the recovery state). Model
// embeds it, and OpenPath replaces it as a whole (newWorkspace), so a field
// added to it cannot leak from one project into the next.
//
// Focus (FocusEditor, FocusLeftPane, FocusResults) selects the pane that
// receives keys. The transitions in focus.go (focusEditor, focusResults,
// focusLeftPane, and reconcileFocus for a pane the terminal is too narrow to
// draw) are the only writers of focus; setFocus assigns it and marks every pane
// focused or blurred. An explicit move drops the pending-focus flags.
//
// LeftPaneMode is command.Pane (outline, project, state). The leftPanes table is
// the one place that maps a mode to its status-bar label and its navigator.
//
// llmRequest is the state of the one in-flight or last LLM request: a phase
// (idle, waiting, streaming), the status label, spinner, stream buffer and
// channel, the cancel function, the request id, the command.Operation, and the
// target's fingerprint (which lives here because command imports only the
// standard library). Its lifecycle fields are written only by its methods.
//
// connectState is the :connect flow. It owns its attempt id and cancel
// function; messages carry the attempt id and are dropped unless it matches.
//
// # Pending actions
//
// A PendingAction is the sole accept/reject capability. offerPending is the one
// constructor: it binds a payload to a command.Operation and shows the pane
// that offers the decision. The payload differs per kind (replaceRequest,
// proposalBatch, llmResultOffer). takePending is the one accessor: it compares
// the decision's action id, kind, and operation with the pending action's,
// removes it, and reports whether it is still current. stillCurrent is the only
// function that applies the staleness rules, to arriving results (stage
// arriving) and to accepts (stage deciding).
//
// # ":" commands
//
// Every verb is defined exactly once: a row of the builtinCommands table
// (commands.go), a command.Command registered by command.RegisterDefaults, or
// an llmcmd.Command from llmcmd.Commands(). colon.go builds verbIndex from the
// three and fails at init on a verb defined twice. handleCommandInput calls
// executeCommand, which looks the verb up in verbIndex and nowhere else.
// Related builtin verbs share a handler that receives the verb. fromResults
// marks the rows allowed at the prompt opened from the results pane. Registry
// commands run through runRegistryCommand (the Execute result is a typed intent
// the model carries out) and LLM commands through runLLMCommand (which passes
// the live client to the definition's runner). Registry Aliases dispatch but
// never complete and are not listed by :help.
//
// A row's help lines feed :help in table order, and helpAfter holds static
// lines printed after the row's own. A line naming several verbs sits on the row
// of the first one and the other rows carry empty help.
//
// allColonVerbs is the single completion source: every table verb and every
// registry and LLM Verb. completeCommand cycles matches on Tab and Shift+Tab,
// resets whenever the buffer text changes (including deletes and history
// recall), and never completes inside an argument. commandBarView draws a dim
// bracketed candidate hint. Up and Down recall history only in the ":" prompt.
//
// # Prompts and the bottom bar
//
// All bottom-line prompts share internal/input. The open prompt's text, cursor,
// and the ":" history live only in Model.prompt.input (bottomPrompt); prompt
// rows draw a copy of it, so rendering never writes prompt state. The prompt
// context (promptContext) is given when the prompt opens and cleared when it
// closes.
//
// bottomBar owns the error and notice row, the deferred notices, and the cached
// pane frame. Every Update is bracketed by beginUpdate and endUpdate, and the
// one place that routes a key to an open prompt calls keyRoutedToPrompt. While a
// prompt row is showing (including the connect wait rows) the bar shows only the
// prompt; feedback the prompt gives about its own input is drawn beside the
// input; notices set meanwhile by anything else are queued and shown, one per
// keystroke, after it closes. View has a value receiver and reuses the pane
// frame while a prompt is open; Update keeps that frame only for a message that
// did nothing but edit the prompt (keepPromptFrame).
//
// # Persistence
//
// persistenceCoordinator (coordinator.go) is the app-level path for editor
// buffer loads and saves (saveBufferTo) and for fingerprint-checked state
// document writes (writeExternalDocument: the voice guide, proposal updates and
// appends, and :AddTimeline). Other durable writes have their own writers:
// state.Manager (:InitState, :AddCharacter, :AddLocation, new proposal entries,
// and the fixed state files), project.Scaffold (new projects), project.Project
// (:NewChapter, chapter lifecycle, :replace, :Compile), and the swap, notes,
// session, config, and auth stores.
//
// Opening a project (OpenPath) and refreshing the project navigator
// (tryRefreshProjectNav) call RecoverInterruptedRenumber; project.Project.Open
// never does.
package app
