// Package templates loads and renders embedded prompt templates and JSON schemas.
package templates

import (
	"bytes"
	"embed"
	"fmt"
	"path"
	"strings"
	"text/template"
)

//go:embed prompts/*.tmpl
var promptFS embed.FS

//go:embed schemas/*.json
var schemaFS embed.FS

var parsedPrompts = template.Must(template.ParseFS(promptFS, "prompts/*.tmpl"))

// HistoryStep records a single completed ReAct step for prompt context.
type HistoryStep struct {
	Step        int
	Action      string
	Status      string
	Thought     string
	Observation string
	Error       string
}

// AgentSystemData holds optional context parameters for agent_system.tmpl.
type AgentSystemData struct {
	OS           string
	Workdir      string
	ActiveWindow string
	Clipboard    string
	StepNumber   int
	MaxSteps     int
	Memories     []string
	History      []HistoryStep
}

// RenderAgentSystemPrompt renders the control-plane system prompt template.
func RenderAgentSystemPrompt(data AgentSystemData) (string, error) {
	var buf bytes.Buffer
	if err := parsedPrompts.ExecuteTemplate(&buf, "agent_system.tmpl", data); err != nil {
		return "", fmt.Errorf("execute agent_system.tmpl: %w", err)
	}
	return strings.TrimSpace(buf.String()), nil
}

// LoadSchema reads an embedded JSON schema file from internal/templates/schemas/.
func LoadSchema(name string) ([]byte, error) {
	clean := path.Base(strings.TrimSpace(name))
	if clean == "." || clean == "/" || clean == "" {
		return nil, fmt.Errorf("invalid schema name: %q", name)
	}
	if !strings.HasSuffix(clean, ".json") {
		clean += ".json"
	}
	data, err := schemaFS.ReadFile(path.Join("schemas", clean))
	if err != nil {
		return nil, fmt.Errorf("read schema %s: %w", clean, err)
	}
	return data, nil
}
