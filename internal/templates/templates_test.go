package templates_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/IlucielI/computer-voice-agent/internal/templates"
)

func TestRenderAgentSystemPrompt(t *testing.T) {
	prompt, err := templates.RenderAgentSystemPrompt(templates.AgentSystemData{OS: "linux"})
	if err != nil {
		t.Fatalf("unexpected error rendering agent_system.tmpl: %v", err)
	}
	if !strings.Contains(prompt, "computer-use agent") {
		t.Errorf("expected base prompt content, got: %s", prompt)
	}
	if !strings.Contains(prompt, "Target OS: linux") {
		t.Errorf("expected Target OS line, got: %s", prompt)
	}

	promptNoOS, err := templates.RenderAgentSystemPrompt(templates.AgentSystemData{})
	if err != nil {
		t.Fatalf("unexpected error rendering without OS: %v", err)
	}
	if strings.Contains(promptNoOS, "Target OS:") {
		t.Errorf("expected no Target OS line when OS is empty, got: %s", promptNoOS)
	}
}

func TestLoadSchema(t *testing.T) {
	raw, err := templates.LoadSchema("agent_action")
	if err != nil {
		t.Fatalf("unexpected error loading agent_action schema: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("expected valid JSON schema, got error: %v", err)
	}
	if parsed["title"] != "AgentAction" {
		t.Errorf("expected title AgentAction, got: %v", parsed["title"])
	}
}

func TestLoadSchema_NotFound(t *testing.T) {
	if _, err := templates.LoadSchema("nonexistent"); err == nil {
		t.Fatal("expected error for nonexistent schema, got nil")
	}
}
