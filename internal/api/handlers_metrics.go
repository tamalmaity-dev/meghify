package api

// Per-workload metrics history: combined CPU/memory/storage points (summed
// across every container of the workload per sample instant, bucketed in
// SQL) served to the shared Metrics charts on application, database,
// service and S3 storage pages.

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/tamalmaity-dev/meghify/internal/config"
	"github.com/tamalmaity-dev/meghify/internal/db"
)

// applicationMetrics returns bucket-averaged CPU/memory history for the
// application Metrics charts. Ranges are fixed (5m..7d); the bucket size
// targets ~240 points regardless of the underlying 10s sample cadence.
func (s *Server) applicationMetrics(w http.ResponseWriter, r *http.Request) {
	app, err := s.store.Applications.ApplicationByID(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		mapError(w, err)
		return
	}
	s.workloadMetrics(w, r, db.GuardWorkloadApplication, app.ID, app.CPULimit, app.MemoryLimit)
}

// serviceMetrics is the same combined history for a managed service's
// Metrics section: every container in the stack contributes to one
// summed CPU/memory/storage series.
func (s *Server) serviceMetrics(w http.ResponseWriter, r *http.Request) {
	service, err := s.store.Resources.ServiceByID(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		mapError(w, err)
		return
	}
	s.workloadMetrics(w, r, db.GuardWorkloadService, service.ID, 0, 0)
}

// databaseMetrics is the same history for a database's Metrics section.
func (s *Server) databaseMetrics(w http.ResponseWriter, r *http.Request) {
	database, err := s.store.Resources.DatabaseByID(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		mapError(w, err)
		return
	}
	s.workloadMetrics(w, r, db.GuardWorkloadDatabase, database.ID, database.CPULimit, database.MemoryLimitBytes)
}

func (s *Server) workloadMetrics(w http.ResponseWriter, r *http.Request, kind, workloadID string, cpuLimit float64, memoryLimit int64) {
	ranges := map[string]time.Duration{
		"5m":  5 * time.Minute,
		"15m": 15 * time.Minute,
		"30m": 30 * time.Minute,
		"1h":  time.Hour,
		"6h":  6 * time.Hour,
		"12h": 12 * time.Hour,
		"24h": 24 * time.Hour,
		"7d":  7 * 24 * time.Hour,
		"15d": 15 * 24 * time.Hour,
		"30d": 30 * 24 * time.Hour,
	}
	raw := r.URL.Query().Get("range")
	if raw == "" {
		raw = "1h"
	}
	window, ok := ranges[raw]
	if !ok {
		writeError(w, http.StatusBadRequest, "range must be one of 5m, 15m, 30m, 1h, 6h, 12h, 24h, 7d, 15d, 30d")
		return
	}
	// Aim for ~240 points per chart regardless of range: aggregation happens
	// in SQL, so a month costs the database one indexed GROUP BY instead of
	// shipping every 30-second sample to the panel.
	bucketSeconds := int64(window.Seconds()) / 240
	if bucketSeconds < 10 {
		bucketSeconds = 10
	}
	dialect := config.DialectSQLite
	if s.cfg != nil {
		dialect = s.cfg.Dialect
	}
	points, err := s.store.ResourceGuard.ContainerMetricPoints(
		r.Context(), kind, workloadID, time.Now().UTC().Add(-window), bucketSeconds, dialect, 500)
	if err != nil {
		mapError(w, err)
		return
	}
	if points == nil {
		points = []*db.ContainerMetricPoint{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"range":         raw,
		"bucketSeconds": bucketSeconds,
		"points":        points,
		"cpuLimit":      cpuLimit,
		"memoryLimit":   memoryLimit,
	})
}

func (s *Server) s3StorageMetrics(w http.ResponseWriter, r *http.Request) {
	st, ok := s.s3StorageFromParam(w, r)
	if !ok {
		return
	}
	s.workloadMetrics(w, r, db.GuardWorkloadS3Storage, st.ID, st.CPULimit, st.MemoryLimitBytes)
}
