package db

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// BuildResourceSettings is the singleton set of operator overrides for the
// build sandbox limits and the build-cache ceiling, edited from the server
// page's Build sandbox section. Zero means unset at every level: CPU/memory
// fall back to BUILD_*_LIMIT env values, then node-size auto values; the
// cache follows BUILD_CACHE_KEEP, where -1 means explicitly unbounded.
type BuildResourceSettings struct {
	SandboxCPU         float64   `json:"sandboxCpu"`
	SandboxMemoryBytes int64     `json:"sandboxMemoryBytes"`
	CacheKeepBytes     int64     `json:"cacheKeepBytes"`
	UpdatedAt          time.Time `json:"updatedAt"`
}

// BuildResourceRepo persists the singleton build-resource overrides.
type BuildResourceRepo struct{ db *sql.DB }

func (r *BuildResourceRepo) ensure(ctx context.Context) error {
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO build_resource_settings (id, updated_at) VALUES ('local', ?)
		 ON CONFLICT (id) DO NOTHING`, Text(time.Now().UTC()))
	return err
}

// Settings returns the singleton overrides, creating the zero row on first use.
func (r *BuildResourceRepo) Settings(ctx context.Context) (*BuildResourceSettings, error) {
	if err := r.ensure(ctx); err != nil {
		return nil, fmt.Errorf("ensure build resource settings: %w", err)
	}
	var s BuildResourceSettings
	var updated string
	if err := r.db.QueryRowContext(ctx,
		`SELECT sandbox_cpu, sandbox_memory_bytes, cache_keep_bytes, updated_at
		   FROM build_resource_settings WHERE id = 'local'`).
		Scan(&s.SandboxCPU, &s.SandboxMemoryBytes, &s.CacheKeepBytes, &updated); err != nil {
		return nil, fmt.Errorf("read build resource settings: %w", err)
	}
	s.UpdatedAt = Parse(updated)
	return &s, nil
}

// SaveSettings writes the singleton overrides.
func (r *BuildResourceRepo) SaveSettings(ctx context.Context, s *BuildResourceSettings) error {
	if s == nil {
		return fmt.Errorf("build resource settings are required")
	}
	if err := r.ensure(ctx); err != nil {
		return fmt.Errorf("ensure build resource settings: %w", err)
	}
	now := Text(time.Now().UTC())
	res, err := r.db.ExecContext(ctx,
		`UPDATE build_resource_settings
		    SET sandbox_cpu = ?, sandbox_memory_bytes = ?, cache_keep_bytes = ?, updated_at = ?
		  WHERE id = 'local'`,
		s.SandboxCPU, s.SandboxMemoryBytes, s.CacheKeepBytes, now)
	if err != nil {
		return fmt.Errorf("save build resource settings: %w", err)
	}
	if err := rowsAffected(res); err != nil {
		return err
	}
	s.UpdatedAt = Parse(now)
	return nil
}
