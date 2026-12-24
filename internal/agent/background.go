package agent

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IlucielI/computer-voice-agent/internal/constants"
	"github.com/IlucielI/computer-voice-agent/internal/ui"
)

const backgroundNotifyTimeout = 15 * time.Second

// BackgroundTask represents an asynchronous task managed by BackgroundTaskManager.
type BackgroundTask struct {
	ID          string                         `json:"id"`
	Name        string                         `json:"name"`
	Status      constants.BackgroundTaskStatus `json:"status"`
	StartedAt   time.Time                      `json:"started_at"`
	CompletedAt time.Time                      `json:"completed_at,omitempty"`
	Error       string                         `json:"error,omitempty"`
}

// BackgroundTaskManager runs non-blocking background tasks and emits HUD + TTS notifications on completion.
type BackgroundTaskManager struct {
	hud        ui.HUD
	notifyTTS  func(ctx context.Context, text string)
	onComplete func(BackgroundTask)

	seq     atomic.Uint64
	mu      sync.Mutex
	tasks   map[string]BackgroundTask
	cancels map[string]context.CancelFunc
	wg      sync.WaitGroup
}

// NewBackgroundTaskManager creates a BackgroundTaskManager with optional HUD and TTS completion callbacks.
func NewBackgroundTaskManager(hud ui.HUD, notifyTTS func(ctx context.Context, text string)) *BackgroundTaskManager {
	return &BackgroundTaskManager{
		hud:       hud,
		notifyTTS: notifyTTS,
		tasks:     make(map[string]BackgroundTask),
		cancels:   make(map[string]context.CancelFunc),
	}
}

// SetOnComplete registers an optional callback invoked whenever a background task finishes.
func (m *BackgroundTaskManager) SetOnComplete(fn func(BackgroundTask)) {
	m.mu.Lock()
	m.onComplete = fn
	m.mu.Unlock()
}

// Spawn launches fn in a background goroutine without blocking the caller and returns its task ID.
func (m *BackgroundTaskManager) Spawn(parentCtx context.Context, name string, fn func(ctx context.Context) error) string {
	if parentCtx == nil {
		parentCtx = context.Background()
	}

	taskID := fmt.Sprintf("bg-%d", m.seq.Add(1))
	trimmedName := strings.TrimSpace(name)
	if trimmedName == "" {
		trimmedName = taskID
	}

	taskCtx, cancel := context.WithCancel(parentCtx)
	task := BackgroundTask{
		ID:        taskID,
		Name:      trimmedName,
		Status:    constants.BackgroundStatusRunning,
		StartedAt: time.Now().UTC(),
	}

	m.mu.Lock()
	m.tasks[taskID] = task
	m.cancels[taskID] = cancel
	m.mu.Unlock()

	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer cancel()

		var err error
		if fn != nil {
			err = fn(taskCtx)
		}
		m.finishTask(parentCtx, taskID, err)
	}()

	return taskID
}

// List returns a snapshot of all tracked background tasks sorted by start time.
func (m *BackgroundTaskManager) List() []BackgroundTask {
	m.mu.Lock()
	out := make([]BackgroundTask, 0, len(m.tasks))
	for _, t := range m.tasks {
		out = append(out, t)
	}
	m.mu.Unlock()

	sort.Slice(out, func(i, j int) bool {
		if out[i].StartedAt.Equal(out[j].StartedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].StartedAt.Before(out[j].StartedAt)
	})
	return out
}

// Wait blocks until all spawned background tasks have finished.
func (m *BackgroundTaskManager) Wait() {
	m.wg.Wait()
}

// CancelAll cancels all currently running background tasks.
func (m *BackgroundTaskManager) CancelAll() {
	m.mu.Lock()
	cancels := make([]context.CancelFunc, 0, len(m.cancels))
	for _, cancel := range m.cancels {
		cancels = append(cancels, cancel)
	}
	m.mu.Unlock()

	for _, cancel := range cancels {
		cancel()
	}
}

func (m *BackgroundTaskManager) finishTask(parentCtx context.Context, taskID string, err error) {
	now := time.Now().UTC()

	m.mu.Lock()
	delete(m.cancels, taskID)
	task := m.tasks[taskID]
	task.CompletedAt = now
	if errors.Is(err, context.Canceled) {
		task.Status = constants.BackgroundStatusCanceled
		task.Error = err.Error()
	} else if err != nil {
		task.Status = constants.BackgroundStatusFailed
		task.Error = err.Error()
	} else {
		task.Status = constants.BackgroundStatusCompleted
	}
	m.tasks[taskID] = task
	onComplete := m.onComplete
	m.mu.Unlock()

	if task.Status != constants.BackgroundStatusCanceled {
		m.notifyCompletion(parentCtx, task)
	}
	if onComplete != nil {
		onComplete(task)
	}
}

func (m *BackgroundTaskManager) notifyCompletion(parentCtx context.Context, task BackgroundTask) {
	msg := fmt.Sprintf("Background task %q completed.", task.Name)
	if task.Status == constants.BackgroundStatusFailed {
		msg = fmt.Sprintf("Background task %q failed: %s", task.Name, task.Error)
	}

	if m.hud != nil {
		m.hud.SetState(constants.StateIdle, msg)
	}
	if m.notifyTTS != nil && parentCtx.Err() == nil {
		notifyCtx, cancel := context.WithTimeout(parentCtx, backgroundNotifyTimeout)
		defer cancel()
		m.notifyTTS(notifyCtx, msg)
	}
}
