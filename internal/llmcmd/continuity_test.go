package llmcmd

import (
	"context"
	"strings"
	"testing"

	"github.com/ShayCichocki/marginctl/internal/command"
	"github.com/ShayCichocki/marginctl/internal/config"
	"github.com/ShayCichocki/marginctl/internal/llm"
)

func TestContinuityFailsClosedOnStateReadError(t *testing.T) {
	c := llm.NewClient(testConfig())
	root := t.TempDir()
	ctx := &command.Context{ProjectRoot: root, StateFilePaths: map[string]string{"characters/ada": root + "/state/characters/missing.md"}}
	msg := definition(t, "llm.continuity").Run(c, ctx, context.Background())().(ResponseMsg)
	if msg.Result.Type != command.ResultError || !strings.Contains(msg.Result.Content, "characters/ada") {
		t.Fatalf("result = %#v", msg.Result)
	}
}

func testConfig() config.LLMConfig {
	return config.LLMConfig{Provider: config.ProviderAnthropic, APIKey: "test-key"}
}
