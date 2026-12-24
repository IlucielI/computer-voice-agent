package ui

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/IlucielI/computer-voice-agent/internal/constants"
)

func TestStateHUD_AutoFadeVisibility(t *testing.T) {
	var events []HUDStateSnapshot
	hud := NewStateHUD(func(snap HUDStateSnapshot) {
		events = append(events, snap)
	})

	initial := hud.Snapshot()
	if initial.State != constants.StateIdle || initial.Visible {
		t.Fatalf("expected initial state idle and hidden, got %+v", initial)
	}

	activeStates := []constants.AgentState{
		constants.StateListening,
		constants.StateThinking,
		constants.StateActing,
		constants.StateSpeaking,
	}

	for _, st := range activeStates {
		hud.SetState(st, "working")
		snap := hud.Snapshot()
		if snap.State != st || !snap.Visible || snap.Message != "working" {
			t.Fatalf("expected visible state %s, got %+v", st, snap)
		}
		if snap.UpdatedAt.IsZero() {
			t.Fatalf("expected non-zero UpdatedAt for state %s", st)
		}
	}

	hud.SetState(constants.StateIdle, "Stopped")
	idle := hud.Snapshot()
	if idle.State != constants.StateIdle || idle.Visible || idle.Message != "Stopped" {
		t.Fatalf("expected hidden StateIdle, got %+v", idle)
	}

	if len(events) != len(activeStates)+1 {
		t.Fatalf("expected %d change events, got %d", len(activeStates)+1, len(events))
	}
}

func TestStateHUD_SetMuted(t *testing.T) {
	hud := NewStateHUD()
	before := hud.Snapshot().UpdatedAt
	time.Sleep(time.Millisecond)

	hud.SetMuted(true)
	snap := hud.Snapshot()
	if !snap.Muted {
		t.Fatal("expected Muted=true")
	}
	if !snap.UpdatedAt.After(before) {
		t.Fatal("expected UpdatedAt to advance on SetMuted")
	}

	hud.SetMuted(false)
	if hud.Snapshot().Muted {
		t.Fatal("expected Muted=false")
	}
}

func TestConsoleHUD_RunAndOutput(t *testing.T) {
	var buf bytes.Buffer
	hud := NewConsoleHUD(&buf)

	hud.SetState(constants.StateListening, "Listening...")
	hud.SetMuted(true)
	hud.SetState(constants.StateIdle, "")

	out := buf.String()
	if !strings.Contains(out, "state=listening visible=true") {
		t.Fatalf("expected listening output, got %q", out)
	}
	if !strings.Contains(out, "muted=true") {
		t.Fatalf("expected muted output, got %q", out)
	}
	if !strings.Contains(out, "state=idle visible=false") {
		t.Fatalf("expected idle output, got %q", out)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := hud.Run(ctx); err != nil {
		t.Fatalf("ConsoleHUD.Run returned unexpected error: %v", err)
	}
}

func TestEmbeddedHUDAssets(t *testing.T) {
	data, err := Assets.ReadFile("assets/index.html")
	if err != nil {
		t.Fatalf("failed to read embedded index.html: %v", err)
	}
	html := string(data)
	if !strings.Contains(html, "hud:state") || !strings.Contains(html, "pointer-events: none") {
		t.Fatalf("embedded index.html missing expected HUD markers")
	}
}
