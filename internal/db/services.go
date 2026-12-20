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
		   description, endpoint_host, credentials_enc, assets, last_operation_log, deployed_compose_hash,
		   gzip_enabled, search_indexing, www_redirect, tls_enabled, redirect_https, dns_status, dns_checked_at,
		   created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.ID, s.EnvironmentID, NullString(s.NodeID), s.Name, s.Kind, s.Compose, s.Status,
		s.Description, s.EndpointHost, s.CredentialsEnc, s.Assets, s.LastOperationLog, s.DeployedComposeHash,
		boolToInt(s.GzipEnabled), boolToInt(s.SearchIndexing), s.WWWRedirect, boolToInt(s.TlsEnabled),
		boolToInt(s.RedirectHTTPS), s.DNSStatus, TextOptional(s.DNSCheckedAt), now, now); err != nil {
		return fmt.Errorf("insert service: %w", err)
	}
	s.CreatedAt, s.UpdatedAt = Parse(now), Parse(now)
	return nil
}

const serviceColumns = `id, environment_id, node_id, name, kind, compose, status,
	description, endpoint_host, credentials_enc, assets, last_operation_log, deployed_compose_hash,
	gzip_enabled, search_indexing, www_redirect, tls_enabled, redirect_https, dns_status, dns_checked_at,
	created_at, updated_at`

func scanService(scanner interface{ Scan(...any) error }) (*Service, error) {
	var s Service
	var nodeID, dnsCheckedAt, createdAt, updatedAt sql.NullString
	var gzipEnabled, searchIndexing, tlsEnabled, redirectHTTPS int64
	err := scanner.Scan(&s.ID, &s.EnvironmentID, &nodeID, &s.Name, &s.Kind, &s.Compose, &s.Status,
		&s.Description, &s.EndpointHost, &s.CredentialsEnc, &s.Assets, &s.LastOperationLog, &s.DeployedComposeHash,
		&gzipEnabled, &searchIndexing, &s.WWWRedirect, &tlsEnabled, &redirectHTTPS, &s.DNSStatus, &dnsCheckedAt,
		&createdAt, &updatedAt)
	s.GzipEnabled = gzipEnabled != 0
	s.SearchIndexing = searchIndexing != 0
	s.TlsEnabled = tlsEnabled != 0
	s.RedirectHTTPS = redirectHTTPS != 0
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil, ErrNotFound
	case err != nil:
		return nil, err
	}
	s.NodeID = nullString(nodeID)
	s.DNSCheckedAt = optionalTime(dnsCheckedAt)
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
		   deployed_compose_hash = ?, gzip_enabled = ?, search_indexing = ?, www_redirect = ?, tls_enabled = ?,
		   redirect_https = ?, dns_status = ?, dns_checked_at = ?,
		   updated_at = ? WHERE id = ?`,
		NullString(s.NodeID), s.Name, s.Kind, s.Compose, s.Status,
		s.Description, s.EndpointHost, s.CredentialsEnc, s.Assets, s.LastOperationLog,
		s.DeployedComposeHash, boolToInt(s.GzipEnabled), boolToInt(s.SearchIndexing), s.WWWRedirect, boolToInt(s.TlsEnabled),
		boolToInt(s.RedirectHTTPS), s.DNSStatus, TextOptional(s.DNSCheckedAt),
		Text(time.Now().UTC()), s.ID)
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

// PatchServiceDomainCheck records the cached DNS check outcome for a
// service's public hostname without touching any other column.
func (r *ResourceRepo) PatchServiceDomainCheck(ctx context.Context, id, status string, at time.Time) error {
	res, err := r.db.ExecContext(ctx,
		`UPDATE services SET dns_status = ?, dns_checked_at = ?, updated_at = ? WHERE id = ?`,
		status, Text(at), Text(time.Now().UTC()), id)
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
