# CLAUDE.md

Guidance for agents and contributors working in this repository. User-facing behavior
(keys, commands, configuration) is documented in `README.md`; this file covers internals,
invariants, and conventions. Mechanics of a package (retry rules, decoders, polling, command
dispatch) live in that package's `doc.go`; read it before changing the package.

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
go test -race -shuffle=on ./...         # race detector, shuffled order
go vet ./...                            # vet
golangci-lint run ./...                 # lint (v2)
```

GitHub runs no CI for this repository, so this local gate (`gofmt -l .` empty, build, vet, tests,
lint) is the only check. Run all of it before you finish.

A directory is a project only if it contains `chapters/`. Story state lives in `state/`:
`characters/`, `locations/`, custom category directories, `style/voice.md`, `timeline.md`,
and `open_threads.md`.

## Architecture

`cmd/marginctl/main.go` builds the root model and runs it in the alternate screen. All logic
lives in `internal/`, one concept per package, with no import cycles. Leaf packages never
import `app`.

**Root model: `internal/app`.** Owns the sub-models, routes `tea.Msg` values, and coordinates
layout, persistence, prompts, pending actions, and generation-checked asynchronous work. The
package comment in `internal/app/doc.go` describes its files and each piece of state. In short:

- `workspace` holds everything that belongs to the open project, and `OpenPath` replaces it as a
  whole, so nothing leaks from one project into the next.
- Focus changes only through the transitions in `focus.go`, and `setFocus` is the only writer of
  `Focus`. `LeftPaneMode` is `command.Pane`, and one `leftPanes` table maps a mode to its label
  and navigator.
- `llmRequest` has a phase and methods that are the only writers of its lifecycle fields.
  `connectState` owns its attempt id and cancel function.
- A `PendingAction` carries a per-kind payload. `offerPending` is its one constructor and
  `takePending` its one accessor, which calls `stillCurrent`.
- `bottomBar` owns the error and notice row and the cached pane frame, bracketed by
  `beginUpdate` and `endUpdate`. `View` has a value receiver; `Update` keeps the prompt frame.
  The open prompt's text, cursor, and the `:` history live only in `Model.prompt.input`, and the
  prompt owns its context.
- While a prompt row is showing (including the connect wait rows), the bottom bar shows only
  that prompt. Feedback the prompt gives about its own input is drawn beside the input. Notices
  set meanwhile by anything else are queued and shown, one per keystroke, after it closes.
- Every `:` verb is defined exactly once: a row of the `builtinCommands` table, a
  `command.Command` registered by `RegisterDefaults` (synchronous; its `Execute` receives an
  immutable `command.Context` and returns a typed intent), or an `llmcmd.Command` from
  `llmcmd.Commands()`. `colon.go` indexes all three in `verbIndex` for dispatch, completion, and
  `:help`. Only the root model executes side effects. LLM calls and slow file work run as
  `tea.Cmd`s and carry immutable project and file generations back to `Update`. An LLM request,
  its result, and its accept message carry one `command.Operation` (request id, project, source
  file, buffer revision); the target's fingerprint stays in `llmRequest`.
- Durable writes go through `persistenceCoordinator` (`coordinator.go`) for editor-buffer loads
  and saves and for fingerprint-checked state-document writes (voice guide, proposal updates and
  appends, `:AddTimeline`). The other writers are `state.Manager` (`:InitState`,
  `:AddCharacter`/`:AddLocation`, new proposal entries, the fixed state files),
  `project.Scaffold` (new projects), `project.Project` (`:NewChapter`, chapter lifecycle,
  `:replace`, `:Compile`), and the swap, notes, session, config, and auth stores. State paths
  resolve through `state.ResolvePath` (which uses `fsutil.ContainedUnder`), not by hand.

**Sub-models.** Each pane package exposes a Bubbletea-style `Model` with
`Update(tea.Msg) (Model, tea.Cmd)`, `View() string`, `Focus()`/`Blur()`, and `SetSize(w, h)`,
and takes a `theme.Styles`. Panes communicate upward by returning typed messages
(`ChapterSelectedMsg`, `HeadingSelectedMsg`, `DiffAcceptedMsg`, and so on) that `app.Update`
handles, and they do no disk I/O.

| Package | Role |
|---|---|
| `editor` | Modal buffer (Normal/Insert/Visual), soft wrap, Markdown-tinted rendering, cursor and scroll, clipboard. One motion table serves Normal, Visual, and operators; every buffer change runs inside one edit transaction. |
| `command` | Leaf package (standard library only): the `Registry` of synchronous named commands (`Info`: ID, verb, hidden aliases, help name, text, and category; plus `Execute`), the `Context` snapshot, typed intents and results, and the plain-data `Binding` and `Operation`. `RegisterDefaults` registers the non-LLM commands. |
| `results` | Review pane with a fixed header and footer, streaming reports, confirmations, and word-aware diffs. |
| `llm` | Transport only: hand-rolled HTTP client for `anthropic`, `openai`, `vercel`, and `chatgpt`, with retries, streaming, and finish-reason verdicts. No vendor SDK, no prompts, no budgeting. Never imports `command` or `state`. |
| `llmcmd` | Owns the LLM commands: `Commands()` returns each definition (`command.Info`, status text, `Binding`, `Target`, runner). Also the prompts and fences, continuity budgeting, the stream wait command, usage formatting and failure lines, `command.Result` builders, state-proposal parsing, and async runners. Imports `llm` and `command`. |
| `auth` | ChatGPT OAuth (browser and device-code flows), token store, provider activation, the shared secret redactor, and the network policy helpers. |
| `config` | Loads `config.toml` plus environment overrides; holds the provider table (`providers.go`); surgical `[llm]` saves (`tomledit.go`). |
| `session` | Per-project last file, cursor, and layout in `sessions.json` next to the config file. Restored on `OpenPath`, saved on an intentional quit. |
| `project` | Project and file discovery, `Scaffold`, chapter listing and lifecycle, reads and saves, search and replace, compile. |
| `state` | Contained `state/` discovery and creation; the category table; entry slugs (`slug.go`); `ResolvePath`. |
| `mdtitle` | Leaf package: title-heading rule shared by `state` and `project`. |
| `fsutil` | Containment (`ContainedPath`, `ContainedUnder`), symlink rejection, name validation (`pathshape.go`), atomic and staged writes, `RenameNoReplace` with directory sync, and user-file symlink resolution (`ResolveUserFile`). |
| `swap` | File-level swap rules: slot naming, generations, which are offerable. |
| `userdirs` | Per-user config, data, and auth-store directories. |
| `outline`, `projectnav`, `statenav` | Left-pane navigators, built on `navlist` (the shared scrolling list). |
| `input`, `notification` | Cursor-aware prompt editing (by grapheme cluster); persistent typed notifications. |
| `headerbar`, `statusbar`, `theme` | Chrome and styles. |
| `testenv` | Test isolation of user-level directories. |

## Conventions

- Standard Go idioms. Import groups: standard library, third party, internal. Alias Bubbletea
  as `tea`.
- Pointer receivers for mutation, value receivers for reads. Sub-models are stored and returned
  by value through `Update`.
- Panes never reach into `app`; they emit messages.
- Every package has a `// Package` comment (in `doc.go` where it is longer than a sentence).
  Put per-function mechanics there, not in this file.
- Keep `README.md` accurate when you change user-visible keys, commands, or configuration.
  `:help` (`internal/app/help.go`) has a hand-maintained static section for keys and
  explanations. Each `builtinCommands` row carries its own `help` lines, which `:help` prints in
  table order under ": commands" (a row's `helpAfter` lines print after its own), followed by
  lists generated from the named commands in `verbIndex`. Update the static section when you add
  a key; a new builtin verb needs only its row, and some builtin row's `help` must name it. A
  `:help` line that names several verbs sits on the row of the first one, and the other rows
  carry empty `help`. `TestHelpListsExactlyTheReachableCommands` and
  `TestEveryBuiltinVerbIsNamedInRowHelp` fail when they drift, and
  `TestHelpCommandsSectionKeepsItsWording` pins the section text, so changing it means updating
  that test on purpose.
- Several structural rules are enforced by AST and reflection tests; keep them passing rather
  than weakening them: `TestFocusAssignedOnlyInSetFocus`,
  `TestLLMRequestFieldsWrittenOnlyByItsMethods`, `TestBottomBarFieldsWrittenOnlyByItsMethods`,
  `TestPendingActionMadeAndMatchedInOnePlace`, `TestIdentityComparedOnlyInStillCurrent`,
  `TestViewLeavesTheModelUnchanged` (all in `internal/app`), `TestCommandImportsOnlyStandardLibrary`,
  `TestBufferWritesGoThroughCommitPoint`, and `TestTextChangeOutsideAnEditPanicsUnderTest`.

## Integrity invariants

- Editor positions are grapheme indices, and the raw and displayed text share one index space.
  Wrapped segments own authoritative source ranges; never reconstruct coordinates from rendered
  strings.
- Every buffer change goes through the editor's begin and end edit transaction, which owns undo
  and note relocation. An edit that changes nothing records no undo step and no revision.
- Project-controlled chapter and state paths reject symlinks and must pass
  `fsutil.ContainedUnder` (state paths through `state.ResolvePath`) or `fsutil.ContainedPath`.
  Chapter and category directory names pass through `fsutil.SanitizeName`. State entry
  filenames are `state.Slug` output, checked with `fsutil.PlainName`; the real name is kept in
  the entry's `# ` heading.
- Renames use `fsutil.RenameNoReplace`, which never replaces, syncs both directories, and reports
  a rename whose directory sync failed as `fsutil.ErrNotDurable` (`fsutil.Renamed` says the file
  moved anyway). Callers follow such a move and warn; they never treat it as not having happened.
- Chapter renumbering (`normalizeOrder`) stages every chapter and notes sidecar under
  `.marginctl-order-<i>-<name>` (sidecar `..marginctl-order-<i>-<name>.notes.json`), renames
  only with `RenameNoReplace`, and refuses to start while staging files are left over.
  Rollback moves committed files back to their staging names before restoring original names;
  a `RenumberError` names any file it could not restore, and callers never delete files after
  an incomplete rollback. Opening or refreshing a project (`RecoverInterruptedRenumber`,
  called only from `OpenPath` and `tryRefreshProjectNav`, never from `Project.Open`) restores
  leftover staging files whose original name is free and unclaimed, never overwrites or
  deletes, and reports the rest in a notification. Chapter moves (archive, trash, restore,
  rename) share `renamePair`, so they also refuse, naming the hidden notes file, when a stray
  `.<name>.notes.json` already sits at the destination.
- `:replace` compares each chapter's fingerprint again before its commit, so a chapter changed on
  disk since it was read is never overwritten, and its rollback never overwrites a chapter changed
  since (`ReplaceError.NotRestored`).
- Saves preserve existing file modes, use an atomic rename plus a directory sync, and compare
  strong fingerprints. Private sidecars, the compile record, and credential stores use `0600`.
  `config.toml` and `sessions.json` are written through a symlink (`fsutil.ResolveUserFile`).
- `:Compile` replaces an existing `manuscript.md` only when its SHA-256 matches
  `.manuscript.md.compile.json` (written `0600` after each compile). A missing, unreadable, or
  mismatched record refuses with `CompileRefusedError`; `:Compile!`
  (`CompileIntent{Force: true}`) overwrites and keeps the `.bak`.
- Crash-recovery swaps never overwrite or delete an unresolved recovery artifact. Only
  `:discard`, or a save of the file the offer belongs to, removes the offered generation; a
  save-as to another path leaves it. While an offer is pending, autosave writes to the lowest
  free generation `.<name>.swp.N` (N = 2..9), every generation is checked with `Lstat` and never
  followed through a symlink, and quits remove only the buffer's own live swap. The
  lowest-numbered offerable generation is offered first; because a slot freed by `:discard` is
  reused, that is not always the oldest version. These file-level rules live in `internal/swap`;
  `app` keeps the removal. A plain `:q` refuses when the live swap cannot be removed; `:q!`
  quits anyway.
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
- A state proposal writes only inside its own category and never the voice guide; a proposal
  naming another target is skipped and counted. A missing `timeline.md` or `open_threads.md` is
  created when a proposal appends to it.
- Prompt fences (`fence` in `llmcmd`) escape tag forms in untrusted text rather than stripping
  them. The voice guide is fenced too, with an explicit exception to the injection guard so the
  model follows its style rules.
- Secrets are redacted in two layers. `auth.RedactSecrets` covers any text that may reach the UI
  and keeps provider error codes. OAuth error text gets stricter rules on top, and an OAuth
  request strips the exact secrets it sent from any error text it reports.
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

- Tests that can reach user directories must isolate them. `testenv.Isolate()` points `HOME`,
  `USERPROFILE`, `XDG_*`, `APPDATA`, and `LOCALAPPDATA` at a temporary directory; call it from
  the `TestMain` of every package whose tests could touch them (`cmd/marginctl`, `internal/app`,
  `internal/auth`, `internal/config`, `internal/llm`, `internal/llmcmd`, `internal/session`,
  `internal/swap`). Some tests also use `t.Setenv` or the `authStorePath` seam. Packages whose
  tests drive the editor clipboard call `editor.UseMemoryClipboard()` from `TestMain`
  (`internal/app/testmain_test.go` does both). Add the applicable isolation to any new package.
  Tests must never read or write the real `~/.config/marginctl` or the system clipboard.
- Assert on rendered `View()` output when a test checks what the user sees, not only on model
  fields; the status bar is one row and clips long text.

## Configuration internals

The config file is `$XDG_CONFIG_HOME/marginctl/config.toml`, defaulting to
`~/.config/marginctl/config.toml`. `config.Load` applies env > file > defaults:

- An explicit `provider` (file or `MARGINCTL_LLM_PROVIDER`) always wins. Provider inference
  from a stray `*_API_KEY` runs only when no provider is chosen, and a chosen provider never
  borrows another provider's key. An unknown provider is a configuration error.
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
`-X main.version=` stamp (a release build), else the module version embedded by `go install`,
else `dev`. The Homebrew formula stamps the `v`-prefixed form so every route prints `vX.Y.Z`.

## LLM internals

Providers: `anthropic` (`/v1/messages`), `openai` and `vercel` (OpenAI-compatible
`/v1/chat/completions`), and `chatgpt` (OAuth, Responses API). The provider table in
`internal/config/providers.go` is the only place providers, their default endpoints, and their
default models are listed (`claude-sonnet-5`, `gpt-5.6-sol`, `openai/gpt-5.6-sol`). Re-check that
the models are current when you touch it, and keep the README table in sync. `endpoint` is the
full POST URL, used verbatim, except that `chatgpt` accepts only `https://chatgpt.com` or a
loopback host (`CheckChatGPTEndpoint`).

The retry, timeout, streaming, finish-reason, and refresh rules are described in
`internal/llm/doc.go`. The points to keep in mind when changing them:

- One verdict function decides every provider path, one-shot and stream, so a new stop reason is
  added to one per-provider table. The stream cap and terminal grace are per-client settings.
- The single-timeout wording (one deadline, retries inside it) applies to `anthropic`, `openai`,
  and `vercel`. `chatgpt` always streams, so its one-shot calls use the idle timeout and the
  10-minute cap, and a one-shot timeout matches `context.DeadlineExceeded`.
- Text-result commands (continuity, summarize) stream through `Client.CompleteStream`, request-id
  gated like the one-shot `ResponseMsg` path; diff and voice-guide commands use one-shot
  `Complete`, because a diff needs the whole text. A stream's producer gives up every send when
  its context ends, so a cancelled or superseded stream cannot leak.
- `llmcmd.ErrorLabel` and `FailureLine` turn a failure into the one labeled line the UI shows.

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
API support. The backend speaks the Responses API, not Chat Completions, and accepts only the
parameters the Codex CLI sends; `internal/llm/chatgpt.go` has its own request and response code.
Device-code polling, token refresh sequencing, and redaction details are in `internal/llm/doc.go`
and `internal/auth/doc.go`.
