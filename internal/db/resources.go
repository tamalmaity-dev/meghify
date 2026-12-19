package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

// ResourceRepo persists Compose services, databases and backups.
type ResourceRepo struct{ db *sql.DB }

// --- services ---

// ServiceComposeHash fingerprints a stored compose definition. The API
// compares it against DeployedComposeHash to flag pending redeploys, and
// the deploy pipeline stamps it after a successful deploy.
func ServiceComposeHash(compose string) string {
	sum := sha256.Sum256([]byte(compose))
	return hex.EncodeToString(sum[:])
}

// CreateService inserts a Compose service record.
func (r *ResourceRepo) CreateService(ctx context.Context, s *Service) error {
	now := Text(time.Now().UTC())
	if _, err := r.db.ExecContext(ctx,
		`INSERT INTO services (id, environment_id, node_id, name, kind, compose, status,
		   description, endpoint_host, credentials_enc, assets, last_operation_log, deployed_compose_hash, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.ID, s.EnvironmentID, NullString(s.NodeID), s.Name, s.Kind, s.Compose, s.Status,
		s.Description, s.EndpointHost, s.CredentialsEnc, s.Assets, s.LastOperationLog, s.DeployedComposeHash, now, now); err != nil {
		return fmt.Errorf("insert service: %w", err)
	}
	s.CreatedAt, s.UpdatedAt = Parse(now), Parse(now)
	return nil
}

const serviceColumns = `id, environment_id, node_id, name, kind, compose, status,
	description, endpoint_host, credentials_enc, assets, last_operation_log, deployed_compose_hash, created_at, updated_at`

func scanService(scanner interface{ Scan(...any) error }) (*Service, error) {
	var s Service
	var nodeID, createdAt, updatedAt sql.NullString
	err := scanner.Scan(&s.ID, &s.EnvironmentID, &nodeID, &s.Name, &s.Kind, &s.Compose, &s.Status,
		&s.Description, &s.EndpointHost, &s.CredentialsEnc, &s.Assets, &s.LastOperationLog, &s.DeployedComposeHash,
		&createdAt, &updatedAt)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil, ErrNotFound
	case err != nil:
		return nil, err
	}
	s.NodeID = nullString(nodeID)
	s.CreatedAt, s.UpdatedAt = Parse(nullString(createdAt)), Parse(nullString(updatedAt))
	return &s, nil
}

// ServiceByID loads a service.
func (r *ResourceRepo) ServiceByID(ctx context.Context, id string) (*Service, error) {
	s, err := scanService(r.db.QueryRowContext(ctx,
		`SELECT `+serviceColumns+` FROM services WHERE id = ?`, id))
	if err != nil {
		return nil, fmt.Errorf("service %s: %w", id, err)
	}
	return s, nil
}

// ServicesByEnvironment lists an environment's services.
func (r *ResourceRepo) ServicesByEnvironment(ctx context.Context, envID string) ([]*Service, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+serviceColumns+` FROM services WHERE environment_id = ? ORDER BY created_at DESC`, envID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*Service
	for rows.Next() {
		s, err := scanService(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// ListServices returns every service (settings/resource guard sweeps).
func (r *ResourceRepo) ListServices(ctx context.Context) ([]*Service, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+serviceColumns+` FROM services ORDER BY created_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("list services: %w", err)
	}
	defer rows.Close()

	var out []*Service
	for rows.Next() {
		s, err := scanService(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// UpdateService writes a service's compose definition, metadata and status.
func (r *ResourceRepo) UpdateService(ctx context.Context, s *Service) error {
	res, err := r.db.ExecContext(ctx,
		`UPDATE services SET node_id = ?, name = ?, kind = ?, compose = ?, status = ?,
		   description = ?, endpoint_host = ?, credentials_enc = ?, assets = ?, last_operation_log = ?,
		   deployed_compose_hash = ?, updated_at = ? WHERE id = ?`,
		NullString(s.NodeID), s.Name, s.Kind, s.Compose, s.Status,
		s.Description, s.EndpointHost, s.CredentialsEnc, s.Assets, s.LastOperationLog,
		s.DeployedComposeHash, Text(time.Now().UTC()), s.ID)
	if err != nil {
		return err
	}
	return rowsAffected(res)
}

// PatchServiceOperation records the latest lifecycle log/note for a service.
func (r *ResourceRepo) PatchServiceOperation(ctx context.Context, id, log string) error {
	res, err := r.db.ExecContext(ctx,
		`UPDATE services SET last_operation_log = ?, updated_at = ? WHERE id = ?`,
		log, Text(time.Now().UTC()), id)
	if err != nil {
		return err
	}
	return rowsAffected(res)
}

// PatchServiceDeployedHash records which compose definition the last
// successful deploy applied. Saved edits hash differently and read as
// pending a redeploy until the next successful deploy stamps them.
func (r *ResourceRepo) PatchServiceDeployedHash(ctx context.Context, id, hash string) error {
	res, err := r.db.ExecContext(ctx,
		`UPDATE services SET deployed_compose_hash = ? WHERE id = ?`, hash, id)
	if err != nil {
		return err
	}
	return rowsAffected(res)
}

// PatchServiceStatus updates only the lifecycle state.
func (r *ResourceRepo) PatchServiceStatus(ctx context.Context, id, status string) error {
	res, err := r.db.ExecContext(ctx,
		`UPDATE services SET status = ?, updated_at = ? WHERE id = ?`, status, Text(time.Now().UTC()), id)
	if err != nil {
		return err
	}
	return rowsAffected(res)
}

// DeleteService removes a service.
func (r *ResourceRepo) DeleteService(ctx context.Context, id string) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM services WHERE id = ?`, id)
	if err != nil {
		return err
	}
	return rowsAffected(res)
}

// --- databases ---

const databaseColumns = `id, environment_id, node_id, name, kind, version, image, description, status,
	public_port, cpu_limit, memory_limit_bytes, cpu_shares, cpuset_cpus,
	memory_reservation_bytes, memory_swap_bytes, swappiness, created_at, updated_at`

// CreateDatabase records a provisioned database.
func (r *ResourceRepo) CreateDatabase(ctx context.Context, d *Database) error {
	now := Text(time.Now().UTC())
	if _, err := r.db.ExecContext(ctx,
		`INSERT INTO databases (`+databaseColumns+`)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		d.ID, d.EnvironmentID, NullString(d.NodeID), d.Name, d.Kind, d.Version, d.Image, d.Description, d.Status, d.PublicPort,
		d.CPULimit, d.MemoryLimitBytes, d.CPUShares, d.CpusetCpus, d.MemoryReservationBytes, d.MemorySwapBytes, d.Swappiness, now, now); err != nil {
		return fmt.Errorf("insert database: %w", err)
	}
	d.CreatedAt, d.UpdatedAt = Parse(now), Parse(now)
	return nil
}

func scanDatabase(scanner interface{ Scan(...any) error }) (*Database, error) {
	var d Database
	var nodeID, createdAt, updatedAt sql.NullString
	err := scanner.Scan(&d.ID, &d.EnvironmentID, &nodeID, &d.Name, &d.Kind, &d.Version, &d.Image, &d.Description, &d.Status,
		&d.PublicPort, &d.CPULimit, &d.MemoryLimitBytes, &d.CPUShares, &d.CpusetCpus,
		&d.MemoryReservationBytes, &d.MemorySwapBytes, &d.Swappiness, &createdAt, &updatedAt)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil, ErrNotFound
	case err != nil:
		return nil, err
	}
	d.NodeID = nullString(nodeID)
	d.CreatedAt, d.UpdatedAt = Parse(nullString(createdAt)), Parse(nullString(updatedAt))
	return &d, nil
}

// DatabaseByID loads a database.
func (r *ResourceRepo) DatabaseByID(ctx context.Context, id string) (*Database, error) {
	d, err := scanDatabase(r.db.QueryRowContext(ctx,
		`SELECT `+databaseColumns+`
		   FROM databases WHERE id = ?`, id))
	if err != nil {
		return nil, fmt.Errorf("database %s: %w", id, err)
	}
	return d, nil
}

// DatabasesByEnvironment lists an environment's databases.
func (r *ResourceRepo) DatabasesByEnvironment(ctx context.Context, envID string) ([]*Database, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+databaseColumns+`
		   FROM databases WHERE environment_id = ? ORDER BY created_at DESC`, envID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*Database
	for rows.Next() {
		d, err := scanDatabase(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ListDatabases returns every database.
func (r *ResourceRepo) ListDatabases(ctx context.Context) ([]*Database, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+databaseColumns+`
		   FROM databases ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*Database
	for rows.Next() {
		d, err := scanDatabase(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// UpdateDatabase writes the editable fields of a database record. Kind and
// owning environment are immutable after creation and are not updated here.
func (r *ResourceRepo) UpdateDatabase(ctx context.Context, d *Database) error {
	res, err := r.db.ExecContext(ctx,
		`UPDATE databases
		    SET name = ?, version = ?, image = ?, description = ?, public_port = ?,
		        cpu_limit = ?, memory_limit_bytes = ?, cpu_shares = ?, cpuset_cpus = ?,
		        memory_reservation_bytes = ?, memory_swap_bytes = ?, swappiness = ?,
		        updated_at = ?
		  WHERE id = ?`,
		d.Name, d.Version, d.Image, d.Description, d.PublicPort,
		d.CPULimit, d.MemoryLimitBytes, d.CPUShares, d.CpusetCpus,
		d.MemoryReservationBytes, d.MemorySwapBytes, d.Swappiness,
		Text(time.Now().UTC()), d.ID)
	if err != nil {
		return fmt.Errorf("update database: %w", err)
	}
	if err := rowsAffected(res); err != nil {
		return err
	}
	d.UpdatedAt = Parse(Text(time.Now().UTC()))
	return nil
}

// --- database operations ---

const databaseOperationColumns = `id, database_id, action, status, started_at,
	finished_at, duration_ms, output_tail, error`

func scanDatabaseOperation(scanner interface{ Scan(dest ...any) error }) (*DatabaseOperation, error) {
	var op DatabaseOperation
	var startedAt string
	var finishedAt sql.NullString
	err := scanner.Scan(&op.ID, &op.DatabaseID, &op.Action, &op.Status, &startedAt,
		&finishedAt, &op.DurationMS, &op.OutputTail, &op.Error)
	if err != nil {
		return nil, err
	}
	op.StartedAt = Parse(startedAt)
	if finishedAt.Valid && finishedAt.String != "" {
		t := Parse(finishedAt.String)
		op.FinishedAt = &t
	}
	return &op, nil
}

// CreateDatabaseOperation records an operation in the running state.
func (r *ResourceRepo) CreateDatabaseOperation(ctx context.Context, op *DatabaseOperation) error {
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO database_operations (id, database_id, action, status, started_at)
		 VALUES (?, ?, ?, ?, ?)`,
		op.ID, op.DatabaseID, op.Action, DBOpRunning, Text(op.StartedAt))
	if err != nil {
		return fmt.Errorf("create database operation: %w", err)
	}
	return nil
}

// UpdateDatabaseOperationOutput refreshes the live output tail.
func (r *ResourceRepo) UpdateDatabaseOperationOutput(ctx context.Context, id, tail string) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE database_operations SET output_tail = ? WHERE id = ?`, tail, id)
	return err
}

// FinishDatabaseOperation closes an operation with its final tail.
func (r *ResourceRepo) FinishDatabaseOperation(ctx context.Context, id string, finishedAt time.Time, durationMS int64, tail, errText string) error {
	status := DBOpCompleted
	if errText != "" {
		status = DBOpFailed
	}
	_, err := r.db.ExecContext(ctx,
		`UPDATE database_operations
		    SET status = ?, finished_at = ?, duration_ms = ?, output_tail = ?, error = ?
		  WHERE id = ?`,
		status, Text(finishedAt), durationMS, tail, errText, id)
	if err != nil {
		return fmt.Errorf("finish database operation: %w", err)
	}
	return nil
}

// LatestDatabaseOperation returns the newest operation for a database, or
// across all databases when databaseID is empty.
func (r *ResourceRepo) LatestDatabaseOperation(ctx context.Context, databaseID string) (*DatabaseOperation, error) {
	var row *sql.Row
	if databaseID == "" {
		row = r.db.QueryRowContext(ctx,
			`SELECT `+databaseOperationColumns+` FROM database_operations
			  ORDER BY started_at DESC LIMIT 1`)
	} else {
		row = r.db.QueryRowContext(ctx,
			`SELECT `+databaseOperationColumns+` FROM database_operations
			  WHERE database_id = ? ORDER BY started_at DESC LIMIT 1`, databaseID)
	}
	op, err := scanDatabaseOperation(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return op, err
}

// ListDatabaseOperations returns recent operations for a database.
func (r *ResourceRepo) ListDatabaseOperations(ctx context.Context, databaseID string, limit int) ([]*DatabaseOperation, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+databaseOperationColumns+` FROM database_operations
		  WHERE database_id = ? ORDER BY started_at DESC LIMIT ?`, databaseID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []*DatabaseOperation{}
	for rows.Next() {
		op, err := scanDatabaseOperation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, op)
	}
	return out, rows.Err()
}

// PatchDatabaseStatus updates the database state.
func (r *ResourceRepo) PatchDatabaseStatus(ctx context.Context, id, status string) error {
	res, err := r.db.ExecContext(ctx,
		`UPDATE databases SET status = ?, updated_at = ? WHERE id = ?`, status, Text(time.Now().UTC()), id)
	if err != nil {
		return err
	}
	return rowsAffected(res)
}

// DeleteDatabase removes a database record.
func (r *ResourceRepo) DeleteDatabase(ctx context.Context, id string) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM databases WHERE id = ?`, id)
	if err != nil {
		return err
	}
	return rowsAffected(res)
}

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
