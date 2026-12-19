package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/tamalmaity-dev/meghify/internal/db"
	managedservices "github.com/tamalmaity-dev/meghify/internal/services"
)

type createProjectRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

func (s *Server) listProjects(w http.ResponseWriter, r *http.Request) {
	projects, err := s.store.Projects.ListProjects(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, projects)
}

// projectNameTaken reports whether another project already uses this name
// (case-insensitive). Existing duplicates created before this guard remain
// untouched; new ones are refused at the API boundary.
func (s *Server) projectNameTaken(ctx context.Context, name, excludeID string) (bool, error) {
	projects, err := s.store.Projects.ListProjects(ctx)
	if err != nil {
		return false, err
	}
	for _, project := range projects {
		if project.ID == excludeID {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(project.Name), name) {
			return true, nil
		}
	}
	return false, nil
}

func (s *Server) createProject(w http.ResponseWriter, r *http.Request) {
	var req createProjectRequest
	if err := decode(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "project name is required")
		return
	}
	if len(name) > 100 {
		writeError(w, http.StatusBadRequest, "project name is too long")
		return
	}
	if taken, err := s.projectNameTaken(r.Context(), name, ""); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	} else if taken {
		writeError(w, http.StatusConflict, "a project with this name already exists")
		return
	}

	project := &db.Project{ID: db.NewID(), Name: name, Description: req.Description}
	if err := s.store.Projects.CreateProject(r.Context(), project); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// Every project starts with a production environment.
	if err := s.store.Projects.CreateEnvironment(r.Context(), &db.Environment{
		ID: db.NewID(), ProjectID: project.ID, Name: "production",
	}); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r.Context(), r, "project.create", "project", project.ID, nil)
	writeJSON(w, http.StatusCreated, project)
}

func (s *Server) getProject(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	project, err := s.store.Projects.ProjectByID(r.Context(), id)
	if err != nil {
		mapError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, project)
}

func (s *Server) updateProject(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req createProjectRequest
	if err := decode(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		writeError(w, http.StatusBadRequest, "project name is required")
		return
	}
	name := strings.TrimSpace(req.Name)
	if len(name) > 100 {
		writeError(w, http.StatusBadRequest, "project name is too long")
		return
	}
	if taken, err := s.projectNameTaken(r.Context(), name, id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	} else if taken {
		writeError(w, http.StatusConflict, "a project with this name already exists")
		return
	}
	if err := s.store.Projects.UpdateProject(r.Context(), id, name, req.Description); err != nil {
		mapError(w, err)
		return
	}
	s.audit(r.Context(), r, "project.update", "project", id, nil)
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) deleteProject(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	envs, err := s.store.Projects.EnvironmentsByProject(r.Context(), id)
	if err != nil {
		mapError(w, err)
		return
	}
	var appCount, dbCount, s3Count, svcCount int
	for _, env := range envs {
		if apps, err := s.store.Applications.ApplicationsByEnvironment(r.Context(), env.ID); err == nil {
			appCount += len(apps)
		}
		if dbs, err := s.store.Resources.DatabasesByEnvironment(r.Context(), env.ID); err == nil {
			dbCount += len(dbs)
		}
		if storages, err := s.store.ObjectStorage.S3StoragesByEnvironment(r.Context(), env.ID); err == nil {
			s3Count += len(storages)
		}
		if svcs, err := s.store.Resources.ServicesByEnvironment(r.Context(), env.ID); err == nil {
			svcCount += len(svcs)
		}
	}
	if appCount+dbCount+s3Count+svcCount > 0 {
		var parts []string
		if appCount > 0 {
			parts = append(parts, pluralCount(appCount, "application", "applications"))
		}
		if dbCount > 0 {
			parts = append(parts, pluralCount(dbCount, "database", "databases"))
		}
		if s3Count > 0 {
			parts = append(parts, pluralCount(s3Count, "S3 storage", "S3 storages"))
		}
		if svcCount > 0 {
			parts = append(parts, pluralCount(svcCount, "service", "services"))
		}
		writeError(w, http.StatusConflict, "delete all resources inside this project first ("+strings.Join(parts, ", ")+")")
		return
	}
	for _, env := range envs {
		s.teardownEnvironment(r.Context(), env.ID)
	}
	if err := s.store.Projects.DeleteProject(r.Context(), id); err != nil {
		mapError(w, err)
		return
	}
	s.audit(r.Context(), r, "project.delete", "project", id, nil)
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func pluralCount(n int, singular, plural string) string {
	if n == 1 {
		return "1 " + singular
	}
	return fmt.Sprintf("%d %s", n, plural)
}

// teardownEnvironment removes the workloads inside an environment before its
// rows cascade. Best effort per resource: one unreachable node must not make it
// impossible to delete the rest of the project, but every failure is logged.
func (s *Server) teardownEnvironment(ctx context.Context, envID string) {
	apps, err := s.store.Applications.ApplicationsByEnvironment(ctx, envID)
	if err == nil {
		for _, app := range apps {
			s.teardownApplication(ctx, app, teardownOptions{
				Volumes:   true,
				Networks:  true,
				Workspace: true,
				Routes:    true,
				Images:    true,
			})
			if err := s.store.Applications.DeleteApplication(ctx, app.ID); err != nil {
				s.logger.Warn("could not delete application during environment teardown",
					"application", app.ID, "error", err)
			}
		}
	} else {
		s.logger.Warn("could not list applications during environment teardown", "environment", envID, "error", err)
	}

	services, err := s.store.Resources.ServicesByEnvironment(ctx, envID)
	if err == nil && s.pipeline != nil {
		for _, service := range services {
			// Give a hung compose down a bound, but keep enough time for a
			// normal stack with a few containers to stop cleanly.
			runCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
			if managedservices.IsManaged(service.Kind) {
				if err := s.pipeline.ClearServiceRoutes(runCtx, service.NodeID, service.ID); err != nil {
					s.logger.Warn("could not clear service routes", "service", service.ID, "error", err)
				}
			}
			if err := s.pipeline.RemoveServiceAndVolumes(runCtx, service); err != nil {
				s.logger.Warn("could not remove service stack", "service", service.ID, "error", err)
			}
			cancel()
			if err := s.store.Resources.DeleteService(ctx, service.ID); err != nil {
				s.logger.Warn("could not delete service during environment teardown", "service", service.ID, "error", err)
			} else {
				s.removeServiceFiles(service.ID)
			}
		}
	} else if err != nil {
		s.logger.Warn("could not list services during environment teardown", "environment", envID, "error", err)
	}

	databases, err := s.store.Resources.DatabasesByEnvironment(ctx, envID)
	if err == nil {
		for _, database := range databases {
			s.teardownDatabase(ctx, database, true, true)
			if err := s.store.Resources.DeleteDatabase(ctx, database.ID); err != nil {
				s.logger.Warn("could not delete database during environment teardown", "database", database.ID, "error", err)
			}
		}
	} else {
		s.logger.Warn("could not list databases during environment teardown", "environment", envID, "error", err)
	}

	storages, err := s.store.ObjectStorage.S3StoragesByEnvironment(ctx, envID)
	if err == nil {
		for _, storage := range storages {
			s.teardownS3Storage(ctx, storage, true)
		}
	} else {
		s.logger.Warn("could not list S3 storages during environment teardown", "environment", envID, "error", err)
	}
}

func (s *Server) listEnvironments(w http.ResponseWriter, r *http.Request) {
	envs, err := s.store.Projects.EnvironmentsByProject(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, envs)
}

func (s *Server) createEnvironment(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	name := strings.TrimSpace(strings.ToLower(req.Name))
	if name == "" {
		writeError(w, http.StatusBadRequest, "environment name is required")
		return
	}
	env := &db.Environment{ID: db.NewID(), ProjectID: chi.URLParam(r, "id"), Name: name}
	if err := s.store.Projects.CreateEnvironment(r.Context(), env); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, env)
}

func (s *Server) deleteEnvironment(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if _, err := s.store.Projects.EnvironmentByID(r.Context(), id); err != nil {
		mapError(w, err)
		return
	}
	s.teardownEnvironment(r.Context(), id)
	if err := s.store.Projects.DeleteEnvironment(r.Context(), id); err != nil {
		mapError(w, err)
		return
	}
	s.audit(r.Context(), r, "environment.delete", "environment", id, nil)
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
