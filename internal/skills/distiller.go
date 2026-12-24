package skills

import (
	"context"
	"fmt"
	"strings"

	"github.com/IlucielI/computer-voice-agent/internal/constants"
	"github.com/IlucielI/computer-voice-agent/internal/templates"
)

// ShouldAutoDistill reports whether a completed workflow merits automatic SKILL.md creation:
// either it took at least DefaultSkillAutoDistillMinSteps steps or recovered from an earlier error.
func ShouldAutoDistill(history []templates.HistoryStep) bool {
	if len(history) >= constants.DefaultSkillAutoDistillMinSteps {
		return true
	}

	sawError := false
	for _, step := range history {
		hasErr := strings.TrimSpace(step.Error) != ""
		if hasErr {
			sawError = true
			continue
		}
		if sawError {
			return true
		}
	}
	return false
}

// AutoDistill evaluates whether history qualifies for distillation, asks the LLM to synthesize
// a SKILL.md using skill_distill.tmpl, saves it to disk, and indexes it into memory.Store.
// It returns (skill, true, nil) when distilled, or (Skill{}, false, nil) when threshold is not met.
func (m *Manager) AutoDistill(ctx context.Context, instruction string, history []templates.HistoryStep) (Skill, bool, error) {
	if err := ctx.Err(); err != nil {
		return Skill{}, false, err
	}
	if !ShouldAutoDistill(history) {
		return Skill{}, false, nil
	}
	if m.llm == nil {
		return Skill{}, false, fmt.Errorf("llm client not configured for skill distillation")
	}

	prompt, err := templates.RenderSkillDistillPrompt(templates.SkillDistillData{
		Instruction: strings.TrimSpace(instruction),
		History:     history,
	})
	if err != nil {
		return Skill{}, false, err
	}

	raw, err := m.llm.Plan(ctx, "", prompt, nil)
	if err != nil {
		return Skill{}, false, fmt.Errorf("distill skill via llm: %w", err)
	}

	cleaned := stripCodeFence(raw)
	parsed, err := ParseSkill("", cleaned)
	if err != nil {
		return Skill{}, false, fmt.Errorf("parse distilled skill: %w", err)
	}

	slug := Slugify(parsed.Name)
	if slug == "" {
		slug = Slugify(instruction)
	}
	if slug == "" {
		slug = constants.DefaultDistilledSkillSlug
	}

	saved, err := m.SaveSkill(ctx, slug, cleaned)
	if err != nil {
		return Skill{}, false, err
	}
	return saved, true, nil
}

func stripCodeFence(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "```") {
		return trimmed
	}

	firstNewline := strings.IndexByte(trimmed, '\n')
	if firstNewline < 0 {
		return trimmed
	}
	inner := trimmed[firstNewline+1:]
	if lastFence := strings.LastIndex(inner, "```"); lastFence >= 0 {
		inner = inner[:lastFence]
	}
	return strings.TrimSpace(inner)
}
