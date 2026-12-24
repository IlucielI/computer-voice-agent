package constants

// Skill management and persona defaults.
const (
	DefaultSkillsDir                = "~/.config/computer-voice-agent/skills"
	SkillFileName                   = "SKILL.md"
	DefaultSkillAutoDistillMinSteps = 4
	SkillMemoryTagPrefix            = "skill:"
	DefaultDistilledSkillSlug       = "distilled-skill"
	DefaultSkillAddTimeoutSeconds   = 60
)

// Supported agent persona identifiers.
const (
	PersonaCoding  = "coding"
	PersonaWork    = "work"
	PersonaCasual  = "casual"
	DefaultPersona = PersonaCoding
)

// Proactive scheduler defaults.
const (
	DefaultSchedulerDBPath      = "~/.local/share/computer-voice-agent/scheduler.db"
	DefaultSchedulerTickSeconds = 1
)
