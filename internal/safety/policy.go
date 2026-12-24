// Package safety implements tiered action risk classification for the agent orchestrator.
package safety

import (
	"strings"

	"github.com/IlucielI/computer-voice-agent/internal/constants"
)

// ActionInput describes a planned action to evaluate against a safety policy.
type ActionInput struct {
	Action  constants.ActionType
	Command string
	URL     string
	Text    string
}

// Decision is the outcome of evaluating an action.
type Decision struct {
	Risk   constants.RiskLevel
	Reason string
}

// Evaluator classifies planned actions into risk tiers.
type Evaluator interface {
	Evaluate(input ActionInput) Decision
}

type patternRule struct {
	pattern string
	reason  string
}

var defaultConfirmShellRules = []patternRule{
	{pattern: "rm -rf", reason: "recursive forced deletion (rm -rf)"},
	{pattern: "sudo ", reason: "privileged command execution (sudo)"},
	{pattern: "mkfs", reason: "filesystem formatting (mkfs)"},
	{pattern: "dd ", reason: "raw disk/block write (dd)"},
	{pattern: "shutdown", reason: "system shutdown"},
	{pattern: "reboot", reason: "system reboot"},
	{pattern: ":(){", reason: "fork bomb pattern (:(){)"},
	{pattern: "chmod -r 777 /", reason: "recursive world-writable root permissions (chmod -R 777 /)"},
}

// PolicyOption configures optional Policy behavior.
type PolicyOption func(*Policy)

// WithBlockedPatterns adds shell substrings that are unconditionally blocked in tiered_confirm mode.
func WithBlockedPatterns(patterns ...string) PolicyOption {
	return func(p *Policy) {
		for _, pat := range patterns {
			trimmed := strings.ToLower(strings.TrimSpace(pat))
			if trimmed != "" {
				p.blockedPatterns = append(p.blockedPatterns, trimmed)
			}
		}
	}
}

// Policy implements Evaluator using SafetyModeFull or SafetyModeTieredConfirm.
type Policy struct {
	mode            constants.SafetyMode
	confirmRules    []patternRule
	blockedPatterns []string
}

// NewPolicy creates a Policy for the given safety mode.
func NewPolicy(mode constants.SafetyMode, opts ...PolicyOption) *Policy {
	if mode == "" {
		mode = constants.SafetyModeFull
	}
	p := &Policy{
		mode:         mode,
		confirmRules: defaultConfirmShellRules,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(p)
		}
	}
	return p
}

// Evaluate classifies input into RiskSafe, RiskConfirmRequired, or RiskBlocked.
func (p *Policy) Evaluate(input ActionInput) Decision {
	if p.mode != constants.SafetyModeTieredConfirm {
		return Decision{Risk: constants.RiskSafe}
	}
	if input.Action != constants.ActionShell {
		return Decision{Risk: constants.RiskSafe}
	}

	normalized := normalizeCommand(input.Command)
	if normalized == "" {
		return Decision{Risk: constants.RiskSafe}
	}

	for _, pat := range p.blockedPatterns {
		if strings.Contains(normalized, pat) {
			return Decision{
				Risk:   constants.RiskBlocked,
				Reason: "blocked shell pattern: " + pat,
			}
		}
	}

	for _, rule := range p.confirmRules {
		if strings.Contains(normalized, rule.pattern) {
			return Decision{
				Risk:   constants.RiskConfirmRequired,
				Reason: rule.reason,
			}
		}
	}

	return Decision{Risk: constants.RiskSafe}
}

func normalizeCommand(cmd string) string {
	fields := strings.Fields(strings.ToLower(cmd))
	if len(fields) == 0 {
		return ""
	}
	joined := strings.Join(fields, " ")
	if strings.HasSuffix(cmd, " ") {
		return joined + " "
	}
	return joined
}
