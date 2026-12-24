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

func TestRenderAgentSystemPrompt_FullContextAndHistory(t *testing.T) {
	prompt, err := templates.RenderAgentSystemPrompt(templates.AgentSystemData{
		OS:           "linux",
		Workdir:      "/home/user/project",
		ActiveWindow: "Firefox - GitHub",
		Clipboard:    "git status",
		StepNumber:   3,
		MaxSteps:     15,
		History: []templates.HistoryStep{
			{
				Step:        1,
				Action:      "shell",
				Status:      "Checking git status",
				Thought:     "Inspect repository state via shell first",
				Observation: "On branch main",
			},
			{
				Step:    2,
				Action:  "browser_click",
				Status:  "Clicking merge button",
				Thought: "Click the merge pull request button",
				Error:   "selector not found: #merge-btn",
			},
		},
	})
	if err != nil {
		t.Fatalf("unexpected error rendering full agent_system.tmpl: %v", err)
	}

	expectedSubstrings := []string{
		"observe_screen",
		"AT-SPI",
		"Target OS: linux",
		"Working Directory: /home/user/project",
		"Active Window: Firefox - GitHub",
		"Clipboard: git status",
		"Step: 3 / 15",
		"Step 1: action=shell",
		`observation="On branch main"`,
		"Step 2: action=browser_click",
		`error="selector not found: #merge-btn"`,
	}
	for _, want := range expectedSubstrings {
		if !strings.Contains(prompt, want) {
			t.Errorf("expected prompt to contain %q, got:\n%s", want, prompt)
		}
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
	if parsed["additionalProperties"] != false {
		t.Errorf("expected additionalProperties=false, got: %v", parsed["additionalProperties"])
	}

	required, ok := parsed["required"].([]any)
	if !ok {
		t.Fatalf("expected required array, got %T", parsed["required"])
	}
	reqSet := make(map[string]bool, len(required))
	for _, item := range required {
		if s, isStr := item.(string); isStr {
			reqSet[s] = true
		}
	}
	for _, wantReq := range []string{"thought", "status", "action"} {
		if !reqSet[wantReq] {
			t.Errorf("expected %q in required fields, got %v", wantReq, required)
		}
	}

	props, ok := parsed["properties"].(map[string]any)
	if !ok {
		t.Fatalf("expected properties object, got %T", parsed["properties"])
	}
	for _, wantProp := range []string{"thought", "status", "action", "x", "y", "dx", "dy", "text", "command", "url", "selector", "keys"} {
		if _, exists := props[wantProp]; !exists {
			t.Errorf("expected property %q in schema", wantProp)
		}
	}

	actionProp, ok := props["action"].(map[string]any)
	if !ok {
		t.Fatalf("expected action property object, got %T", props["action"])
	}
	enumRaw, ok := actionProp["enum"].([]any)
	if !ok {
		t.Fatalf("expected action enum array, got %T", actionProp["enum"])
	}
	enumSet := make(map[string]bool, len(enumRaw))
	for _, item := range enumRaw {
		if s, isStr := item.(string); isStr {
			enumSet[s] = true
		}
	}
	wantActions := []string{
		"click", "type", "hotkey", "scroll", "shell",
		"browser_open", "browser_click", "browser_type",
		"observe_screen", "wait", "respond", "done",
	}
	for _, wantAct := range wantActions {
		if !enumSet[wantAct] {
			t.Errorf("expected action enum to include %q", wantAct)
		}
	}
}

func TestLoadSchema_NotFound(t *testing.T) {
	if _, err := templates.LoadSchema("nonexistent"); err == nil {
		t.Fatal("expected error for nonexistent schema, got nil")
	}
}

func TestRenderSkillDistillPrompt(t *testing.T) {
	prompt, err := templates.RenderSkillDistillPrompt(templates.SkillDistillData{
		Instruction: "check PR status and summarize",
		History: []templates.HistoryStep{
			{Step: 1, Action: "shell", Observation: "PR #42 open"},
			{Step: 2, Action: "respond", Status: "Summarizing PR"},
		},
	})
	if err != nil {
		t.Fatalf("unexpected error rendering skill_distill.tmpl: %v", err)
	}
	for _, want := range []string{"SKILL.md", "name:", "description:", "check PR status and summarize", "PR #42 open"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("expected prompt to contain %q, got:\n%s", want, prompt)
		}
	}
}
