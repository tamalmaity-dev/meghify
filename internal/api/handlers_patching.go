package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/tamalmaity-dev/meghify/internal/db"
	"github.com/tamalmaity-dev/meghify/internal/patching"
)

// OS package patching for the local server: discovery snapshot, check
// frequency / automatic-security policy, and check/apply runs. All admin-only
// (registered inside the RequireAdmin group) because applying packages mutates
// the host.

func (s *Server) patchService() *patching.Service {
	return &patching.Service{Store: s.store, Logger: s.logger}
}

// patchStatusPayload assembles the Settings-style state the Patching panel
// polls: policy + snapshot, detected manager, and run activity.
func (s *Server) patchStatusPayload(r *http.Request) (map[string]any, error) {
	settings, err := s.store.Patching.Settings(r.Context())
	if err != nil {
		return nil, err
	}
	managerName := settings.Manager
	removeUnusedSupported := false
	if detected, err := patching.Detect(); err == nil {
		managerName = detected.Name()
		removeUnusedSupported = detected.RemoveUnusedSupported()
	}

	var running *db.PatchRun
	if active, err := s.store.Patching.RunningRun(r.Context()); err == nil {
		running = active
	}
	var lastRun *db.PatchRun
	if runs, err := s.store.Patching.ListRuns(r.Context(), 1); err == nil && len(runs) > 0 {
		lastRun = runs[0]
		if running != nil && lastRun.ID == running.ID {
			lastRun = nil
		}
	}

	return map[string]any{
		"settings":              settings,
		"manager":               managerName,
		"autoSecuritySupported": patching.SupportsAutoSecurity(managerName),
		"removeUnusedSupported": removeUnusedSupported,
		"running":               running,
		"lastRun":               lastRun,
	}, nil
}

func (s *Server) patchStatus(w http.ResponseWriter, r *http.Request) {
	payload, err := s.patchStatusPayload(r)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, payload)
}

func (s *Server) updatePatchSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CheckFrequency    *string `json:"checkFrequency"`
		AutoSecurity      *bool   `json:"autoSecurity"`
		MaintenanceWindow *string `json:"maintenanceWindow"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	settings, err := s.store.Patching.Settings(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if req.CheckFrequency != nil {
		switch *req.CheckFrequency {
		case db.PatchFrequencyManual, db.PatchFrequencyDaily, db.PatchFrequencyWeekly:
			settings.CheckFrequency = *req.CheckFrequency
		default:
			writeError(w, http.StatusBadRequest, "checkFrequency must be manual, daily or weekly")
			return
		}
	}
	if req.MaintenanceWindow != nil {
		if err := patching.ValidWindow(*req.MaintenanceWindow); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		settings.MaintenanceWindow = *req.MaintenanceWindow
	}
	if req.AutoSecurity != nil {
		if *req.AutoSecurity {
			manager, err := patching.Detect()
			if err != nil || !patching.SupportsAutoSecurity(manager.Name()) {
				writeError(w, http.StatusBadRequest,
					"automatic security updates are available for apt and dnf hosts")
				return
			}
		}
		settings.AutoSecurity = *req.AutoSecurity
	}

	if err := s.store.Patching.SaveSettings(r.Context(), settings); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r.Context(), r, "patching.settings", "server", "local", map[string]any{
		"checkFrequency":    settings.CheckFrequency,
		"autoSecurity":      settings.AutoSecurity,
		"maintenanceWindow": settings.MaintenanceWindow,
	})

	payload, err := s.patchStatusPayload(r)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, payload)
}

// startPatchRun launches a check or apply and maps service errors to HTTP.
func (s *Server) startPatchRun(w http.ResponseWriter, r *http.Request, applyNames []string, isApply bool) {
	svc := s.patchService()
	var run *db.PatchRun
	var err error
	if isApply {
		run, err = svc.StartApply(r.Context(), applyNames)
	} else {
		run, err = svc.StartCheck(r.Context())
	}
	switch {
	case errors.Is(err, patching.ErrRunActive):
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "a patch operation is already running",
			"run":   run,
		})
		return
	case errors.Is(err, patching.ErrNoManager):
		writeError(w, http.StatusConflict, "no supported package manager (apt, dnf, apk, pacman, zypper) was found on this host")
		return
	case errors.Is(err, patching.ErrPackageUnavailable):
		writeError(w, http.StatusConflict, err.Error())
		return
	case err != nil:
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if isApply {
		s.audit(r.Context(), r, "patching.apply", "server", "local", map[string]any{
			"packages": run.Packages,
		})
	} else {
		s.audit(r.Context(), r, "patching.check", "server", "local", nil)
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"run": run})
}

func (s *Server) startPatchCheck(w http.ResponseWriter, r *http.Request) {
	s.startPatchRun(w, r, nil, false)
}

func (s *Server) startPatchApply(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Packages []string `json:"packages"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := patching.ValidatePackageNames(req.Packages); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.startPatchRun(w, r, req.Packages, true)
}

// listUnusedPackages computes the current orphan list synchronously (the
// dry-run simulations are fast) for the remove-unused dialog.
func (s *Server) listUnusedPackages(w http.ResponseWriter, r *http.Request) {
	list, supported, err := s.patchService().ListUnused(r.Context())
	switch {
	case errors.Is(err, patching.ErrNoManager):
		writeError(w, http.StatusConflict, "no supported package manager was found on this host")
		return
	case err != nil:
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"packages": list, "supported": supported})
}

func (s *Server) startRemoveUnused(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Packages []string `json:"packages"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(req.Packages) > 0 {
		if err := patching.ValidatePackageNames(req.Packages); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}

	run, err := s.patchService().StartRemoveUnused(r.Context(), req.Packages)
	switch {
	case errors.Is(err, patching.ErrRunActive):
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "a patch operation is already running",
			"run":   run,
		})
		return
	case errors.Is(err, patching.ErrNoManager):
		writeError(w, http.StatusConflict, "no supported package manager was found on this host")
		return
	case errors.Is(err, patching.ErrRemoveUnusedUnsupported):
		writeError(w, http.StatusConflict, "removing unused packages is not supported for this package manager")
		return
	case errors.Is(err, patching.ErrNothingToRemove):
		writeError(w, http.StatusConflict, "no unused packages found")
		return
	case errors.Is(err, patching.ErrPackageUnavailable):
		writeError(w, http.StatusConflict, err.Error())
		return
	case err != nil:
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.audit(r.Context(), r, "patching.remove-unused", "server", "local", map[string]any{
		"packages": run.Packages,
	})
	writeJSON(w, http.StatusAccepted, map[string]any{"run": run})
}

func (s *Server) listPatchRuns(w http.ResponseWriter, r *http.Request) {
	limit := 20
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	if limit > 50 {
		limit = 50
	}
	runs, err := s.store.Patching.ListRuns(r.Context(), limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	for _, run := range runs {
		if run.Status == db.PatchRunRunning {
			continue // keep live tail for the running row
		}
		run.OutputTail = ""
	}
	writeJSON(w, http.StatusOK, runs)
}

func (s *Server) getPatchRun(w http.ResponseWriter, r *http.Request) {
	run, err := s.store.Patching.GetRun(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, run)
}
