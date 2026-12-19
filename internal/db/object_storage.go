package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// ObjectStorageRepo persists S3 storage resources, their buckets and
// scoped access keys (migration 024). It follows the ResourceRepo
// conventions: Text() timestamps, ErrNotFound on missing rows, and the
// ? placeholder dialect shared by sqlite/postgres drivers.
type ObjectStorageRepo struct {
	db *sql.DB
}

const s3StorageColumns = `id, environment_id, node_id, name, engine, image, status,
	description, endpoint_host, region, admin_access_key, admin_secret_enc,
	loopback_port, force_path_style, extra_env, last_operation_log, last_operation_at, cpu_limit,
	memory_limit_bytes, cpu_shares, cpuset_cpus, memory_reservation_bytes,
	memory_swap_bytes, swappiness, created_at, updated_at`

func marshalS3ExtraEnv(vars []S3EnvVar) string {
	if len(vars) == 0 {
		return "[]"
	}
	raw, err := json.Marshal(vars)
	if err != nil {
		return "[]"
	}
	return string(raw)
}

func unmarshalS3ExtraEnv(raw string) []S3EnvVar {
	var vars []S3EnvVar
	if raw == "" || json.Unmarshal([]byte(raw), &vars) != nil {
		return []S3EnvVar{}
	}
	return vars
}

func (r *ObjectStorageRepo) CreateS3Storage(ctx context.Context, s *S3Storage) error {
	now := Text(time.Now().UTC())
	var lastOp any
	if s.LastOperationAt != nil {
		lastOp = Text(*s.LastOperationAt)
	}
	if _, err := r.db.ExecContext(ctx,
		`INSERT INTO s3_storages (`+s3StorageColumns+`)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.ID, s.EnvironmentID, s.NodeID, s.Name, s.Engine, s.Image, s.Status,
		s.Description, s.EndpointHost, s.Region, s.AdminAccessKey, s.AdminSecretEnc,
		s.LoopbackPort, boolToInt(s.ForcePathStyle), marshalS3ExtraEnv(s.ExtraEnv),
		s.LastOperationLog, lastOp, s.CPULimit, s.MemoryLimitBytes,
		s.CPUShares, s.CpusetCpus, s.MemoryReservationBytes, s.MemorySwapBytes,
		s.Swappiness, now, now); err != nil {
		return fmt.Errorf("insert s3 storage: %w", err)
	}
	s.CreatedAt, s.UpdatedAt = Parse(now), Parse(now)
	return nil
}

func scanS3Storage(scanner interface{ Scan(...any) error }) (*S3Storage, error) {
	var s S3Storage
	var nodeID, createdAt, updatedAt, lastOpAt sql.NullString
	var forcePathStyle int64
	var extraEnv string
	err := scanner.Scan(&s.ID, &s.EnvironmentID, &nodeID, &s.Name, &s.Engine, &s.Image,
		&s.Status, &s.Description, &s.EndpointHost, &s.Region, &s.AdminAccessKey,
		&s.AdminSecretEnc, &s.LoopbackPort, &forcePathStyle, &extraEnv,
		&s.LastOperationLog, &lastOpAt, &s.CPULimit,
		&s.MemoryLimitBytes, &s.CPUShares, &s.CpusetCpus, &s.MemoryReservationBytes,
		&s.MemorySwapBytes, &s.Swappiness, &createdAt, &updatedAt)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil, ErrNotFound
	case err != nil:
		return nil, err
	}
	s.NodeID = nullString(nodeID)
	s.ForcePathStyle = forcePathStyle != 0
	s.ExtraEnv = unmarshalS3ExtraEnv(extraEnv)
	if lastOpAt.Valid {
		at := Parse(nullString(lastOpAt))
		s.LastOperationAt = &at
	}
	s.CreatedAt, s.UpdatedAt = Parse(nullString(createdAt)), Parse(nullString(updatedAt))
	return &s, nil
}

func (r *ObjectStorageRepo) S3StorageByID(ctx context.Context, id string) (*S3Storage, error) {
	s, err := scanS3Storage(r.db.QueryRowContext(ctx,
		`SELECT `+s3StorageColumns+`
		   FROM s3_storages WHERE id = ?`, id))
	if err != nil {
		return nil, fmt.Errorf("s3 storage %s: %w", id, err)
	}
	return s, nil
}

func (r *ObjectStorageRepo) ListS3Storages(ctx context.Context) ([]*S3Storage, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+s3StorageColumns+`
		   FROM s3_storages ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*S3Storage
	for rows.Next() {
		s, err := scanS3Storage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (r *ObjectStorageRepo) S3StoragesByEnvironment(ctx context.Context, envID string) ([]*S3Storage, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+s3StorageColumns+`
		   FROM s3_storages WHERE environment_id = ? ORDER BY created_at DESC`, envID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*S3Storage
	for rows.Next() {
		s, err := scanS3Storage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// UpdateS3Storage writes the editable fields (name, description, public
// endpoint host, region, loopback port, force-path-style, extra env and
// resource constraints). Engine, environment and node are immutable
// after creation.
func (r *ObjectStorageRepo) UpdateS3Storage(ctx context.Context, s *S3Storage) error {
	res, err := r.db.ExecContext(ctx,
		`UPDATE s3_storages
		    SET name = ?, description = ?, endpoint_host = ?, region = ?,
		        loopback_port = ?, force_path_style = ?, extra_env = ?,
		        cpu_limit = ?, memory_limit_bytes = ?, cpu_shares = ?,
		        cpuset_cpus = ?, memory_reservation_bytes = ?,
		        memory_swap_bytes = ?, swappiness = ?, updated_at = ?
		  WHERE id = ?`,
		s.Name, s.Description, s.EndpointHost, s.Region, s.LoopbackPort,
		boolToInt(s.ForcePathStyle), marshalS3ExtraEnv(s.ExtraEnv),
		s.CPULimit, s.MemoryLimitBytes,
		s.CPUShares, s.CpusetCpus, s.MemoryReservationBytes, s.MemorySwapBytes,
		s.Swappiness, Text(time.Now().UTC()), s.ID)
	if err != nil {
		return fmt.Errorf("update s3 storage: %w", err)
	}
	return rowsAffected(res)
}

// PatchS3StorageStatus changes only the lifecycle status.
func (r *ObjectStorageRepo) PatchS3StorageStatus(ctx context.Context, id, status string) error {
	res, err := r.db.ExecContext(ctx,
		`UPDATE s3_storages SET status = ?, updated_at = ? WHERE id = ?`,
		status, Text(time.Now().UTC()), id)
	if err != nil {
		return fmt.Errorf("patch s3 storage status: %w", err)
	}
	return rowsAffected(res)
}

// PatchS3StorageOperation stores the latest lifecycle log (Deployment
// logs section) with its timestamp.
func (r *ObjectStorageRepo) PatchS3StorageOperation(ctx context.Context, id, log string) error {
	now := time.Now().UTC()
	res, err := r.db.ExecContext(ctx,
		`UPDATE s3_storages SET last_operation_log = ?, last_operation_at = ?, updated_at = ? WHERE id = ?`,
		log, Text(now), Text(now), id)
	if err != nil {
		return fmt.Errorf("patch s3 storage operation log: %w", err)
	}
	return rowsAffected(res)
}

// DeleteS3Storage removes the storage row and its buckets/keys.
func (r *ObjectStorageRepo) DeleteS3Storage(ctx context.Context, id string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM s3_access_keys WHERE bucket_id IN (SELECT id FROM s3_buckets WHERE storage_id = ?)`, id); err != nil {
		return fmt.Errorf("delete s3 keys: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM s3_buckets WHERE storage_id = ?`, id); err != nil {
		return fmt.Errorf("delete s3 buckets: %w", err)
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM s3_storages WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete s3 storage: %w", err)
	}
	if err := rowsAffected(res); err != nil {
		return err
	}
	return tx.Commit()
}

// --- buckets ---

const s3BucketColumns = `id, storage_id, project_id, environment_id, name, engine_bucket_id, created_at, updated_at`

func (r *ObjectStorageRepo) CreateS3Bucket(ctx context.Context, b *S3Bucket) error {
	now := Text(time.Now().UTC())
	if _, err := r.db.ExecContext(ctx,
		`INSERT INTO s3_buckets (`+s3BucketColumns+`)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		b.ID, b.StorageID, b.ProjectID, b.EnvironmentID, b.Name, b.EngineBucketID, now, now); err != nil {
		return fmt.Errorf("insert s3 bucket: %w", err)
	}
	b.CreatedAt, b.UpdatedAt = Parse(now), Parse(now)
	return nil
}

func scanS3Bucket(scanner interface{ Scan(...any) error }) (*S3Bucket, error) {
	var b S3Bucket
	var createdAt, updatedAt sql.NullString
	err := scanner.Scan(&b.ID, &b.StorageID, &b.ProjectID, &b.EnvironmentID, &b.Name,
		&b.EngineBucketID, &createdAt, &updatedAt)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil, ErrNotFound
	case err != nil:
		return nil, err
	}
	b.CreatedAt, b.UpdatedAt = Parse(nullString(createdAt)), Parse(nullString(updatedAt))
	return &b, nil
}

func (r *ObjectStorageRepo) S3BucketByID(ctx context.Context, id string) (*S3Bucket, error) {
	b, err := scanS3Bucket(r.db.QueryRowContext(ctx,
		`SELECT `+s3BucketColumns+`
		   FROM s3_buckets WHERE id = ?`, id))
	if err != nil {
		return nil, fmt.Errorf("s3 bucket %s: %w", id, err)
	}
	return b, nil
}

func (r *ObjectStorageRepo) S3BucketByName(ctx context.Context, name string) (*S3Bucket, error) {
	b, err := scanS3Bucket(r.db.QueryRowContext(ctx,
		`SELECT `+s3BucketColumns+`
		   FROM s3_buckets WHERE name = ?`, name))
	if err != nil {
		return nil, fmt.Errorf("s3 bucket %s: %w", name, err)
	}
	return b, nil
}

func (r *ObjectStorageRepo) S3BucketsByStorage(ctx context.Context, storageID string) ([]*S3Bucket, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+s3BucketColumns+`
		   FROM s3_buckets WHERE storage_id = ? ORDER BY created_at DESC`, storageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*S3Bucket
	for rows.Next() {
		b, err := scanS3Bucket(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (r *ObjectStorageRepo) DeleteS3Bucket(ctx context.Context, id string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM s3_access_keys WHERE bucket_id = ?`, id); err != nil {
		return fmt.Errorf("delete s3 bucket keys: %w", err)
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM s3_buckets WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete s3 bucket: %w", err)
	}
	if err := rowsAffected(res); err != nil {
		return err
	}
	return tx.Commit()
}

// --- access keys ---

const s3AccessKeyColumns = `id, bucket_id, application_id, name, access_key_id, secret_enc, can_read, can_write, created_at, revoked_at`

func (r *ObjectStorageRepo) CreateS3AccessKey(ctx context.Context, k *S3AccessKey) error {
	now := Text(time.Now().UTC())
	var appID any
	if k.ApplicationID != "" {
		appID = k.ApplicationID
	}
	if _, err := r.db.ExecContext(ctx,
		`INSERT INTO s3_access_keys (`+s3AccessKeyColumns+`)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, NULL)`,
		k.ID, k.BucketID, appID, k.Name, k.AccessKeyID, k.SecretEnc,
		boolToInt(k.CanRead), boolToInt(k.CanWrite), now); err != nil {
		return fmt.Errorf("insert s3 access key: %w", err)
	}
	k.CreatedAt = Parse(now)
	return nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func scanS3AccessKey(scanner interface{ Scan(...any) error }) (*S3AccessKey, error) {
	var k S3AccessKey
	var appID, createdAt, revokedAt sql.NullString
	var canRead, canWrite int64
	err := scanner.Scan(&k.ID, &k.BucketID, &appID, &k.Name, &k.AccessKeyID, &k.SecretEnc,
		&canRead, &canWrite, &createdAt, &revokedAt)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil, ErrNotFound
	case err != nil:
		return nil, err
	}
	k.ApplicationID = nullString(appID)
	k.CanRead = canRead != 0
	k.CanWrite = canWrite != 0
	k.CreatedAt = Parse(nullString(createdAt))
	if revokedAt.Valid {
		at := Parse(nullString(revokedAt))
		k.RevokedAt = &at
	}
	return &k, nil
}

func (r *ObjectStorageRepo) S3AccessKeyByID(ctx context.Context, id string) (*S3AccessKey, error) {
	k, err := scanS3AccessKey(r.db.QueryRowContext(ctx,
		`SELECT `+s3AccessKeyColumns+`
		   FROM s3_access_keys WHERE id = ?`, id))
	if err != nil {
		return nil, fmt.Errorf("s3 access key %s: %w", id, err)
	}
	return k, nil
}

func (r *ObjectStorageRepo) S3AccessKeysByBucket(ctx context.Context, bucketID string) ([]*S3AccessKey, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+s3AccessKeyColumns+`
		   FROM s3_access_keys WHERE bucket_id = ? ORDER BY created_at DESC`, bucketID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*S3AccessKey
	for rows.Next() {
		k, err := scanS3AccessKey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (r *ObjectStorageRepo) RevokeS3AccessKey(ctx context.Context, id string) error {
	res, err := r.db.ExecContext(ctx,
		`UPDATE s3_access_keys SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`,
		Text(time.Now().UTC()), id)
	if err != nil {
		return fmt.Errorf("revoke s3 access key: %w", err)
	}
	return rowsAffected(res)
}

// RestoreS3AccessKey clears revoked_at when an engine-side revocation failed
// after the panel row was marked revoked, keeping DB and engine consistent.
func (r *ObjectStorageRepo) RestoreS3AccessKey(ctx context.Context, id string) error {
	res, err := r.db.ExecContext(ctx,
		`UPDATE s3_access_keys SET revoked_at = NULL WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("restore s3 access key: %w", err)
	}
	return rowsAffected(res)
}

// SetS3AccessKeyApplication updates the optional application link on a key.
func (r *ObjectStorageRepo) SetS3AccessKeyApplication(ctx context.Context, id, applicationID string) error {
	var appID any
	if applicationID != "" {
		appID = applicationID
	}
	res, err := r.db.ExecContext(ctx,
		`UPDATE s3_access_keys SET application_id = ? WHERE id = ?`, appID, id)
	if err != nil {
		return fmt.Errorf("link s3 access key application: %w", err)
	}
	return rowsAffected(res)
}
