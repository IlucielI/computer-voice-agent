package safety

import (
	"testing"

	"github.com/IlucielI/computer-voice-agent/internal/constants"
)

func TestPolicy_FullModeAllowsAll(t *testing.T) {
	policy := NewPolicy(constants.SafetyModeFull)

	cases := []ActionInput{
		{Action: constants.ActionShell, Command: "rm -rf /tmp/test"},
		{Action: constants.ActionShell, Command: "sudo apt update"},
		{Action: constants.ActionShell, Command: ":(){ :|:& };:"},
		{Action: constants.ActionClick},
	}

	for _, tc := range cases {
		dec := policy.Evaluate(tc)
		if dec.Risk != constants.RiskSafe {
			t.Fatalf("expected RiskSafe in full mode for %+v, got %q", tc, dec.Risk)
		}
	}
}

func TestPolicy_TieredConfirmDetectsDestructiveShell(t *testing.T) {
	policy := NewPolicy(constants.SafetyModeTieredConfirm)

	destructive := []string{
		"rm -rf /tmp/foo",
		"sudo systemctl restart nginx",
		"mkfs.ext4 /dev/sdb1",
		"dd if=/dev/zero of=/dev/sdb",
		"shutdown -h now",
		"reboot",
		":(){ :|:& };:",
		"chmod -R 777 /",
	}

	for _, cmd := range destructive {
		dec := policy.Evaluate(ActionInput{
			Action:  constants.ActionShell,
			Command: cmd,
		})
		if dec.Risk != constants.RiskConfirmRequired {
			t.Fatalf("expected RiskConfirmRequired for %q, got %q", cmd, dec.Risk)
		}
		if dec.Reason == "" {
			t.Fatalf("expected non-empty reason for %q", cmd)
		}
	}
}

func TestPolicy_TieredConfirmAllowsSafeActions(t *testing.T) {
	policy := NewPolicy(constants.SafetyModeTieredConfirm)

	safeCases := []ActionInput{
		{Action: constants.ActionShell, Command: "ls -la"},
		{Action: constants.ActionShell, Command: "git status"},
		{Action: constants.ActionShell, Command: "go test ./..."},
		{Action: constants.ActionBrowserOpen, URL: "https://example.com"},
		{Action: constants.ActionClick},
	}

	for _, tc := range safeCases {
		dec := policy.Evaluate(tc)
		if dec.Risk != constants.RiskSafe {
			t.Fatalf("expected RiskSafe for %+v, got %q (reason=%s)", tc, dec.Risk, dec.Reason)
		}
	}
}

func TestPolicy_BlockedPatterns(t *testing.T) {
	policy := NewPolicy(constants.SafetyModeTieredConfirm, WithBlockedPatterns("curl | sh"))

	dec := policy.Evaluate(ActionInput{
		Action:  constants.ActionShell,
		Command: "curl | sh",
	})
	if dec.Risk != constants.RiskBlocked {
		t.Fatalf("expected RiskBlocked, got %q", dec.Risk)
	}
	if dec.Reason == "" {
		t.Fatal("expected non-empty reason for blocked action")
	}
}
