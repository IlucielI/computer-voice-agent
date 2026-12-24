// Package scheduler provides a SQLite-backed proactive timer and cron job runner.
package scheduler

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite" // Register pure-Go SQLite database/sql driver.

	"github.com/IlucielI/computer-voice-agent/internal/constants"
)

const sqliteDriverName = "sqlite"

const schemaSQL = `
PRAGMA journal_mode = WAL;
PRAGMA busy_timeout = 5000;

CREATE TABLE IF NOT EXISTS scheduled_jobs (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL,
	cron_expr TEXT NOT NULL DEFAULT '',
	run_at DATETIME,
	instruction TEXT NOT NULL,
	enabled INTEGER NOT NULL DEFAULT 1,
	last_run_at DATETIME,
	created_at DATETIME NOT NULL
);
`

// Job represents a persisted one-shot timer or recurring cron job.
type Job struct {
	ID          int64
	Name        string
	CronExpr    string
	RunAt       *time.Time
	Instruction string
	Enabled     bool
	LastRunAt   *time.Time
	CreatedAt   time.Time
}

// TriggerFunc is invoked whenever a scheduled job becomes due.
type TriggerFunc func(ctx context.Context, job Job) error

// Option configures optional Scheduler behavior.
type Option func(*Scheduler)

// WithTickInterval sets how often Run evaluates due jobs.
func WithTickInterval(interval time.Duration) Option {
	return func(s *Scheduler) {
		if interval > 0 {
			s.tickInterval = interval
		}
	}
}

// Scheduler persists scheduled_jobs in SQLite and triggers due jobs on a ticker.
type Scheduler struct {
	db           *sql.DB
	onTrigger    TriggerFunc
	tickInterval time.Duration
}

// NewScheduler opens (or creates) the SQLite scheduler database at dbPath and initializes tables.
func NewScheduler(dbPath string, onTrigger TriggerFunc, opts ...Option) (*Scheduler, error) {
	resolved := expandHomePath(dbPath)
	if resolved == "" {
		return nil, fmt.Errorf("empty scheduler db path")
	}
	if resolved != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(resolved), 0o750); err != nil {
			return nil, fmt.Errorf("create scheduler db directory: %w", err)
		}
	}

	db, err := sql.Open(sqliteDriverName, resolved)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %s: %w", resolved, err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schemaSQL); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("initialize scheduler schema: %w", err)
	}

	s := &Scheduler{
		db:           db,
		onTrigger:    onTrigger,
		tickInterval: time.Duration(constants.DefaultSchedulerTickSeconds) * time.Second,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s, nil
}

// AddOneShot schedules a one-time job to fire at runAt.
func (s *Scheduler) AddOneShot(ctx context.Context, name, instruction string, runAt time.Time) (Job, error) {
	if err := ctx.Err(); err != nil {
		return Job{}, err
	}
	cleanName := strings.TrimSpace(name)
	cleanInstruction := strings.TrimSpace(instruction)
	if cleanName == "" || cleanInstruction == "" {
		return Job{}, fmt.Errorf("job name and instruction are required")
	}
	if runAt.IsZero() {
		return Job{}, fmt.Errorf("run_at must be a non-zero timestamp")
	}

	now := time.Now().UTC()
	runAtUTC := runAt.UTC()
	res, err := s.db.ExecContext(
		ctx,
		`INSERT INTO scheduled_jobs (name, cron_expr, run_at, instruction, enabled, created_at) VALUES (?, '', ?, ?, 1, ?)`,
		cleanName,
		runAtUTC.Format(time.RFC3339Nano),
		cleanInstruction,
		now.Format(time.RFC3339Nano),
	)
	if err != nil {
		return Job{}, fmt.Errorf("insert one-shot job: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Job{}, fmt.Errorf("read inserted job id: %w", err)
	}

	return Job{
		ID:          id,
		Name:        cleanName,
		RunAt:       &runAtUTC,
		Instruction: cleanInstruction,
		Enabled:     true,
		CreatedAt:   now,
	}, nil
}

// AddCron schedules a recurring job using a standard 5-field cron expression.
func (s *Scheduler) AddCron(ctx context.Context, name, instruction, cronExpr string) (Job, error) {
	if err := ctx.Err(); err != nil {
		return Job{}, err
	}
	cleanName := strings.TrimSpace(name)
	cleanInstruction := strings.TrimSpace(instruction)
	cleanExpr := strings.TrimSpace(cronExpr)
	if cleanName == "" || cleanInstruction == "" {
		return Job{}, fmt.Errorf("job name and instruction are required")
	}
	if _, err := ParseCron(cleanExpr); err != nil {
		return Job{}, fmt.Errorf("invalid cron expression %q: %w", cleanExpr, err)
	}

	now := time.Now().UTC()
	res, err := s.db.ExecContext(
		ctx,
		`INSERT INTO scheduled_jobs (name, cron_expr, run_at, instruction, enabled, created_at) VALUES (?, ?, NULL, ?, 1, ?)`,
		cleanName,
		cleanExpr,
		cleanInstruction,
		now.Format(time.RFC3339Nano),
	)
	if err != nil {
		return Job{}, fmt.Errorf("insert cron job: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Job{}, fmt.Errorf("read inserted job id: %w", err)
	}

	return Job{
		ID:          id,
		Name:        cleanName,
		CronExpr:    cleanExpr,
		Instruction: cleanInstruction,
		Enabled:     true,
		CreatedAt:   now,
	}, nil
}

// ListJobs returns all scheduled jobs ordered by ID.
func (s *Scheduler) ListJobs(ctx context.Context) ([]Job, error) {
	return s.queryJobs(ctx, false)
}

// SetEnabled enables or disables a scheduled job by ID.
func (s *Scheduler) SetEnabled(ctx context.Context, id int64, enabled bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	flag := 0
	if enabled {
		flag = 1
	}
	_, err := s.db.ExecContext(ctx, `UPDATE scheduled_jobs SET enabled = ? WHERE id = ?`, flag, id)
	return err
}

// DeleteJob removes a scheduled job by ID.
func (s *Scheduler) DeleteJob(ctx context.Context, id int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM scheduled_jobs WHERE id = ?`, id)
	return err
}

// Run evaluates due jobs on each tick until ctx is canceled.
func (s *Scheduler) Run(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return nil
	}

	ticker := time.NewTicker(s.tickInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case now := <-ticker.C:
			if err := s.EvaluateDue(ctx, now.UTC()); err != nil && ctx.Err() == nil {
				return err
			}
		}
	}
}

// EvaluateDue checks all enabled jobs against now and invokes onTrigger for each due job.
func (s *Scheduler) EvaluateDue(ctx context.Context, now time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	jobs, err := s.queryJobs(ctx, true)
	if err != nil {
		return err
	}

	nowUTC := now.UTC()
	for _, job := range jobs {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !isJobDue(job, nowUTC) {
			continue
		}
		if err := s.markTriggered(ctx, job, nowUTC); err != nil {
			return err
		}
		if s.onTrigger != nil {
			if err := s.onTrigger(ctx, job); err != nil {
				return err
			}
		}
	}
	return nil
}

// Close closes the underlying SQLite database connection.
func (s *Scheduler) Close() error {
	if s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Scheduler) queryJobs(ctx context.Context, onlyEnabled bool) ([]Job, error) {
	query := `SELECT id, name, cron_expr, run_at, instruction, enabled, last_run_at, created_at FROM scheduled_jobs`
	if onlyEnabled {
		query += ` WHERE enabled = 1`
	}
	query += ` ORDER BY id ASC`

	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("query scheduled jobs: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var jobs []Job
	for rows.Next() {
		job, scanErr := scanJobRow(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		jobs = append(jobs, job)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate scheduled jobs: %w", err)
	}
	return jobs, nil
}

func (s *Scheduler) markTriggered(ctx context.Context, job Job, now time.Time) error {
	nowStr := now.UTC().Format(time.RFC3339Nano)
	if job.CronExpr == "" && job.RunAt != nil {
		_, err := s.db.ExecContext(
			ctx,
			`UPDATE scheduled_jobs SET last_run_at = ?, enabled = 0 WHERE id = ?`,
			nowStr,
			job.ID,
		)
		return err
	}
	_, err := s.db.ExecContext(
		ctx,
		`UPDATE scheduled_jobs SET last_run_at = ? WHERE id = ?`,
		nowStr,
		job.ID,
	)
	return err
}

func scanJobRow(rows *sql.Rows) (Job, error) {
	var (
		job       Job
		enabled   int
		runAtRaw  sql.NullString
		lastRaw   sql.NullString
		createdAt string
	)
	if err := rows.Scan(
		&job.ID,
		&job.Name,
		&job.CronExpr,
		&runAtRaw,
		&job.Instruction,
		&enabled,
		&lastRaw,
		&createdAt,
	); err != nil {
		return Job{}, fmt.Errorf("scan scheduled job: %w", err)
	}
	job.Enabled = enabled != 0
	job.RunAt = parseNullTime(runAtRaw)
	job.LastRunAt = parseNullTime(lastRaw)
	if parsed, err := time.Parse(time.RFC3339Nano, createdAt); err == nil {
		job.CreatedAt = parsed
	}
	return job, nil
}

func parseNullTime(ns sql.NullString) *time.Time {
	if !ns.Valid || strings.TrimSpace(ns.String) == "" {
		return nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, ns.String)
	if err != nil {
		return nil
	}
	return &parsed
}

func isJobDue(job Job, now time.Time) bool {
	if !job.Enabled {
		return false
	}
	if job.CronExpr == "" {
		if job.RunAt == nil || job.LastRunAt != nil {
			return false
		}
		return !now.Before(*job.RunAt)
	}

	sched, err := ParseCron(job.CronExpr)
	if err != nil || !sched.Matches(now) {
		return false
	}
	if job.LastRunAt == nil {
		return true
	}
	return job.LastRunAt.UTC().Truncate(time.Minute).Before(now.UTC().Truncate(time.Minute))
}

// CronSchedule represents a parsed 5-field cron expression (minute hour dom month dow).
type CronSchedule struct {
	minute cronField
	hour   cronField
	dom    cronField
	month  cronField
	dow    cronField
}

type cronField struct {
	allowed map[int]bool
}

// ParseCron parses a standard 5-field cron expression (* * * * *, */N, M H * * *, ranges, lists).
func ParseCron(expr string) (CronSchedule, error) {
	fields := strings.Fields(strings.TrimSpace(expr))
	if len(fields) != 5 {
		return CronSchedule{}, fmt.Errorf("expected 5 cron fields, got %d", len(fields))
	}

	minute, err := parseCronField(fields[0], 0, 59, false)
	if err != nil {
		return CronSchedule{}, fmt.Errorf("minute field: %w", err)
	}
	hour, err := parseCronField(fields[1], 0, 23, false)
	if err != nil {
		return CronSchedule{}, fmt.Errorf("hour field: %w", err)
	}
	dom, err := parseCronField(fields[2], 1, 31, false)
	if err != nil {
		return CronSchedule{}, fmt.Errorf("day-of-month field: %w", err)
	}
	month, err := parseCronField(fields[3], 1, 12, false)
	if err != nil {
		return CronSchedule{}, fmt.Errorf("month field: %w", err)
	}
	dow, err := parseCronField(fields[4], 0, 7, true)
	if err != nil {
		return CronSchedule{}, fmt.Errorf("day-of-week field: %w", err)
	}

	return CronSchedule{
		minute: minute,
		hour:   hour,
		dom:    dom,
		month:  month,
		dow:    dow,
	}, nil
}

// Matches reports whether t satisfies all 5 fields of the cron schedule.
func (c CronSchedule) Matches(t time.Time) bool {
	return c.minute.allowed[t.Minute()] &&
		c.hour.allowed[t.Hour()] &&
		c.dom.allowed[t.Day()] &&
		c.month.allowed[int(t.Month())] &&
		c.dow.allowed[int(t.Weekday())]
}

func parseCronField(raw string, minVal, maxVal int, wrapSunday bool) (cronField, error) {
	allowed := make(map[int]bool)
	for _, part := range strings.Split(raw, ",") {
		if err := applyCronPart(allowed, strings.TrimSpace(part), minVal, maxVal, wrapSunday); err != nil {
			return cronField{}, err
		}
	}
	if len(allowed) == 0 {
		return cronField{}, fmt.Errorf("empty cron field %q", raw)
	}
	return cronField{allowed: allowed}, nil
}

func applyCronPart(allowed map[int]bool, part string, minVal, maxVal int, wrapSunday bool) error {
	if part == "" {
		return fmt.Errorf("empty field segment")
	}

	rangePart, stepPart, hasStep := strings.Cut(part, "/")
	step := 1
	if hasStep {
		parsedStep, err := strconv.Atoi(stepPart)
		if err != nil || parsedStep <= 0 {
			return fmt.Errorf("invalid step %q", stepPart)
		}
		step = parsedStep
	}

	start, end, err := parseCronRange(rangePart, minVal, maxVal)
	if err != nil {
		return err
	}

	for v := start; v <= end; v += step {
		val := v
		if wrapSunday && val == 7 {
			val = 0
		}
		allowed[val] = true
	}
	return nil
}

func parseCronRange(raw string, minVal, maxVal int) (int, int, error) {
	if raw == "*" {
		return minVal, maxVal, nil
	}
	startStr, endStr, hasRange := strings.Cut(raw, "-")
	if !hasRange {
		val, err := strconv.Atoi(raw)
		if err != nil || val < minVal || val > maxVal {
			return 0, 0, fmt.Errorf("value %q out of range [%d,%d]", raw, minVal, maxVal)
		}
		return val, val, nil
	}

	start, err := strconv.Atoi(startStr)
	if err != nil || start < minVal || start > maxVal {
		return 0, 0, fmt.Errorf("range start %q out of range [%d,%d]", startStr, minVal, maxVal)
	}
	end, err := strconv.Atoi(endStr)
	if err != nil || end < start || end > maxVal {
		return 0, 0, fmt.Errorf("range end %q out of range [%d,%d]", endStr, start, maxVal)
	}
	return start, end, nil
}

func expandHomePath(p string) string {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" || trimmed == ":memory:" {
		return trimmed
	}
	if trimmed == "~" || strings.HasPrefix(trimmed, "~/") {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return trimmed
		}
		if trimmed == "~" {
			return home
		}
		return filepath.Join(home, trimmed[2:])
	}
	return trimmed
}
