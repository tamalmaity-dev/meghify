package api

// Docker storage: a breakdown of what the engine keeps (the dashboard's
// "Docker disk usage" card) and a manual cleanup that reclaims the same
// categories the hourly GC pass targets.

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/robfig/cron/v3"

	"github.com/tamalmaity-dev/meghify/internal/config"
	"github.com/tamalmaity-dev/meghify/internal/db"
	"github.com/tamalmaity-dev/meghify/internal/deploy"
	"github.com/tamalmaity-dev/meghify/internal/docker"
)

// dockerSystemImageRefs is the set of panel-infrastructure image references
// that must never be deleted by hand: the build sandbox, reverse proxy,
// build helper and terminal images from configuration. The Cleanup page
// groups these as protected system images, and the removal endpoint
// refuses them server-side.
func dockerSystemImageRefs(cfg *config.Config) map[string]bool {
	refs := map[string]bool{
		terminalHelperImage:                 true,
		s3EngineImage(db.S3EngineSeaweedFS): true,
		s3EngineImage(db.S3EngineGarage):    true,
		// The control-plane PostgreSQL image backs DATA_DIR/database.json's
		// managed local database; deleting it from the Cleanup page would
		// break the panel on its next restart.
		localPostgresImage: true,
	}
	if cfg != nil {
		for _, ref := range []string{cfg.BuildSandboxImage, cfg.ProxyImage, cfg.EffectiveHelperImage()} {
			if ref != "" {
				refs[ref] = true
			}
		}
	}
	return refs
}

func dockerIsSystemImage(tags []string, systemRefs map[string]bool) bool {
	for _, tag := range tags {
		if systemRefs[tag] {
			return true
		}
	}
	return false
}

const (
	// Docker's /system/df call walks image layers, volumes and build cache.
	// On a small VPS this can consume a visible slice of a CPU core, so the
	// dashboard reuses one measurement instead of rescanning on every open.
	dockerUsageCacheTTL = 15 * time.Minute
	dockerUsageTimeout  = 2 * time.Minute
)

type dockerDiskUsagePayload struct {
	Engine    docker.DiskUsageReport `json:"engine"`
	Top       []docker.UsageItem     `json:"top"`
	Sandbox   *deploy.SandboxUsage   `json:"sandbox,omitempty"`
	SampledAt time.Time              `json:"sampledAt"`
}

// dockerDiskUsage answers the dashboard's Docker disk usage card. Normal
// requests can be served from a recent measurement; ?fresh=1 is used by the
// explicit Refresh button and always blocks for a new scan.
func (s *Server) dockerDiskUsage(w http.ResponseWriter, r *http.Request) {
	if s.docker == nil {
		writeError(w, http.StatusServiceUnavailable, "the Docker engine is unavailable")
		return
	}

	force := r.URL.Query().Get("fresh") == "1"
	if !force {
		s.dockerUsageMu.Lock()
		cached, sampledAt := s.dockerUsage, s.dockerUsageAt
		s.dockerUsageMu.Unlock()
		if cached != nil && dockerUsageCacheFresh(sampledAt, time.Now()) {
			writeJSON(w, http.StatusOK, cached)
			return
		}
	}

	payload, err := s.loadDockerUsage(r.Context())
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, payload)
}

func dockerUsageCacheFresh(sampledAt, now time.Time) bool {
	return !sampledAt.IsZero() && now.Sub(sampledAt) < dockerUsageCacheTTL
}

// loadDockerUsage serialises expensive scans. Two browser tabs opening the
// dashboard at once must not both walk the engine's stores.
func (s *Server) loadDockerUsage(ctx context.Context) (*dockerDiskUsagePayload, error) {
	started := time.Now()
	s.dockerUsageLoadMu.Lock()
	defer s.dockerUsageLoadMu.Unlock()

	s.dockerUsageMu.Lock()
	if cached := s.dockerUsage; cached != nil && !s.dockerUsageAt.Before(started) {
		s.dockerUsageMu.Unlock()
		return cached, nil
	}
	s.dockerUsageMu.Unlock()

	payload, err := s.collectDockerUsage(ctx)
	if err != nil {
		return nil, err
	}
	s.dockerUsageMu.Lock()
	s.dockerUsage = payload
	s.dockerUsageAt = payload.SampledAt
	s.dockerUsageMu.Unlock()
	return payload, nil
}

func (s *Server) collectDockerUsage(ctx context.Context) (*dockerDiskUsagePayload, error) {
	ctx, cancel := context.WithTimeout(ctx, dockerUsageTimeout)
	defer cancel()

	engine, top, err := s.docker.DiskUsageDetail(ctx)
	if err != nil {
		return nil, err
	}
	payload := &dockerDiskUsagePayload{
		Engine:    engine,
		Top:       top,
		SampledAt: time.Now().UTC(),
	}
	// The sandbox decomposition is best-effort: a stopped or missing sandbox
	// simply renders without its row.
	if usage, ok, err := deploy.SandboxDiskUsage(ctx, s.docker); err == nil && ok {
		payload.Sandbox = &usage
	}
	return payload, nil
}

func (s *Server) clearDockerUsageCache() {
	s.dockerUsageMu.Lock()
	s.dockerUsage = nil
	s.dockerUsageAt = time.Time{}
	s.dockerUsageMu.Unlock()
}

// dockerCleanupSettings returns the server-scoped Docker cleanup schedule.
func (s *Server) dockerCleanupSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := s.store.DockerCleanup.Settings(r.Context())
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, settings)
}

// updateDockerCleanupSettings validates and saves the cleanup schedule. The
// scheduler reads the same row, so a save takes effect on the next minute
// without restarting the panel.
func (s *Server) updateDockerCleanupSettings(w http.ResponseWriter, r *http.Request) {
	var body db.DockerCleanupSettings
	if err := decode(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := validateDockerCleanupSettings(&body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.store.DockerCleanup.SaveSettings(r.Context(), &body); err != nil {
		mapError(w, err)
		return
	}
	s.audit(r.Context(), r, "docker.cleanup_settings", "docker", "", map[string]any{
		"enabled":  body.Enabled,
		"schedule": body.Schedule,
		"trigger":  body.Trigger,
	})
	writeJSON(w, http.StatusOK, body)
}

func validateDockerCleanupSettings(settings *db.DockerCleanupSettings) error {
	defaults := db.DefaultDockerCleanupSettings()
	settings.Schedule = strings.TrimSpace(settings.Schedule)
	settings.Trigger = strings.TrimSpace(settings.Trigger)
	settings.ApplicationImages = strings.TrimSpace(settings.ApplicationImages)
	if settings.Schedule == "" {
		settings.Schedule = defaults.Schedule
	}
	if settings.Trigger == "" {
		settings.Trigger = defaults.Trigger
	}
	if settings.ApplicationImages == "" {
		settings.ApplicationImages = defaults.ApplicationImages
	}
	if settings.ThresholdPercent == 0 {
		settings.ThresholdPercent = defaults.ThresholdPercent
	}
	if len(settings.Schedule) > 128 {
		return fmt.Errorf("schedule is too long")
	}
	if _, err := cron.ParseStandard(settings.Schedule); err != nil {
		return fmt.Errorf("schedule must be a valid cron expression: %w", err)
	}
	switch settings.Trigger {
	case db.CleanupTriggerSchedule, db.CleanupTriggerThreshold:
	default:
		return fmt.Errorf("trigger must be %q or %q", db.CleanupTriggerSchedule, db.CleanupTriggerThreshold)
	}
	if settings.ThresholdPercent < 1 || settings.ThresholdPercent > 99 {
		return fmt.Errorf("threshold must be between 1 and 99 percent")
	}
	switch settings.ApplicationImages {
	case db.CleanupImagesKeep, db.CleanupImagesRemove:
	default:
		return fmt.Errorf("application images must be %q or %q", db.CleanupImagesKeep, db.CleanupImagesRemove)
	}
	return nil
}

// dockerCleanupHistory powers the "Recent executions" list.
func (s *Server) dockerCleanupHistory(w http.ResponseWriter, r *http.Request) {
	limit := 10
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			limit = parsed
		}
	}
	runs, err := s.store.DockerCleanup.Runs(r.Context(), limit)
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, runs)
}

// dockerCleanup runs one cleanup pass with the saved options and reports what
// it reclaimed. The run is recorded in the same history the scheduler writes.
func (s *Server) dockerCleanup(w http.ResponseWriter, r *http.Request) {
	// The server page opts into its saved advanced options explicitly. The
	// dashboard's generic Free up space button leaves them off so a schedule
	// setting cannot silently turn a routine click into a volume prune.
	applyOptions := r.URL.Query().Get("applyOptions") == "1"
	result, err := deploy.RunDockerCleanup(r.Context(), s.docker, s.store, s.cfg, "manual", applyOptions)
	s.clearDockerUsageCache()
	if result.Reclaimed > 0 || result.ImagesRemoved > 0 {
		s.logger.Info("manual docker cleanup reclaimed storage",
			"bytes", result.Reclaimed, "images", result.ImagesRemoved, "sandbox", result.Sandbox)
	}
	s.audit(r.Context(), r, "docker.cleanup", "docker", "", map[string]any{
		"reclaimed":     result.Reclaimed,
		"imagesRemoved": result.ImagesRemoved,
		"volumes":       result.VolumesRemoved,
		"networks":      result.NetworksRemoved,
	})
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// dockerContainerUsageRow is one row of the Resources page's live
// per-container table.
type dockerContainerUsageRow struct {
	ID               string  `json:"id"`
	Name             string  `json:"name"`
	Image            string  `json:"image"`
	State            string  `json:"state"`
	CPUPercent       float64 `json:"cpuPercent"`
	MemoryBytes      int64   `json:"memoryBytes"`
	MemoryLimitBytes int64   `json:"memoryLimitBytes"`
}

// dockerContainerUsage samples every running container on this engine
// once (the daemon's one-shot stats priming makes the CPU figure usable)
// and returns them heaviest-first. Containers that exit between listing
// and sampling are skipped.
func (s *Server) dockerContainerUsage(w http.ResponseWriter, r *http.Request) {
	if s.docker == nil {
		writeError(w, http.StatusServiceUnavailable, "the Docker engine is unavailable")
		return
	}
	ctx := r.Context()
	containers, err := s.docker.ListAllContainers(ctx)
	if err != nil {
		mapError(w, err)
		return
	}
	rows := make([]dockerContainerUsageRow, 0, len(containers))
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for _, c := range containers {
		if c.State != "running" {
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(c *docker.ContainerInfo) {
			defer wg.Done()
			defer func() { <-sem }()
			usage, err := s.docker.ContainerUsage(ctx, c.ID)
			if err != nil {
				return
			}
			mu.Lock()
			rows = append(rows, dockerContainerUsageRow{
				ID: c.ID, Name: c.Name, Image: c.Image, State: c.State,
				CPUPercent: usage.CPUPercent, MemoryBytes: usage.MemoryBytes,
				MemoryLimitBytes: usage.MemoryLimit,
			})
			mu.Unlock()
		}(c)
	}
	wg.Wait()
	sort.Slice(rows, func(i, j int) bool { return rows[i].MemoryBytes > rows[j].MemoryBytes })
	writeJSON(w, http.StatusOK, rows)
}

// dockerLimitsPayload is the Resources page's optimization snapshot: the
// effective sandbox caps (explicit BUILD_*_LIMIT or auto half-node) and
// the panel knobs that bound build memory, CPU and cache disk.
type dockerLimitsPayload struct {
	SandboxRunning      bool    `json:"sandboxRunning"`
	SandboxCPU          float64 `json:"sandboxCpu"`
	SandboxMemoryBytes  int64   `json:"sandboxMemoryBytes"`
	SandboxExplicit     bool    `json:"sandboxExplicit"`
	BuildCacheKeepBytes int64   `json:"buildCacheKeepBytes"`
	BuildConcurrency    int     `json:"buildConcurrency"`
	SandboxIdleSeconds  int64   `json:"sandboxIdleSeconds"`
	ImageKeep           int     `json:"imageKeep"`
}

func (s *Server) dockerLimits(w http.ResponseWriter, r *http.Request) {
	payload := dockerLimitsPayload{}
	if s.cfg != nil {
		payload.BuildCacheKeepBytes = deploy.ResolveCacheKeep(r.Context(), s.docker, s.store, s.cfg.BuildCacheKeepBytes())
		payload.BuildConcurrency = s.cfg.BuildConcurrency
		payload.SandboxIdleSeconds = int64(s.cfg.BuildSandboxIdle / time.Second)
		payload.ImageKeep = s.cfg.ImageKeep
	}
	if s.pipeline != nil {
		cpu, mem, explicit := s.pipeline.EffectiveBuildLimits(r.Context())
		payload.SandboxCPU, payload.SandboxMemoryBytes, payload.SandboxExplicit = cpu, mem, explicit
	}
	if s.docker != nil {
		if info, err := s.docker.ContainerByName(r.Context(), "buildd"); err == nil && info != nil {
			payload.SandboxRunning = info.State == "running"
		}
	}
	writeJSON(w, http.StatusOK, payload)
}

// dockerStopSandbox stops the build sandbox now instead of waiting for
// the idle sweep, releasing its RAM back to the host. The next
// deployment starts it again.
func (s *Server) dockerStopSandbox(w http.ResponseWriter, r *http.Request) {
	if s.pipeline == nil {
		writeError(w, http.StatusServiceUnavailable, "the deployment pipeline is unavailable")
		return
	}
	stopped, err := s.pipeline.StopAllSandboxes(r.Context())
	if err != nil {
		mapError(w, err)
		return
	}
	s.audit(r.Context(), r, "docker.sandbox_stop", "docker", "", map[string]any{"stopped": stopped})
	writeJSON(w, http.StatusOK, map[string]int{"stopped": stopped})
}

// sandboxSettingsPayload is the operator-override row behind Servers ->
// Build sandbox. Zero means unset at that level (env, then auto); the
// cache ceiling additionally accepts -1 for explicitly unbounded.
type sandboxSettingsPayload struct {
	SandboxCPU         float64   `json:"sandboxCpu"`
	SandboxMemoryBytes int64     `json:"sandboxMemoryBytes"`
	CacheKeepBytes     int64     `json:"cacheKeepBytes"`
	UpdatedAt          time.Time `json:"updatedAt"`
}

func sandboxSettingsPayloadOf(s *db.BuildResourceSettings) sandboxSettingsPayload {
	return sandboxSettingsPayload{
		SandboxCPU:         s.SandboxCPU,
		SandboxMemoryBytes: s.SandboxMemoryBytes,
		CacheKeepBytes:     s.CacheKeepBytes,
		UpdatedAt:          s.UpdatedAt,
	}
}

func (s *Server) dockerSandboxSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := s.store.BuildResources.Settings(r.Context())
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sandboxSettingsPayloadOf(settings))
}

type sandboxSettingsRequest struct {
	SandboxCPU         *float64 `json:"sandboxCpu"`
	SandboxMemoryBytes *int64   `json:"sandboxMemoryBytes"`
	CacheKeepBytes     *int64   `json:"cacheKeepBytes"`
}

func (s *Server) updateDockerSandboxSettings(w http.ResponseWriter, r *http.Request) {
	var req sandboxSettingsRequest
	if err := decode(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	current, err := s.store.BuildResources.Settings(r.Context())
	if err != nil {
		mapError(w, err)
		return
	}
	if req.SandboxCPU != nil {
		v := *req.SandboxCPU
		if v != 0 && (v < 0.25 || v > 64) {
			writeError(w, http.StatusBadRequest, "sandboxCpu must be 0 (auto) or between 0.25 and 64")
			return
		}
		current.SandboxCPU = v
	}
	if req.SandboxMemoryBytes != nil {
		v := *req.SandboxMemoryBytes
		if v != 0 && (v < 256<<20 || v > 1<<40) {
			writeError(w, http.StatusBadRequest, "sandboxMemoryBytes must be 0 (auto) or between 256MiB and 1TiB")
			return
		}
		current.SandboxMemoryBytes = v
	}
	if req.CacheKeepBytes != nil {
		v := *req.CacheKeepBytes
		if v != 0 && v != -1 && (v < 32<<20 || v > 1<<40) {
			writeError(w, http.StatusBadRequest, "cacheKeepBytes must be 0 (auto), -1 (unbounded), or between 32MiB and 1TiB")
			return
		}
		current.CacheKeepBytes = v
	}
	if err := s.store.BuildResources.SaveSettings(r.Context(), current); err != nil {
		mapError(w, err)
		return
	}
	s.audit(r.Context(), r, "docker.sandbox_settings", "docker", "", map[string]any{
		"sandboxCpu":         current.SandboxCPU,
		"sandboxMemoryBytes": current.SandboxMemoryBytes,
		"cacheKeepBytes":     current.CacheKeepBytes,
	})
	writeJSON(w, http.StatusOK, sandboxSettingsPayloadOf(current))
}

// dockerImageInventoryRow classifies one image for the Cleanup page:
// active images are referenced by a running container right now;
// stoppedRef means only stopped containers reference it (the engine will
// refuse deletion until those go); managed marks panel-built images or
// tags in a panel-stamped repository.
type dockerImageInventoryRow struct {
	ID         string   `json:"id"`
	Tags       []string `json:"tags"`
	SizeBytes  int64    `json:"sizeBytes"`
	CreatedAt  int64    `json:"createdAt"`
	Managed    bool     `json:"managed"`
	Active     bool     `json:"active"`
	StoppedRef bool     `json:"stoppedRef"`
	System     bool     `json:"system"`
}

func (s *Server) dockerImageInventory(w http.ResponseWriter, r *http.Request) {
	if s.docker == nil {
		writeError(w, http.StatusServiceUnavailable, "the Docker engine is unavailable")
		return
	}
	ctx := r.Context()
	images, err := s.docker.ListImages(ctx)
	if err != nil {
		mapError(w, err)
		return
	}
	containers, err := s.docker.ListAllContainers(ctx)
	if err != nil {
		mapError(w, err)
		return
	}
	running, stopped := map[string]bool{}, map[string]bool{}
	for _, c := range containers {
		if c.ImageID == "" {
			continue
		}
		if c.State == "running" {
			running[c.ImageID] = true
		} else {
			stopped[c.ImageID] = true
		}
	}
	// Managed = stamped by this panel (label), tagged in a repository a
	// stamped image established, or under the panel's own registry
	// namespace — the same scoping the retention sweep uses. The prefix
	// rule matters where the image-list API surfaces no labels
	// (containerd-backed stores) or a build came through a label-less path.
	managedRepos := map[string]bool{}
	for _, img := range images {
		labeled := img.Labels["meghify.application"] != ""
		for _, tag := range img.RepoTags {
			repo := docker.RepoOf(tag)
			if repo != "" && (labeled || strings.HasPrefix(repo, "meghify.local/")) {
				managedRepos[repo] = true
			}
		}
	}
	systemRefs := dockerSystemImageRefs(s.cfg)
	rows := make([]dockerImageInventoryRow, 0, len(images))
	for _, img := range images {
		tags := make([]string, 0, len(img.RepoTags))
		managed := img.Labels["meghify.application"] != ""
		for _, tag := range img.RepoTags {
			if tag == "<none>:<none>" {
				continue
			}
			tags = append(tags, tag)
			if managedRepos[docker.RepoOf(tag)] {
				managed = true
			}
		}
		active := running[img.ID]
		rows = append(rows, dockerImageInventoryRow{
			ID: img.ID, Tags: tags, SizeBytes: img.Size, CreatedAt: img.Created,
			Managed: managed, Active: active, StoppedRef: !active && stopped[img.ID],
			System: dockerIsSystemImage(tags, systemRefs),
		})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].SizeBytes > rows[j].SizeBytes })
	writeJSON(w, http.StatusOK, rows)
}

type dockerImageRemoveItem struct {
	ID   string   `json:"id"`
	Tags []string `json:"tags"`
}

type dockerImageRemoveRequest struct {
	Images []dockerImageRemoveItem `json:"images"`
}

type dockerImageRemoveResult struct {
	Removed        int      `json:"removed"`
	ReclaimedBytes int64    `json:"reclaimedBytes"`
	Skipped        []string `json:"skipped"`
	Failed         []string `json:"failed"`
}

// dockerImageRemove deletes operator-selected images. Images a running
// container was created from are refused server-side regardless of what
// the client sends; images only untagged (other repository tags remain)
// are reported under failed, not removed.
func (s *Server) dockerImageRemove(w http.ResponseWriter, r *http.Request) {
	if s.docker == nil {
		writeError(w, http.StatusServiceUnavailable, "the Docker engine is unavailable")
		return
	}
	var req dockerImageRemoveRequest
	if err := decode(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(req.Images) == 0 || len(req.Images) > 200 {
		writeError(w, http.StatusBadRequest, "select between 1 and 200 images")
		return
	}
	ctx := r.Context()
	images, err := s.docker.ListImages(ctx)
	if err != nil {
		mapError(w, err)
		return
	}
	byID := make(map[string]int, len(images))
	for i := range images {
		byID[images[i].ID] = i
	}
	containers, err := s.docker.ListAllContainers(ctx)
	if err != nil {
		mapError(w, err)
		return
	}
	running := map[string]bool{}
	for _, c := range containers {
		if c.State == "running" && c.ImageID != "" {
			running[c.ImageID] = true
		}
	}

	systemRefs := dockerSystemImageRefs(s.cfg)
	result := dockerImageRemoveResult{Skipped: []string{}, Failed: []string{}}
	var untagged []string
	for _, item := range req.Images {
		idx, ok := byID[item.ID]
		if !ok {
			result.Failed = append(result.Failed, item.ID)
			continue
		}
		info := images[idx]
		if running[item.ID] {
			result.Skipped = append(result.Skipped, item.ID)
			continue
		}
		if dockerIsSystemImage(info.RepoTags, systemRefs) {
			result.Skipped = append(result.Skipped, item.ID)
			continue
		}
		tags := item.Tags
		if len(tags) == 0 {
			tags = info.RepoTags
		}
		failed := false
		for _, tag := range tags {
			if tag == "" || tag == "<none>:<none>" {
				continue
			}
			if err := s.docker.RemoveImage(ctx, tag); err != nil {
				failed = true
				break
			}
		}
		if failed {
			result.Failed = append(result.Failed, item.ID)
			continue
		}
		untagged = append(untagged, item.ID)
	}
	// An image counts as removed only when every tag went and the engine
	// no longer lists it (other-repository tags keep layers alive).
	if len(untagged) > 0 {
		if after, err := s.docker.ListImages(ctx); err == nil {
			present := make(map[string]bool, len(after))
			for _, img := range after {
				present[img.ID] = true
			}
			for _, id := range untagged {
				if !present[id] {
					result.Removed++
					result.ReclaimedBytes += images[byID[id]].Size
				} else {
					result.Failed = append(result.Failed, id)
				}
			}
		} else {
			result.Failed = append(result.Failed, untagged...)
		}
	}
	s.clearDockerUsageCache()
	s.audit(r.Context(), r, "docker.images_remove", "docker", "", map[string]any{
		"requested": len(req.Images), "removed": result.Removed,
		"skipped": len(result.Skipped), "failed": len(result.Failed),
		"reclaimedBytes": result.ReclaimedBytes,
	})
	writeJSON(w, http.StatusOK, result)
}
