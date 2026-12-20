package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/tamalmaity-dev/meghify/internal/db"
	"github.com/tamalmaity-dev/meghify/internal/deploy"
	"github.com/tamalmaity-dev/meghify/internal/docker"
	"github.com/tamalmaity-dev/meghify/internal/services"
)

type serviceContainerRow struct {
	Name    string `json:"name"`
	Service string `json:"service"`
	Image   string `json:"image"`
	State   string `json:"state"`
}

type servicePayload struct {
	ID               string    `json:"id"`
	EnvironmentID    string    `json:"environmentId"`
	NodeID           string    `json:"nodeId,omitempty"`
	Name             string    `json:"name"`
	Kind             string    `json:"kind"`
	Status           string    `json:"status"`
	Description      string    `json:"description,omitempty"`
	EndpointHost     string    `json:"endpointHost,omitempty"`
	LastOperationLog string    `json:"lastOperationLog,omitempty"`
	CreatedAt        time.Time `json:"createdAt"`
	UpdatedAt        time.Time `json:"updatedAt"`
	ProjectID        string    `json:"projectId,omitempty"`
	ProjectName      string    `json:"projectName,omitempty"`
	EnvironmentName  string    `json:"environmentName,omitempty"`
	PublicURL        string    `json:"publicUrl,omitempty"`
	ConsoleURL       string    `json:"consoleUrl,omitempty"`
	APIURL           string    `json:"apiUrl,omitempty"`
	// PendingRedeploy is true when the saved compose differs from the
	// definition the last successful deploy applied.
	PendingRedeploy       bool                  `json:"pendingRedeploy,omitempty"`
	SuggestedEndpointHost string                `json:"suggestedEndpointHost,omitempty"`
	Containers            []serviceContainerRow `json:"containers,omitempty"`
}

func (s *Server) servicePayload(ctx context.Context, service *db.Service, withContainers bool) servicePayload {
	payload := servicePayload{
		ID:               service.ID,
		EnvironmentID:    service.EnvironmentID,
		NodeID:           service.NodeID,
		Name:             service.Name,
		Kind:             service.Kind,
		Status:           service.Status,
		Description:      service.Description,
		EndpointHost:     service.EndpointHost,
		LastOperationLog: service.LastOperationLog,
		CreatedAt:        service.CreatedAt,
		UpdatedAt:        service.UpdatedAt,
	}
	if service.EndpointHost != "" {
		base := "https://" + service.EndpointHost
		payload.PublicURL = base
		payload.ConsoleURL = base
		if service.Kind == services.KindAppwrite {
			payload.APIURL = base + "/v1"
		}
	} else if services.IsManaged(service.Kind) {
		payload.SuggestedEndpointHost = s.defaultEndpointHost(ctx, service.Kind, service.Name, service.ID, service.NodeID)
	}
	if env, err := s.store.Projects.EnvironmentByID(ctx, service.EnvironmentID); err == nil && env != nil {
		payload.ProjectID = env.ProjectID
		payload.EnvironmentName = env.Name
		if project, err := s.store.Projects.ProjectByID(ctx, env.ProjectID); err == nil && project != nil {
			payload.ProjectName = project.Name
		}
	}
	if withContainers {
		payload.Containers = s.serviceContainerRows(ctx, service)
	}
	payload.PendingRedeploy = service.DeployedComposeHash != "" &&
		db.ServiceComposeHash(service.Compose) != service.DeployedComposeHash
	return payload
}

func (s *Server) serviceContainerRows(ctx context.Context, service *db.Service) []serviceContainerRow {
	client, err := s.clientForNode(ctx, service.NodeID)
	if err != nil || client == nil {
		return nil
	}
	all, err := client.ListAllContainers(ctx)
	if err != nil {
		return nil
	}
	project := deploy.ComposeServiceProject(service)
	var rows []serviceContainerRow
	for _, item := range all {
		if item == nil || item.Labels["com.docker.compose.project"] != project {
			continue
		}
		svc := item.Labels["com.docker.compose.service"]
		if svc == "" {
			svc = item.Name
		}
		rows = append(rows, serviceContainerRow{
			Name:    item.Name,
			Service: svc,
			Image:   item.Image,
			State:   item.State,
		})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Service == rows[j].Service {
			return rows[i].Name < rows[j].Name
		}
		return rows[i].Service < rows[j].Service
	})
	return rows
}

func (s *Server) serviceFromParam(w http.ResponseWriter, r *http.Request) (*db.Service, bool) {
	service, err := s.store.Resources.ServiceByID(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		mapError(w, err)
		return nil, false
	}
	return service, true
}

func (s *Server) listServices(w http.ResponseWriter, r *http.Request) {
	envID := r.URL.Query().Get("environmentId")
	if envID == "" {
		writeError(w, http.StatusBadRequest, "environmentId is required")
		return
	}
	servicesList, err := s.store.Resources.ServicesByEnvironment(r.Context(), envID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]servicePayload, 0, len(servicesList))
	for _, service := range servicesList {
		out = append(out, s.servicePayload(r.Context(), service, false))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) getService(w http.ResponseWriter, r *http.Request) {
	service, ok := s.serviceFromParam(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.servicePayload(r.Context(), service, true))
}

// syncManagedRoutes pushes the service's routing file and returns a warning
// string when it could not be applied (best effort, not fatal).
func (s *Server) syncManagedRoutes(ctx context.Context, service *db.Service) string {
	if !services.IsManaged(service.Kind) {
		return ""
	}
	if s.pipeline == nil {
		return "Routing warning: reverse proxy pipeline is unavailable."
	}
	if err := s.pipeline.ManagedServiceRoutes(ctx, service); err != nil {
		return "Routing warning: public routing was not applied: " + err.Error()
	}
	return ""
}

func (s *Server) enqueueServiceDeploy(ctx context.Context, service *db.Service) error {
	if err := s.store.Resources.PatchServiceStatus(ctx, service.ID, db.StatusDeploying); err != nil {
		return err
	}
	service.Status = db.StatusDeploying
	body, _ := json.Marshal(map[string]string{"serviceId": service.ID})
	if _, err := s.store.Jobs.Enqueue(ctx, db.JobBuildImage, string(body), time.Now(), 2); err != nil {
		_ = s.store.Resources.PatchServiceStatus(ctx, service.ID, db.StatusError)
		_ = s.store.Resources.PatchServiceOperation(ctx, service.ID, "Could not queue deployment: "+err.Error())
		service.Status = db.StatusError
		return err
	}
	return nil
}

type createServiceRequest struct {
	Name          string `json:"name"`
	EnvironmentID string `json:"environmentId"`
	NodeID        string `json:"nodeId"`
	Kind          string `json:"kind"`
	Compose       string `json:"compose"`
	Description   string `json:"description"`
	EndpointHost  string `json:"endpointHost"`
}

func (s *Server) createService(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req createServiceRequest
	if err := decode(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "service name is required")
		return
	}
	if req.EnvironmentID == "" {
		writeError(w, http.StatusBadRequest, "environmentId is required")
		return
	}
	kind := strings.TrimSpace(req.Kind)
	if kind == "" {
		kind = services.KindCompose
	}
	if kind != services.KindCompose && !services.IsManaged(kind) {
		writeError(w, http.StatusBadRequest, "service kind must be one of: "+
			strings.Join(append([]string{services.KindCompose}, services.Kinds()...), ", "))
		return
	}
	if kind == services.KindCompose && strings.TrimSpace(req.Compose) == "" {
		writeError(w, http.StatusBadRequest, "compose definition is required")
		return
	}
	if _, err := s.store.Projects.EnvironmentByID(ctx, req.EnvironmentID); err != nil {
		mapError(w, err)
		return
	}
	if err := s.validateNodeSelection(ctx, req.NodeID); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	service := &db.Service{
		ID:            db.NewID(),
		EnvironmentID: req.EnvironmentID,
		NodeID:        strings.TrimSpace(req.NodeID),
		Name:          name,
		Kind:          kind,
		Status:        db.StatusIdle,
		Description:   strings.TrimSpace(req.Description),
	}
	if kind == services.KindCompose {
		service.Compose = req.Compose
		if err := s.store.Resources.CreateService(ctx, service); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.audit(ctx, r, "service.create", "service", service.ID, map[string]any{"kind": kind})
		writeJSON(w, http.StatusCreated, s.servicePayload(ctx, service, false))
		return
	}

	host := strings.TrimSpace(req.EndpointHost)
	if host != "" {
		normalized, err := normalizeS3EndpointHost(host)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		host = normalized
	} else {
		host = s.defaultEndpointHost(ctx, kind, name, service.ID, service.NodeID)
		if host == "" {
			writeError(w, http.StatusBadRequest, "could not derive a public endpoint host; enter one manually")
			return
		}
	}
	service.EndpointHost = host

	secrets, err := services.GenerateSecrets(kind)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	rendered, err := services.Render(kind, service.ID, host, secrets.Values)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	sealedJSON, err := json.Marshal(secrets)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	sealed, err := s.auth.Seal(string(sealedJSON))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	bundleJSON, err := json.Marshal(rendered.Bundle)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	service.Compose = rendered.Compose
	service.Assets = string(bundleJSON)
	service.CredentialsEnc = sealed
	if err := s.store.Resources.CreateService(ctx, service); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	warning := s.syncManagedRoutes(ctx, service)
	if warning != "" {
		_ = s.store.Resources.PatchServiceOperation(ctx, service.ID, warning)
		service.LastOperationLog = warning
	}
	if err := s.enqueueServiceDeploy(ctx, service); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(ctx, r, "service.create", "service", service.ID, map[string]any{
		"kind": kind,
		"name": service.Name,
		"host": service.EndpointHost,
	})
	writeJSON(w, http.StatusCreated, s.servicePayload(ctx, service, false))
}

type updateServiceRequest struct {
	Name         string  `json:"name"`
	Compose      string  `json:"compose"`
	Description  *string `json:"description"`
	EndpointHost *string `json:"endpointHost"`
}

func (s *Server) updateService(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	existing, ok := s.serviceFromParam(w, r)
	if !ok {
		return
	}
	var req updateServiceRequest
	if err := decode(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if name := strings.TrimSpace(req.Name); name != "" {
		existing.Name = name
	}
	if req.Description != nil {
		existing.Description = strings.TrimSpace(*req.Description)
	}

	if existing.Kind == services.KindCompose {
		if strings.TrimSpace(req.Compose) != "" {
			if err := validateServiceCompose(req.Compose); err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			existing.Compose = req.Compose
		}
		if err := s.store.Resources.UpdateService(ctx, existing); err != nil {
			mapError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, s.servicePayload(ctx, existing, false))
		return
	}

	hostChanged := false
	if req.EndpointHost != nil {
		raw := strings.TrimSpace(*req.EndpointHost)
		host := ""
		if raw == "" {
			host = s.defaultEndpointHost(ctx, existing.Kind, existing.Name, existing.ID, existing.NodeID)
			if host == "" {
				writeError(w, http.StatusBadRequest, "could not derive a public endpoint host; enter one manually")
				return
			}
		} else {
			normalized, err := normalizeS3EndpointHost(raw)
			if err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			host = normalized
		}
		if host != existing.EndpointHost {
			if strings.TrimSpace(existing.CredentialsEnc) == "" {
				writeError(w, http.StatusInternalServerError, "service credentials are missing; recreate the service")
				return
			}
			plain, err := s.auth.Open(existing.CredentialsEnc)
			if err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			var secrets services.Secrets
			if err := json.Unmarshal([]byte(plain), &secrets); err != nil {
				writeError(w, http.StatusInternalServerError, "stored service credentials are invalid: "+err.Error())
				return
			}
			rendered, err := services.Render(existing.Kind, existing.ID, host, secrets.Values)
			if err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			bundleJSON, err := json.Marshal(rendered.Bundle)
			if err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			existing.EndpointHost = host
			existing.Compose = rendered.Compose
			existing.Assets = string(bundleJSON)
			hostChanged = true
		}
	}
	// Edited compose (Compose editor / env Developer View) is saved as-is
	// for managed services too: the stored definition is what the next
	// deploy applies, and the hash comparison flags it pending-redeploy
	// until then. A simultaneous host change re-renders from the template
	// and wins, so the editor text is not applied on top of it.
	if strings.TrimSpace(req.Compose) != "" && !hostChanged {
		if err := validateServiceCompose(req.Compose); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		compose := req.Compose
		if services.IsManaged(existing.Kind) {
			// The editor shows the rendered asset root; store the token
			// form deployment expands again.
			compose = strings.ReplaceAll(compose, deploy.ServiceAssetHostRoot(existing.ID), services.AssetRootToken)
		}
		existing.Compose = compose
	}
	if err := s.store.Resources.UpdateService(ctx, existing); err != nil {
		mapError(w, err)
		return
	}
	if hostChanged {
		warning := s.syncManagedRoutes(ctx, existing)
		if warning != "" {
			_ = s.store.Resources.PatchServiceOperation(ctx, existing.ID, warning)
			existing.LastOperationLog = warning
		}
		if err := s.enqueueServiceDeploy(ctx, existing); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	s.audit(ctx, r, "service.update", "service", existing.ID, nil)
	writeJSON(w, http.StatusOK, s.servicePayload(ctx, existing, false))
}

func (s *Server) deployService(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	service, ok := s.serviceFromParam(w, r)
	if !ok {
		return
	}
	if warning := s.syncManagedRoutes(ctx, service); warning != "" {
		_ = s.store.Resources.PatchServiceOperation(ctx, service.ID, warning)
		service.LastOperationLog = warning
	}
	if err := s.enqueueServiceDeploy(ctx, service); err != nil {
		// No job exists to move the row out of deploying; enqueueServiceDeploy
		// already patched the row to error.
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, s.servicePayload(ctx, service, false))
}

func (s *Server) stopService(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	service, ok := s.serviceFromParam(w, r)
	if !ok {
		return
	}
	if service.Status == db.StatusDeploying {
		writeError(w, http.StatusConflict, "wait for the running deployment to finish before stopping this service")
		return
	}
	if s.pipeline == nil {
		writeError(w, http.StatusServiceUnavailable, "deployment pipeline is unavailable")
		return
	}
	runCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	err := s.pipeline.RemoveService(runCtx, service)
	cancel()
	if err != nil {
		writeError(w, http.StatusBadGateway, "could not stop service: "+err.Error())
		return
	}
	_ = s.store.Resources.PatchServiceStatus(ctx, service.ID, db.StatusStopped)
	_ = s.store.Resources.PatchServiceOperation(ctx, service.ID, "Service stopped.")
	service.Status = db.StatusStopped
	s.audit(ctx, r, "service.stop", "service", service.ID, nil)
	writeJSON(w, http.StatusOK, s.servicePayload(ctx, service, true))
}

func (s *Server) deleteService(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	service, ok := s.serviceFromParam(w, r)
	if !ok {
		return
	}
	if service.Status == db.StatusDeploying {
		writeError(w, http.StatusConflict, "wait for the running deployment to finish before deleting this service")
		return
	}
	// Bring the stack down before losing the compose definition and project
	// name. Best effort: a dead node must not prevent deleting its panel row.
	// The dialog's data options decide what is purged with the stack. Absent
	// parameters keep the historical defaults: a managed service removes
	// everything, a raw compose service leaves volumes behind.
	flag := func(key string, fallback bool) bool {
		switch r.URL.Query().Get(key) {
		case "1":
			return true
		case "0":
			return false
		default:
			return fallback
		}
	}
	managed := services.IsManaged(service.Kind)
	removal := deploy.ServiceRemovalOptions{
		Volumes:  flag("volumes", managed),
		Networks: flag("networks", managed),
		Config:   flag("config", managed),
	}
	cleanup := r.URL.Query().Get("cleanup") == "1"
	if s.pipeline != nil {
		runCtx, cancel := context.WithTimeout(ctx, 180*time.Second)
		removeErr := s.pipeline.RemoveServiceWithOptions(runCtx, service, removal)
		if removeErr != nil {
			s.logger.Warn("could not remove service stack", "service", service.ID, "error", removeErr)
		}
		cancel()
		clearCtx, clearCancel := context.WithTimeout(ctx, 30*time.Second)
		if err := s.pipeline.ClearServiceRoutes(clearCtx, service.NodeID, service.ID); err != nil {
			s.logger.Warn("could not clear service routes", "service", service.ID, "error", err)
		}
		clearCancel()
	}
	if err := s.store.Resources.DeleteService(ctx, service.ID); err != nil {
		mapError(w, err)
		return
	}
	s.removeServiceFiles(service.ID)
	s.audit(ctx, r, "service.delete", "service", service.ID, map[string]any{
		"volumes": removal.Volumes, "networks": removal.Networks, "config": removal.Config,
	})
	result := map[string]any{"status": "ok"}
	if cleanup && s.docker != nil {
		if cleanupResult, err := deploy.RunDockerCleanup(ctx, s.docker, s.store, s.cfg, "manual", false); err == nil {
			result["spaceReclaimed"] = cleanupResult.Reclaimed
		}
	}
	writeJSON(w, http.StatusOK, result)
}

type serviceCredentialsPayload struct {
	Kind             string `json:"kind"`
	Endpoint         string `json:"endpoint"`
	ConsoleURL       string `json:"consoleUrl,omitempty"`
	APIURL           string `json:"apiUrl,omitempty"`
	DashboardURL     string `json:"dashboardUrl,omitempty"`
	Username         string `json:"username,omitempty"`
	Password         string `json:"password,omitempty"`
	AnonKey          string `json:"anonKey,omitempty"`
	ServiceRoleKey   string `json:"serviceRoleKey,omitempty"`
	JWTSecret        string `json:"jwtSecret,omitempty"`
	PostgresPassword string `json:"postgresPassword,omitempty"`
	EnvSnippet       string `json:"envSnippet,omitempty"`
	Note             string `json:"note,omitempty"`
}

func (s *Server) serviceCredentials(w http.ResponseWriter, r *http.Request) {
	service, ok := s.serviceFromParam(w, r)
	if !ok {
		return
	}
	if !services.IsManaged(service.Kind) {
		writeError(w, http.StatusBadRequest, "compose services do not have managed credentials")
		return
	}
	if strings.TrimSpace(service.CredentialsEnc) == "" {
		writeError(w, http.StatusNotFound, "no credentials are stored for this service")
		return
	}
	plain, err := s.auth.Open(service.CredentialsEnc)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	var secrets services.Secrets
	if err := json.Unmarshal([]byte(plain), &secrets); err != nil {
		writeError(w, http.StatusInternalServerError, "stored service credentials are invalid: "+err.Error())
		return
	}
	base := ""
	if service.EndpointHost != "" {
		base = "https://" + service.EndpointHost
	}
	resp := serviceCredentialsPayload{Kind: service.Kind, Endpoint: base}
	switch service.Kind {
	case services.KindAppwrite:
		resp.ConsoleURL = base
		resp.APIURL = base + "/v1"
		resp.Note = "Open the console to create the first administrator account and your first project. Use the API URL as the Appwrite endpoint in your apps."
	case services.KindSupabase:
		resp.DashboardURL = base
		resp.Username = secrets.Credentials.Username
		resp.Password = secrets.Credentials.Password
		resp.AnonKey = secrets.Credentials.AnonKey
		resp.ServiceRoleKey = secrets.Credentials.ServiceRoleKey
		resp.JWTSecret = secrets.Credentials.JWTSecret
		resp.PostgresPassword = secrets.Credentials.PostgresPassword
		resp.EnvSnippet = "SUPABASE_URL=" + base + "\n" +
			"SUPABASE_ANON_KEY=" + secrets.Credentials.AnonKey + "\n" +
			"SUPABASE_SERVICE_ROLE_KEY=" + secrets.Credentials.ServiceRoleKey
		resp.Note = "Studio and the API gateway share this URL. Studio asks for the HTTP basic auth username and password above; use the anon key in client apps and keep the service role key on the server."
	default:
		// Registry-driven kinds (Directus, PocketBase, future additions):
		// dashboard at the endpoint, generated login credentials, and the
		// kind's note from its Definition.
		resp.DashboardURL = base
		resp.Username = secrets.Credentials.Username
		resp.Password = secrets.Credentials.Password
		resp.PostgresPassword = secrets.Credentials.PostgresPassword
		if def, ok := services.DefinitionFor(service.Kind); ok {
			resp.Note = def.Note
		}
	}
	s.audit(r.Context(), r, "service.credentials_reveal", "service", service.ID, nil)
	writeJSON(w, http.StatusOK, resp)
}

// validateServiceCompose is the light shape check for editor-saved compose
// definitions: a top-level `services:` block with at least one service.
// Full YAML validation happens at deploy time via `docker compose`, whose
// error surfaces in the deployment log.
func validateServiceCompose(compose string) error {
	if strings.TrimSpace(compose) == "" {
		return errors.New("compose definition is required")
	}
	inServices := false
	for _, line := range strings.Split(compose, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " \t"))
		if indent == 0 {
			inServices = trimmed == "services:"
			continue
		}
		if inServices && strings.HasSuffix(trimmed, ":") && !strings.Contains(trimmed, ": ") {
			return nil // first service key under services:
		}
	}
	return errors.New("compose definition must define at least one service under a top-level `services:` block")
}

func (s *Server) serviceCompose(w http.ResponseWriter, r *http.Request) {
	service, ok := s.serviceFromParam(w, r)
	if !ok {
		return
	}
	compose := service.Compose
	if services.IsManaged(service.Kind) {
		root := deploy.ServiceAssetHostRoot(service.ID)
		compose = strings.ReplaceAll(compose, services.AssetRootToken, root)
	}
	writeJSON(w, http.StatusOK, map[string]string{"compose": compose})
}

func (s *Server) serviceDeployLog(w http.ResponseWriter, r *http.Request) {
	service, ok := s.serviceFromParam(w, r)
	if !ok {
		return
	}
	root := filepath.Join(s.cfg.DataDir, "services")
	logPath := filepath.Join(root, service.ID+".log")
	content := ""
	if safePathUnder(root, logPath) {
		if data, err := os.ReadFile(logPath); err == nil {
			content = string(data)
			if len(content) > 512*1024 {
				content = content[len(content)-512*1024:]
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"log": content})
}

func (s *Server) serviceDefaultContainer(service *db.Service) string {
	if def, ok := services.DefinitionFor(service.Kind); ok && def.DefaultRole != "" {
		return services.ContainerName(service.ID, def.DefaultRole)
	}
	return ""
}

func (s *Server) serviceResolveContainer(ctx context.Context, service *db.Service, requested string) (*docker.Client, string, error) {
	client, err := s.clientForNode(ctx, service.NodeID)
	if err != nil {
		return nil, "", err
	}
	if client == nil {
		return nil, "", errors.New("no docker engine is configured for the target node")
	}
	all, err := client.ListAllContainers(ctx)
	if err != nil {
		return nil, "", err
	}
	project := deploy.ComposeServiceProject(service)
	desired := strings.TrimSpace(requested)
	if desired == "" {
		desired = s.serviceDefaultContainer(service)
	}
	var fallback *docker.ContainerInfo
	var names []string
	for _, item := range all {
		if item == nil || item.Labels["com.docker.compose.project"] != project {
			continue
		}
		names = append(names, item.Name)
		if desired != "" && item.Name == desired {
			return client, item.ID, nil
		}
		if fallback == nil {
			fallback = item
		}
	}
	if desired != "" && len(names) > 0 {
		// The requested container isn't part of this stack (or has no default
		// match); only fall back when no specific container was requested.
		if strings.TrimSpace(requested) != "" {
			return nil, "", fmt.Errorf("container %q was not found in this service stack", requested)
		}
	}
	if fallback == nil {
		return nil, "", errors.New("service has no running containers")
	}
	return client, fallback.ID, nil
}

func (s *Server) serviceLogs(w http.ResponseWriter, r *http.Request) {
	service, ok := s.serviceFromParam(w, r)
	if !ok {
		return
	}
	client, containerID, err := s.serviceResolveContainer(r.Context(), service, r.URL.Query().Get("container"))
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	tail := r.URL.Query().Get("tail")
	if tail == "" {
		tail = "500"
	}
	follow := r.URL.Query().Get("follow") == "1"
	timestamps := r.URL.Query().Get("timestamps") == "1"
	reader, err := client.ContainerLogs(r.Context(), containerID, tail, follow, timestamps)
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

// removeServiceFiles drops the panel-side compose file and stdout log after a
// service row is gone. Both live under the services directory; neither belongs
// to a node, so they are safe to remove even when the remote stack is gone.
func (s *Server) removeServiceFiles(id string) {
	root := filepath.Join(s.cfg.DataDir, "services")
	if dir, err := deploy.JoinRelative(root, id); err == nil {
		_ = os.RemoveAll(dir)
	}
	logPath := filepath.Join(root, id+".log")
	if safePathUnder(root, logPath) {
		_ = os.Remove(logPath)
	}
}
