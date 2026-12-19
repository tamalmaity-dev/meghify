package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/tamalmaity-dev/meghify/internal/auth"
	"github.com/tamalmaity-dev/meghify/internal/config"
	"github.com/tamalmaity-dev/meghify/internal/db"
	"github.com/tamalmaity-dev/meghify/internal/docker"
)

const (
	// localPostgresName is the logical managed name; docker.CreateContainer
	// prefixes it to "meghify-panel-postgres".
	localPostgresName    = "panel-postgres"
	localPostgresImage   = "postgres:17-alpine"
	localPostgresVolume  = config.PanelPostgresVolume
	localPostgresUser    = "meghify"
	localPostgresDB      = "meghify"
	localPostgresNetwork = "meghify"
	localPostgresPending = "setup-postgres.json"
)

type localPostgresState struct {
	Password string `json:"password"`
	Port     int    `json:"port"`
}

// localPostgresCommand builds the postgres server command with settings sized
// for the machine. The panel's store is small, so the goal is a sane buffer
// pool and planner estimate (not a huge allocation), durable WAL settings and
// fast SSD assumptions. memTotal is the Docker host's memory in bytes; zero
// falls back to a conservative 2 GiB.
func localPostgresCommand(memTotal int64) []string {
	mib := memTotal / (1 << 20)
	if mib <= 0 {
		mib = 2048
	}
	clamp := func(value, low, high int64) int64 {
		if value < low {
			return low
		}
		if value > high {
			return high
		}
		return value
	}
	sharedBuffers := clamp(mib/4, 128, 1024)
	effectiveCache := clamp(mib/2, 256, 4096)
	maintenanceWork := clamp(mib/16, 64, 512)
	workMem := int64(8)
	if mib < 2048 {
		workMem = 4
	}
	return []string{
		"postgres",
		"-c", fmt.Sprintf("shared_buffers=%dMB", sharedBuffers),
		"-c", fmt.Sprintf("effective_cache_size=%dMB", effectiveCache),
		"-c", fmt.Sprintf("work_mem=%dMB", workMem),
		"-c", fmt.Sprintf("maintenance_work_mem=%dMB", maintenanceWork),
		"-c", "max_wal_size=2GB",
		"-c", "min_wal_size=256MB",
		"-c", "wal_compression=on",
		"-c", "checkpoint_timeout=15min",
		"-c", "checkpoint_completion_target=0.9",
		"-c", "random_page_cost=1.1",
		"-c", "effective_io_concurrency=200",
		"-c", "timezone=UTC",
		"-c", "log_min_duration_statement=1000",
	}
}

func localPostgresPendingPath(dataDir string) string {
	if strings.TrimSpace(dataDir) == "" {
		dataDir = "/data"
	}
	return filepath.Join(dataDir, localPostgresPending)
}

func loadLocalPostgresPending(dataDir string) (localPostgresState, bool, error) {
	raw, err := os.ReadFile(localPostgresPendingPath(dataDir))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return localPostgresState{}, false, nil
		}
		return localPostgresState{}, false, err
	}
	var state localPostgresState
	if err := json.Unmarshal(raw, &state); err != nil {
		return localPostgresState{}, false, fmt.Errorf("parse pending local PostgreSQL state: %w", err)
	}
	if strings.TrimSpace(state.Password) == "" || state.Port <= 0 || state.Port > 65535 {
		return localPostgresState{}, false, errors.New("pending local PostgreSQL state is incomplete")
	}
	return state, true, nil
}

func saveLocalPostgresPending(dataDir string, state localPostgresState) error {
	if strings.TrimSpace(dataDir) == "" {
		dataDir = "/data"
	}
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return fmt.Errorf("create data dir: %w", err)
	}
	body, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	body = append(body, '\n')
	tmp, err := os.CreateTemp(dataDir, ".setup-postgres-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	if err := tmp.Chmod(0o600); err != nil {
		cleanup()
		return err
	}
	if _, err := tmp.Write(body); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	path := localPostgresPendingPath(dataDir)
	_ = os.Remove(path)
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	_ = os.Chmod(path, 0o600)
	return nil
}

func clearLocalPostgresPending(dataDir string) {
	_ = os.Remove(localPostgresPendingPath(dataDir))
}

func freeLoopbackPort() (int, error) {
	// Prefer the conventional port but never fight another Postgres for it.
	for port := 5432; port <= 5532; port++ {
		ln, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err == nil {
			_ = ln.Close()
			return port, nil
		}
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return 0, fmt.Errorf("find a free loopback port: %w", err)
	}
	defer ln.Close()
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		return 0, errors.New("could not determine a free loopback port")
	}
	return addr.Port, nil
}

// ensureLocalPostgres provisions a dedicated PostgreSQL container for the
// panel's own control-plane database. The container binds its port to host
// loopback and joins the panel's `meghify` Docker network so both a systemd
// panel (via 127.0.0.1) and the Compose panel container (via container DNS) can
// reach it. Progress is resumable: the generated password and host port are
// written to a 0600 pending file before Docker is touched, so retries after a
// timeout or failed pull reuse the same container and volume.
func ensureLocalPostgres(ctx context.Context, cfg *config.Config, logger *slog.Logger) (string, error) {
	if logger == nil {
		logger = slog.Default()
	}
	dataDir := cfg.DataDir
	if strings.TrimSpace(dataDir) == "" {
		dataDir = "/data"
	}

	state, existed, err := loadLocalPostgresPending(dataDir)
	if err != nil {
		return "", err
	}
	if !existed {
		password, err := auth.RandomToken(24)
		if err != nil {
			return "", fmt.Errorf("generate PostgreSQL password: %w", err)
		}
		port, err := freeLoopbackPort()
		if err != nil {
			return "", err
		}
		state = localPostgresState{Password: password, Port: port}
		if err := saveLocalPostgresPending(dataDir, state); err != nil {
			return "", fmt.Errorf("save local PostgreSQL setup state: %w", err)
		}
	}

	client, err := docker.NewClient(cfg.DockerHost)
	if err != nil {
		return "", fmt.Errorf("Docker engine is unavailable (%v); choose 'Connect existing server' instead", err)
	}
	defer client.Close()
	if err := client.Ping(ctx); err != nil {
		return "", fmt.Errorf("Docker engine is unavailable (%v); choose 'Connect existing server' instead", err)
	}

	actualName := docker.ManagedName(localPostgresName)
	existing, err := client.InspectContainer(ctx, actualName)
	switch {
	case err == nil:
		labels := map[string]string{}
		if existing.Config != nil {
			labels = existing.Config.Labels
		}
		if labels["meghify.managed"] != "true" || labels["meghify.role"] != "panel-database" {
			return "", fmt.Errorf("a container named %s already exists and is not managed by Meghify; remove it or connect to it with 'Connect existing server'", actualName)
		}
		if !existed {
			return "", fmt.Errorf("a managed PostgreSQL container %s already exists. Restore its database.json selection or remove the container and volume %s before retrying", actualName, localPostgresVolume)
		}
		if existing.State == nil || !existing.State.Running {
			status := ""
			if existing.State != nil {
				status = existing.State.Status
			}
			logger.Info("starting existing local PostgreSQL container", "container", actualName, "status", status)
			if err := client.StartContainer(ctx, existing.ID); err != nil && status != "running" && status != "restarting" {
				return "", fmt.Errorf("start existing local PostgreSQL container: %w", err)
			}
		}

	case errors.Is(err, docker.ErrNoSuchContainer):
		if !existed {
			// A leftover volume without its setup state would be initialized
			// with a fresh password that cannot open the existing data dir.
			// Refuse early instead of timing out on an auth failure.
			if present, _, verr := client.VolumeInfo(ctx, localPostgresVolume); verr != nil {
				return "", fmt.Errorf("inspect PostgreSQL volume: %w", verr)
			} else if present {
				return "", fmt.Errorf("the PostgreSQL volume %s already exists but its setup state %s is missing; restore the database.json selection or remove the volume to start over",
					localPostgresVolume, localPostgresPendingPath(dataDir))
			}
		}
		if _, err := client.EnsureNetwork(ctx, localPostgresNetwork, false); err != nil {
			return "", fmt.Errorf("prepare Docker network: %w", err)
		}
		if err := client.EnsureVolume(ctx, localPostgresVolume); err != nil {
			return "", fmt.Errorf("prepare PostgreSQL volume: %w", err)
		}
		exists, err := client.ImageExists(ctx, localPostgresImage)
		if err != nil {
			return "", fmt.Errorf("inspect Docker image: %w", err)
		}
		if !exists {
			logger.Info("pulling local PostgreSQL image", "image", localPostgresImage)
			if err := client.PullImageRetry(ctx, localPostgresImage, io.Discard); err != nil {
				return "", fmt.Errorf("pull %s: %w", localPostgresImage, err)
			}
		}
		// A panel running in a container reaches PostgreSQL over the shared
		// `meghify` Docker network, so publishing a host port there would only
		// risk a conflict. A host (systemd) panel connects through loopback.
		var ports map[int]int
		hostIP := ""
		if !isContainer() {
			ports = map[int]int{5432: state.Port}
			hostIP = "127.0.0.1"
		}
		memTotal := int64(0)
		if info, ierr := client.Info(ctx); ierr == nil {
			memTotal = info.MemTotal
		}
		id, err := client.CreateContainer(ctx, &docker.ContainerSpec{
			Name:  localPostgresName,
			Image: localPostgresImage,
			Env: []string{
				"POSTGRES_USER=" + localPostgresUser,
				"POSTGRES_PASSWORD=" + state.Password,
				"POSTGRES_DB=" + localPostgresDB,
				"PGDATA=/var/lib/postgresql/data/pgdata",
			},
			Labels: map[string]string{
				"meghify.role": "panel-database",
			},
			Cmd: localPostgresCommand(memTotal),
			// Postgres parallel workers use /dev/shm; the engine default of
			// 64 MB is the classic cause of "could not resize shared memory".
			ShmSize: 128 << 20,
			Ports:   ports,
			HostIP:  hostIP,
			Volumes: []docker.Mount{
				{Source: localPostgresVolume, Target: "/var/lib/postgresql/data"},
			},
			Networks: []string{localPostgresNetwork},
			// Postgres is the panel's long-lived control-plane store. The
			// container restart policy brings it back after a crash or host
			// reboot even before the panel's own startup recovery runs.
			RestartPolicy: "unless-stopped",
			HealthCheck: &docker.HealthConfig{
				Test:        []string{"CMD-SHELL", "pg_isready -U " + localPostgresUser + " -d " + localPostgresDB},
				Interval:    5 * time.Second,
				Timeout:     3 * time.Second,
				Retries:     20,
				StartPeriod: 10 * time.Second,
			},
		})
		if err != nil {
			return "", err
		}
		if err := client.StartContainer(ctx, id); err != nil {
			return "", fmt.Errorf("start local PostgreSQL container: %w", err)
		}

	default:
		return "", fmt.Errorf("inspect local PostgreSQL container: %w", err)
	}

	host := "127.0.0.1"
	port := state.Port
	if isContainer() {
		// The Compose panel runs in a container on the same `meghify` network.
		// The published loopback port is for host tools and systemd installs.
		host = actualName
		port = 5432
	}
	u := &url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(localPostgresUser, state.Password),
		Host:     net.JoinHostPort(host, strconv.Itoa(port)),
		Path:     "/" + localPostgresDB,
		RawQuery: "sslmode=disable",
	}
	dsn := u.String()

	deadline := time.Now().Add(2 * time.Minute)
	var lastErr error
	for {
		probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		_, lastErr = db.TestPostgres(probeCtx, dsn)
		cancel()
		if lastErr == nil {
			return dsn, nil
		}

		// Surface an early crash instead of waiting out the whole timeout.
		if info, ierr := client.InspectContainer(ctx, actualName); ierr == nil && info.State != nil {
			if info.State.Status == "exited" || info.State.Status == "dead" {
				detail := strings.TrimSpace(info.State.Error)
				if tail, lerr := client.TailContainerLogs(ctx, info.ID, "20", 4096); lerr == nil && strings.TrimSpace(tail) != "" {
					if detail != "" {
						detail += "\n"
					}
					detail += strings.TrimSpace(tail)
				}
				return "", fmt.Errorf("local PostgreSQL stopped before becoming ready: %s", detail)
			}
		}

		if time.Now().After(deadline) {
			return "", fmt.Errorf("timed out waiting for local PostgreSQL to accept connections: %v", lastErr)
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// EnsureManagedPostgres runs on every boot before the database is opened. For
// a locally managed PostgreSQL selection it makes sure the container is
// running and accepting connections, so a host reboot, a stopped container or
// a slow engine start does not surface as a bare connection error. Anything
// else (SQLite, an external server, or a database that already answers) is a
// no-op.
func EnsureManagedPostgres(ctx context.Context, cfg *config.Config, logger *slog.Logger) error {
	if cfg == nil {
		return nil
	}
	selection, ok, err := config.LoadDatabaseSelection(cfg.DataDir)
	if err != nil {
		return err
	}
	if !ok || selection.Dialect != config.DialectPostgres || !selection.Managed {
		return nil
	}

	probe := func() error {
		probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		_, err := db.TestPostgres(probeCtx, selection.DSN)
		return err
	}
	// The common case: the container is already serving. Skip Docker entirely.
	if probe() == nil {
		return nil
	}

	client, err := docker.NewClient(cfg.DockerHost)
	if err != nil {
		if logger != nil {
			logger.Warn("managed PostgreSQL: Docker is unavailable, leaving startup to the database connection", "error", err)
		}
		return nil
	}
	defer client.Close()

	name := docker.ManagedName(localPostgresName)
	info, err := client.InspectContainer(ctx, name)
	if errors.Is(err, docker.ErrNoSuchContainer) {
		return fmt.Errorf("the panel's PostgreSQL container %s is missing; restore volume %s together with %s, or delete that file to run setup again",
			name, localPostgresVolume, config.DatabaseSelectionPath(cfg.DataDir))
	}
	if err != nil {
		if logger != nil {
			logger.Warn("managed PostgreSQL: could not inspect container", "container", name, "error", err)
		}
		return nil
	}

	if info.State == nil || !info.State.Running {
		if logger != nil {
			logger.Info("starting managed PostgreSQL", "container", name)
		}
		if err := client.StartContainer(ctx, info.ID); err != nil {
			return fmt.Errorf("start managed PostgreSQL container %s: %w", name, err)
		}
	}

	deadline := time.Now().Add(90 * time.Second)
	var lastErr error
	for {
		if lastErr = probe(); lastErr == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("managed PostgreSQL is not accepting connections: %v", lastErr)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}
