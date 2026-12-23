package main

import (
	"os"
	"strings"
	"testing"
)

// docs/agent-setup.md shows the same prompt -agent-prompt prints (with the
// docs ref rendered as main), so the two cannot drift.
func TestAgentPromptMatchesDocs(t *testing.T) {
	doc, err := os.ReadFile("../../docs/agent-setup.md")
	if err != nil {
		t.Fatal(err)
	}
	want := renderAgentPrompt("dev")
	if !strings.Contains(string(doc), "```text\n"+want+"```") {
		t.Fatal("docs/agent-setup.md does not contain the current agent prompt; copy cmd/phronesis/agent_prompt.md into its ```text block with {{DOCS_REF}} replaced by main")
	}
	if strings.Contains(want, "{{") {
		t.Fatal("rendered prompt still has a placeholder")
	}
	if !strings.Contains(renderAgentPrompt("0.1.2"), "/dhanesh/phronesis/v0.1.2/docs/admin-guide.md") {
		t.Fatal("release builds should pin doc links to their tag")
	}
}
