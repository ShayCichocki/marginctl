package llmcmd

import (
	"strings"

	"github.com/ShayCichocki/marginctl/internal/llm"
)

// FailureLine is the one line shown for a failed LLM call, for a one-shot result
// and a stream's terminal error alike: the ErrorLabel, then the error's text with
// what the label already says removed (wrapped context errors, sentinel messages,
// "request failed:" prefixes). A failure with nothing left to add is the label alone.
func FailureLine(err error, text string) string {
	label := ErrorLabel(err)
	if label == "" {
		return text
	}
	detail := strings.TrimSpace(text)
	for _, noise := range []string{": context deadline exceeded", ": context canceled"} {
		detail = strings.TrimSuffix(detail, noise)
	}
	switch detail {
	case "context deadline exceeded", "context canceled":
		detail = ""
	}
	joiner := ": "
	switch label {
	case "Timed out":
		detail = strings.TrimSpace(strings.TrimPrefix(detail, "LLM request timed out"))
		if strings.HasPrefix(detail, "after ") {
			joiner = " "
		}
	case "Refused":
		detail = strings.Replace(detail, llm.ErrRefused.Error(), "", 1)
	case "Truncated":
		detail = strings.Replace(detail, llm.ErrTruncated.Error(), "the output limit was reached; try again with less text", 1)
	case "Incomplete response":
		detail = strings.TrimPrefix(detail, llm.ErrStreamProtocol.Error())
	case "Provider failed":
		detail = strings.TrimPrefix(detail, llm.ErrStreamProvider.Error())
	case "Request failed":
		detail = strings.TrimPrefix(detail, "request failed: ")
	}
	detail = strings.Trim(detail, ": ")
	if detail == "" {
		return label
	}
	return label + joiner + detail
}
