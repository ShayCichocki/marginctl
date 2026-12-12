package app

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/ShayCichocki/marginctl/internal/command"
	"github.com/ShayCichocki/marginctl/internal/config"
	"github.com/ShayCichocki/marginctl/internal/fsutil"
	"github.com/ShayCichocki/marginctl/internal/llm"
	"github.com/ShayCichocki/marginctl/internal/llmcmd"
)

// isolateAppEnv redirects every location the app may touch (config, session,
// auth store, swap/unnamed-buffer data) plus all LLM env vars into temp dirs.
func isolateAppEnv(t *testing.T) {
	t.Helper()
	isolateConfigEnv(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("AppData", t.TempDir())
}

// tableVerbs returns every verb in the builtinCommands table, failing on
// duplicate verbs or rows without a handler.
func tableVerbs(t *testing.T) map[string]bool {
	t.Helper()
	verbs := map[string]bool{}
	for _, bc := range builtinCommands {
		if bc.run == nil || len(bc.verbs) == 0 {
			t.Fatalf("builtinCommands row %v has no handler or no verbs", bc.verbs)
		}
		for _, v := range bc.verbs {
			if verbs[v] {
				t.Errorf("builtinCommands lists %q more than once", v)
			}
			verbs[v] = true
		}
	}
	return verbs
}

// The index is the single source: every table verb is in it, completes, and is in
// the completion list; every completable verb dispatches to a handler.
func TestColonParityBuiltinVerbsMatchCommandTable(t *testing.T) {
	cases := tableVerbs(t)
	completable := map[string]bool{}
	for _, v := range allColonVerbs() {
		completable[v] = true
	}
	for v := range cases {
		entry, ok := verbIndex.verbs[v]
		if !ok || !entry.completes || !completable[v] {
			t.Errorf("table verb %q is not in the index, not completable, or not in allColonVerbs", v)
		}
	}
	for _, v := range allColonVerbs() {
		if entry, ok := verbIndex.verbs[v]; !ok || entry.run == nil {
			t.Errorf("%q is completable but has no handler (would be 'unknown command')", v)
		}
	}
}

func TestEveryNamedCommandHasOneReachableDefinition(t *testing.T) {
	completable := map[string]bool{}
	for _, v := range allColonVerbs() {
		completable[v] = true
	}
	want := len(tableVerbs(t))
	for _, c := range verbIndex.named {
		if c.Verb == "" {
			t.Errorf("%s has no verb", c.ID)
			continue
		}
		if entry, ok := verbIndex.verbs[c.Verb]; !ok || !entry.completes || !completable[c.Verb] {
			t.Errorf("%s verb %q is not a completable verb", c.ID, c.Verb)
		}
		want++
		for _, alias := range c.Aliases {
			want++
			entry, ok := verbIndex.verbs[alias]
			if !ok || entry.completes || completable[alias] {
				t.Errorf("%s alias %q must dispatch but never complete", c.ID, alias)
			}
		}
	}
	if len(verbIndex.verbs) != want {
		t.Errorf("index has %d verbs, definitions account for %d (a verb was overwritten or is undefined)", len(verbIndex.verbs), want)
	}

	reg := command.NewRegistry()
	reg.RegisterDefaults()
	for _, c := range reg.All() {
		if c.Execute == nil {
			t.Errorf("registry command %s has no Execute", c.ID)
		}
	}
	for _, d := range llmcmd.Commands() {
		if d.Status == "" || d.Run == nil || d.Category != "LLM" {
			t.Errorf("LLM command %s is incomplete: status %q, run-nil %v, category %q", d.ID, d.Status, d.Run == nil, d.Category)
		}
	}
	removed := map[string]bool{"file.save": true, "help.keys": true, "app.setup": true, "auth.connect": true, "auth.disconnect": true, "auth.status": true}
	for _, c := range verbIndex.named {
		if removed[c.ID] {
			t.Errorf("%s is named although no verb reaches it", c.ID)
		}
	}
}

func TestColonIndexRejectsDuplicateAndEmptyVerbs(t *testing.T) {
	noop := func(*Model, string, string) tea.Cmd { return nil }
	rows := []builtinCommand{{[]string{"w"}, noop, false, "", ""}}
	reg := func(verb string, aliases ...string) command.Command {
		return command.Command{Info: command.Info{ID: "x." + verb, Verb: verb, Aliases: aliases}}
	}
	llmDefn := func(verb string) llmcmd.Command {
		return llmcmd.Command{Info: command.Info{ID: "llm." + verb, Verb: verb}}
	}
	cases := []struct {
		name string
		rows []builtinCommand
		reg  []command.Command
		llm  []llmcmd.Command
	}{
		{"builtin and registry share a verb", rows, []command.Command{reg("w")}, nil},
		{"registry alias equals an LLM verb", nil, []command.Command{reg("A", "Tighten")}, []llmcmd.Command{llmDefn("Tighten")}},
		{"empty registry verb", nil, []command.Command{reg("")}, nil},
		{"empty LLM verb", nil, nil, []llmcmd.Command{llmDefn("")}},
	}
	for _, tc := range cases {
		if _, err := buildColonIndex(tc.rows, tc.reg, tc.llm); err == nil {
			t.Errorf("%s: buildColonIndex succeeded", tc.name)
		}
	}
	if _, err := buildColonIndex(rows, []command.Command{reg("A", "a")}, []llmcmd.Command{llmDefn("B")}); err != nil {
		t.Errorf("distinct verbs rejected: %v", err)
	}
}

func TestColonParityAliasesDoNotShadowBuiltinsOrEachOther(t *testing.T) {
	cases := tableVerbs(t)
	for _, c := range verbIndex.named {
		if cases[c.Verb] {
			t.Errorf("%s verb %q is shadowed by a builtin command", c.ID, c.Verb)
		}
		for _, alias := range c.Aliases {
			if cases[alias] {
				t.Errorf("%s alias %q is shadowed by a builtin command", c.ID, alias)
			}
			if alias == c.Verb {
				t.Errorf("%s alias %q repeats its verb", c.ID, alias)
			}
			for _, v := range allColonVerbs() {
				if v == alias {
					t.Errorf("hidden alias %q leaked into completion", alias)
				}
			}
		}
	}
}

// Every builtin verb that is safe to run for real must be recognized (never the
// "unknown command" notice). Quit verbs are skipped; everything else runs on a
// fresh model with HOME/XDG_* and all LLM env redirected into temp dirs.
func TestColonParitySafeBuiltinVerbsAreRecognized(t *testing.T) {
	skip := map[string]string{
		"q": "quits", "q!": "quits", "wq": "quits", "wq!": "quits",
	}
	var verbs []string
	for v := range tableVerbs(t) {
		verbs = append(verbs, v)
	}
	sort.Strings(verbs)
	for _, verb := range verbs {
		verb := verb
		t.Run(verb, func(t *testing.T) {
			if why, ok := skip[verb]; ok {
				t.Skipf("not executed: %s", why)
			}
			isolateAppEnv(t)
			m, _, _ := openTestModel(t)
			m.notice, m.noticeIsErr = "", false
			_ = m.executeCommand(verb)
			if strings.Contains(strings.ToLower(m.notice), "unknown command") {
				t.Fatalf(":%s produced %q", verb, m.notice)
			}
		})
	}
}

func TestColonParityUnknownVerbReportsNotice(t *testing.T) {
	isolateAppEnv(t)
	m, _, _ := openTestModel(t)
	if cmd := m.executeCommand("definitelynotacommand"); cmd != nil {
		t.Fatal("unknown verb returned a command")
	}
	if !m.noticeIsErr || !strings.Contains(m.notice, "unknown command") {
		t.Fatalf("notice = %q err=%v", m.notice, m.noticeIsErr)
	}
}

func TestColonParityHiddenAliasesDispatchWithoutUnknownNotice(t *testing.T) {
	isolateAppEnv(t)
	aliases := 0
	for _, c := range verbIndex.named {
		for _, verb := range c.Aliases {
			aliases++
			m, _, _ := openTestModel(t)
			m.notice = ""
			_ = m.executeCommand(verb)
			if strings.Contains(m.notice, "unknown command") {
				t.Errorf(":%s -> %q", verb, m.notice)
			}
		}
	}
	if aliases == 0 {
		t.Fatal("no back-compat aliases are defined; :words and :compile must still dispatch")
	}
}

// executeCommand must reach every builtin verb only through the table: a verb
// special-cased in its body (e.g. `if verb == "w"`) would bypass the parity
// checks above. Assert no builtin verb appears as a string literal there.
func TestColonParityNoVerbSpecialCasedInExecuteCommand(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "commands.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	verbs := tableVerbs(t)
	found := false
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "executeCommand" {
			continue
		}
		found = true
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				if s := strings.Trim(lit.Value, "\"`"); verbs[s] {
					t.Errorf("executeCommand special-cases builtin verb %q outside the table", s)
				}
			}
			return true
		})
	}
	if !found {
		t.Fatal("executeCommand not found in commands.go")
	}
}

// :help lists exactly the commands the user can run: every completable verb
// appears, no hidden alias does, and the generated lists name each defined
// command once.
func TestHelpListsExactlyTheReachableCommands(t *testing.T) {
	isolateAppEnv(t)
	m, _, _ := openTestModel(t)
	help := m.helpText()

	// Every ":token" in the help text is a verb that exists, and every completable
	// verb is mentioned.
	re := regexp.MustCompile(`(?:^|[\s(])(:[A-Za-z][A-Za-z0-9-]*!?)`)
	mentioned := map[string]bool{}
	for _, match := range re.FindAllStringSubmatch(help, -1) {
		mentioned[strings.TrimPrefix(match[1], ":")] = true
	}
	for _, v := range allColonVerbs() {
		if !mentioned[v] {
			t.Errorf("completable verb :%s is not in :help", v)
		}
	}
	for _, c := range verbIndex.named {
		for _, alias := range c.Aliases {
			if mentioned[alias] {
				t.Errorf("hidden alias :%s is listed by :help", alias)
			}
		}
	}

	// The "All commands" list names every defined command with its description,
	// and nothing else.
	_, all, ok := strings.Cut(help, "All commands")
	if !ok {
		t.Fatal(`:help has no "All commands" section`)
	}
	lines := 0
	for _, line := range strings.Split(all, "\n") {
		if strings.HasPrefix(line, "    ") {
			lines++
		}
	}
	if lines != len(verbIndex.named) {
		t.Errorf("All commands lists %d commands, %d are defined", lines, len(verbIndex.named))
	}
	for _, c := range verbIndex.named {
		if !strings.Contains(all, fmt.Sprintf("    %-24s %s\n", c.Name, c.Description)) {
			t.Errorf("All commands is missing %q", c.Name)
		}
	}
	for _, gone := range []string{"Save File", "Help: Keybindings", "Configure LLM Provider", "Connect ChatGPT", "Disconnect ChatGPT", "ChatGPT Auth Status"} {
		if strings.Contains(help, gone) {
			t.Errorf(":help still lists %q, which no verb runs", gone)
		}
	}
}

// Every LLM command starts from its own definition: the status text, binding,
// and target all come from it.
func TestLLMCommandStartsFromItsDefinition(t *testing.T) {
	for _, d := range llmcmd.Commands() {
		t.Run(d.Verb, func(t *testing.T) {
			isolateAppEnv(t)
			m, _, _ := openTestModel(t)
			m = update(m, tea.WindowSizeMsg{Width: 140, Height: 40})
			if err := m.state.Initialize(); err != nil {
				t.Fatal(err)
			}
			m = update(m, keyRunes("v"))
			m = update(m, keyRunes("j"))

			_ = m.executeCommand(d.Verb) // the returned request is deliberately not run
			defer m.cancelLLM()

			if !m.llmReq.busy() {
				t.Fatalf(":%s did not start a request; notice=%q", d.Verb, m.notice)
			}
			if got := lastRow(m.View()); !strings.Contains(got, d.Status) {
				t.Errorf("status row = %q, want it to contain %q", got, d.Status)
			}
			if m.llmReq.operation.Binding != d.Binding {
				t.Errorf("binding = %v, want %v", m.llmReq.operation.Binding, d.Binding)
			}
			if d.Target == "" {
				if m.llmReq.operation.Target != "" {
					t.Errorf("target = %q, want none", m.llmReq.operation.Target)
				}
				if !reflect.DeepEqual(m.llmReq.targetFingerprint, fsutil.Fingerprint{}) {
					t.Errorf("target fingerprint = %+v, want none", m.llmReq.targetFingerprint)
				}
				return
			}
			want := filepath.Join(m.project.Root, filepath.FromSlash(d.Target))
			if m.llmReq.operation.Target != want {
				t.Fatalf("target = %q, want %q", m.llmReq.operation.Target, want)
			}
			fp, _ := fsutil.FileFingerprint(want)
			if !m.llmReq.targetFingerprint.Equal(fp) {
				t.Errorf("target fingerprint = %+v, want %+v", m.llmReq.targetFingerprint, fp)
			}
		})
	}
}

// The runner receives the client that is live at dispatch, not one captured when
// the definitions were built.
func TestLLMCommandRunsOnTheClientLiveAtDispatch(t *testing.T) {
	isolateAppEnv(t)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte(`{"content":[{"type":"text","text":"tightened"}]}`))
	}))
	defer srv.Close()

	m, _, _ := openTestModel(t)
	m.llmClient = llm.NewClient(config.LLMConfig{Provider: config.ProviderAnthropic, APIKey: "k", Endpoint: srv.URL})
	m = update(m, keyRunes("v"))
	m = update(m, keyRunes("e"))

	cmd := m.executeCommand("Tighten")
	if cmd == nil {
		t.Fatalf(":Tighten returned no command; notice=%q", m.notice)
	}
	batch, ok := cmd().(tea.BatchMsg)
	if !ok || len(batch) == 0 {
		t.Fatalf("command result is not a batch")
	}
	resp, ok := batch[0]().(llmcmd.ResponseMsg)
	if !ok {
		t.Fatalf("request did not produce a ResponseMsg")
	}
	if hits.Load() != 1 || resp.Result.ProposedText != "tightened" {
		t.Fatalf("server hits = %d, proposed = %q (result %+v)", hits.Load(), resp.Result.ProposedText, resp.Result)
	}
}

// A builtin row's own help text is what :help shows for it: a row added to the
// table appears in :help without touching help.go.
func TestHelpRendersBuiltinRowHelp(t *testing.T) {
	isolateAppEnv(t)
	m, _, _ := openTestModel(t)
	noop := func(*Model, string, string) tea.Cmd { return nil }
	rows := append([]builtinCommand{{[]string{"zzprobe"}, noop, false, "  :zzprobe     probe help line", ""}}, builtinCommands...)
	idx, err := buildColonIndex(rows, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	saved := verbIndex
	verbIndex = idx
	t.Cleanup(func() { verbIndex = saved })
	if help := m.helpText(); !strings.Contains(help, "  :zzprobe     probe help line\n") {
		t.Errorf(":help does not show the help of a builtin row:\n%s", help)
	}
}

// Every builtin verb is documented in :help. A :help line may name several
// rows' verbs and sit on one of them (the others carry empty help), so a verb
// must be named by some row's help, not necessarily its own.
func TestEveryBuiltinVerbIsNamedInRowHelp(t *testing.T) {
	var all strings.Builder
	for _, bc := range builtinCommands {
		all.WriteString(bc.help + "\n")
	}
	for _, bc := range builtinCommands {
		for _, v := range bc.verbs {
			if !regexp.MustCompile(`(?:^|[\s(/])` + regexp.QuoteMeta(":"+v) + `(?:$|[\s/])`).MatchString(all.String()) {
				t.Errorf("no builtin row's help names :%s (row %v)", v, bc.verbs)
			}
		}
	}
}

// The ": commands" section of :help keeps its two-column wording and order. A
// change here is a change to what the user reads, so it must be deliberate.
func TestHelpCommandsSectionKeepsItsWording(t *testing.T) {
	isolateAppEnv(t)
	m, _, _ := openTestModel(t)
	help := m.helpText()
	start := strings.Index(help, "\n: commands\n")
	end := strings.Index(help, "\n\nLLM auth\n")
	if start < 0 || end < start {
		t.Fatalf(":help has no ': commands' section:\n%s", help)
	}
	got := help[start+1 : end]
	const want = `: commands
  :w [path]    save (path = save-as)     :w! overwrite changed/existing target
  :q :q!       quit / force quit         :wq :wq! save and quit
  :help        this screen               :setup   configure API-key provider
  :setup!      change provider or key when a config file exists
  :connect openai  browser ChatGPT OAuth login   :connect openai --device  device login
  :auth        show local ChatGPT auth status     :disconnect  delete local auth store
  :model [id]  show / switch model       :search <text>  search all chapters
  :replace old/new  replace across chapters (confirm first)
  :note <text>  attach a note to the Visual selection   :notes [open|resolved|orphans]
  :note-edit N text   :note-resolve N   :note-delete N   :notes-project [filter]
  :ChapterRename name   :ChapterReorder N   :ChapterInsert N name
  :ChapterDuplicate [name]   :ChapterArchive   :ChapterTrash   :ChapterRestore path
  :ShowChapters / :ShowState / :ShowOutline  open a left-pane navigator
  :ToggleNav / :panes  hide/show navigator   :DistractionFree  editor-only canvas
  :navwidth N / :resultswidth N  resize panes (persisted per project)
  :notifications inspect persistent failure  :ack acknowledge it
  :recover     restore crash-recovered changes   :discard  delete them
  Tab / Shift+Tab  cycle command-name completions
  Prompt editing: Left/Right Home/End Delete Ctrl+W; Up/Down command history; path Tab completion
  Navigator j/k/g/G only move selection; Enter opens. Too-small mode blocks hidden actions.
  From Visual mode ":" keeps the selection — run :Tighten, :Expand, :AddCharacter, :note, …
  :Continuity aborts on unreadable state and reports checked/omitted state entries.
  :ExtractState proposals: y apply all, n discard all, or ":" from the results pane
  (only while proposals are pending; just these, :w and :q run there):
  :proposal-review N   :proposal-accept N   :proposal-edit N text   :proposal-merge N
  :proposal-skip N     :proposals  show the list again
  In a review: y accept it, n skip it, Esc or q back to the list (nothing is discarded).`
	if got != want {
		t.Errorf("': commands' section of :help changed.\ngot:\n%s\nwant:\n%s", got, want)
	}
}
