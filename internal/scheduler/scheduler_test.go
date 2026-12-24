package scheduler_test

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/IlucielI/computer-voice-agent/internal/scheduler"
)

func TestScheduler_OneShotTimer(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "scheduler.db")
	var triggered []scheduler.Job
	sched, err := scheduler.NewScheduler(dbPath, func(_ context.Context, job scheduler.Job) error {
		triggered = append(triggered, job)
		return nil
	})
	if err != nil {
		t.Fatalf("NewScheduler failed: %v", err)
	}
	defer func() { _ = sched.Close() }()

	base := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	_, err = sched.AddOneShot(context.Background(), "reminder", "Remind me to stand up", base.Add(5*time.Minute))
	if err != nil {
		t.Fatalf("AddOneShot failed: %v", err)
	}

	// Before run_at: should not fire.
	if err := sched.EvaluateDue(context.Background(), base.Add(4*time.Minute)); err != nil {
		t.Fatalf("EvaluateDue before run_at failed: %v", err)
	}
	if len(triggered) != 0 {
		t.Fatalf("expected 0 triggers before run_at, got %d", len(triggered))
	}

	// At run_at: should fire once.
	if err := sched.EvaluateDue(context.Background(), base.Add(5*time.Minute)); err != nil {
		t.Fatalf("EvaluateDue at run_at failed: %v", err)
	}
	if len(triggered) != 1 || triggered[0].Instruction != "Remind me to stand up" {
		t.Fatalf("expected 1 trigger at run_at, got %+v", triggered)
	}

	// Subsequent evaluation: one-shot should be disabled and not re-fire.
	if err := sched.EvaluateDue(context.Background(), base.Add(6*time.Minute)); err != nil {
		t.Fatalf("EvaluateDue after run_at failed: %v", err)
	}
	if len(triggered) != 1 {
		t.Fatalf("expected one-shot to fire only once, got %d", len(triggered))
	}
}

func TestScheduler_CronExpressions(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "scheduler.db")
	var triggered []string
	sched, err := scheduler.NewScheduler(dbPath, func(_ context.Context, job scheduler.Job) error {
		triggered = append(triggered, job.Name)
		return nil
	})
	if err != nil {
		t.Fatalf("NewScheduler failed: %v", err)
	}
	defer func() { _ = sched.Close() }()

	if _, err := sched.AddCron(context.Background(), "every-5m", "check status", "*/5 * * * *"); err != nil {
		t.Fatalf("AddCron */5 failed: %v", err)
	}
	if _, err := sched.AddCron(context.Background(), "daily-930", "check PRs", "30 9 * * *"); err != nil {
		t.Fatalf("AddCron 30 9 failed: %v", err)
	}
	if _, err := sched.AddCron(context.Background(), "invalid", "bad", "* *"); err == nil {
		t.Fatal("expected error for invalid cron expression")
	}

	// 09:05 UTC: only every-5m matches.
	t0 := time.Date(2026, 12, 24, 9, 5, 0, 0, time.UTC)
	if err := sched.EvaluateDue(context.Background(), t0); err != nil {
		t.Fatal(err)
	}
	if len(triggered) != 1 || triggered[0] != "every-5m" {
		t.Fatalf("expected [every-5m], got %v", triggered)
	}

	// Same minute (09:05:30): should NOT double-fire.
	if err := sched.EvaluateDue(context.Background(), t0.Add(30*time.Second)); err != nil {
		t.Fatal(err)
	}
	if len(triggered) != 1 {
		t.Fatalf("expected no double-fire in same minute, got %v", triggered)
	}

	// 09:30 UTC: both every-5m and daily-930 match.
	t1 := time.Date(2026, 12, 24, 9, 30, 0, 0, time.UTC)
	if err := sched.EvaluateDue(context.Background(), t1); err != nil {
		t.Fatal(err)
	}
	if len(triggered) != 3 {
		t.Fatalf("expected 3 total triggers, got %v", triggered)
	}
}

func TestScheduler_RunAndCleanShutdown(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "scheduler.db")

	var (
		mu    sync.Mutex
		count int
	)
	doneCh := make(chan struct{}, 1)
	sched, err := scheduler.NewScheduler(
		dbPath,
		func(_ context.Context, _ scheduler.Job) error {
			mu.Lock()
			count++
			mu.Unlock()
			select {
			case doneCh <- struct{}{}:
			default:
			}
			return nil
		},
		scheduler.WithTickInterval(10*time.Millisecond),
	)
	if err != nil {
		t.Fatalf("NewScheduler failed: %v", err)
	}
	defer func() { _ = sched.Close() }()

	_, err = sched.AddOneShot(context.Background(), "immediate", "say hello", time.Now().UTC().Add(-time.Second))
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	runErr := make(chan error, 1)
	go func() {
		runErr <- sched.Run(ctx)
	}()

	select {
	case <-doneCh:
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatal("timed out waiting for scheduler trigger")
	}

	cancel()
	select {
	case err := <-runErr:
		if err != nil {
			t.Fatalf("expected clean shutdown nil error, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for scheduler Run to exit on ctx.Done()")
	}

	mu.Lock()
	defer mu.Unlock()
	if count != 1 {
		t.Fatalf("expected 1 trigger, got %d", count)
	}
}
