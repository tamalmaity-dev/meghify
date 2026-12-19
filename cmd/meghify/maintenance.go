package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/robfig/cron/v3"

	"github.com/tamalmaity-dev/meghify/internal/config"
	"github.com/tamalmaity-dev/meghify/internal/db"
	"github.com/tamalmaity-dev/meghify/internal/deploy"
	"github.com/tamalmaity-dev/meghify/internal/docker"
)

// jsonUnmarshal parses a job payload.
func jsonUnmarshal(payload string, dst any) error { return json.Unmarshal([]byte(payload), dst) }

// valueOr returns the first non-empty string.
func valueOr(value, fallback string) string {
	if value != "" {
		return value
	}
	return fallback
}

// collectMetrics samples the machine the panel runs on and stores the result.
//
// Sampling reads the host directly (CPU, memory, disk, network), not the
// Docker engine, so metrics keep flowing when the engine is down. The row is
// written against the "local" node id so the dashboard can render one series
// even when no remote nodes exist yet; the matching nodes row is created and
// kept fresh on every collection.
//
// Hardware facts prefer the engine's report (the engine sees the real host,
// while /proc and /etc/os-release are namespaced into the panel container);
// the host sample is the fallback when no engine answers.
// localFactsTTL bounds how often the engine is asked for its hardware facts.
// OS, kernel, CPU count and memory do not change between 15-second samples;
// calling `docker info` and rewriting the nodes row on every tick was pure
// overhead, especially on small hosts.
const localFactsTTL = 5 * time.Minute

type localNodeFacts struct {
	osName, kernel, arch, dockerVersion string
	cpus                                int
	memory                              int64
}

var (
	localFactsMu    sync.Mutex
	localFactsCache = map[*docker.Client]time.Time{}
)

func collectMetrics(ctx context.Context, store *db.Store, client *docker.Client) error {
	sample, ok := hostSampleNow()
	if !ok {
		return nil
	}

	// Hardware facts prefer the engine's report (the engine sees the real
	// host, while /proc and /etc/os-release are namespaced into the panel
	// container); the host sample is the fallback when no engine answers.
	if client != nil {
		localFactsMu.Lock()
		checkedAt, cached := localFactsCache[client]
		localFactsMu.Unlock()
		if !cached || time.Since(checkedAt) >= localFactsTTL {
			facts := localNodeFacts{
				osName: sample.OS, kernel: sample.Kernel, arch: sample.Arch,
				cpus: sample.CPUs, memory: sample.MemTotal,
			}
			if info, err := client.Info(ctx); err == nil {
				facts.osName = valueOr(info.OperatingSystem, facts.osName)
				facts.kernel = valueOr(info.KernelVersion, facts.kernel)
				facts.arch = valueOr(info.Architecture, facts.arch)
				if info.NCPU > 0 {
					facts.cpus = info.NCPU
				}
				if info.MemTotal > 0 {
					facts.memory = info.MemTotal
				}
				facts.dockerVersion = info.ServerVersion
			}
			// Metric rows are foreign-keyed to nodes, so the local row must
			// exist before the first sample on a fresh install.
			if err := store.Nodes.EnsureLocalNode(ctx); err != nil {
				return err
			}
			var bootTime *time.Time
			if !sample.BootTime.IsZero() {
				bootTime = &sample.BootTime
			}
			if err := store.Nodes.UpdateLocalNodeFacts(ctx, facts.osName, facts.kernel, facts.arch,
				facts.dockerVersion, facts.cpus, facts.memory, bootTime); err != nil {
				return err
			}
			localFactsMu.Lock()
			localFactsCache[client] = time.Now()
			localFactsMu.Unlock()
		}
	} else {
		if err := store.Nodes.EnsureLocalNode(ctx); err != nil {
			return err
		}
		var bootTime *time.Time
		if !sample.BootTime.IsZero() {
			bootTime = &sample.BootTime
		}
		if err := store.Nodes.UpdateLocalNodeFacts(ctx, sample.OS, sample.Kernel, sample.Arch,
			"", sample.CPUs, sample.MemTotal, bootTime); err != nil {
			return err
		}
	}

	return store.Nodes.InsertMetric(ctx, &db.NodeMetrics{
		ID:         db.NewID(),
		NodeID:     db.LocalNodeID,
		CPUPercent: math.Round(sample.CPUPercent*10) / 10,
		MemUsed:    sample.MemUsed,
		MemTotal:   sample.MemTotal,
		DiskUsed:   sample.DiskUsed,
		DiskTotal:  sample.DiskTotal,
		NetRx:      sample.NetRx,
		NetTx:      sample.NetTx,
		Load1:      math.Round(sample.Load1*100) / 100,
		Load5:      math.Round(sample.Load5*100) / 100,
		Load15:     math.Round(sample.Load15*100) / 100,
		RecordedAt: time.Now().UTC(),
	})
}

// collectGarbage enforces the retention window and prunes unused artifacts:
// stored rows, then Docker storage — dangling images, application images past
// the retention count and a build cache held within its bound, on the engine
// and inside the build sandbox.
func collectGarbage(ctx context.Context, store *db.Store, client *docker.Client, cfg *config.Config, logger *slog.Logger) error {
	retentionDays := cfg.MetricsRetentionDays
	if retentionDays <= 0 {
		retentionDays = 30
	}
	if _, err := store.Nodes.PruneMetrics(ctx, time.Now().AddDate(0, 0, -retentionDays)); err != nil {
		return err
	}
	if _, err := store.ResourceGuard.PruneContainerMetrics(ctx, time.Now().AddDate(0, 0, -retentionDays)); err != nil {
		return err
	}
	if _, err := store.Jobs.PruneJobs(ctx, time.Now().AddDate(0, 0, -7)); err != nil {
		return err
	}
	// Deployment logs follow their rows: 30 days of history is plenty for a
	// self-hosted panel, and build output can be hundreds of megabytes.
	if paths, err := store.Deployments.PruneDeploymentsBefore(ctx, time.Now().AddDate(0, 0, -30)); err != nil {
		if logger != nil {
			logger.Warn("could not prune old deployments", "error", err)
		}
	} else {
		logRoot := filepath.Join(cfg.DataDir, "deployments")
		for _, path := range paths {
			if managedPathUnder(logRoot, path) {
				_ = os.Remove(path)
			}
		}
	}
	// Cleanup history is diagnostic, not an audit record; keep three months of
	// scheduled/manual runs even when the schedule runs frequently.
	if _, err := store.DockerCleanup.PruneRuns(ctx, time.Now().AddDate(0, 0, -90)); err != nil && logger != nil {
		logger.Warn("could not prune docker cleanup history", "error", err)
	}
	// Resource-guard actions are diagnostic history like cleanup runs. Keep
	// three months so an incident can still be investigated later.
	if _, err := store.ResourceGuard.PruneEvents(ctx, time.Now().AddDate(0, 0, -90)); err != nil && logger != nil {
		logger.Warn("could not prune resource guard history", "error", err)
	}
	// Host-metrics sampling no longer enters the queue, but panels upgraded from
	// older releases still hold thousands of rows: clear them within the hour.
	if _, err := store.Jobs.PruneJobsByKind(ctx, db.JobNodeMetrics, time.Now().Add(-time.Hour)); err != nil {
		return err
	}
	if _, err := store.Users.DeleteExpiredSessions(ctx); err != nil {
		return err
	}

	if client == nil {
		return nil
	}
	// Only running containers protect their images (see RunDockerCleanup).
	protect := map[string]struct{}{}
	if containers, err := client.ListContainers(ctx, "", ""); err == nil {
		for _, container := range containers {
			if container.State == "running" && container.Image != "" {
				protect[container.Image] = struct{}{}
			}
		}
	}
	knownApps := map[string]struct{}{}
	if apps, err := store.Applications.ListApplications(ctx); err != nil {
		// A database hiccup must not turn every application container into an
		// orphan. Skip that part of the pass and let the next run retry.
		knownApps = nil
		if logger != nil {
			logger.Warn("could not list applications for orphan cleanup", "error", err)
		}
	} else {
		for _, app := range apps {
			if app != nil {
				knownApps[app.ID] = struct{}{}
			}
		}
	}
	result, err := deploy.CleanupEngine(ctx, client, deploy.CleanupOptions{
		Protect:     protect,
		KnownApps:   knownApps,
		ImageKeep:   cfg.ImageKeep,
		CacheKeep:   deploy.ResolveCacheKeep(ctx, client, store, cfg.BuildCacheKeepBytes()),
		HelperImage: cfg.EffectiveHelperImage(),
		ProxyImage:  cfg.ProxyImage,
	})
	if (result.Reclaimed > 0 || result.ImagesRemoved > 0) && logger != nil {
		logger.Info("docker cleanup reclaimed storage",
			"bytes", result.Reclaimed, "images", result.ImagesRemoved, "sandbox", result.Sandbox)
	}
	return err
}

// scheduleDockerCleanup checks the server-page schedule once a minute. It only
// enqueues a durable job; the cleanup itself runs in the worker so a slow
// sandbox prune cannot block the scheduler. A pending job is collapsed by
// EnqueueUnique, which also makes a panel restart safe.
func scheduleDockerCleanup(ctx context.Context, store *db.Store, logger *slog.Logger) {
	settings, err := store.DockerCleanup.Settings(ctx)
	if err != nil {
		if logger != nil {
			logger.Warn("could not read docker cleanup schedule", "error", err)
		}
		return
	}
	if !settings.Enabled {
		return
	}

	now := time.Now().UTC()
	if settings.Trigger == db.CleanupTriggerThreshold {
		sample, ok := hostSampleNow()
		if !ok || sample.DiskTotal <= 0 {
			return
		}
		usedPercent := float64(sample.DiskUsed) / float64(sample.DiskTotal) * 100
		if usedPercent < float64(settings.ThresholdPercent) {
			return
		}
	}

	last, err := store.DockerCleanup.LatestScheduledRun(ctx)
	if err != nil {
		if logger != nil {
			logger.Warn("could not read last docker cleanup run", "error", err)
		}
		return
	}
	if last != nil && last.Status == db.CleanupRunRunning {
		return
	}

	base := now.Add(-time.Minute)
	if last != nil {
		if !last.FinishedAt.IsZero() {
			base = last.FinishedAt
		} else if !last.StartedAt.IsZero() {
			base = last.StartedAt
		}
	}
	schedule, err := cron.ParseStandard(settings.Schedule)
	if err != nil {
		if logger != nil {
			logger.Warn("invalid docker cleanup schedule", "schedule", settings.Schedule, "error", err)
		}
		return
	}
	if next := schedule.Next(base); next.After(now) {
		return
	}

	job, created, err := store.Jobs.EnqueueUnique(ctx, db.JobDockerCleanup, db.CleanupTriggerSchedule, now, 1)
	if err != nil {
		if logger != nil {
			logger.Warn("could not enqueue scheduled docker cleanup", "error", err)
		}
		return
	}
	if created && logger != nil {
		logger.Info("scheduled docker cleanup", "job", job.ID)
	}
}

// runBackup executes one database backup.
//
// v1 records the outcome of the run. Uploading the artifact to S3 is wired
// through the same job once a destination is configured.
func runBackup(ctx context.Context, store *db.Store, backupID string, logger *slog.Logger) error {
	backup, err := store.Resources.BackupByID(ctx, backupID)
	if err != nil {
		return err
	}

	if backup.Target != db.TargetDatabase {
		return &unsupportedBackupTargetError{target: backup.Target}
	}

	database, err := store.Resources.DatabaseByID(ctx, backup.TargetID)
	if err != nil {
		return err
	}
	// Do not leave a row in "running" forever. The dump/upload half of this
	// feature is deliberately deferred; fail visibly until it exists.
	const reason = "backup artifacts are not implemented in this release"
	logger.Warn("database backup is not implemented",
		"backup", backupID, "database", database.Name, "kind", database.Kind)
	if err := store.Resources.FinishBackup(ctx, backupID, db.StatusError, 0, reason); err != nil {
		return err
	}
	return errors.New(reason)
}

type unsupportedBackupTargetError struct{ target string }

func (e *unsupportedBackupTargetError) Error() string {
	return "backups are not supported for target " + e.target
}

// managedPathUnder refuses to unlink anything outside the panel-owned log
// directory, even if a database row was tampered with.
func managedPathUnder(root, path string) bool {
	root = filepath.Clean(root)
	path = filepath.Clean(path)
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
