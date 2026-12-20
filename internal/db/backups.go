package db

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// --- backups ---

func scanBackup(scanner interface{ Scan(...any) error }) (*Backup, error) {
	var b Backup
	var lastRun, createdAt sql.NullString
	if err := scanner.Scan(&b.ID, &b.Target, &b.TargetID, &b.Destination, &b.Status, &b.SizeBytes,
		&b.Error, &b.Schedule, &lastRun, &createdAt); err != nil {
		return nil, err
	}
	b.LastRunAt = optionalTime(lastRun)
	b.CreatedAt = Parse(nullString(createdAt))
	return &b, nil
}

// CreateBackup schedules or records a backup, running it once immediately.
func (r *ResourceRepo) CreateBackup(ctx context.Context, b *Backup) error {
	if _, err := r.db.ExecContext(ctx,
		`INSERT INTO backups (id, target, target_id, destination, status, size_bytes, error, schedule, last_run_at, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		b.ID, b.Target, b.TargetID, b.Destination, b.Status, b.SizeBytes, b.Error,
		b.Schedule, TextOptional(b.LastRunAt), Text(time.Now().UTC())); err != nil {
		return fmt.Errorf("insert backup: %w", err)
	}
	return nil
}

func (r *ResourceRepo) BackupsByTarget(ctx context.Context, target, targetID string) ([]*Backup, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, target, target_id, destination, status, size_bytes, error, schedule, last_run_at, created_at
		   FROM backups WHERE target = ? AND target_id = ? ORDER BY created_at DESC`, target, targetID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*Backup
	for rows.Next() {
		b, err := scanBackup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// ScheduledBackups returns every backup that has a cron schedule attached.
func (r *ResourceRepo) ScheduledBackups(ctx context.Context) ([]*Backup, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, target, target_id, destination, status, size_bytes, error, schedule, last_run_at, created_at
		   FROM backups WHERE schedule != '' ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*Backup
	for rows.Next() {
		b, err := scanBackup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// FinishBackup records the terminal state of a backup run.
func (r *ResourceRepo) FinishBackup(ctx context.Context, id, status string, size int64, errMsg string) error {
	res, err := r.db.ExecContext(ctx,
		`UPDATE backups SET status = ?, size_bytes = ?, error = ?, last_run_at = ? WHERE id = ?`,
		status, size, errMsg, Text(time.Now().UTC()), id)
	if err != nil {
		return err
	}
	return rowsAffected(res)
}

// BackupByID loads a single backup.
func (r *ResourceRepo) BackupByID(ctx context.Context, id string) (*Backup, error) {
	backup, err := scanBackup(r.db.QueryRowContext(ctx,
		`SELECT id, target, target_id, destination, status, size_bytes, error, schedule, last_run_at, created_at
		   FROM backups WHERE id = ?`, id))
	if err != nil {
		return nil, fmt.Errorf("backup %s: %w", id, err)
	}
	return backup, nil
}

// DeleteBackup removes a backup record.
func (r *ResourceRepo) DeleteBackup(ctx context.Context, id string) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM backups WHERE id = ?`, id)
	if err != nil {
		return err
	}
	return rowsAffected(res)
}
