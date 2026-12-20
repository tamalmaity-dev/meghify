package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/tamalmaity-dev/meghify/internal/db"
	"github.com/tamalmaity-dev/meghify/internal/deploy"
	"github.com/tamalmaity-dev/meghify/internal/docker"
	"github.com/tamalmaity-dev/meghify/internal/services"
)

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
