// Package llmcmd owns the LLM commands. Commands returns each definition (its
// command.Info, status text, Binding, project-relative Target, and a runner that
// receives the live client). The package builds the prompts and fences untrusted
// text, budgets the continuity check, parses state proposals, waits on streams
// (WaitForStream), and formats usage and failure lines. It imports llm and
// command.
package llmcmd
