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
			Ports:  ports,
			HostIP: hostIP,
			Volumes: []docker.Mount{
				{Source: localPostgresVolume, Target: "/var/lib/postgresql/data"},
			},
			Networks: []string{localPostgresNetwork},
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
