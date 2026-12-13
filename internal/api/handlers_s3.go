package api

// S3 storage resources: one-click S3-compatible object storage treated
// like databases — created inside a project environment with a chosen
// engine (SeaweedFS or Garage), deployed as a managed container, and
// then managed from its own detail page (buckets, scoped access keys,
// logs, metrics, files, terminal, resource limits). Buckets belong to
// the project+environment; keys attach S3 env vars to applications.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/go-chi/chi/v5"
	"github.com/tamalmaity-dev/meghify/internal/db"
	"github.com/tamalmaity-dev/meghify/internal/deploy"
	"github.com/tamalmaity-dev/meghify/internal/docker"
)

// s3StoragePayload enriches a storage row with breadcrumb context and
// the computed names/endpoints the detail page displays.
type s3StoragePayload struct {
	*db.S3Storage
	ProjectID         string `json:"projectId,omitempty"`
	ProjectName       string `json:"projectName,omitempty"`
	EnvironmentName   string `json:"environmentName,omitempty"`
	ContainerName     string `json:"containerName,omitempty"`
	DataVolume        string `json:"dataVolume,omitempty"`
	ConfigVolume      string `json:"configVolume,omitempty"`
	InternalEndpoint  string `json:"internalEndpoint,omitempty"`
	PublicEndpoint    string `json:"publicEndpoint,omitempty"`
	EnginePort        int    `json:"enginePort,omitempty"`
	AdminVolume       string `json:"adminVolume,omitempty"`
	AdminEndpoint     string `json:"adminEndpoint,omitempty"`
	AdminLoopbackPort int    `json:"adminLoopbackPort,omitempty"`
	// Containers mirrors the Coolify "Compose resources" table: the
	// deployment's containers with their live engine state.
	Containers []s3ContainerRow `json:"containers,omitempty"`
}

type s3ContainerRow struct {
	Role  string `json:"role"`
	Name  string `json:"name"`
	Image string `json:"image"`
	State string `json:"state"`
}

func (s *Server) s3Payload(ctx context.Context, st *db.S3Storage) s3StoragePayload {
	payload := s3StoragePayload{
		S3Storage:        st,
		ContainerName:    docker.ManagedName(s3ContainerName(st)),
		DataVolume:       s3DataVolume(st),
		ConfigVolume:     s3ConfigVolume(st),
		InternalEndpoint: fmt.Sprintf("http://%s:%d", docker.ManagedName(s3ContainerName(st)), deploy.S3EnginePort(st.Engine)),
		EnginePort:       deploy.S3EnginePort(st.Engine),
	}
	if st.EndpointHost != "" {
		payload.PublicEndpoint = "https://" + st.EndpointHost
	}
	if st.Engine == db.S3EngineSeaweedFS {
		payload.AdminVolume = s3AdminVolume(st)
		payload.AdminLoopbackPort = s3AdminLoopbackPort(st)
		if st.EndpointHost != "" {
			payload.AdminEndpoint = "https://" + deploy.S3AdminHost(st.EndpointHost)
		}
	}
	// Live container states (best effort — the Compose resources table).
	if client, err := s.clientForNode(ctx, st.NodeID); err == nil && client != nil {
		row := func(role, logicalName string) s3ContainerRow {
			r := s3ContainerRow{Role: role, Name: docker.ManagedName(logicalName), Image: st.Image, State: "missing"}
			if info, err := client.ContainerByName(ctx, logicalName); err == nil && info != nil {
				r.State = info.State
				if info.Image != "" {
					r.Image = info.Image
				}
			}
			return r
		}
		payload.Containers = []s3ContainerRow{row("master", s3ContainerName(st))}
		if st.Engine == db.S3EngineSeaweedFS {
			payload.Containers = append(payload.Containers, row("admin", s3AdminContainerName(st)))
		}
	}
	if env, err := s.store.Projects.EnvironmentByID(ctx, st.EnvironmentID); err == nil && env != nil {
		payload.ProjectID = env.ProjectID
		payload.EnvironmentName = env.Name
		if project, err := s.store.Projects.ProjectByID(ctx, env.ProjectID); err == nil && project != nil {
			payload.ProjectName = project.Name
		}
	}
	return payload
}

// s3OpLog accumulates lifecycle lines for the Deployment logs section.
type s3OpLog struct {
	lines []string
}

func (l *s3OpLog) add(line string) { l.lines = append(l.lines, line) }

func (l *s3OpLog) save(ctx context.Context, store *db.Store, storageID string) {
	body := strings.Join(l.lines, "\n")
	_ = store.ObjectStorage.PatchS3StorageOperation(ctx, storageID, body)
}

func (s *Server) s3StorageFromParam(w http.ResponseWriter, r *http.Request) (*db.S3Storage, bool) {
	st, err := s.store.ObjectStorage.S3StorageByID(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		mapError(w, err)
		return nil, false
	}
	return st, true
}

// s3RunningContainer resolves the storage's container when it must be
// running (engine operations). kind selects the error wording.
func (s *Server) s3RunningContainer(ctx context.Context, st *db.S3Storage) (*docker.Client, *docker.ContainerInfo, error) {
	client, err := s.clientForNode(ctx, st.NodeID)
	if err != nil {
		return nil, nil, err
	}
	container, err := client.ContainerByName(ctx, s3ContainerName(st))
	if err != nil {
		return nil, nil, err
	}
	if container == nil || container.State != "running" {
		return nil, nil, errors.New("s3 storage is not running")
	}
	return client, container, nil
}

// s3DefaultEndpointHost derives s3-<slug>.<panel-host> when the panel's
// public URL is a real domain (subdomains can be routed); IP/localhost
// panel URLs yield no public endpoint until the operator sets one.
func (s *Server) s3DefaultEndpointHost(ctx context.Context, name string) string {
	raw := s.publicURL(ctx)
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	host := u.Hostname()
	if host == "" || host == "localhost" || net.ParseIP(host) != nil || !strings.Contains(host, ".") {
		return ""
	}
	slug := s3Slug(name)
	if slug == "" {
		slug = "storage"
	}
	return "s3-" + slug + "." + host
}

func (s *Server) s3SyncRoutes(ctx context.Context, st *db.S3Storage) {
	if s.pipeline == nil {
		return
	}
	_ = s.pipeline.S3StorageRoutes(ctx, st.NodeID, st.ID, st.EndpointHost, s3ContainerName(st), deploy.S3EnginePort(st.Engine))
	if st.Engine == db.S3EngineSeaweedFS {
		_ = s.pipeline.S3StorageRoutes(ctx, st.NodeID, st.ID+"-admin", deploy.S3AdminHost(st.EndpointHost), s3AdminContainerName(st), deploy.S3AdminPort)
	}
}

// createS3Container (re)creates and starts the engine container from
// the storage row: pull (optional), config file from current DB state,
// create, copy config in, start, verify it stays running.
func (s *Server) createS3Container(ctx context.Context, st *db.S3Storage, pull bool, logf func(string)) error {
	client, err := s.clientForNode(ctx, st.NodeID)
	if err != nil {
		return err
	}
	if pull {
		logf("Pulling " + st.Image + " image.")
		if err := client.PullImage(ctx, st.Image, io.Discard); err != nil {
			return fmt.Errorf("pull image: %w", err)
		}
		logf("  Image " + st.Image + " pulled")
	}
	if _, err := client.EnsureNetwork(ctx, deploy.ProxyNetwork, false); err != nil {
		return fmt.Errorf("ensure network: %w", err)
	}
	if err := client.EnsureVolume(ctx, s3DataVolume(st)); err != nil {
		return err
	}
	if err := client.EnsureVolume(ctx, s3ConfigVolume(st)); err != nil {
		return err
	}

	// Remove any previous container incarnations (restart path).
	for _, name := range []string{s3ContainerName(st), s3AdminContainerName(st)} {
		if existing, err := client.ContainerByName(ctx, name); err == nil && existing != nil {
			_ = client.StopContainer(ctx, existing.ID, 20*time.Second)
			_ = client.RemoveContainer(ctx, existing.ID)
		}
	}

	keys, err := s.s3ActiveKeys(ctx, st)
	if err != nil {
		return err
	}
	bucketNames, err := s.s3BucketNames(ctx, st)
	if err != nil {
		return err
	}
	spec, configName, configContent, err := s.s3EngineSpec(st, keys, bucketNames)
	if err != nil {
		return err
	}
	logf("Volume " + s3DataVolume(st) + " ready")
	logf("Container " + s3ContainerName(st) + " creating")
	containerID, err := client.CreateContainer(ctx, spec.toDocker())
	if err != nil {
		return err
	}
	if err := client.CopyFileToContainer(ctx, containerID, s3ConfigDir, configName, []byte(configContent), s3ConfigPerm); err != nil {
		return fmt.Errorf("write engine config: %w", err)
	}
	logf("Container " + s3ContainerName(st) + " starting")
	if err := client.StartContainer(ctx, containerID); err != nil {
		return err
	}
	if err := confirmDatabaseStartup(ctx, client, containerID); err != nil {
		if tail, terr := client.TailContainerLogs(ctx, containerID, "40", 8*1024); terr == nil && strings.TrimSpace(tail) != "" {
			logf("Recent container output:\n" + tail)
		}
		return fmt.Errorf("container failed to stay running: %w (see Runtime logs)", err)
	}
	logf("Storage started.")
	if err := s.ensureS3AdminRunning(ctx, st, client, logf); err != nil {
		return err
	}
	return nil
}

// createS3AdminContainer (re)creates the SeaweedFS admin UI container.
func (s *Server) createS3AdminContainer(ctx context.Context, st *db.S3Storage, client *docker.Client, logf func(string)) error {
	if err := client.EnsureVolume(ctx, s3AdminVolume(st)); err != nil {
		return err
	}
	if existing, err := client.ContainerByName(ctx, s3AdminContainerName(st)); err == nil && existing != nil {
		_ = client.StopContainer(ctx, existing.ID, 20*time.Second)
		_ = client.RemoveContainer(ctx, existing.ID)
	}
	spec, err := s.s3AdminSpec(st)
	if err != nil {
		return err
	}
	logf("Admin UI container " + s3AdminContainerName(st) + " creating")
	containerID, err := client.CreateContainer(ctx, spec.toDocker())
	if err != nil {
		return err
	}
	logf("Admin UI container " + s3AdminContainerName(st) + " starting")
	if err := client.StartContainer(ctx, containerID); err != nil {
		return err
	}
	if err := confirmDatabaseStartup(ctx, client, containerID); err != nil {
		if tail, terr := client.TailContainerLogs(ctx, containerID, "40", 8*1024); terr == nil && strings.TrimSpace(tail) != "" {
			logf("Recent admin container output:\n" + tail)
		}
		return fmt.Errorf("admin container failed to stay running: %w (see Runtime logs)", err)
	}
	logf("Admin UI started.")
	return nil
}

// ensureS3AdminRunning makes sure the SeaweedFS admin UI container is
// up (no-op for Garage). Existing stopped admins are started; missing
// ones are created; running ones are left alone.
func (s *Server) ensureS3AdminRunning(ctx context.Context, st *db.S3Storage, client *docker.Client, logf func(string)) error {
	if st.Engine != db.S3EngineSeaweedFS {
		return nil
	}
	existing, err := client.ContainerByName(ctx, s3AdminContainerName(st))
	if err != nil {
		return err
	}
	if existing != nil && existing.State == "running" {
		return nil
	}
	if existing != nil {
		logf("Admin UI container " + s3AdminContainerName(st) + " starting")
		if err := client.StartContainer(ctx, existing.ID); err != nil {
			return err
		}
		if err := confirmDatabaseStartup(ctx, client, existing.ID); err != nil {
			return fmt.Errorf("admin container failed to stay running: %w", err)
		}
		logf("Admin UI started.")
		return nil
	}
	return s.createS3AdminContainer(ctx, st, client, logf)
}

// s3ActiveKeys loads every non-revoked key of the storage's buckets.
func (s *Server) s3ActiveKeys(ctx context.Context, st *db.S3Storage) ([]db.S3AccessKey, error) {
	buckets, err := s.store.ObjectStorage.S3BucketsByStorage(ctx, st.ID)
	if err != nil {
		return nil, err
	}
	var out []db.S3AccessKey
	for _, bucket := range buckets {
		keys, err := s.store.ObjectStorage.S3AccessKeysByBucket(ctx, bucket.ID)
		if err != nil {
			return nil, err
		}
		for _, key := range keys {
			if key != nil && key.RevokedAt == nil {
				out = append(out, *key)
			}
		}
	}
	return out, nil
}

func (s *Server) s3BucketNames(ctx context.Context, st *db.S3Storage) (map[string]string, error) {
	buckets, err := s.store.ObjectStorage.S3BucketsByStorage(ctx, st.ID)
	if err != nil {
		return nil, err
	}
	names := make(map[string]string, len(buckets))
	for _, bucket := range buckets {
		names[bucket.ID] = bucket.Name
	}
	return names, nil
}

// applyEngineConfig rewrites the generated engine config from DB state
// and restarts the engine container so it picks the file up (SeaweedFS
// identities, Garage region/public endpoint). Called after SeaweedFS
// key/bucket changes and Garage configure changes. A stopped container
// just gets the new file copied for its next start.
func (s *Server) applyEngineConfig(ctx context.Context, st *db.S3Storage) error {
	client, container, err := s.s3RunningContainer(ctx, st)
	if err != nil {
		// Container exists but stopped: just rewrite its config file;
		// the next start applies it. Missing container: nothing to do.
		client2, cerr := s.clientForNode(ctx, st.NodeID)
		if cerr != nil {
			return err
		}
		existing, cerr := client2.ContainerByName(ctx, s3ContainerName(st))
		if cerr != nil {
			return cerr
		}
		if existing == nil {
			return nil
		}
		keys, kerr := s.s3ActiveKeys(ctx, st)
		if kerr != nil {
			return kerr
		}
		names, kerr := s.s3BucketNames(ctx, st)
		if kerr != nil {
			return kerr
		}
		_, configName, content, serr := s.s3EngineSpec(st, keys, names)
		if serr != nil {
			return serr
		}
		return client2.CopyFileToContainer(ctx, existing.ID, s3ConfigDir, configName, []byte(content), s3ConfigPerm)
	}
	_ = client.StopContainer(ctx, container.ID, 20*time.Second)
	keys, err := s.s3ActiveKeys(ctx, st)
	if err != nil {
		return err
	}
	names, err := s.s3BucketNames(ctx, st)
	if err != nil {
		return err
	}
	_, configName, content, err := s.s3EngineSpec(st, keys, names)
	if err != nil {
		return err
	}
	if err := client.CopyFileToContainer(ctx, container.ID, s3ConfigDir, configName, []byte(content), s3ConfigPerm); err != nil {
		return err
	}
	if err := client.StartContainer(ctx, container.ID); err != nil {
		return err
	}
	return confirmDatabaseStartup(ctx, client, container.ID)
}

// --- storage CRUD ---

func (s *Server) listS3Storages(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var storages []*db.S3Storage
	var err error
	if envID := r.URL.Query().Get("environmentId"); envID != "" {
		storages, err = s.store.ObjectStorage.S3StoragesByEnvironment(ctx, envID)
	} else {
		storages, err = s.store.ObjectStorage.ListS3Storages(ctx)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if storages == nil {
		storages = []*db.S3Storage{}
	}
	writeJSON(w, http.StatusOK, storages)
}

func (s *Server) getS3Storage(w http.ResponseWriter, r *http.Request) {
	st, ok := s.s3StorageFromParam(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.s3Payload(r.Context(), st))
}

type createS3StorageRequest struct {
	EnvironmentID string `json:"environmentId"`
	Name          string `json:"name"`
	Engine        string `json:"engine"`
	NodeID        string `json:"nodeId"`
	Description   string `json:"description"`
}

func (s *Server) createS3Storage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req createS3StorageRequest
	if err := decode(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	env, err := s.store.Projects.EnvironmentByID(ctx, req.EnvironmentID)
	if err != nil {
		mapError(w, err)
		return
	}
	_ = env
	switch req.Engine {
	case db.S3EngineSeaweedFS, db.S3EngineGarage:
	default:
		writeError(w, http.StatusBadRequest, "engine must be seaweedfs or garage")
		return
	}
	if _, err := s.nodeFor(ctx, req.NodeID); err != nil {
		mapError(w, err)
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = req.Engine + "-storage"
	}
	st := &db.S3Storage{
		ID:             db.NewID(),
		EnvironmentID:  req.EnvironmentID,
		NodeID:         req.NodeID,
		Name:           name,
		Engine:         req.Engine,
		Image:          s3EngineImage(req.Engine),
		Status:         db.StatusDeploying,
		Description:    strings.TrimSpace(req.Description),
		Region:         s3DefaultRegion(req.Engine),
		ForcePathStyle: true,
		Swappiness:     -1,
	}
	st.LoopbackPort = s3LoopbackPort(st.ID)
	st.EndpointHost = s.s3DefaultEndpointHost(ctx, name)
	// Engine admin credentials, generated once and sealed.
	if req.Engine == db.S3EngineGarage {
		// AdminAccessKey carries the Garage RPC secret (stable node
		// identity across recreates); the secret column seals the
		// Admin API token written into garage.toml.
		st.AdminAccessKey = s3RandomHex(32)
		token := s3RandomBase64(32)
		sealed, err := s.auth.Seal(token)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		st.AdminSecretEnc = sealed
	} else {
		st.AdminAccessKey = "meghify-admin-" + s3RandomString(8, s3RandomCharset)
		password, perr := generateStrongPassword()
		if perr != nil {
			writeError(w, http.StatusInternalServerError, perr.Error())
			return
		}
		sealed, err := s.auth.Seal(password)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		st.AdminSecretEnc = sealed
	}
	if err := s.store.ObjectStorage.CreateS3Storage(ctx, st); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	log := &s3OpLog{}
	log.add(fmt.Sprintf("Create %s storage %q.", st.Engine, st.Name))
	err = s.createS3Container(ctx, st, true, log.add)
	if err != nil {
		log.add("Failed: " + err.Error())
		log.save(ctx, s.store, st.ID)
		_ = s.store.ObjectStorage.PatchS3StorageStatus(ctx, st.ID, db.StatusError)
		st.Status = db.StatusError
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	_ = s.store.ObjectStorage.PatchS3StorageStatus(ctx, st.ID, db.StatusRunning)
	st.Status = db.StatusRunning
	log.save(ctx, s.store, st.ID)
	s.s3SyncRoutes(ctx, st)
	s.audit(ctx, r, "s3.storage_create", "s3_storage", st.ID, map[string]any{"engine": st.Engine, "name": st.Name})
	writeJSON(w, http.StatusCreated, s.s3Payload(ctx, st))
}

var s3RegionPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

var s3EnvKeyPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// cleanS3ExtraEnv validates operator env vars for the engine container:
// shell-style keys, no duplicates, never the reserved Garage config key.
func cleanS3ExtraEnv(vars []db.S3EnvVar) ([]db.S3EnvVar, error) {
	out := []db.S3EnvVar{}
	seen := map[string]bool{}
	for _, v := range vars {
		key := strings.TrimSpace(v.Key)
		if key == "" && v.Value == "" {
			continue
		}
		if !s3EnvKeyPattern.MatchString(key) {
			return nil, fmt.Errorf("invalid env var name %q", v.Key)
		}
		if key == "GARAGE_CONFIG_FILE" {
			return nil, fmt.Errorf("GARAGE_CONFIG_FILE is managed by Meghify and cannot be overridden")
		}
		if seen[key] {
			return nil, fmt.Errorf("duplicate env var %q", key)
		}
		seen[key] = true
		out = append(out, db.S3EnvVar{Key: key, Value: v.Value})
	}
	return out, nil
}

func s3EnvEqual(a, b []db.S3EnvVar) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

type updateS3StorageRequest struct {
	Name              *string        `json:"name"`
	Description       *string        `json:"description"`
	EndpointHost      *string        `json:"endpointHost"`
	Region            *string        `json:"region"`
	LoopbackPort      *int           `json:"loopbackPort"`
	ForcePathStyle    *bool          `json:"forcePathStyle"`
	ExtraEnv          *[]db.S3EnvVar `json:"extraEnv"`
	CPULimit          *float64       `json:"cpuLimit"`
	MemoryLimitBytes  *int64         `json:"memoryLimitBytes"`
	CPUShares         *int64         `json:"cpuShares"`
	CpusetCpus        *string        `json:"cpusetCpus"`
	MemoryReservation *int64         `json:"memoryReservationBytes"`
	MemorySwap        *int64         `json:"memorySwapBytes"`
	Swappiness        *int64         `json:"swappiness"`
}

func (s *Server) updateS3Storage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	st, ok := s.s3StorageFromParam(w, r)
	if !ok {
		return
	}
	var req updateS3StorageRequest
	if err := decode(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	endpointChanged := false
	limitsChanged := false
	regionChanged := false
	portChanged := false
	envChanged := false
	if req.Region != nil {
		region := strings.ToLower(strings.TrimSpace(*req.Region))
		if region != "" && !s3RegionPattern.MatchString(region) {
			writeError(w, http.StatusBadRequest, "region may contain lowercase letters, digits and hyphens only")
			return
		}
		if region != "" && region != st.Region {
			st.Region = region
			regionChanged = true
		}
	}
	if req.LoopbackPort != nil {
		port := *req.LoopbackPort
		if port == 0 {
			port = s3LoopbackPort(st.ID)
		}
		if port < 1024 || port > 65535 {
			writeError(w, http.StatusBadRequest, "loopback port must be between 1024 and 65535")
			return
		}
		if port != st.LoopbackPort {
			st.LoopbackPort = port
			portChanged = true
		}
	}
	if req.ForcePathStyle != nil {
		st.ForcePathStyle = *req.ForcePathStyle
	}
	if req.ExtraEnv != nil {
		cleaned, err := cleanS3ExtraEnv(*req.ExtraEnv)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if !s3EnvEqual(cleaned, st.ExtraEnv) {
			st.ExtraEnv = cleaned
			envChanged = true
		}
	}
	if req.Name != nil && strings.TrimSpace(*req.Name) != "" {
		st.Name = strings.TrimSpace(*req.Name)
	}
	if req.Description != nil {
		st.Description = *req.Description
	}
	if req.EndpointHost != nil {
		host := strings.TrimSpace(*req.EndpointHost)
		if host != st.EndpointHost {
			st.EndpointHost = host
			endpointChanged = true
		}
	}
	if req.CPULimit != nil && *req.CPULimit != st.CPULimit {
		st.CPULimit = *req.CPULimit
		limitsChanged = true
	}
	if req.MemoryLimitBytes != nil && *req.MemoryLimitBytes != st.MemoryLimitBytes {
		st.MemoryLimitBytes = *req.MemoryLimitBytes
		limitsChanged = true
	}
	if req.CPUShares != nil && *req.CPUShares != st.CPUShares {
		st.CPUShares = *req.CPUShares
		limitsChanged = true
	}
	if req.CpusetCpus != nil && *req.CpusetCpus != st.CpusetCpus {
		st.CpusetCpus = *req.CpusetCpus
		limitsChanged = true
	}
	if req.MemoryReservation != nil && *req.MemoryReservation != st.MemoryReservationBytes {
		st.MemoryReservationBytes = *req.MemoryReservation
		limitsChanged = true
	}
	if req.MemorySwap != nil && *req.MemorySwap != st.MemorySwapBytes {
		st.MemorySwapBytes = *req.MemorySwap
		limitsChanged = true
	}
	if req.Swappiness != nil && *req.Swappiness != st.Swappiness {
		st.Swappiness = *req.Swappiness
		limitsChanged = true
	}
	if err := s.store.ObjectStorage.UpdateS3Storage(ctx, st); err != nil {
		mapError(w, err)
		return
	}
	// Configuration application: port mappings and container env are
	// create-time facts (recreate), Garage's region/public endpoint live
	// in garage.toml (config restart). A stopped storage just records
	// the values and applies them at its next start/recreate.
	if portChanged || envChanged || ((regionChanged || endpointChanged) && st.Engine == db.S3EngineGarage) {
		if client, cerr := s.clientForNode(ctx, st.NodeID); cerr == nil && client != nil {
			if existing, cerr := client.ContainerByName(ctx, s3ContainerName(st)); cerr == nil && existing != nil {
				log := &s3OpLog{}
				log.add("Applying configuration changes.")
				var applyErr error
				switch {
				case (portChanged || envChanged) && existing.State == "running":
					applyErr = s.createS3Container(ctx, st, false, log.add)
				case existing.State == "running":
					applyErr = s.applyEngineConfig(ctx, st)
					if applyErr == nil {
						log.add("Configuration applied (engine restarted).")
					}
				default:
					// Stopped: copy the fresh config in for the next start.
					applyErr = s.applyEngineConfig(ctx, st)
					if applyErr == nil {
						log.add("Configuration saved; it applies on the next start.")
					}
				}
				if applyErr != nil {
					log.add("Failed: " + applyErr.Error())
					log.save(ctx, s.store, st.ID)
					_ = s.store.ObjectStorage.PatchS3StorageStatus(ctx, st.ID, db.StatusError)
					writeError(w, http.StatusInternalServerError, "configuration saved but applying it failed: "+applyErr.Error())
					return
				}
				if existing.State == "running" {
					_ = s.store.ObjectStorage.PatchS3StorageStatus(ctx, st.ID, db.StatusRunning)
					st.Status = db.StatusRunning
				}
				log.save(ctx, s.store, st.ID)
			}
		}
	}
	if endpointChanged {
		s.s3SyncRoutes(ctx, st)
	}
	if limitsChanged {
		if client, container, err := s.s3RunningContainer(ctx, st); err == nil && container != nil {
			_ = client.UpdateContainerResourcesFull(ctx, container.ID, docker.ResourceLimits{
				CPULimit:          st.CPULimit,
				MemoryLimit:       st.MemoryLimitBytes,
				CPUShares:         specCPUSharesFor(st.CPUShares),
				CpusetCpus:        st.CpusetCpus,
				MemoryReservation: st.MemoryReservationBytes,
				MemorySwap:        st.MemorySwapBytes,
				Swappiness:        specSwappinessFor(st.Swappiness),
			})
		}
	}
	s.audit(ctx, r, "s3_storage.update", "s3_storage", st.ID, map[string]any{"endpointChanged": endpointChanged, "limitsChanged": limitsChanged})
	writeJSON(w, http.StatusOK, s.s3Payload(ctx, st))
}

func (s *Server) deleteS3Storage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	st, ok := s.s3StorageFromParam(w, r)
	if !ok {
		return
	}
	// Clear public routes first, while the row still describes them.
	if s.pipeline != nil {
		_ = s.pipeline.S3StorageRoutes(ctx, st.NodeID, st.ID, "", s3ContainerName(st), deploy.S3EnginePort(st.Engine))
		if st.Engine == db.S3EngineSeaweedFS {
			_ = s.pipeline.S3StorageRoutes(ctx, st.NodeID, st.ID+"-admin", "", s3AdminContainerName(st), deploy.S3AdminPort)
		}
	}
	if client, err := s.clientForNode(ctx, st.NodeID); err == nil && client != nil {
		for _, name := range []string{s3ContainerName(st), s3AdminContainerName(st)} {
			if container, err := client.ContainerByName(ctx, name); err == nil && container != nil {
				_ = client.StopContainer(ctx, container.ID, 20*time.Second)
				_ = client.RemoveContainer(ctx, container.ID)
			}
		}
		_ = client.RemoveVolume(ctx, s3DataVolume(st))
		_ = client.RemoveVolume(ctx, s3ConfigVolume(st))
		_ = client.RemoveVolume(ctx, s3AdminVolume(st))
	}
	if err := s.store.ObjectStorage.DeleteS3Storage(ctx, st.ID); err != nil {
		mapError(w, err)
		return
	}
	s.audit(ctx, r, "s3.storage_delete", "s3_storage", st.ID, map[string]any{"engine": st.Engine, "name": st.Name})
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) s3StorageAction(w http.ResponseWriter, r *http.Request, action string) {
	ctx := r.Context()
	st, ok := s.s3StorageFromParam(w, r)
	if !ok {
		return
	}
	log := &s3OpLog{}
	log.add(fmt.Sprintf("%s storage %q.", titleFirst(action), st.Name))
	fail := func(err error) {
		log.add("Failed: " + err.Error())
		log.save(ctx, s.store, st.ID)
		_ = s.store.ObjectStorage.PatchS3StorageStatus(ctx, st.ID, db.StatusError)
		writeError(w, http.StatusInternalServerError, err.Error())
	}

	client, err := s.clientForNode(ctx, st.NodeID)
	if err != nil {
		fail(err)
		return
	}
	container, err := client.ContainerByName(ctx, s3ContainerName(st))
	if err != nil {
		fail(err)
		return
	}

	switch action {
	case "stop":
		if admin, err := client.ContainerByName(ctx, s3AdminContainerName(st)); err == nil && admin != nil && admin.State == "running" {
			_ = client.StopContainer(ctx, admin.ID, 20*time.Second)
		}
		if container != nil {
			log.add("Container " + s3ContainerName(st) + " stopping")
			if err := client.StopContainer(ctx, container.ID, 20*time.Second); err != nil {
				fail(err)
				return
			}
		}
		_ = s.store.ObjectStorage.PatchS3StorageStatus(ctx, st.ID, db.StatusStopped)
		st.Status = db.StatusStopped
		log.add("Storage stopped.")
		log.save(ctx, s.store, st.ID)
		writeJSON(w, http.StatusOK, s.s3Payload(ctx, st))
		return
	case "start":
		if container != nil && container.State == "running" {
			if err := s.ensureS3AdminRunning(ctx, st, client, log.add); err != nil {
				fail(err)
				return
			}
			_ = s.store.ObjectStorage.PatchS3StorageStatus(ctx, st.ID, db.StatusRunning)
			st.Status = db.StatusRunning
			log.add("Storage already running.")
			log.save(ctx, s.store, st.ID)
			writeJSON(w, http.StatusOK, s.s3Payload(ctx, st))
			return
		}
		if container != nil {
			// Refresh the generated config from DB state (revoked keys
			// must not survive a restart) before starting.
			if st.Engine == db.S3EngineSeaweedFS {
				if err := s.applyEngineConfig(ctx, st); err != nil {
					fail(err)
					return
				}
				// applyEngineConfig may have started it already.
				if fresh, err := client.ContainerByName(ctx, s3ContainerName(st)); err == nil && fresh != nil && fresh.State == "running" {
					if err := s.ensureS3AdminRunning(ctx, st, client, log.add); err != nil {
						fail(err)
						return
					}
					_ = s.store.ObjectStorage.PatchS3StorageStatus(ctx, st.ID, db.StatusRunning)
					st.Status = db.StatusRunning
					log.add("Storage started.")
					log.save(ctx, s.store, st.ID)
					s.s3SyncRoutes(ctx, st)
					writeJSON(w, http.StatusOK, s.s3Payload(ctx, st))
					return
				}
			}
			log.add("Container " + s3ContainerName(st) + " starting")
			if err := client.StartContainer(ctx, container.ID); err != nil {
				fail(err)
				return
			}
			if err := confirmDatabaseStartup(ctx, client, container.ID); err != nil {
				fail(err)
				return
			}
		} else {
			if err := s.createS3Container(ctx, st, true, log.add); err != nil {
				fail(err)
				return
			}
		}
	case "restart":
		if err := s.createS3Container(ctx, st, false, log.add); err != nil {
			fail(err)
			return
		}
	}
	if err := s.ensureS3AdminRunning(ctx, st, client, log.add); err != nil {
		fail(err)
		return
	}
	_ = s.store.ObjectStorage.PatchS3StorageStatus(ctx, st.ID, db.StatusRunning)
	st.Status = db.StatusRunning
	log.add("Storage running.")
	log.save(ctx, s.store, st.ID)
	s.s3SyncRoutes(ctx, st)
	s.audit(ctx, r, "s3.storage_"+action, "s3_storage", st.ID, nil)
	writeJSON(w, http.StatusOK, s.s3Payload(ctx, st))
}

func (s *Server) startS3Storage(w http.ResponseWriter, r *http.Request) {
	s.s3StorageAction(w, r, "start")
}

func (s *Server) stopS3Storage(w http.ResponseWriter, r *http.Request) {
	s.s3StorageAction(w, r, "stop")
}

func (s *Server) restartS3Storage(w http.ResponseWriter, r *http.Request) {
	s.s3StorageAction(w, r, "restart")
}

// --- logs, metrics, terminal ---

func (s *Server) s3StorageLogs(w http.ResponseWriter, r *http.Request) {
	st, ok := s.s3StorageFromParam(w, r)
	if !ok {
		return
	}
	client, err := s.clientForNode(r.Context(), st.NodeID)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	container, err := client.ContainerByName(r.Context(), s3ContainerName(st))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if container == nil {
		writeError(w, http.StatusNotFound, "container not found (start the storage to create it)")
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

func (s *Server) s3StorageMetrics(w http.ResponseWriter, r *http.Request) {
	st, ok := s.s3StorageFromParam(w, r)
	if !ok {
		return
	}
	s.workloadMetrics(w, r, db.GuardWorkloadS3Storage, st.ID, st.CPULimit, st.MemoryLimitBytes)
}

func (s *Server) s3StorageTerminal(w http.ResponseWriter, r *http.Request) {
	st, ok := s.s3StorageFromParam(w, r)
	if !ok {
		return
	}
	client, err := s.clientForNode(r.Context(), st.NodeID)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	container, err := client.ContainerByName(r.Context(), s3ContainerName(st))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if container == nil {
		writeError(w, http.StatusNotFound, "container is not running")
		return
	}
	if container.State != "running" {
		writeError(w, http.StatusConflict, "container is not running (state: "+container.State+") — check Runtime logs")
		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	ctx := r.Context()
	session, err := client.ExecInteractive(ctx, docker.ExecOptions{ContainerID: container.ID})
	if err != nil {
		conn.Close(websocket.StatusInternalError, err.Error())
		return
	}
	defer session.Conn.Close()
	pumpTerminal(ctx, conn, session.Conn, func(rows, cols uint) {
		_ = client.ResizeExec(ctx, session.ID, rows, cols)
	})
}

// s3StorageCompose renders the effective deployment as Docker Compose
// (the Coolify "Edit Compose File" view). Read-only and secret-redacted:
// edits happen on the Configure page.
func (s *Server) s3StorageCompose(w http.ResponseWriter, r *http.Request) {
	st, ok := s.s3StorageFromParam(w, r)
	if !ok {
		return
	}
	compose, err := s.s3ComposeYAML(r.Context(), st)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"compose": compose})
}

// s3AdminSecret reveals the SeaweedFS panel admin credential pair
// (admin-only, audited) for the Configure page's SERVICE_* rows.
// Garage has no equivalent S3 credential pair to show.
func (s *Server) s3StorageAdminSecret(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	st, ok := s.s3StorageFromParam(w, r)
	if !ok {
		return
	}
	if st.Engine != db.S3EngineSeaweedFS {
		writeError(w, http.StatusBadRequest, "garage storages have no S3 admin credential pair")
		return
	}
	secret, err := s.auth.Open(st.AdminSecretEnc)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(ctx, r, "s3.admin_reveal", "s3_storage", st.ID, nil)
	writeJSON(w, http.StatusOK, map[string]string{"accessKey": st.AdminAccessKey, "secret": secret})
}

// --- buckets ---

type s3BucketPayload struct {
	*db.S3Bucket
	Bytes    *int64 `json:"bytes,omitempty"`
	Objects  *int64 `json:"objects,omitempty"`
	KeyCount int    `json:"keyCount"`
}

func (s *Server) s3BucketPayload(ctx context.Context, st *db.S3Storage, bucket *db.S3Bucket) s3BucketPayload {
	payload := s3BucketPayload{S3Bucket: bucket}
	if keys, err := s.store.ObjectStorage.S3AccessKeysByBucket(ctx, bucket.ID); err == nil {
		for _, key := range keys {
			if key != nil && key.RevokedAt == nil {
				payload.KeyCount++
			}
		}
	}
	if client, container, err := s.s3RunningContainer(ctx, st); err == nil && container != nil {
		if bytesUsed, objects, known := s.s3BucketInfo(ctx, st, client, container.ID, bucket); known {
			payload.Bytes = &bytesUsed
			payload.Objects = &objects
		}
	}
	return payload
}

func (s *Server) listS3Buckets(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	st, ok := s.s3StorageFromParam(w, r)
	if !ok {
		return
	}
	buckets, err := s.store.ObjectStorage.S3BucketsByStorage(ctx, st.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]s3BucketPayload, 0, len(buckets))
	for _, bucket := range buckets {
		out = append(out, s.s3BucketPayload(ctx, st, bucket))
	}
	writeJSON(w, http.StatusOK, out)
}

type createS3BucketRequest struct {
	Suffix string `json:"suffix"`
}

func (s *Server) createS3Bucket(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	st, ok := s.s3StorageFromParam(w, r)
	if !ok {
		return
	}
	var req createS3BucketRequest
	if err := decode(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	client, container, err := s.s3RunningContainer(ctx, st)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	env, err := s.store.Projects.EnvironmentByID(ctx, st.EnvironmentID)
	if err != nil {
		mapError(w, err)
		return
	}
	project, err := s.store.Projects.ProjectByID(ctx, env.ProjectID)
	if err != nil {
		mapError(w, err)
		return
	}
	name := s3BucketName(project.Name, env.Name, req.Suffix)
	if _, err := s.store.ObjectStorage.S3BucketByName(ctx, name); err == nil {
		writeError(w, http.StatusConflict, "bucket already exists: "+name)
		return
	}
	engineID, err := s.s3CreateBucket(ctx, st, client, container.ID, name)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	bucket := &db.S3Bucket{
		ID:             db.NewID(),
		StorageID:      st.ID,
		ProjectID:      env.ProjectID,
		EnvironmentID:  st.EnvironmentID,
		Name:           name,
		EngineBucketID: engineID,
	}
	if err := s.store.ObjectStorage.CreateS3Bucket(ctx, bucket); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(ctx, r, "s3.bucket_create", "s3_bucket", bucket.ID, map[string]any{"bucket": name, "storage": st.ID})
	writeJSON(w, http.StatusCreated, s.s3BucketPayload(ctx, st, bucket))
}

func (s *Server) deleteS3Bucket(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	st, ok := s.s3StorageFromParam(w, r)
	if !ok {
		return
	}
	bucket, err := s.store.ObjectStorage.S3BucketByID(ctx, chi.URLParam(r, "bucketId"))
	if err != nil || bucket.StorageID != st.ID {
		writeError(w, http.StatusNotFound, "bucket not found")
		return
	}
	force := r.URL.Query().Get("force") == "1"
	client, container, rerr := s.s3RunningContainer(ctx, st)
	running := rerr == nil && container != nil
	if running {
		empty, err := s.s3BucketIsEmpty(ctx, st, client, container.ID, bucket)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if !empty && !force {
			writeError(w, http.StatusConflict, "bucket is not empty — delete its objects first, or confirm the forced delete")
			return
		}
		if err := s.s3DeleteBucket(ctx, st, client, container.ID, bucket, force); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	if err := s.store.ObjectStorage.DeleteS3Bucket(ctx, bucket.ID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if running && st.Engine == db.S3EngineSeaweedFS {
		// Drop the bucket's identities from the generated config.
		_ = s.applyEngineConfig(ctx, st)
	}
	s.audit(ctx, r, "s3.bucket_delete", "s3_bucket", bucket.ID, map[string]any{"bucket": bucket.Name, "force": force})
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// --- access keys ---

type createS3KeyRequest struct {
	Name          string `json:"name"`
	ApplicationID string `json:"applicationId"`
	CanRead       bool   `json:"canRead"`
	CanWrite      bool   `json:"canWrite"`
}

func (s *Server) listS3Keys(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	bucket, err := s.store.ObjectStorage.S3BucketByID(ctx, chi.URLParam(r, "bucketId"))
	if err != nil {
		mapError(w, err)
		return
	}
	keys, err := s.store.ObjectStorage.S3AccessKeysByBucket(ctx, bucket.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if keys == nil {
		keys = []*db.S3AccessKey{}
	}
	writeJSON(w, http.StatusOK, keys)
}

type createdS3Key struct {
	*db.S3AccessKey
	Secret string `json:"secret"`
}

func (s *Server) createS3Key(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	st, ok := s.s3StorageFromParam(w, r)
	if !ok {
		return
	}
	bucket, err := s.store.ObjectStorage.S3BucketByID(ctx, chi.URLParam(r, "bucketId"))
	if err != nil || bucket.StorageID != st.ID {
		writeError(w, http.StatusNotFound, "bucket not found")
		return
	}
	var req createS3KeyRequest
	if err := decode(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if !req.CanRead && !req.CanWrite {
		writeError(w, http.StatusBadRequest, "grant at least read or write permission")
		return
	}
	if req.ApplicationID != "" {
		if _, err := s.store.Applications.ApplicationByID(ctx, req.ApplicationID); err != nil {
			mapError(w, err)
			return
		}
	}
	client, container, err := s.s3RunningContainer(ctx, st)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	keyName := strings.TrimSpace(req.Name)
	if keyName == "" {
		keyName = "key-" + strings.ToLower(s3RandomString(4, "abcdefghijklmnopqrstuvwxyz0123456789"))
	}

	var accessKeyID, secret string
	if st.Engine == db.S3EngineGarage {
		accessKeyID, secret, err = s.s3CreateKey(ctx, st, client, container.ID, keyName, bucket, req.CanRead, req.CanWrite, "", "")
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	} else {
		accessKeyID = s3RandomString(20, s3RandomCharset)
		pw, perr := generateStrongPassword()
		if perr != nil {
			writeError(w, http.StatusInternalServerError, perr.Error())
			return
		}
		secret = pw
	}
	sealed, err := s.auth.Seal(secret)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	key := &db.S3AccessKey{
		ID:            db.NewID(),
		BucketID:      bucket.ID,
		ApplicationID: req.ApplicationID,
		Name:          keyName,
		AccessKeyID:   accessKeyID,
		SecretEnc:     sealed,
		CanRead:       req.CanRead,
		CanWrite:      req.CanWrite,
	}
	if err := s.store.ObjectStorage.CreateS3AccessKey(ctx, key); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if st.Engine == db.S3EngineSeaweedFS {
		if err := s.applyEngineConfig(ctx, st); err != nil {
			_ = s.store.ObjectStorage.RevokeS3AccessKey(ctx, key.ID)
			writeError(w, http.StatusInternalServerError, "key created in the panel but the engine failed to apply it: "+err.Error())
			return
		}
	}
	s.audit(ctx, r, "s3.key_create", "s3_access_key", key.ID, map[string]any{
		"bucket": bucket.Name, "canRead": req.CanRead, "canWrite": req.CanWrite, "applicationId": req.ApplicationID,
	})
	writeJSON(w, http.StatusCreated, createdS3Key{S3AccessKey: key, Secret: secret})
}

func (s *Server) s3KeyFromParam(w http.ResponseWriter, r *http.Request) (*db.S3AccessKey, bool) {
	key, err := s.store.ObjectStorage.S3AccessKeyByID(r.Context(), chi.URLParam(r, "keyId"))
	if err != nil {
		mapError(w, err)
		return nil, false
	}
	return key, true
}

func (s *Server) revokeS3Key(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	key, ok := s.s3KeyFromParam(w, r)
	if !ok {
		return
	}
	if key.RevokedAt != nil {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
		return
	}
	bucket, err := s.store.ObjectStorage.S3BucketByID(ctx, key.BucketID)
	if err != nil {
		mapError(w, err)
		return
	}
	st, err := s.store.ObjectStorage.S3StorageByID(ctx, bucket.StorageID)
	if err != nil {
		mapError(w, err)
		return
	}
	if st.Engine == db.S3EngineGarage {
		if client, container, err := s.s3RunningContainer(ctx, st); err == nil && container != nil {
			if err := s.s3RevokeKey(ctx, st, client, container.ID, bucket, key); err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
		}
		if err := s.store.ObjectStorage.RevokeS3AccessKey(ctx, key.ID); err != nil {
			mapError(w, err)
			return
		}
	} else {
		if err := s.store.ObjectStorage.RevokeS3AccessKey(ctx, key.ID); err != nil {
			mapError(w, err)
			return
		}
		_ = s.applyEngineConfig(ctx, st)
	}
	s.audit(ctx, r, "s3.key_revoke", "s3_access_key", key.ID, map[string]any{"bucket": bucket.Name})
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) revealS3Key(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	key, ok := s.s3KeyFromParam(w, r)
	if !ok {
		return
	}
	if key.RevokedAt != nil {
		writeError(w, http.StatusConflict, "this key has been revoked")
		return
	}
	secret, err := s.auth.Open(key.SecretEnc)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(ctx, r, "s3.key_reveal", "s3_access_key", key.ID, nil)
	writeJSON(w, http.StatusOK, map[string]string{"accessKeyId": key.AccessKeyID, "secret": secret})
}

type attachS3KeyRequest struct {
	ApplicationID string `json:"applicationId"`
}

func sameNodeID(a, b string) bool {
	norm := func(s string) string {
		if s == "" {
			return "local"
		}
		return s
	}
	return norm(a) == norm(b)
}

func (s *Server) attachS3Key(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	key, ok := s.s3KeyFromParam(w, r)
	if !ok {
		return
	}
	if key.RevokedAt != nil {
		writeError(w, http.StatusConflict, "this key has been revoked")
		return
	}
	var req attachS3KeyRequest
	if err := decode(r, &req); err != nil || req.ApplicationID == "" {
		writeError(w, http.StatusBadRequest, "applicationId is required")
		return
	}
	app, err := s.store.Applications.ApplicationByID(ctx, req.ApplicationID)
	if err != nil {
		mapError(w, err)
		return
	}
	bucket, err := s.store.ObjectStorage.S3BucketByID(ctx, key.BucketID)
	if err != nil {
		mapError(w, err)
		return
	}
	st, err := s.store.ObjectStorage.S3StorageByID(ctx, bucket.StorageID)
	if err != nil {
		mapError(w, err)
		return
	}
	secret, err := s.auth.Open(key.SecretEnc)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	internal := fmt.Sprintf("http://%s:%d", docker.ManagedName(s3ContainerName(st)), deploy.S3EnginePort(st.Engine))
	public := internal
	if st.EndpointHost != "" {
		public = "https://" + st.EndpointHost
	}
	endpoint := public
	if sameNodeID(app.NodeID, st.NodeID) {
		endpoint = internal
	} else if st.EndpointHost == "" {
		writeError(w, http.StatusBadRequest, "this application runs on another server and the storage has no public endpoint host set")
		return
	}
	vars := []struct {
		key    string
		value  string
		secret bool
	}{
		{"S3_ENDPOINT_URL", endpoint, false},
		{"S3_PUBLIC_ENDPOINT_URL", public, false},
		{"S3_BUCKET", bucket.Name, false},
		{"S3_REGION", st.Region, false},
		{"AWS_ACCESS_KEY_ID", key.AccessKeyID, false},
		{"AWS_SECRET_ACCESS_KEY", secret, true},
		{"S3_FORCE_PATH_STYLE", strconv.FormatBool(st.ForcePathStyle), false},
	}
	names := make([]string, 0, len(vars))
	for _, v := range vars {
		sealed, err := s.auth.Seal(v.value)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if err := s.store.Applications.UpsertEnvVar(ctx, &db.EnvVar{
			ID:       db.NewID(),
			Target:   db.TargetApplication,
			TargetID: app.ID,
			Key:      v.key,
			ValueEnc: sealed,
			IsSecret: v.secret,
		}); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		names = append(names, v.key)
	}
	s.audit(ctx, r, "s3.key_attach", "s3_access_key", key.ID, map[string]any{"applicationId": app.ID, "bucket": bucket.Name})
	writeJSON(w, http.StatusOK, map[string]any{
		"applicationId": app.ID,
		"vars":          names,
		"endpoint":      endpoint,
	})
}

// --- files (container filesystem, like databases/apps) ---

func (s *Server) s3StorageFilesList(w http.ResponseWriter, r *http.Request) {
	s.listContainerFiles(w, r, "s3storage")
}

func (s *Server) s3StorageFileRead(w http.ResponseWriter, r *http.Request) {
	s.readContainerFileHandler(w, r, "s3storage")
}

func (s *Server) s3StorageFileWrite(w http.ResponseWriter, r *http.Request) {
	s.writeContainerFileHandler(w, r, "s3storage")
}

func (s *Server) s3StorageFileDownload(w http.ResponseWriter, r *http.Request) {
	s.downloadContainerFile(w, r, "s3storage")
}

func (s *Server) s3StorageFileMkdir(w http.ResponseWriter, r *http.Request) {
	s.mkdirContainerFile(w, r, "s3storage")
}

func (s *Server) s3StorageFileUpload(w http.ResponseWriter, r *http.Request) {
	s.uploadContainerFile(w, r, "s3storage")
}

func (s *Server) s3StorageFileDelete(w http.ResponseWriter, r *http.Request) {
	s.deleteContainerFile(w, r, "s3storage")
}

func titleFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
