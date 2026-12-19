package api

// Live Docker measurements for the Resources page and dashboard: the
// expensive engine-wide disk scan (cached and refreshed off the request path)
// and the per-container usage table (served from the resource guard's latest
// sample when one is recent).

import (
	"context"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/tamalmaity-dev/meghify/internal/deploy"
	"github.com/tamalmaity-dev/meghify/internal/docker"
)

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
// requests are served from a recent measurement. Once a measurement exists it
// is served even after the TTL expires while a single background scan refreshes
// it: `docker system df` walks every image layer, volume and build-cache record,
// so opening the page must never wait on that scan. ?fresh=1 is used by the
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
		if cached != nil {
			if !dockerUsageCacheFresh(sampledAt, time.Now()) {
				s.refreshDockerUsageInBackground()
			}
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

// refreshDockerUsageInBackground starts at most one background re-measurement.
// The request context is deliberately not used: it is cancelled as soon as the
// cached response is written.
func (s *Server) refreshDockerUsageInBackground() {
	s.dockerUsageMu.Lock()
	if s.dockerUsageRefreshing || s.docker == nil {
		s.dockerUsageMu.Unlock()
		return
	}
	s.dockerUsageRefreshing = true
	s.dockerUsageMu.Unlock()

	go func() {
		defer func() {
			s.dockerUsageMu.Lock()
			s.dockerUsageRefreshing = false
			s.dockerUsageMu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), dockerUsageTimeout)
		defer cancel()
		if _, err := s.loadDockerUsage(ctx); err != nil && s.logger != nil {
			s.logger.Warn("background docker disk usage refresh failed", "error", err)
		}
	}()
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

// dockerContainerUsage samples every running container on this engine and
// returns them heaviest-first. The resource guard already samples each
// container every 10s, so readings up to a minute old are reused instead of
// collecting the same cgroup stats once more for every open browser tab.
// Containers that exit between listing and sampling are skipped.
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
			// The resource guard samples every container every 10s. Reusing a
			// reading up to a minute old keeps the page open cost-free while
			// still showing recent numbers when the guard is disabled.
			usage, err := s.docker.ContainerUsageWithin(ctx, c.ID, 60*time.Second)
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
