package agent

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IlucielI/computer-voice-agent/internal/constants"
)

type spyHUD struct {
	mu       sync.Mutex
	states   []constants.AgentState
	messages []string
}

func (h *spyHUD) SetState(state constants.AgentState, message string) {
	h.mu.Lock()
	h.states = append(h.states, state)
	h.messages = append(h.messages, message)
	h.mu.Unlock()
}

func (h *spyHUD) snapshot() ([]constants.AgentState, []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]constants.AgentState(nil), h.states...), append([]string(nil), h.messages...)
}

func TestBackgroundTaskManager_SpawnListWaitAndNotify(t *testing.T) {
	hud := &spyHUD{}
	var ttsMu sync.Mutex
	var spoken []string

	mgr := NewBackgroundTaskManager(hud, func(_ context.Context, text string) {
		ttsMu.Lock()
		spoken = append(spoken, text)
		ttsMu.Unlock()
	})

	var completed []BackgroundTask
	var compMu sync.Mutex
	mgr.SetOnComplete(func(task BackgroundTask) {
		compMu.Lock()
		completed = append(completed, task)
		compMu.Unlock()
	})

	gate := make(chan struct{})
	id1 := mgr.Spawn(context.Background(), "run tests", func(ctx context.Context) error {
		<-gate
		return nil
	})
	id2 := mgr.Spawn(context.Background(), "deploy check", func(_ context.Context) error {
		return errors.New("connection refused")
	})

	if id1 == "" || id2 == "" || id1 == id2 {
		t.Fatalf("unexpected task IDs: %q, %q", id1, id2)
	}

	// Ensure Spawn is non-blocking while task 1 is still gated.
	runningFound := false
	for _, task := range mgr.List() {
		if task.ID == id1 && task.Status == constants.BackgroundStatusRunning {
			runningFound = true
		}
	}
	if !runningFound {
		t.Fatal("expected task 1 to be running before gate closes")
	}

	close(gate)
	mgr.Wait()

	tasks := mgr.List()
	if len(tasks) != 2 {
		t.Fatalf("expected 2 tasks, got %d", len(tasks))
	}
	if tasks[0].Status != constants.BackgroundStatusCompleted {
		t.Fatalf("expected task 1 completed, got %s", tasks[0].Status)
	}
	if tasks[1].Status != constants.BackgroundStatusFailed {
		t.Fatalf("expected task 2 failed, got %s", tasks[1].Status)
	}

	states, msgs := hud.snapshot()
	if len(states) != 2 || len(msgs) != 2 {
		t.Fatalf("expected 2 HUD notifications, got %d states / %d msgs", len(states), len(msgs))
	}

	ttsMu.Lock()
	spokenCount := len(spoken)
	ttsMu.Unlock()
	if spokenCount != 2 {
		t.Fatalf("expected 2 TTS notifications, got %d", spokenCount)
	}

	compMu.Lock()
	compCount := len(completed)
	compMu.Unlock()
	if compCount != 2 {
		t.Fatalf("expected 2 completion callbacks, got %d", compCount)
	}
}

func TestBackgroundTaskManager_CancelAll(t *testing.T) {
	hud := &spyHUD{}
	var ttsCalled int
	mgr := NewBackgroundTaskManager(hud, func(_ context.Context, _ string) {
		ttsCalled++
	})

	started := make(chan struct{})
	mgr.Spawn(context.Background(), "long job", func(ctx context.Context) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	})

	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for task to start")
	}

	mgr.CancelAll()
	mgr.Wait()

	tasks := mgr.List()
	if len(tasks) != 1 || tasks[0].Status != constants.BackgroundStatusCanceled {
		t.Fatalf("expected canceled task, got %+v", tasks)
	}
	if !strings.Contains(tasks[0].Error, "canceled") {
		t.Fatalf("expected canceled error message, got %q", tasks[0].Error)
	}
	if ttsCalled != 0 {
		t.Fatalf("expected no TTS notification on canceled task, got %d", ttsCalled)
	}
}
