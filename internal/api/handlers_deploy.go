package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/tamalmaity-dev/meghify/internal/config"
	"github.com/tamalmaity-dev/meghify/internal/db"
	"github.com/tamalmaity-dev/meghify/internal/deploy"
)

// deployRequest starts a deployment for an application.
type deployRequest struct {
	NoCache bool `json:"noCache"`
}

func (s *Server) deployApplication(w http.ResponseWriter, r *http.Request) {
	appID := chi.URLParam(r, "id")
	app, err := s.store.Applications.ApplicationByID(r.Context(), appID)
	if err != nil {
		mapError(w, err)
		return
	}

	var req deployRequest
	if r.ContentLength > 0 {
		if err := decode(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}

	// Applications created before automatic domains existed get their sslip.io
	// address on their first deploy.
	s.ensureDefaultDomain(r.Context(), app)

	deployment, err := s.queueDeployment(r.Context(), app, db.TriggerManual, req.NoCache, "", "")
	switch {
	case errors.Is(err, errDeploymentRunning):
		writeError(w, http.StatusConflict, err.Error())
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.audit(r.Context(), r, "deployment.create", "deployment", deployment.ID,
		map[string]any{"application": app.Name})
	writeJSON(w, http.StatusAccepted, deployment)
}

// errDeploymentRunning reports a build already in flight for an application.
// The manual endpoint surfaces it as a 409; webhooks treat it as a no-op.
var errDeploymentRunning = errors.New("a deployment is already running")

// queueDeployment records a deployment and enqueues the job that runs it. The
// manual deploy endpoint and GitHub push webhooks share it, so both paths
// enforce the same "one build at a time" rule.
func (s *Server) queueDeployment(
	ctx context.Context,
	app *db.Application,
	trigger string,
	noCache bool,
	commitSHA, commitMessage string,
) (*db.Deployment, error) {
	// Never run two builds for the same application concurrently.
	if running, err := s.store.Deployments.LatestDeployment(ctx, app.ID); err == nil && running != nil {
		if isInFlight(running.Status) {
			return nil, errDeploymentRunning
		}
	}

	deployment := &db.Deployment{
		ID:            db.NewID(),
		ApplicationID: app.ID,
		Status:        db.DeployQueued,
		Trigger:       trigger,
		CommitSHA:     commitSHA,
		CommitMessage: commitMessage,
		QueuedAt:      time.Now().UTC(),
	}
	if err := s.store.Deployments.CreateDeployment(ctx, deployment); err != nil {
		return nil, err
	}

	payload, err := json.Marshal(deployPayload{
		DeploymentID:  deployment.ID,
		ApplicationID: app.ID,
		NoCache:       noCache,
	})
	if err != nil {
		_ = s.store.Deployments.FinishDeployment(ctx, deployment.ID, db.DeployFailed, err.Error())
		return nil, err
	}

	if _, err := s.store.Jobs.Enqueue(ctx, db.JobDeploy, string(payload), time.Now(), 1); err != nil {
		// A queued row whose job never entered the queue would block every
		// later deployment as "already running". Fail it visibly instead.
		_ = s.store.Deployments.FinishDeployment(ctx, deployment.ID, db.DeployFailed, err.Error())
		return nil, err
	}
	return deployment, nil
}

// deployPayload mirrors deploy.Payload without importing the package here.
type deployPayload struct {
	DeploymentID  string `json:"deploymentId"`
	ApplicationID string `json:"applicationId"`
	NoCache       bool   `json:"noCache"`
}

func isInFlight(status string) bool {
	switch status {
	case db.DeployQueued, db.DeployBuilding, db.DeployPushing, db.DeployDeploying:
		return true
	}
	return false
}

func (s *Server) restartApplication(w http.ResponseWriter, r *http.Request) {
	s.containerAction(w, r, "restart")
}

func (s *Server) stopApplication(w http.ResponseWriter, r *http.Request) {
	s.containerAction(w, r, "stop")
}

func (s *Server) containerAction(w http.ResponseWriter, r *http.Request, action string) {
	appID := chi.URLParam(r, "id")
	app, err := s.store.Applications.ApplicationByID(r.Context(), appID)
	if err != nil {
		mapError(w, err)
		return
	}
	client, err := s.clientForNode(r.Context(), app.NodeID)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}

	container, err := client.ContainerByName(r.Context(), deploy.ContainerName(app))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if container == nil {
		app.Status = db.StatusStopped
		s.store.Applications.UpdateApplication(r.Context(), app)
		writeJSON(w, http.StatusOK, map[string]string{"status": db.StatusStopped})
		return
	}

	timeout := 20 * time.Second
	switch action {
	case "restart":
		err = client.RestartContainer(r.Context(), container.ID, timeout)
		app.Status = db.StatusRunning
	default:
		err = client.StopContainer(r.Context(), container.ID, timeout)
		app.Status = db.StatusStopped
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.store.Applications.UpdateApplication(r.Context(), app)

	if s.hub != nil {
		s.hub.BroadcastApplication(appID, map[string]any{
			"applicationId": appID,
			"event":         action,
			"status":        app.Status,
		})
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": app.Status})
}

func (s *Server) applicationLogs(w http.ResponseWriter, r *http.Request) {
	appID := chi.URLParam(r, "id")
	app, err := s.store.Applications.ApplicationByID(r.Context(), appID)
	if err != nil {
		mapError(w, err)
		return
	}
	client, err := s.clientForNode(r.Context(), app.NodeID)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}

	container, err := client.ContainerByName(r.Context(), deploy.ContainerName(app))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if container == nil {
		writeError(w, http.StatusNotFound, "container is not running")
		return
	}

	tail := r.URL.Query().Get("tail")
	if tail == "" {
		tail = "500"
	}
	follow := r.URL.Query().Get("follow") == "1"
	timestamps := r.URL.Query().Get("timestamps") == "1"
	reader, err := client.ContainerLogs(r.Context(), container.ID, tail, follow, timestamps)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer reader.Close()

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	streamDockerLogs(w, reader)
}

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

func (s *Server) listDeployments(w http.ResponseWriter, r *http.Request) {
	limit := 50
	deployments, err := s.store.Deployments.DeploymentsByApplication(r.Context(), chi.URLParam(r, "id"), limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, deployments)
}

func (s *Server) getDeployment(w http.ResponseWriter, r *http.Request) {
	deployment, err := s.store.Deployments.DeploymentByID(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, deployment)
}

// deploymentLogs replays the stored build output for a finished deployment.
func (s *Server) deploymentLogs(w http.ResponseWriter, r *http.Request) {
	deployment, err := s.store.Deployments.DeploymentByID(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		mapError(w, err)
		return
	}

	content, readErr := readLogFile(deployment.LogPath)
	if readErr != nil {
		writeError(w, http.StatusNotFound, "no logs available for this deployment")
		return
	}
	// Stored lines carry a timestamp prefix (see teeWriter); only return it
	// when requested so default output stays byte-identical.
	if r.URL.Query().Get("timestamps") != "1" {
		content = stripLogTimestamps(content)
	}

	if r.URL.Query().Get("follow") == "1" {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("data: " + jsonEscape(content) + "\n\n"))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		s.streamDeploymentStatus(w, r, deployment.ID)
		return
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	w.Write([]byte(content))
}

func (s *Server) cancelDeployment(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	deployment, err := s.store.Deployments.DeploymentByID(r.Context(), id)
	if err != nil {
		mapError(w, err)
		return
	}
	if !isInFlight(deployment.Status) {
		writeError(w, http.StatusConflict, "deployment is not running")
		return
	}

	// Cancel the running work first: this stops the build context and removes
	// the helper container, so a hung build actually dies.
	if s.pipeline != nil {
		s.pipeline.Cancel(id)
	}

	if err := s.store.Deployments.FinishDeployment(r.Context(), id, db.DeployCanceled, "canceled by user"); err != nil {
		mapError(w, err)
		return
	}

	// Restore the application status: the previous container may still be
	// serving traffic while the canceled deployment is gone.
	if app, err := s.store.Applications.ApplicationByID(r.Context(), deployment.ApplicationID); err == nil {
		status := db.StatusError
		if client, err := s.clientForNode(r.Context(), app.NodeID); err == nil {
			if container, err := client.ContainerByName(r.Context(), deploy.ContainerName(app)); err == nil && container != nil {
				status = db.StatusStopped
				if container.State == "running" {
					status = db.StatusRunning
				}
			}
		}
		_ = s.store.Applications.PatchApplicationStatus(r.Context(), app.ID, status)
		if s.hub != nil {
			s.hub.BroadcastApplication(app.ID, map[string]any{
				"applicationId": app.ID,
				"event":         "canceled",
				"status":        status,
			})
		}
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": db.DeployCanceled})
}

func (s *Server) clearDeployments(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if paths, err := s.store.Deployments.LogPathsForApplication(r.Context(), id); err == nil {
		logRoot := filepath.Join(s.cfg.DataDir, "deployments")
		for _, path := range paths {
			if safePathUnder(logRoot, path) {
				_ = os.Remove(path)
			}
		}
	}
	if err := s.store.Deployments.DeleteDeploymentsForApplication(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// --- job queue visibility ---

func (s *Server) listJobs(w http.ResponseWriter, r *http.Request) {
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	// Host-metrics samples are pruned quickly, but hide the kind outright so the
	// queue page can never be flooded by telemetry again. Every row it shows is
	// work someone (or a schedule) actually asked for.
	list, err := s.store.Jobs.JobsExcludingKind(r.Context(), status, db.JobNodeMetrics, 100)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) retryJob(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if err := s.store.Jobs.Requeue(r.Context(), id); err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": db.JobPending})
}
