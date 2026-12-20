package api

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/tamalmaity-dev/meghify/internal/db"
	"github.com/tamalmaity-dev/meghify/internal/deploy"
	"github.com/tamalmaity-dev/meghify/internal/services"
)

type serviceContainerRow struct {
	Name    string `json:"name"`
	Service string `json:"service"`
	Image   string `json:"image"`
	State   string `json:"state"`
}

// exposedServiceRow is one proxy-published compose service: the path prefix
// Traefik routes to it and the container port behind the prefix.
type exposedServiceRow struct {
	Service string `json:"service"`
	Path    string `json:"path"`
	Port    int    `json:"port"`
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
	GzipEnabled           bool                  `json:"gzipEnabled"`
	SearchIndexing        bool                  `json:"searchIndexing"`
	WWWRedirect           string                `json:"wwwRedirect"`
	TlsEnabled            bool                  `json:"tlsEnabled"`
	RedirectHTTPS         bool                  `json:"redirectHttps"`
	DNSStatus             string                `json:"dnsStatus"`
	DNSCheckedAt          *time.Time            `json:"dnsCheckedAt,omitempty"`
	SuggestedEndpointHost string                `json:"suggestedEndpointHost,omitempty"`
	Containers            []serviceContainerRow `json:"containers,omitempty"`
	// ExposedServices lists the compose services published through the
	// proxy with their path prefix and container port (the kind's routes
	// for managed kinds; empty for raw compose services).
	ExposedServices []exposedServiceRow    `json:"exposedServices,omitempty"`
	ConfigFields    []services.ConfigField `json:"configFields,omitempty"`
	ConfigValues    map[string]string      `json:"configValues,omitempty"`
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
		GzipEnabled:      service.GzipEnabled,
		SearchIndexing:   service.SearchIndexing,
		WWWRedirect:      service.WWWRedirect,
		TlsEnabled:       service.TlsEnabled,
		RedirectHTTPS:    service.RedirectHTTPS,
		DNSStatus:        service.DNSStatus,
		DNSCheckedAt:     service.DNSCheckedAt,
		CreatedAt:        service.CreatedAt,
		UpdatedAt:        service.UpdatedAt,
	}
	if service.EndpointHost != "" {
		base := "https://" + service.EndpointHost
		payload.PublicURL = base
		// Panel links always show the bare hostname. Kinds whose admin UI
		// lives under a subpath (PocketBase /_/) get a root redirect from
		// the proxy, so the visible/copied URL stays clean while still
		// landing on the dashboard.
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
	if def, ok := services.DefinitionFor(service.Kind); ok {
		seen := map[string]bool{}
		for _, route := range def.Routes {
			if !seen[route.Service] {
				seen[route.Service] = true
				payload.ExposedServices = append(payload.ExposedServices, exposedServiceRow{
					Service: route.Service, Path: route.PathPrefix, Port: route.Port,
				})
			}
		}
	}
	if def, ok := services.DefinitionFor(service.Kind); ok && len(def.ConfigFields) > 0 {
		payload.ConfigFields = append([]services.ConfigField(nil), def.ConfigFields...)
		if strings.TrimSpace(service.CredentialsEnc) != "" && s.auth != nil {
			if plain, err := s.auth.Open(service.CredentialsEnc); err == nil {
				var secrets services.Secrets
				if err := json.Unmarshal([]byte(plain), &secrets); err == nil {
					vals := map[string]string{}
					for _, field := range def.ConfigFields {
						// Never leak sealed password fields in the general service payload.
						if field.Type == "password" {
							continue
						}
						if v := strings.TrimSpace(secrets.Values[field.Key]); v != "" {
							vals[field.Key] = v
						}
					}
					if len(vals) > 0 {
						payload.ConfigValues = vals
					}
				}
			}
		}
	}
	// While a deploy is already running its saved definition is being
	// applied — don't also flag it as pending (the badge would flash next
	// to "deploying" after saving a hostname/env change that auto-queued
	// a redeploy). It returns if that deploy fails.
	payload.PendingRedeploy = service.Status != db.StatusDeploying &&
		service.DeployedComposeHash != "" &&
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

func (s *Server) listServiceCatalog(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, services.Catalog())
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
	Name          string            `json:"name"`
	EnvironmentID string            `json:"environmentId"`
	NodeID        string            `json:"nodeId"`
	Kind          string            `json:"kind"`
	Compose       string            `json:"compose"`
	Description   string            `json:"description"`
	EndpointHost  string            `json:"endpointHost"`
	Config        map[string]string `json:"config,omitempty"`
	Deploy        *bool             `json:"deploy,omitempty"`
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
		ID:             db.NewID(),
		EnvironmentID:  req.EnvironmentID,
		NodeID:         strings.TrimSpace(req.NodeID),
		Name:           name,
		Kind:           kind,
		Status:         db.StatusIdle,
		Description:    strings.TrimSpace(req.Description),
		GzipEnabled:    true,
		SearchIndexing: true,
		TlsEnabled:     true,
		RedirectHTTPS:  true,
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
	if err := services.ApplyConfig(kind, secrets, req.Config); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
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
	if req.Deploy == nil || *req.Deploy {
		if err := s.enqueueServiceDeploy(ctx, service); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	s.audit(ctx, r, "service.create", "service", service.ID, map[string]any{
		"kind": kind,
		"name": service.Name,
		"host": service.EndpointHost,
	})
	writeJSON(w, http.StatusCreated, s.servicePayload(ctx, service, false))
}

type updateServiceRequest struct {
	Name         string            `json:"name"`
	Compose      string            `json:"compose"`
	Description  *string           `json:"description"`
	EndpointHost *string           `json:"endpointHost"`
	Config       map[string]string `json:"config,omitempty"`
	// Proxy domain options (Domains dialog / container settings). Nil means
	// unchanged; routing-only changes re-push Traefik routes, no redeploy.
	GzipEnabled    *bool   `json:"gzipEnabled,omitempty"`
	SearchIndexing *bool   `json:"searchIndexing,omitempty"`
	WWWRedirect    *string `json:"wwwRedirect,omitempty"`
	TlsEnabled     *bool   `json:"tlsEnabled,omitempty"`
	RedirectHTTPS  *bool   `json:"redirectHttps,omitempty"`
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
	routingChanged := false
	if req.GzipEnabled != nil && *req.GzipEnabled != existing.GzipEnabled {
		existing.GzipEnabled = *req.GzipEnabled
		routingChanged = true
	}
	if req.SearchIndexing != nil && *req.SearchIndexing != existing.SearchIndexing {
		existing.SearchIndexing = *req.SearchIndexing
		routingChanged = true
	}
	if req.TlsEnabled != nil && *req.TlsEnabled != existing.TlsEnabled {
		existing.TlsEnabled = *req.TlsEnabled
		routingChanged = true
	}
	if req.RedirectHTTPS != nil && *req.RedirectHTTPS != existing.RedirectHTTPS {
		existing.RedirectHTTPS = *req.RedirectHTTPS
		routingChanged = true
	}
	if req.WWWRedirect != nil {
		mode := strings.TrimSpace(*req.WWWRedirect)
		switch mode {
		case "", "www", "non-www":
			if mode != existing.WWWRedirect {
				existing.WWWRedirect = mode
				routingChanged = true
			}
		default:
			writeError(w, http.StatusBadRequest, "wwwRedirect must be one of: '', 'www', 'non-www'")
			return
		}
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
	nextHost := existing.EndpointHost
	if req.EndpointHost != nil {
		raw := strings.TrimSpace(*req.EndpointHost)
		if raw == "" {
			nextHost = s.defaultEndpointHost(ctx, existing.Kind, existing.Name, existing.ID, existing.NodeID)
			if nextHost == "" {
				writeError(w, http.StatusBadRequest, "could not derive a public endpoint host; enter one manually")
				return
			}
		} else {
			normalized, err := normalizeS3EndpointHost(raw)
			if err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			nextHost = normalized
		}
		hostChanged = nextHost != existing.EndpointHost
	}

	configChanged := len(req.Config) > 0
	composeChanged := false
	if hostChanged || configChanged {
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
		if configChanged {
			if err := services.ApplyConfig(existing.Kind, &secrets, req.Config); err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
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
			existing.CredentialsEnc = sealed
		}
		rendered, err := services.Render(existing.Kind, existing.ID, nextHost, secrets.Values)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		bundleJSON, err := json.Marshal(rendered.Bundle)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		// Compare the re-rendered stack against the stored one: kinds that
		// never reference the hostname in their compose (e.g. PocketBase,
		// whose host only lives in the proxy routes) leave the definition
		// byte-identical, so the change is routing-only — re-push the routes
		// and skip the stack redeploy entirely.
		composeChanged = rendered.Compose != existing.Compose ||
			string(bundleJSON) != existing.Assets
		if hostChanged {
			// DNS status belongs to the previous hostname.
			existing.DNSStatus = ""
			existing.DNSCheckedAt = nil
		}
		existing.EndpointHost = nextHost
		existing.Compose = rendered.Compose
		existing.Assets = string(bundleJSON)
	}
	// Edited compose (Compose editor / env Developer View) is saved as-is
	// for managed services too: the stored definition is what the next
	// deploy applies, and the hash comparison flags it pending-redeploy
	// until then. A simultaneous host/config change re-renders from the
	// template and wins, so the editor text is not applied on top of it.
	if strings.TrimSpace(req.Compose) != "" && !hostChanged && !configChanged {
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
		// Public routing always follows the hostname immediately.
		warning := s.syncManagedRoutes(ctx, existing)
		if warning != "" {
			_ = s.store.Resources.PatchServiceOperation(ctx, existing.ID, warning)
			existing.LastOperationLog = warning
		}
		// Only restart the stack when its rendered definition changed (the
		// host is baked into some kinds' env, e.g. Directus/Supabase) or the
		// stack is not running. A running routing-only kind (PocketBase)
		// reconnects on the new hostname without any redeploy.
		routingOnly := existing.Status == db.StatusRunning || existing.Status == db.StatusDeploying
		if !routingOnly || composeChanged || configChanged {
			if err := s.enqueueServiceDeploy(ctx, existing); err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
		}
	} else if routingChanged {
		// Proxy-only options (gzip/indexing/www): re-push the route file,
		// no stack redeploy needed.
		if warning := s.syncManagedRoutes(ctx, existing); warning != "" {
			_ = s.store.Resources.PatchServiceOperation(ctx, existing.ID, warning)
			existing.LastOperationLog = warning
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
