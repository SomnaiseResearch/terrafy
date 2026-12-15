package agent

import (
	"strings"
	"testing"
)

// TestMainCloudInPrompt: a main cloud set by the user tells the model to
// build for it instead of asking which cloud; unset, nothing is said.
func TestMainCloudInPrompt(t *testing.T) {
	text := func(in PromptInput) string {
		var b strings.Builder
		for _, s := range BuildSystem(in) {
			b.WriteString(s.Text)
		}
		return b.String()
	}
	if got := text(PromptInput{MainCloud: "Azure"}); !strings.Contains(got, "Main cloud: Azure") || !strings.Contains(got, "without asking which cloud") {
		t.Fatal("the main cloud is missing from the prompt")
	}
	if strings.Contains(text(PromptInput{}), "Main cloud") {
		t.Fatal("the prompt names a main cloud that was not set")
	}
}
