package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Patch check frequencies.
const (
	PatchFrequencyManual = "manual"
	PatchFrequencyDaily  = "daily"
	PatchFrequencyWeekly = "weekly"
)

// Patch run kinds, states and triggers.
const (
	PatchRunCheck        = "check"
	PatchRunApply        = "apply"
	PatchRunRemoveUnused = "remove-unused"

	PatchRunRunning   = "running"
	PatchRunCompleted = "completed"
	PatchRunFailed    = "failed"

	PatchTriggerManual       = "manual"
	PatchTriggerSchedule     = "schedule"
	PatchTriggerAutoSecurity = "auto-security"
)

// PackageUpdate is one available OS package update from the latest sweep.
type PackageUpdate struct {
	Name           string `json:"name"`
	CurrentVersion string `json:"currentVersion"`
	NewVersion     string `json:"newVersion"`
	Security       bool   `json:"security"`
}

// PatchSettings is the singleton patching configuration plus the latest
// discovery snapshot.
type PatchSettings struct {
	Manager           string          `json:"manager"`
	CheckFrequency    string          `json:"checkFrequency"`
	AutoSecurity      bool            `json:"autoSecurity"`
	MaintenanceWindow string          `json:"maintenanceWindow"`
	Packages          []PackageUpdate `json:"packages"`
	HeldBack          []PackageUpdate `json:"heldBack"`
	LastCheckedAt     *time.Time      `json:"lastCheckedAt,omitempty"`
	LastAutoDate      string          `json:"-"`
	UpdatedAt         time.Time       `json:"updatedAt"`
}

// DefaultPatchSettings is used until the operator saves a schedule.
func DefaultPatchSettings() PatchSettings {
	return PatchSettings{
		CheckFrequency:    PatchFrequencyWeekly,
		MaintenanceWindow: "03:00",
		Packages:          []PackageUpdate{},
		HeldBack:          []PackageUpdate{},
	}
}

// PatchRun is one check or apply execution.
type PatchRun struct {
	ID           string     `json:"id"`
	Kind         string     `json:"kind"`
	Status       string     `json:"status"`
	Trigger      string     `json:"trigger"`
	Packages     []string   `json:"packages"`
	StartedAt    time.Time  `json:"startedAt"`
	FinishedAt   *time.Time `json:"finishedAt,omitempty"`
	DurationMS   int64      `json:"durationMs"`
	UpdatesFound int        `json:"updatesFound"`
	AppliedCount int        `json:"appliedCount"`
	OutputTail   string     `json:"outputTail,omitempty"`
	Error        string     `json:"error,omitempty"`
}

// PatchRepo persists patch settings, the discovery snapshot and run history.
type PatchRepo struct{ db *sql.DB }

const patchSettingsColumns = `manager, check_frequency, auto_security,
	maintenance_window, packages_json, held_json, last_checked_at,
	last_auto_date, updated_at`

func scanPatchSettings(scanner interface{ Scan(dest ...any) error }) (*PatchSettings, error) {
	var s PatchSettings
	var packagesJSON, heldJSON, updated string
	var lastChecked sql.NullString
	err := scanner.Scan(&s.Manager, &s.CheckFrequency, &s.AutoSecurity,
		&s.MaintenanceWindow, &packagesJSON, &heldJSON, &lastChecked,
		&s.LastAutoDate, &updated)
	if err != nil {
		return nil, err
	}
	s.Packages = []PackageUpdate{}
	s.HeldBack = []PackageUpdate{}
	_ = json.Unmarshal([]byte(packagesJSON), &s.Packages)
	_ = json.Unmarshal([]byte(heldJSON), &s.HeldBack)
	if lastChecked.Valid && lastChecked.String != "" {
		t := Parse(lastChecked.String)
		s.LastCheckedAt = &t
	}
	s.UpdatedAt = Parse(updated)
	return &s, nil
}

func (r *PatchRepo) ensureSettingsRow(ctx context.Context) error {
	now := Text(time.Now().UTC())
	if _, err := r.db.ExecContext(ctx,
		`INSERT INTO patch_settings (id, check_frequency, maintenance_window, updated_at)
		 VALUES ('local', ?, ?, ?) ON CONFLICT (id) DO NOTHING`,
		PatchFrequencyWeekly, "03:00", now); err != nil {
		return fmt.Errorf("ensure patch settings: %w", err)
	}
	return nil
}

// Settings returns the singleton configuration, creating defaults on first use.
func (r *PatchRepo) Settings(ctx context.Context) (*PatchSettings, error) {
	if err := r.ensureSettingsRow(ctx); err != nil {
		return nil, err
	}
	row := r.db.QueryRowContext(ctx,
		`SELECT `+patchSettingsColumns+` FROM patch_settings WHERE id = 'local'`)
	s, err := scanPatchSettings(row)
	if err != nil {
		return nil, fmt.Errorf("read patch settings: %w", err)
	}
	return s, nil
}

// SaveSettings writes the operator-controlled policy fields only; the
// discovery snapshot is owned by SaveCheckResults.
func (r *PatchRepo) SaveSettings(ctx context.Context, s *PatchSettings) error {
	if err := r.ensureSettingsRow(ctx); err != nil {
		return err
	}
	_, err := r.db.ExecContext(ctx,
		`UPDATE patch_settings
		    SET check_frequency = ?, auto_security = ?, maintenance_window = ?,
		        last_auto_date = ?, updated_at = ?
		  WHERE id = 'local'`,
		s.CheckFrequency, s.AutoSecurity, s.MaintenanceWindow, s.LastAutoDate, Text(time.Now().UTC()))
	if err != nil {
		return fmt.Errorf("save patch settings: %w", err)
	}
	return nil
}

// SaveCheckResults stores a fresh discovery snapshot.
func (r *PatchRepo) SaveCheckResults(ctx context.Context, manager string, packages, held []PackageUpdate, checkedAt time.Time) error {
	if packages == nil {
		packages = []PackageUpdate{}
	}
	if held == nil {
		held = []PackageUpdate{}
	}
	packagesJSON, err := json.Marshal(packages)
	if err != nil {
		return err
	}
	heldJSON, err := json.Marshal(held)
	if err != nil {
		return err
	}
	if err := r.ensureSettingsRow(ctx); err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx,
		`UPDATE patch_settings
		    SET manager = ?, packages_json = ?, held_json = ?, last_checked_at = ?,
		        updated_at = ?
		  WHERE id = 'local'`,
		manager, string(packagesJSON), string(heldJSON), Text(checkedAt), Text(time.Now().UTC()))
	if err != nil {
		return fmt.Errorf("save patch check results: %w", err)
	}
	return nil
}

const patchRunColumns = `id, kind, status, trigger, packages_json, started_at,
	finished_at, duration_ms, updates_found, applied_count, output_tail, error`

func scanPatchRun(scanner interface{ Scan(dest ...any) error }) (*PatchRun, error) {
	var run PatchRun
	var packagesJSON, startedAt string
	var finishedAt sql.NullString
	err := scanner.Scan(&run.ID, &run.Kind, &run.Status, &run.Trigger, &packagesJSON,
		&startedAt, &finishedAt, &run.DurationMS, &run.UpdatesFound, &run.AppliedCount,
		&run.OutputTail, &run.Error)
	if err != nil {
		return nil, err
	}
	run.Packages = []string{}
	_ = json.Unmarshal([]byte(packagesJSON), &run.Packages)
	run.StartedAt = Parse(startedAt)
	if finishedAt.Valid && finishedAt.String != "" {
		t := Parse(finishedAt.String)
		run.FinishedAt = &t
	}
	return &run, nil
}

// CreateRun records a run in the running state.
func (r *PatchRepo) CreateRun(ctx context.Context, run *PatchRun) error {
	packagesJSON, err := json.Marshal(run.Packages)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx,
		`INSERT INTO patch_runs (id, kind, status, trigger, packages_json, started_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		run.ID, run.Kind, PatchRunRunning, run.Trigger, string(packagesJSON), Text(run.StartedAt))
	if err != nil {
		return fmt.Errorf("create patch run: %w", err)
	}
	return nil
}

// FinishRun closes a run with its counters and output tail.
func (r *PatchRepo) FinishRun(ctx context.Context, id string, finishedAt time.Time, durationMS int64, updatesFound, appliedCount int, outputTail, errText string) error {
	status := PatchRunCompleted
	if errText != "" {
		status = PatchRunFailed
	}
	_, err := r.db.ExecContext(ctx,
		`UPDATE patch_runs
		    SET status = ?, finished_at = ?, duration_ms = ?, updates_found = ?,
		        applied_count = ?, output_tail = ?, error = ?
		  WHERE id = ?`,
		status, Text(finishedAt), durationMS, updatesFound, appliedCount, outputTail, errText, id)
	if err != nil {
		return fmt.Errorf("finish patch run: %w", err)
	}
	return nil
}

// MarkAutoRun records that the automatic security window for a local date
// has been claimed, so the scheduler does not relaunch it all day.
func (r *PatchRepo) MarkAutoRun(ctx context.Context, date string) error {
	if err := r.ensureSettingsRow(ctx); err != nil {
		return err
	}
	_, err := r.db.ExecContext(ctx,
		`UPDATE patch_settings SET last_auto_date = ? WHERE id = 'local'`, date)
	if err != nil {
		return fmt.Errorf("mark patch auto run: %w", err)
	}
	return nil
}

// UpdateRunPackages sets the package list of a run (used when an
// auto-security run resolves its targets after a fresh check).
func (r *PatchRepo) UpdateRunPackages(ctx context.Context, id string, packages []string) error {
	packagesJSON, err := json.Marshal(packages)
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx,
		`UPDATE patch_runs SET packages_json = ? WHERE id = ?`,
		string(packagesJSON), id)
	return err
}

// UpdateRunOutput refreshes the live output tail of a running apply.
func (r *PatchRepo) UpdateRunOutput(ctx context.Context, id, outputTail string) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE patch_runs SET output_tail = ? WHERE id = ? AND status = ?`,
		outputTail, id, PatchRunRunning)
	return err
}

// RunningRun returns the in-flight run, if any (single-flight guard).
func (r *PatchRepo) RunningRun(ctx context.Context) (*PatchRun, error) {
	row := r.db.QueryRowContext(ctx,
		`SELECT `+patchRunColumns+` FROM patch_runs
		  WHERE status = ? ORDER BY started_at DESC LIMIT 1`, PatchRunRunning)
	run, err := scanPatchRun(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return run, err
}

// GetRun loads one run.
func (r *PatchRepo) GetRun(ctx context.Context, id string) (*PatchRun, error) {
	row := r.db.QueryRowContext(ctx,
		`SELECT `+patchRunColumns+` FROM patch_runs WHERE id = ?`, id)
	run, err := scanPatchRun(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return run, err
}

// ListRuns returns recent runs, newest first.
func (r *PatchRepo) ListRuns(ctx context.Context, limit int) ([]*PatchRun, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+patchRunColumns+` FROM patch_runs ORDER BY started_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []*PatchRun{}
	for rows.Next() {
		run, err := scanPatchRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, run)
	}
	return out, rows.Err()
}

// FailRunningRuns closes runs left running by an unclean panel exit.
func (r *PatchRepo) FailRunningRuns(ctx context.Context, reason string) (int64, error) {
	res, err := r.db.ExecContext(ctx,
		`UPDATE patch_runs
		    SET status = ?, finished_at = ?, error = ?
		  WHERE status = ?`,
		PatchRunFailed, Text(time.Now().UTC()), reason, PatchRunRunning)
	if err != nil {
		return 0, fmt.Errorf("fail stale patch runs: %w", err)
	}
	return res.RowsAffected()
}
