package app

// promptKind is the single root input mode, held in Model.prompt.kind and
// changed only through setPrompt. promptConnect is never stored: it is derived
// from connect state by activePrompt.
type promptKind uint8

const (
	promptNone promptKind = iota
	promptCommand
	promptSearch
	promptChapter
	promptStateName
	promptCategory
	promptPath
	promptSetup
	promptConnect
)

func (m *Model) setPrompt(kind promptKind) {
	m.prompt.kind = kind
	if kind != promptCommand {
		m.prompt.fromResults = false
	}
}

// activePrompt reports which prompt owns keyboard input. It is a pure getter.
// The connect picker is derived from connect state rather than stored, so it
// can never go stale when the connect flow ends.
func (m *Model) activePrompt() promptKind {
	if m.prompt.kind != promptNone && m.prompt.kind != promptConnect {
		return m.prompt.kind
	}
	if m.connect.prompting() {
		return promptConnect
	}
	return promptNone
}
