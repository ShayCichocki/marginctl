# CLAUDE.md

Guidance for agents and contributors working in this repository. User-facing behavior
(keys, commands, configuration) is documented in `README.md`; this file covers internals,
invariants, and conventions.

## What this is

marginctl is a terminal novel editor written in Go on
[Bubbletea](https://github.com/charmbracelet/bubbletea) (Elm-style Model/Update/View) with
Lipgloss for styling. It provides Vim-style modal editing, chapter projects, story-state
tracking, outline navigation, a `:` command prompt, and optional LLM assistance.

## Commands

```bash
go build -o marginctl ./cmd/marginctl   # build
go run ./cmd/marginctl [path]           # run (no path: empty buffer; directory: project; file: single file)
go test ./...                           # tests
go test -race ./...                     # race detector
go vet ./...                            # vet
golangci-lint run ./...                 # lint (v2, also run in CI)
```

A directory is a project only if it contains `chapters/`. Story state lives in `state/`:
`characters/`, `locations/`, custom category directories, `style/voice.md`, `timeline.md`,
and `open_threads.md`.

## Architecture

`cmd/marginctl/main.go` builds the root model and runs it in the alternate screen. All logic
lives in `internal/`, one concept per package, with no import cycles. Leaf packages never
import `app`.

**Root model: `internal/app`.** Owns the sub-models, routes `tea.Msg` values, and coordinates
layout, persistence, prompts, pending actions, and generation-checked asynchronous work. The
package is split one concept per file (for example `update.go`, `keys.go`, `commands.go`,
`prompts.go`, `pending.go`, `proposals.go`, `chapters.go`, `view.go`). `coordinator.go`
(`persistenceCoordinator`, `writeExternalDocument`, `saveBufferTo`) is the app-level path for
editor-buffer loads and saves and for fingerprint-checked state-document writes (voice guide,
proposal updates and appends). Other durable writes have their own writers: `state.Manager`
(`:InitState`, `:AddCharacter`/`:AddLocation`, `:AddTimeline`, new proposal entries),
`project.Project` (`:NewChapter`, chapter lifecycle, `:replace`, `:Compile`), swap files, notes
sidecars, sessions, config, auth, and project scaffolding.

- **`Focus`** (`FocusEditor`, `FocusLeftPane`, `FocusResults`) selects which pane receives keys.
- **`LeftPaneMode`** (`PaneModeOutline`, `PaneModeProject`, `PaneModeState`) selects what the
  left pane shows.
- `promptKind`, `PendingAction`, recovery state, connection state, and LLM operation envelopes
  are tagged states. All bottom-line prompts share `internal/input`. The open prompt's text,
  cursor, and the `:` history live only in `Model.prompt.input` (`bottomPrompt` in
  `prompts.go`); prompt rows draw a copy of it, so rendering never writes prompt state, and
  only the `:` prompt recalls history. While a prompt row is
  showing (including the connect wait rows), the bottom bar shows only that prompt. Feedback the
  prompt gives about its own input is drawn beside the input. Notices set meanwhile by anything
  else are queued and shown, one per keystroke, after it closes. `View` reuses the pane frame
  while a prompt is open; `Update` invalidates it for any message other than a prompt edit.
- Every `:` verb is defined exactly once: a row of the `builtinCommands` table
  (`internal/app/commands.go`), a `command.Command` registered by `RegisterDefaults`
  (synchronous; its `Execute` receives an immutable `command.Context` snapshot and returns a typed
  intent), or an `llmcmd.Command` from `llmcmd.Commands()` (status text, `Binding`,
  project-relative `Target`, and a runner that receives the live client at dispatch).
  `internal/app` indexes all three once, in `colon.go` (`verbIndex`), for dispatch, completion,
  and `:help`. Only the root model executes side effects. LLM calls and slow file work run as
  `tea.Cmd`s and carry immutable project and file generations back to `Update`. An LLM request,
  its result, and its accept message carry one `command.Operation` (request id, project, source
  file, buffer revision); the target's fingerprint stays in the app's `llmRequest` state, which
  also holds the loading flag, status, spinner, stream buffer and channel, and cancel function.

**Sub-models.** Each pane package exposes a Bubbletea-style `Model` with
`Update(tea.Msg) (Model, tea.Cmd)`, `View() string`, `Focus()`/`Blur()`, and `SetSize(w, h)`.
Panes communicate upward by returning typed messages (`ChapterSelectedMsg`,
`HeadingSelectedMsg`, `DiffAcceptedMsg`, and so on) that `app.Update` handles.

| Package | Role |
|---|---|
| `editor` | Modal buffer (Normal/Insert/Visual), soft wrap, Markdown-tinted rendering, cursor and scroll, clipboard. |
| `command` | Leaf package (standard library only): the `Registry` of synchronous named commands (`Info`: ID, verb, hidden aliases, help name, text, and category; plus `Execute`), the `Context` snapshot, typed intents and results, and the plain-data `Binding` and `Operation` (the request identity). `RegisterDefaults` registers the non-LLM commands. |
| `results` | Review pane with a fixed header and footer, streaming reports, confirmations, and word-aware diffs. |
| `llm` | Hand-rolled HTTP client for `anthropic`, `openai`, `vercel`, and `chatgpt`; prompts; streaming. No vendor SDK. Never imports `command`. |
| `llmcmd` | Owns the LLM commands: `Commands()` returns each definition (`command.Info`, status text, `Binding`, `Target`, runner); `command.Result` builders, `ResponseMsg`/`StreamStartMsg`, state-proposal parsing, async runners. Imports `llm` and `command`. |
| `auth` | ChatGPT OAuth (browser and device-code flows), token store, and provider activation. |
| `config` | Loads `config.toml` plus environment overrides; surgical `[llm]` saves (`tomledit.go`). |
| `session` | Per-project last file, cursor, and layout in `sessions.json` next to the config file. Restored on `OpenPath`, saved on an intentional quit. |
| `project` | Project and file discovery, chapter listing and lifecycle, reads and saves, search and replace, compile. |
| `state` | Contained `state/` discovery and creation; entry slugs (`slug.go`). |
| `mdtitle` | Leaf package: title-heading rule shared by `state` and `project`. |
| `fsutil` | Containment, symlink rejection, name validation (`pathshape.go`), atomic writes. |
| `outline`, `projectnav`, `statenav` | Left-pane navigators. |
| `input`, `notification` | Cursor-aware prompt editing; persistent typed notifications. |
| `headerbar`, `statusbar`, `theme` | Chrome and styles. |

## Conventions

- Standard Go idioms. Import groups: standard library, third party, internal. Alias Bubbletea
  as `tea`.
- Pointer receivers for mutation, value receivers for reads. Sub-models are stored and returned
  by value through `Update`.
- Panes never reach into `app`; they emit messages.
- Keep `README.md` accurate when you change user-visible keys, commands, or configuration.
  `:help` (`internal/app/help.go`) has a hand-maintained static section for keys and
  explanations. Each `builtinCommands` row carries its own `help` lines, which `:help` prints in
  table order under ": commands" (a few static lines in `helpAfterVerb` sit between rows),
  followed by lists generated from the named commands in `verbIndex` (each `Verb` with its
  `Name`, then every command by `Category`). Update the static section when you add a key; a new
  builtin verb needs only its row, and some builtin row's `help` must name it. A `:help` line
  that names several verbs sits on the row of the first one, and the other rows carry empty
  `help`. `TestHelpListsExactlyTheReachableCommands` and `TestEveryBuiltinVerbIsNamedInRowHelp`
  fail when they drift, and `TestHelpCommandsSectionKeepsItsWording` pins the section text, so
  changing it means updating that test on purpose.

## Integrity invariants

- Editor positions are grapheme indices, and the raw and displayed text share one index space.
  Wrapped segments own authoritative source ranges; never reconstruct coordinates from rendered
  strings.
- Project-controlled chapter and state paths reject symlinks and must pass
  `fsutil.ContainedPath`. Chapter and category directory names pass through
  `fsutil.SanitizeName`. State entry filenames are `state.Slug` output, checked with
  `fsutil.PlainName`; the real name is kept in the entry's `# ` heading.
- Chapter renumbering (`normalizeOrder`) stages every chapter and notes sidecar under
  `.marginctl-order-<i>-<name>` (sidecar `..marginctl-order-<i>-<name>.notes.json`), renames
  only with `renameNoReplace`, and refuses to start while staging files are left over.
  Rollback moves committed files back to their staging names before restoring original names;
  a `RenumberError` names any file it could not restore, and callers never delete files after
  an incomplete rollback. Opening or refreshing a project (`RecoverInterruptedRenumber`,
  called only from `OpenPath` and `tryRefreshProjectNav`, never from `Project.Open`) restores
  leftover staging files whose original name is free and unclaimed, never overwrites or
  deletes, and reports the rest in a notification. Chapter moves (archive, trash, restore,
  rename) share `renamePair`, so they also refuse, naming the hidden notes file, when a stray
  `.<name>.notes.json` already sits at the destination.
- Saves preserve existing file modes, use an atomic rename plus a directory sync, and compare
  strong fingerprints. Private sidecars, the compile record, and credential stores use `0600`.
- `:Compile` replaces an existing `manuscript.md` only when its SHA-256 matches
  `.manuscript.md.compile.json` (written `0600` after each compile). A missing, unreadable, or
  mismatched record refuses with `CompileRefusedError`; `:Compile!`
  (`CompileIntent{Force: true}`) overwrites and keeps the `.bak`.
- Crash-recovery swaps never overwrite or delete an unresolved recovery artifact. Only
  `:discard`, or a save of the file the offer belongs to, removes the offered generation; a
  save-as to another path leaves it. While an offer is
  pending, autosave writes to the lowest free generation `.<name>.swp.N` (N = 2..9), every
  generation is checked with `Lstat` and never followed through a symlink, and quits remove only
  the buffer's own live swap. The lowest-numbered offerable generation is offered first; because a
  slot freed by `:discard` is reused, that is not always the oldest version.
- Recovery offers and pending confirmations are bound to exact buffer, project, revision,
  target, and action identities. Asynchronous LLM results are bound to their request id,
  project, and source file, and are discarded if the file is switched or reloaded, the project
  changes, the request is cancelled, or another request starts. A result that splices into the
  buffer (the selection edits) is also bound to the exact buffer revision. Streamed reports
  (`:Summarize`, `:Continuity`), the voice-guide proposal, and state proposals survive edits made
  while the request ran and are labeled as reflecting an earlier revision; once on screen, they
  are bound to the revision at which they were shown. Writes they lead to keep every
  target-fingerprint, containment, and pending-action check. Never weaken those checks.
  `stillCurrent` (`pending.go`) is the one function that applies these rules, to arriving
  results and to accepts.
- Navigator motion only moves the selection. Files load on `Enter` and must preserve a dirty
  active buffer.

### Titles and state entries

State entry files (characters, locations, custom categories) are named with `state.Slug`;
collisions get `-2`, `-3`, and so on. The display name is the `# ` heading when it is the first
non-blank line after any front matter, else the front-matter `name:`, else the filename stem
(for hand-made files). Proposals resolve existing entries by normalized display name (NFC,
invisible characters stripped, case-folded; the stem only for untitled files) and never build a
path from a model-supplied name.

Chapter display titles use the same rule through `internal/mdtitle`. The navigator shows
`N  Title` from the title heading and falls back to the filename. Filenames keep the
`%03d_` ordering prefix.

## Testing

- Tests that can reach user directories must isolate them. `cmd/marginctl`, `internal/app`,
  `internal/auth`, `internal/config`, `internal/session`, `internal/llm`, and `internal/llmcmd`
  have a `TestMain` that points `HOME`, `USERPROFILE`, `XDG_*`, `APPDATA`, and `LOCALAPPDATA` at a
  temporary directory. Some tests also use `t.Setenv` or the `authStorePath` seam.
  Packages whose tests drive the editor clipboard call `editor.UseMemoryClipboard()` from
  `TestMain` (`internal/app/testmain_test.go` does both). Add the applicable isolation to any
  new package.
  Tests must never read or write the real `~/.config/marginctl` or the system clipboard.
- Assert on rendered `View()` output when a test checks what the user sees, not only on model
  fields; the status bar is one row and clips long text.

## `:` command prompt

`handleCommandInput` (`prompts.go`) calls `executeCommand` (`commands.go`), which looks the verb
up in `verbIndex` (`colon.go`) and nowhere else. `init` builds that index from three kinds of
definition and fails on a verb defined twice: rows of the `builtinCommands` table (app-side
verbs; related verbs share a handler that receives the verb, and `fromResults` marks the rows
allowed at the prompt opened from the results pane, and `help` is the row's `:help` text, possibly empty), the registry commands from
`command.RegisterDefaults`, and the LLM commands from `llmcmd.Commands()`. A registry or LLM
command carries its PascalCase `Verb`; registry commands run through `runRegistryCommand` and
LLM commands through `runLLMCommand`, which passes the live client to the definition's runner.
`command` stays a leaf package; `llmcmd` owns everything LLM-specific about a command. Registry
`Aliases` (`:words`, `:compile`) dispatch but never complete and are not listed by `:help`.

`colon.go` is the single completion source (`allColonVerbs`, `matchColonPrefix`).
`allColonVerbs` is the index's completable verbs (every table verb and every registry and LLM
`Verb`), so adding a row or a definition both dispatches and completes the verb.
`completeCommand` cycles matches on `Tab`/`Shift+Tab`, resets whenever the buffer
text changes (including deletes and history recall), and never completes inside an argument.
`commandBarView` renders a dim bracketed candidate hint. Up/Down recall history only in the `:`
prompt.

## Configuration internals

The config file is `$XDG_CONFIG_HOME/marginctl/config.toml`, defaulting to
`~/.config/marginctl/config.toml`. `config.Load` applies env > file > defaults:

- An explicit `provider` (file or `MARGINCTL_LLM_PROVIDER`) always wins. Provider inference
  from a stray `*_API_KEY` runs only when no provider is chosen, and a chosen provider never
  borrows another provider's key.
- Switching provider through the environment drops the file-sourced `api_key`, `model`, and
  `endpoint`, unless those are also set in the environment.
- Unknown TOML keys and load errors surface through notifications at startup.

`:setup` writes through `config.SaveSetup` using file-sourced values only, never the env-merged
`Config`, so an environment key cannot leak to disk. A provider switch clears the file `model`
and `endpoint`. Saves edit only the `[llm]` keys in place (`tomledit.go`), preserving comments
and other tables. An empty key passed to `SaveSetup` keeps the file's key when the provider is
unchanged (the `:setup` prompt itself requires a key). When the layout cannot be edited safely,
the save rewrites the file, keeps `config.toml.bak-<timestamp>`, and returns a notice in
`SaveResult` that the app shows through `reportConfigRewrite`. OAuth activation uses
`SaveProviderMetadataResult` and carries the same notice.

With no config file and no environment key, startup hints at `:setup`. `--version` prints the
`-X main.version=` stamp (CI), else the module version embedded by `go install`, else `dev`.

## LLM internals

Providers: `anthropic` (`/v1/messages`), `openai` and `vercel` (OpenAI-compatible
`/v1/chat/completions`), and `chatgpt` (OAuth, Responses API). `endpoint` is the full POST URL,
used verbatim, except that `chatgpt` accepts only `https://chatgpt.com` or a loopback host
(`CheckChatGPTEndpoint`). Default models are in `internal/llm/client.go` (`claude-sonnet-5`,
`gpt-5.6-sol`, `openai/gpt-5.6-sol`); re-check that they are current when you touch that file,
and keep the README table in sync.

- **Output cap.** `modelRequiresMaxCompletionTokens` is a prefix heuristic (o-series and `gpt-N`
  with N ≥ 5) that sends `max_completion_tokens`; other models get `max_tokens`. Chat
  Completions returns 400 for `max_tokens` on GPT-5+ and o-series, so a new model family the
  heuristic misses needs a one-line update.
- **Retries.** `Client.send` retries 429, 500, 502, 503, 529, and connection errors up to
  `maxRetries` times with exponential backoff, honoring `Retry-After` (seconds or HTTP date),
  all within the one-shot call's single `timeout` deadline. A cancel or timeout during backoff is reported as
  such through `ctxError`, never as the last HTTP status. Streaming requests make a single
  attempt and do not retry rate-limit, server, or connection failures; ChatGPT requests refresh
  credentials and retry once after a 401. ChatGPT one-shot calls retry opening their
  stream (`openResponsesStreamRetrying`) but never restart a partially consumed one.
- **API.** `Complete` returns `(text, Usage, error)`.
- **Finish reasons.** `finishCompletion` (`finish.go`) is the one verdict for every provider
  path, one-shot and stream: refusal, then any abnormal stop reason from the per-provider tables
  (`ErrTruncated`, `ErrRefused`, or an error naming the reason, including unknown reasons), then
  empty text, so a response cut off before any text reports truncation. A missing reason counts
  as normal when the path's terminal marker arrived. Chat Completions also accepts `eos`,
  `eos_token`, `end_turn`, and `stop_sequence` as normal completion.
- **Streaming.** Text-result commands (continuity, summarize) use `Client.CompleteStream`
  (`internal/llm/stream.go`), which returns a `<-chan StreamEvent`. The app subscribes through
  `waitForStream` and renders through `results.StreamText`. The stream path is request-ID-gated
  like the one-shot `ResponseMsg` path, and the producer goroutine gives up every delta send when its context ends, so a cancelled or
  superseded stream cannot leak. Diff and voice-guide commands use one-shot `Complete`, because
  a diff needs the whole text. All three providers share one SSE read loop, `readSSE`
  (`internal/llm/sse.go`), parameterized by a per-provider `sseDecoder` (`anthropicDecoder`,
  `chatCompletionsDecoder`, `responsesDecoder`) that parses one event into a delta, a last
  flag, and a verdict (`sseVerdict`: usage, refusal, stop error). `CompleteStream` picks an
  opener (`openAnthropicStream`, `openChatCompletionsStream`, `openResponsesStream`) and a
  decoder, and `streamResponse` forwards the deltas and applies `finishCompletion`.
  Anthropic and Responses streams are read to EOF; the Chat Completions stream stops at
  `[DONE]`. `timeout` is an idle timeout for streams (`idleWatchdog`): it
  bounds the wait for the response to start and each gap in the body, resets on every byte read,
  and pauses while the producer waits on the consumer; `streamDurationCap` (10 minutes) bounds
  the whole stream. `sendTerminal` always delivers the single terminal event to a consumer that
  keeps reading; after the caller cancels it waits at most `terminalGrace`. Idle and cap
  failures are `streamTimeoutError`s (`context.DeadlineExceeded`, label "Timed out"), distinct
  from a user cancel.

### ChatGPT OAuth

`chatgpt` is separate from the API-key `openai` provider. Activation (`internal/auth`) stores
tokens in marginctl's own auth store (paths in `README.md`) and writes only non-secret
`provider = "chatgpt"` metadata through `SaveProviderMetadataResult`. Environment provider
precedence still applies, so `MARGINCTL_LLM_PROVIDER` can block activation until it is unset.
`CheckChatGPTEndpoint` limits where OAuth credentials go: any other endpoint is a configuration
error (`configErr`, shown through `UnconfiguredMessage`), the send path and its 401 retry check
it again, and `:connect` refuses to start while such an endpoint is set.

This path uses the private Codex-style contract at
`https://chatgpt.com/backend-api/codex/responses`. Never document it as stable public OpenAI
API support. The backend speaks the Responses API, not Chat Completions. It rejects `messages`,
`max_tokens`, and even `max_output_tokens` (it accepts only the exact parameters the Codex CLI
sends, so there is no token cap), and it defaults `store` to true. Each violation returns
`400 {"detail":"…"}` from ChatGPT's gateway.

So `internal/llm/chatgpt.go` has its own request and response code, separate from the
`openai`/`vercel` Chat Completions path. `newResponsesRequest` builds a `responsesRequest` with
system `instructions`, a structured `input` message array, `store: false`, and `stream: true`;
the backend requires streaming, so both entry points consume Responses SSE.
`completeChatGPT` accumulates the deltas through `readSSE` before returning, and the stream path
(`openResponsesStream` plus `streamResponse`) forwards them. `responsesDecoder` handles
`response.output_text.delta`, refusals, `response.completed`,
`response.incomplete` (no reason or `max_output_tokens` is truncated, `content_filter` is a
refusal, and any other reason, on `response.completed` too, is an error naming it), and
`response.failed`, including usage (`usage.{input,output}_tokens`). Both use
`withChatGPTRefresh` for the endpoint check and the single 401 refresh retry. `Complete` and
`CompleteStream` route `chatgpt` to these functions; `openai` and `vercel` keep the Chat
Completions body unchanged.

Device-code polling treats HTTP 403 and 404 as pending, mirroring the Codex CLI (unverified
against the production service), and also accepts an RFC 8628 style HTTP 400
`authorization_pending` or `slow_down`. It honors the server's `interval` and `slow_down` (never
polling faster than asked), treats other non-2xx statuses as fatal, and stops after 15 minutes
or on Esc.

Token refresh is single-flight per credential source: it re-reads the store inside the flight,
runs on its own 30-second context (never the request's), lets each waiter give up on its own
context, and persists a completed refresh even if the request that triggered it was cancelled. It
leaves the store alone, and uses what the store holds, when a re-read shows a different refresh
token than the one it presented (a newer sign-in or refresh replaced it). On `invalid_grant` it
deletes the store only if a re-read still shows the refresh token it presented. A token response
without `expires_in` stores no expiry (`TokenSet.ExpiresAt` returns the zero time); such a token
is refreshed only after a 401.
