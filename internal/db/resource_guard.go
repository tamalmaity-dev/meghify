package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/tamalmaity-dev/meghify/internal/config"
)

// Resource guard action, metric and event-state values shared by the
// scheduler, API and UI.
const (
	GuardActionNotify   = "notify"
	GuardActionThrottle = "throttle"
	GuardActionStop     = "stop"
	// GuardActionRestore is recorded when a throttled container calms down
	// and its saved CPU limit is put back.
	GuardActionRestore = "restore"

	GuardMetricCPU        = "cpu"
	GuardMetricMemory     = "memory"
	GuardMetricHostMemory = "host_memory"
	GuardMetricHostCPU    = "host_cpu"
	GuardMetricHostDisk   = "host_disk"

	// Workload kinds recorded on events.
	GuardWorkloadApplication = "application"
	GuardWorkloadDatabase    = "database"
	GuardWorkloadService     = "service"
	GuardWorkloadSandbox     = "sandbox"
	GuardWorkloadS3Storage   = "s3_storage"
	// GuardMetricMemoryGrowth is a leak-trend detection: steady memory
	// growth projected to reach the limit soon, acted on before the
	// percentage threshold itself is crossed.
	GuardMetricMemoryGrowth = "memory_growth"

	GuardStatusSuccess = "success"
	GuardStatusFailed  = "failed"
)

// ResourceGuardSettings is the panel-wide resource protection configuration.
// The guard samples application containers on every managed server; these
// defaults apply unless an application overrides them.
type ResourceGuardSettings struct {
	Enabled                bool      `json:"enabled"`
	CPUEnabled             bool      `json:"cpuEnabled"`
	CPUPercent             int       `json:"cpuPercent"`
	CPUDurationSeconds     int       `json:"cpuDurationSeconds"`
	CPUAction              string    `json:"cpuAction"`
	CPUThrottlePercent     int       `json:"cpuThrottlePercent"`
	MemoryEnabled          bool      `json:"memoryEnabled"`
	MemoryPercent          int       `json:"memoryPercent"`
	MemoryDurationSeconds  int       `json:"memoryDurationSeconds"`
	MemoryAction           string    `json:"memoryAction"`
	HostMemoryEnabled      bool      `json:"hostMemoryEnabled"`
	HostMemoryPercent      int       `json:"hostMemoryPercent"`
	HostMemoryDurationSecs int       `json:"hostMemoryDurationSeconds"`
	HostCPUEnabled         bool      `json:"hostCpuEnabled"`
	HostCPUPercent         int       `json:"hostCpuPercent"`
	HostCPUDurationSecs    int       `json:"hostCpuDurationSeconds"`
	HostDiskEnabled        bool      `json:"hostDiskEnabled"`
	HostDiskPercent        int       `json:"hostDiskPercent"`
	HostDiskDurationSecs   int       `json:"hostDiskDurationSeconds"`
	GraceSeconds           int       `json:"graceSeconds"`
	CooldownSeconds        int       `json:"cooldownSeconds"`
	UpdatedAt              time.Time `json:"updatedAt"`
}

// DefaultResourceGuardSettings is used until the operator saves a policy.
// CPU defaults to throttle+notify (the least destructive useful action);
// memory defaults to stop because a full host is dangerous to every workload.
//
// The thresholds are deliberately sized for a small VPS. The original 90% CPU
// default could never fire on a 2-core box: one pegged core is only ~50% of the
// host, so a runaway single-core process was never caught. 40% leaves a margin
// below that ~50% (Docker reports a full core as ~99.97% per-core, which is
// ~49.98% of the host) and still leaves room on larger machines. Throttling to
// 25% of the host (half a core on two cores) actually relieves the pressure it
// detected.
func DefaultResourceGuardSettings() ResourceGuardSettings {
	return ResourceGuardSettings{
		Enabled:                true,
		CPUEnabled:             true,
		CPUPercent:             40,
		CPUDurationSeconds:     600,
		CPUAction:              GuardActionThrottle,
		CPUThrottlePercent:     25,
		MemoryEnabled:          true,
		MemoryPercent:          60,
		MemoryDurationSeconds:  300,
		MemoryAction:           GuardActionStop,
		HostMemoryEnabled:      true,
		HostMemoryPercent:      90,
		HostMemoryDurationSecs: 120,
		HostCPUEnabled:         true,
		HostCPUPercent:         90,
		HostCPUDurationSecs:    120,
		HostDiskEnabled:        true,
		HostDiskPercent:        95,
		HostDiskDurationSecs:   60,
		// Act soon after a container (re)starts instead of waiting five minutes.
		GraceSeconds:    60,
		CooldownSeconds: 900,
	}
}

// ResourceGuardEvent is one decision or attempted action, shown in the server
// page and application runtime card.
type ResourceGuardEvent struct {
	ID               string  `json:"id"`
	ApplicationID    string  `json:"applicationId"`
	ApplicationName  string  `json:"applicationName"`
	NodeID           string  `json:"nodeId"`
	ContainerID      string  `json:"containerId"`
	ContainerName    string  `json:"containerName"`
	Metric           string  `json:"metric"`
	Action           string  `json:"action"`
	Status           string  `json:"status"`
	ObservedPercent  float64 `json:"observedPercent"`
	ThresholdPercent int     `json:"thresholdPercent"`
	DurationSeconds  int     `json:"durationSeconds"`
	UsageBytes       int64   `json:"usageBytes,omitempty"`
	LimitBytes       int64   `json:"limitBytes,omitempty"`
	// WorkloadKind is application|database|service|sandbox. ApplicationID
	// holds the workload record id for every kind.
	WorkloadKind string    `json:"workloadKind,omitempty"`
	Message      string    `json:"message"`
	Error        string    `json:"error,omitempty"`
	CreatedAt    time.Time `json:"createdAt"`
}

// ResourceGuardRepo persists the singleton guard policy and its action history.
type ResourceGuardRepo struct{ db *sql.DB }

// Settings returns the singleton policy, creating defaults on first use.
func (r *ResourceGuardRepo) Settings(ctx context.Context) (*ResourceGuardSettings, error) {
	now := Text(time.Now().UTC())
	// Seed the row with the Go defaults, not the table's column defaults: a new
	// install must get the current policy even though an older migration created
	// the table with the previous values.
	d := DefaultResourceGuardSettings()
	if _, err := r.db.ExecContext(ctx,
		`INSERT INTO resource_guard_settings
		    (id, enabled, cpu_enabled, cpu_percent, cpu_duration_seconds, cpu_action,
		     cpu_throttle_percent, memory_enabled, memory_percent,
		     memory_duration_seconds, memory_action, host_memory_enabled,
		     host_memory_percent, host_memory_duration_seconds, host_cpu_enabled,
		     host_cpu_percent, host_cpu_duration_seconds, host_disk_enabled,
		     host_disk_percent, host_disk_duration_seconds, grace_seconds,
		     cooldown_seconds, updated_at)
		 VALUES ('panel', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT (id) DO NOTHING`,
		d.Enabled, d.CPUEnabled, d.CPUPercent, d.CPUDurationSeconds, d.CPUAction,
		d.CPUThrottlePercent, d.MemoryEnabled, d.MemoryPercent,
		d.MemoryDurationSeconds, d.MemoryAction, d.HostMemoryEnabled,
		d.HostMemoryPercent, d.HostMemoryDurationSecs, d.HostCPUEnabled,
		d.HostCPUPercent, d.HostCPUDurationSecs, d.HostDiskEnabled,
		d.HostDiskPercent, d.HostDiskDurationSecs, d.GraceSeconds,
		d.CooldownSeconds, now); err != nil {
		return nil, fmt.Errorf("ensure resource guard settings: %w", err)
	}

	var s ResourceGuardSettings
	var updated string
	err := r.db.QueryRowContext(ctx,
		`SELECT enabled, cpu_enabled, cpu_percent, cpu_duration_seconds, cpu_action,
		        cpu_throttle_percent, memory_enabled, memory_percent,
		        memory_duration_seconds, memory_action, host_memory_enabled,
		        host_memory_percent, host_memory_duration_seconds, host_cpu_enabled,
		        host_cpu_percent, host_cpu_duration_seconds, host_disk_enabled,
		        host_disk_percent, host_disk_duration_seconds, grace_seconds,
		        cooldown_seconds, updated_at
		   FROM resource_guard_settings WHERE id = 'panel'`).
		Scan(&s.Enabled, &s.CPUEnabled, &s.CPUPercent, &s.CPUDurationSeconds,
			&s.CPUAction, &s.CPUThrottlePercent, &s.MemoryEnabled, &s.MemoryPercent,
			&s.MemoryDurationSeconds, &s.MemoryAction, &s.HostMemoryEnabled,
			&s.HostMemoryPercent, &s.HostMemoryDurationSecs, &s.HostCPUEnabled,
			&s.HostCPUPercent, &s.HostCPUDurationSecs, &s.HostDiskEnabled,
			&s.HostDiskPercent, &s.HostDiskDurationSecs, &s.GraceSeconds,
			&s.CooldownSeconds, &updated)
	if err != nil {
		return nil, fmt.Errorf("read resource guard settings: %w", err)
	}
	s.UpdatedAt = Parse(updated)
	return &s, nil
}

// SaveSettings writes the singleton policy.
func (r *ResourceGuardRepo) SaveSettings(ctx context.Context, s *ResourceGuardSettings) error {
	if s == nil {
		return errors.New("resource guard settings are required")
	}
	now := Text(time.Now().UTC())
	if _, err := r.db.ExecContext(ctx,
		`INSERT INTO resource_guard_settings (id, updated_at) VALUES ('panel', ?)
		 ON CONFLICT (id) DO NOTHING`, now); err != nil {
		return fmt.Errorf("ensure resource guard settings: %w", err)
	}
	res, err := r.db.ExecContext(ctx,
		`UPDATE resource_guard_settings
		    SET enabled = ?, cpu_enabled = ?, cpu_percent = ?, cpu_duration_seconds = ?,
		        cpu_action = ?, cpu_throttle_percent = ?, memory_enabled = ?,
		        memory_percent = ?, memory_duration_seconds = ?, memory_action = ?,
		        host_memory_enabled = ?, host_memory_percent = ?,
		        host_memory_duration_seconds = ?, host_cpu_enabled = ?,
		        host_cpu_percent = ?, host_cpu_duration_seconds = ?,
		        host_disk_enabled = ?, host_disk_percent = ?,
		        host_disk_duration_seconds = ?,
		        grace_seconds = ?, cooldown_seconds = ?, updated_at = ?
		  WHERE id = 'panel'`,
		s.Enabled, s.CPUEnabled, s.CPUPercent, s.CPUDurationSeconds, s.CPUAction,
		s.CPUThrottlePercent, s.MemoryEnabled, s.MemoryPercent,
		s.MemoryDurationSeconds, s.MemoryAction, s.HostMemoryEnabled,
		s.HostMemoryPercent, s.HostMemoryDurationSecs, s.HostCPUEnabled,
		s.HostCPUPercent, s.HostCPUDurationSecs, s.HostDiskEnabled,
		s.HostDiskPercent, s.HostDiskDurationSecs, s.GraceSeconds,
		s.CooldownSeconds, now)
	if err != nil {
		return fmt.Errorf("save resource guard settings: %w", err)
	}
	if err := rowsAffected(res); err != nil {
		return err
	}
	s.UpdatedAt = Parse(now)
	return nil
}

// AddEvent records one guard decision.
func (r *ResourceGuardRepo) AddEvent(ctx context.Context, event *ResourceGuardEvent) error {
	if event == nil {
		return errors.New("resource guard event is required")
	}
	if event.WorkloadKind == "" {
		event.WorkloadKind = GuardWorkloadApplication
	}
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO resource_guard_events
		    (id, application_id, application_name, node_id, container_id,
		     container_name, metric, action, status, observed_percent,
		     threshold_percent, duration_seconds, usage_bytes, limit_bytes,
		     workload_kind, message, error, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		event.ID, event.ApplicationID, event.ApplicationName, event.NodeID,
		event.ContainerID, event.ContainerName, event.Metric, event.Action,
		event.Status, event.ObservedPercent, event.ThresholdPercent,
		event.DurationSeconds, event.UsageBytes, event.LimitBytes,
		event.WorkloadKind, event.Message, event.Error, Text(event.CreatedAt))
	if err != nil {
		return fmt.Errorf("insert resource guard event: %w", err)
	}
	return nil
}

// Events returns recent decisions, optionally scoped to one application.
func (r *ResourceGuardRepo) Events(ctx context.Context, appID string, limit int) ([]*ResourceGuardEvent, error) {
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	query := `SELECT id, application_id, application_name, node_id, container_id,
	                 container_name, metric, action, status, observed_percent,
	                 threshold_percent, duration_seconds, usage_bytes, limit_bytes,
	                 workload_kind, message, error, created_at
	            FROM resource_guard_events`
	args := make([]any, 0, 2)
	if strings.TrimSpace(appID) != "" {
		query += ` WHERE application_id = ?`
		args = append(args, strings.TrimSpace(appID))
	}
	query += ` ORDER BY created_at DESC LIMIT ?`
	args = append(args, limit)

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list resource guard events: %w", err)
	}
	defer rows.Close()

	out := make([]*ResourceGuardEvent, 0, limit)
	for rows.Next() {
		var event ResourceGuardEvent
		var created string
		if err := rows.Scan(&event.ID, &event.ApplicationID, &event.ApplicationName,
			&event.NodeID, &event.ContainerID, &event.ContainerName, &event.Metric,
			&event.Action, &event.Status, &event.ObservedPercent,
			&event.ThresholdPercent, &event.DurationSeconds, &event.UsageBytes,
			&event.LimitBytes, &event.WorkloadKind, &event.Message,
			&event.Error, &created); err != nil {
			return nil, err
		}
		event.CreatedAt = Parse(created)
		out = append(out, &event)
	}
	return out, rows.Err()
}

// PruneEvents keeps the action history bounded.
func (r *ResourceGuardRepo) PruneEvents(ctx context.Context, before time.Time) (int64, error) {
	res, err := r.db.ExecContext(ctx,
		`DELETE FROM resource_guard_events WHERE created_at < ?`, Text(before))
	if err != nil {
		return 0, fmt.Errorf("prune resource guard events: %w", err)
	}
	return res.RowsAffected()
}

// --- container metrics (historical charts) -----------------------------------

// ContainerMetric is one persisted usage sample for a workload container.
// StorageBytes is the container's on-disk footprint at sample time: its
// writable layer plus the sizes of its attached named volumes (a volume
// shared by several containers of one workload is attributed to the first
// of them, so summing a workload's rows never double-counts it). Zero on
// rows recorded before storage sampling existed.
type ContainerMetric struct {
	ID            string    `json:"id"`
	WorkloadKind  string    `json:"workloadKind"`
	WorkloadID    string    `json:"workloadId"`
	WorkloadName  string    `json:"workloadName"`
	ContainerID   string    `json:"containerId"`
	ContainerName string    `json:"containerName"`
	NodeID        string    `json:"nodeId"`
	CPUPercent    float64   `json:"cpuPercent"`
	MemoryBytes   int64     `json:"memoryBytes"`
	StorageBytes  int64     `json:"storageBytes"`
	RecordedAt    time.Time `json:"recordedAt"`
}

// ContainerMetricPoint is one downsampled chart point. CPU, memory and
// storage are combined totals across every container the workload had at
// each sample instant in the bucket, averaged over those instants — a
// three-container stack charts the sum its containers actually used, not
// the average container.
type ContainerMetricPoint struct {
	At           time.Time `json:"t"`
	CPUPercent   float64   `json:"cpuPercent"`
	MemoryBytes  int64     `json:"memoryBytes"`
	StorageBytes int64     `json:"storageBytes"`
	// Containers is the average number of containers sampled per instant
	// in the bucket (1 for a single-container workload).
	Containers float64 `json:"containers"`
}

// InsertContainerMetrics stores one guard pass of samples in a transaction.
func (r *ResourceGuardRepo) InsertContainerMetrics(ctx context.Context, rows []*ContainerMetric) error {
	if len(rows) == 0 {
		return nil
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("insert container metrics: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.PrepareContext(ctx,
		`INSERT INTO container_metrics (id, workload_kind, workload_id, workload_name,
		     container_id, container_name, node_id, cpu_percent, memory_bytes, storage_bytes, recorded_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("insert container metrics: %w", err)
	}
	defer func() { _ = stmt.Close() }()
	for _, row := range rows {
		if _, err := stmt.ExecContext(ctx, row.ID, row.WorkloadKind, row.WorkloadID,
			row.WorkloadName, row.ContainerID, row.ContainerName, row.NodeID,
			row.CPUPercent, row.MemoryBytes, row.StorageBytes, Text(row.RecordedAt)); err != nil {
			return fmt.Errorf("insert container metrics: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("insert container metrics: %w", err)
	}
	return nil
}

// ContainerMetricPoints returns combined samples for one workload since
// the given time, oldest first. The inner query sums every container the
// workload had at each sample instant (all rows of one guard pass share
// the same recorded_at), and the outer query averages those combined
// totals into time buckets — so a stack's chart shows what the whole
// service used. Aggregation happens in SQL with a dialect-specific epoch
// expression (the same shape node metrics use), so a 30-day range over
// millions of rows still returns only ~240 points instead of streaming
// every sample into Go. The database groups by epoch seconds, so
// sub-second precision in RFC3339Nano timestamps is truncated there.
func (r *ResourceGuardRepo) ContainerMetricPoints(ctx context.Context, kind, workloadID string, since time.Time, bucketSeconds int64, dialect config.Dialect, limit int) ([]*ContainerMetricPoint, error) {
	if bucketSeconds <= 0 {
		bucketSeconds = 10
	}
	if limit <= 0 {
		limit = 500
	}
	bucketExpr := "CAST(strftime('%s', recorded_at) AS INTEGER) / ?"
	if dialect == config.DialectPostgres {
		bucketExpr = "floor(extract(epoch FROM recorded_at) / ?)"
	}
	rows, err := r.db.QueryContext(ctx,
		`SELECT MIN(at), AVG(cpu_sum), CAST(AVG(memory_sum) AS BIGINT),
		        CAST(AVG(storage_sum) AS BIGINT), AVG(container_count * 1.0)
		   FROM (
		     SELECT MIN(recorded_at) AS at, `+bucketExpr+` AS bucket,
		            SUM(cpu_percent) AS cpu_sum,
		            CAST(SUM(memory_bytes) AS BIGINT) AS memory_sum,
		            CAST(SUM(storage_bytes) AS BIGINT) AS storage_sum,
		            COUNT(*) AS container_count
		       FROM container_metrics
		      WHERE workload_kind = ? AND workload_id = ? AND recorded_at >= ?
		      GROUP BY recorded_at, bucket
		   )
		  GROUP BY bucket
		  ORDER BY 1
		  LIMIT ?`, bucketSeconds, kind, workloadID, Text(since), limit)
	if err != nil {
		return nil, fmt.Errorf("query container metrics: %w", err)
	}
	defer rows.Close()

	out := make([]*ContainerMetricPoint, 0, 64)
	for rows.Next() {
		var point ContainerMetricPoint
		var recorded string
		if err := rows.Scan(&recorded, &point.CPUPercent, &point.MemoryBytes,
			&point.StorageBytes, &point.Containers); err != nil {
			return nil, err
		}
		point.At = Parse(recorded)
		out = append(out, &point)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// PruneContainerMetrics drops samples older than the retention window.
func (r *ResourceGuardRepo) PruneContainerMetrics(ctx context.Context, before time.Time) (int64, error) {
	res, err := r.db.ExecContext(ctx,
		`DELETE FROM container_metrics WHERE recorded_at < ?`, Text(before))
	if err != nil {
		return 0, fmt.Errorf("prune container metrics: %w", err)
	}
	return res.RowsAffected()
}
