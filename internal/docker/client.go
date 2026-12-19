// Package docker talks to the Docker Engine API on the local node.
//
// The Docker host is configurable so the same client serves the panel container
// (unix socket bind) and a remote node reached over an SSH tunnel.
package docker

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/api/types/system"
	"github.com/docker/docker/api/types/volume"
	"github.com/docker/docker/client"
	"github.com/docker/docker/pkg/stdcopy"
	"github.com/docker/go-connections/nat"
)

// ErrNoSuchContainer is returned when a container id is unknown to the engine.
var ErrNoSuchContainer = errors.New("no such container")

// ErrEngineUnavailable is returned when an operation needs an engine the panel
// did not configure or could not create a client for.
var ErrEngineUnavailable = errors.New("the Docker engine is unavailable")

// Client wraps the official Docker SDK with the operations the panel needs.
type Client struct {
	cli *client.Client

	// usageCache collapses repeated stats requests inside one sampling window.
	// The resource guard samples every container every 10s and the Resources
	// page asks for the same numbers every 15s; without sharing, the engine
	// collects each container's cgroup stats twice for no new information.
	usageMu    sync.Mutex
	usageCache map[string]cachedContainerUsage

	// infoCache keeps the engine's hardware facts for a short while. `docker
	// info` walks the daemon's full state; metrics collection, the Resources
	// page and sandbox sizing all read the same few fields.
	infoMu sync.Mutex
	info   *system.Info
	infoAt time.Time
}

// infoCacheTTL is long enough to spare repeated `docker info` calls from
// pages and metrics ticks, short enough to pick up engine upgrades promptly.
const infoCacheTTL = 2 * time.Minute

// containerStatsTTL is shorter than the guard's 10s pass, so the guard always
// sees a fresh sample.
const containerStatsTTL = 8 * time.Second

// containerStatsRetention keeps a sampled reading available a little longer
// for the Resources page: the guard samples every 10s, so a 30-60s-old reading
// is still a far better answer than asking the engine for the same cgroup
// counters again just because a browser opened a page.
const containerStatsRetention = 60 * time.Second

type cachedContainerUsage struct {
	at    time.Time
	usage *ContainerUsage
}

func (c *Client) cachedUsage(id string, now time.Time, maxAge time.Duration) (*ContainerUsage, bool) {
	if maxAge <= 0 {
		maxAge = containerStatsTTL
	}
	c.usageMu.Lock()
	defer c.usageMu.Unlock()
	entry, ok := c.usageCache[id]
	if !ok || now.Sub(entry.at) >= maxAge {
		return nil, false
	}
	// Callers only read the sample; hand out a copy so a future mutation
	// cannot bleed between the guard and an API response.
	usage := *entry.usage
	return &usage, true
}

func (c *Client) storeUsage(id string, usage *ContainerUsage, now time.Time) {
	c.usageMu.Lock()
	defer c.usageMu.Unlock()
	if c.usageCache == nil {
		c.usageCache = make(map[string]cachedContainerUsage)
	}
	for key, entry := range c.usageCache {
		if now.Sub(entry.at) >= containerStatsRetention {
			delete(c.usageCache, key)
		}
	}
	c.usageCache[id] = cachedContainerUsage{at: now, usage: usage}
}

// NewClient dials the Engine API. host is a docker-style URL such as
// unix:///var/run/docker.sock or tcp://127.0.0.1:2375.
func NewClient(host string) (*Client, error) {
	opts := []client.Opt{client.WithHost(host), client.WithAPIVersionNegotiation()}
	cli, err := client.NewClientWithOpts(opts...)
	if err != nil {
		return nil, fmt.Errorf("docker client %s: %w", host, err)
	}
	return &Client{cli: cli}, nil
}

// NewClientFromTCP dials an engine over TCP with optional TLS material.
func NewClientFromTCP(addr, caPath, certPath, keyPath string) (*Client, error) {
	if addr == "" {
		return nil, errors.New("docker address is required")
	}
	if !strings.Contains(addr, "://") {
		addr = "tcp://" + addr
	}

	httpClient := &http.Client{Timeout: 0}
	if caPath != "" && certPath != "" && keyPath != "" {
		tlsConfig, err := loadTLS(caPath, certPath, keyPath)
		if err != nil {
			return nil, err
		}
		httpClient.Transport = &http.Transport{TLSClientConfig: tlsConfig}
	}

	cli, err := client.NewClientWithOpts(
		client.WithHost(addr),
		client.WithHTTPClient(httpClient),
		client.WithAPIVersionNegotiation(),
	)
	if err != nil {
		return nil, err
	}
	return &Client{cli: cli}, nil
}

// NewClientFromTunnel dials an engine reached through an SSH tunnel.
//
// The tunnel terminates on loopback and the remote daemon presents a
// self-signed certificate, so certificate verification is skipped here. Security
// comes from the SSH transport, not from the certificate chain.
func NewClientFromTunnel(addr string) (*Client, error) {
	if addr == "" {
		return nil, errors.New("tunnel address is required")
	}
	host := addr
	if !strings.Contains(host, "://") {
		host = "tcp://" + host
	}

	httpClient := &http.Client{
		Timeout: 0,
		Transport: &http.Transport{
			// #nosec G402 -- the tunnel is the trust boundary.
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}, //nolint:gosec
		},
	}

	cli, err := client.NewClientWithOpts(
		client.WithHost(host),
		client.WithHTTPClient(httpClient),
		client.WithAPIVersionNegotiation(),
	)
	if err != nil {
		return nil, err
	}
	return &Client{cli: cli}, nil
}

// Ping verifies the engine is reachable.
func (c *Client) Ping(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, err := c.cli.Ping(ctx)
	return err
}

// Info returns engine information used to populate the node record. The
// answer is cached briefly because callers on hot paths (metrics collection,
// the Resources limits card, sandbox sizing) only need the same stable facts.
func (c *Client) Info(ctx context.Context) (system.Info, error) {
	c.infoMu.Lock()
	if c.info != nil && time.Since(c.infoAt) < infoCacheTTL {
		info := *c.info
		c.infoMu.Unlock()
		return info, nil
	}
	c.infoMu.Unlock()

	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	info, err := c.cli.Info(ctx)
	if err != nil {
		return system.Info{}, fmt.Errorf("docker info: %w", err)
	}
	c.infoMu.Lock()
	c.info = &info
	c.infoAt = time.Now()
	c.infoMu.Unlock()
	return info, nil
}

// --- containers ---

// ContainerSpec describes a container to create.
type ContainerSpec struct {
	Name   string
	Image  string
	Env    []string
	Cmd    []string
	Labels map[string]string
	Ports  map[int]int // container port -> host port
	// HostIP is the host address published ports bind to; empty means
	// 0.0.0.0. Loopback-only (127.0.0.1) suits panel-managed engines
	// whose API the panel itself calls (S3 storage).
	HostIP string
	// NetworkMode overrides Docker's network selection (for example "host"
	// for a one-shot helper that must reach a service on the host's
	// loopback). When set, Networks is ignored.
	NetworkMode   string
	Volumes       []Mount
	Networks      []string
	RestartPolicy container.RestartPolicyMode
	HealthCheck   *HealthConfig
	MemoryLimit   int64
	CPULimit      float64
	// Advanced resource constraints; zero/empty/nil keeps the engine default.
	CPUShares         int64
	CpusetCpus        string
	MemoryReservation int64
	MemorySwap        int64
	Swappiness        *int64
	Exposed           []int
	// Privileged is required by the build sandbox: Docker-in-Docker needs its
	// own kernel namespaces (the build never touches the host engine).
	Privileged bool
	// ShmSize raises /dev/shm for builder containers (bytes); zero keeps the
	// engine default.
	ShmSize int64
}

// HealthConfig is the Docker healthcheck configuration alias used by
// ContainerSpec (panel-managed engines set one so Docker itself tracks
// readiness in `docker ps` status).
type HealthConfig = container.HealthConfig

// Mount is a bind or named volume mapping.
type Mount struct {
	Source   string
	Target   string
	ReadOnly bool
}

// ContainerInfo is the panel's view of a running container.
type ContainerInfo struct {
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	Image   string            `json:"image"`
	ImageID string            `json:"imageId"`
	State   string            `json:"state"`
	Status  string            `json:"status"`
	Labels  map[string]string `json:"labels"`
	Ports   []string          `json:"ports"`
	Created int64             `json:"created"`
	Mounts  []ContainerMount  `json:"mounts,omitempty"`
}

// ContainerMount is one mount on a container as the engine reports it.
// Type is "volume", "bind" or "tmpfs"; Name carries the volume name for
// volume mounts (empty for binds).
type ContainerMount struct {
	Type        string `json:"type"`
	Name        string `json:"name,omitempty"`
	Source      string `json:"source,omitempty"`
	Destination string `json:"destination,omitempty"`
}

// ContainerUsage is one resource sample for a container. CPUPercent is a
// percentage of total host CPU capacity (0-100), so it is directly comparable
// to a host threshold. MemoryBytes is the working set with reclaimable page
// cache removed where the kernel exposes it. WriteBytes is the container's
// cumulative block-IO write total since it started; rates are derived from
// consecutive samples.
type ContainerUsage struct {
	CPUPercent  float64
	MemoryBytes int64
	MemoryLimit int64
	WriteBytes  uint64
}

// CreateContainer creates a container without starting it.
func (c *Client) CreateContainer(ctx context.Context, spec *ContainerSpec) (string, error) {
	labels := map[string]string{
		"meghify.managed":  "true",
		"meghify.resource": spec.Name,
	}
	for k, v := range spec.Labels {
		labels[k] = v
	}

	exposed := nat.PortSet{}
	binds := make([]string, 0, len(spec.Volumes))
	for _, m := range spec.Volumes {
		if m.Source == "" {
			continue
		}
		binding := m.Source + ":" + m.Target
		if m.ReadOnly {
			binding += ":ro"
		}
		binds = append(binds, binding)
	}
	for p := range spec.Ports {
		exposed[nat.Port(fmt.Sprintf("%d/tcp", p))] = struct{}{}
	}
	for _, p := range spec.Exposed {
		exposed[nat.Port(fmt.Sprintf("%d/tcp", p))] = struct{}{}
	}

	portBindings := nat.PortMap{}
	hostIP := spec.HostIP
	if hostIP == "" {
		hostIP = "0.0.0.0"
	}
	for cPort, hPort := range spec.Ports {
		if hPort <= 0 {
			continue
		}
		proto := nat.Port(fmt.Sprintf("%d/tcp", cPort))
		portBindings[proto] = []nat.PortBinding{{HostPort: fmt.Sprint(hPort), HostIP: hostIP}}
	}

	resources := container.Resources{
		Memory:   spec.MemoryLimit,
		NanoCPUs: int64(spec.CPULimit * 1e9),
	}
	if spec.CPUShares > 0 {
		resources.CPUShares = spec.CPUShares
	}
	if spec.CpusetCpus != "" {
		resources.CpusetCpus = spec.CpusetCpus
	}
	if spec.MemoryReservation > 0 {
		resources.MemoryReservation = spec.MemoryReservation
	}
	if spec.MemorySwap > 0 {
		resources.MemorySwap = spec.MemorySwap
	}
	if spec.Swappiness != nil {
		resources.MemorySwappiness = spec.Swappiness
	}

	resp, err := c.cli.ContainerCreate(ctx,
		&container.Config{
			Hostname:     containerHostname(spec.Name),
			Image:        spec.Image,
			Env:          spec.Env,
			Cmd:          spec.Cmd,
			Labels:       labels,
			ExposedPorts: exposed,
			Healthcheck:  spec.HealthCheck,
		},
		&container.HostConfig{
			Binds:         binds,
			PortBindings:  portBindings,
			NetworkMode:   container.NetworkMode(spec.NetworkMode),
			RestartPolicy: container.RestartPolicy{Name: restartPolicy(spec.RestartPolicy)},
			Privileged:    spec.Privileged,
			ShmSize:       spec.ShmSize,
			Resources:     resources,
		},
		nil, nil, containerName(spec.Name),
	)
	if err != nil {
		return "", fmt.Errorf("create container: %w", err)
	}

	if len(spec.Networks) > 0 {
		for _, n := range spec.Networks {
			if err := c.cli.NetworkConnect(ctx, n, resp.ID, nil); err != nil {
				return resp.ID, fmt.Errorf("attach network %s: %w", n, err)
			}
		}
	}
	return resp.ID, nil
}

func restartPolicy(mode container.RestartPolicyMode) container.RestartPolicyMode {
	switch mode {
	case container.RestartPolicyAlways, container.RestartPolicyOnFailure, container.RestartPolicyUnlessStopped:
		return mode
	default:
		return container.RestartPolicyUnlessStopped
	}
}

func containerName(name string) string {
	return "meghify-" + sanitize(name)
}

// ManagedName is the container name the panel uses for a logical name: every
// container carries the meghify- prefix so the panel never mistakes a foreign
// container for one it manages.
func ManagedName(name string) string {
	return containerName(name)
}

// containerHostname turns a logical name into a valid RFC 1123 hostname. An
// application named "My API" used to send "My API" as the hostname, which the
// engine rejects because it contains a space and uppercase letters.
func containerHostname(name string) string {
	host := sanitize(name)
	host = strings.ReplaceAll(host, "_", "-")
	host = strings.Trim(host, "-.")
	if host == "" {
		host = "meghify"
	}
	if len(host) > 63 {
		host = strings.TrimRight(host[:63], "-.")
	}
	return host
}

func sanitize(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	return strings.Trim(b.String(), "-")
}

// StartContainer starts a created container.
func (c *Client) StartContainer(ctx context.Context, id string) error {
	if err := c.cli.ContainerStart(ctx, id, container.StartOptions{}); err != nil {
		return fmt.Errorf("start container: %w", err)
	}
	return nil
}

// RenameContainer gives a container its final managed name. It is how a
// rolling deploy swaps the new container into the name the rest of the panel
// (terminal, logs, restart) looks up.
func (c *Client) RenameContainer(ctx context.Context, id, name string) error {
	if err := c.cli.ContainerRename(ctx, id, containerName(name)); err != nil {
		return fmt.Errorf("rename container: %w", err)
	}
	return nil
}

// StopContainer stops a container, waiting up to timeout for a clean exit.
func (c *Client) StopContainer(ctx context.Context, id string, timeout time.Duration) error {
	seconds := int(timeout.Seconds())
	if seconds < 1 {
		seconds = 1
	}
	if err := c.cli.ContainerStop(ctx, id, container.StopOptions{Timeout: &seconds}); err != nil {
		if isNotFound(err) {
			return nil
		}
		return fmt.Errorf("stop container: %w", err)
	}
	return nil
}

// RestartContainer restarts a container.
func (c *Client) RestartContainer(ctx context.Context, id string, timeout time.Duration) error {
	seconds := int(timeout.Seconds())
	if seconds < 1 {
		seconds = 1
	}
	if err := c.cli.ContainerRestart(ctx, id, container.StopOptions{Timeout: &seconds}); err != nil {
		return fmt.Errorf("restart container: %w", err)
	}
	return nil
}

// ContainerUsage reads one stats sample. The non-streaming form primes the CPU
// counters with a second internal sample, so the returned percentage is usable
// without keeping a stream open for every application container.
func (c *Client) ContainerUsage(ctx context.Context, id string) (*ContainerUsage, error) {
	return c.ContainerUsageWithin(ctx, id, containerStatsTTL)
}

// ContainerUsageWithin serves a cached sample no older than maxAge and only
// queries the engine otherwise. The resource guard keeps maxAge at the small
// default so its enforcement windows stay fresh; the Resources page passes a
// wider window to reuse the guard's latest reading instead of duplicating the
// cgroup collection for every open tab.
func (c *Client) ContainerUsageWithin(ctx context.Context, id string, maxAge time.Duration) (*ContainerUsage, error) {
	if usage, ok := c.cachedUsage(id, time.Now(), maxAge); ok {
		return usage, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	reader, err := c.cli.ContainerStats(ctx, id, false)
	if err != nil {
		if isNotFound(err) {
			return nil, ErrNoSuchContainer
		}
		return nil, fmt.Errorf("container stats: %w", err)
	}
	defer reader.Body.Close()

	var stats container.StatsResponse
	if err := json.NewDecoder(reader.Body).Decode(&stats); err != nil {
		return nil, fmt.Errorf("decode container stats: %w", err)
	}
	usage := usageFromStats(&stats)
	c.storeUsage(id, usage, time.Now())
	return usage, nil
}

// usageFromStats separates the engine payload from the math so the CPU and
// memory formulas can be tested without a Docker daemon.
func usageFromStats(stats *container.StatsResponse) *ContainerUsage {
	usage := &ContainerUsage{
		MemoryBytes: int64(stats.MemoryStats.Usage),
		MemoryLimit: int64(stats.MemoryStats.Limit),
	}
	if cache, ok := stats.MemoryStats.Stats["inactive_file"]; ok && usage.MemoryBytes > int64(cache) {
		usage.MemoryBytes -= int64(cache)
	} else if cache, ok := stats.MemoryStats.Stats["cache"]; ok && usage.MemoryBytes > int64(cache) {
		usage.MemoryBytes -= int64(cache)
	}
	if usage.MemoryBytes < 0 {
		usage.MemoryBytes = 0
	}

	for _, entry := range stats.BlkioStats.IoServiceBytesRecursive {
		if entry.Op == "Write" {
			usage.WriteBytes += entry.Value
		}
	}

	var cpuDelta, systemDelta uint64
	if stats.CPUStats.CPUUsage.TotalUsage > stats.PreCPUStats.CPUUsage.TotalUsage {
		cpuDelta = stats.CPUStats.CPUUsage.TotalUsage - stats.PreCPUStats.CPUUsage.TotalUsage
	}
	if stats.CPUStats.SystemUsage > stats.PreCPUStats.SystemUsage {
		systemDelta = stats.CPUStats.SystemUsage - stats.PreCPUStats.SystemUsage
	}
	if systemDelta > 0 && cpuDelta > 0 {
		// cpuDelta/systemDelta is the fraction of all host CPU time consumed,
		// which is already 0-100 when multiplied by 100. Docker CLI multiplies
		// by the core count to report "percent of one core" instead.
		usage.CPUPercent = float64(cpuDelta) / float64(systemDelta) * 100
	}
	return usage
}

// ResourceLimits carries the full Docker constraint set for live updates.
// Zero/empty (and nil Swappiness) resets that constraint to the engine
// default, matching ContainerSpec semantics.
type ResourceLimits struct {
	CPULimit          float64
	MemoryLimit       int64
	CPUShares         int64
	CpusetCpus        string
	MemoryReservation int64
	MemorySwap        int64
	Swappiness        *int64
}

// UpdateContainerResources changes CPU and memory limits on a live container.
// Zero removes the corresponding limit, matching ContainerSpec.
func (c *Client) UpdateContainerResources(ctx context.Context, id string, cpuLimit float64, memoryLimit int64) error {
	return c.UpdateContainerResourcesFull(ctx, id, ResourceLimits{CPULimit: cpuLimit, MemoryLimit: memoryLimit})
}

// UpdateContainerResourcesFull pushes the full constraint set to a live
// container (the apply-limits path for applications and databases).
func (c *Client) UpdateContainerResourcesFull(ctx context.Context, id string, limits ResourceLimits) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	var nanoCPUs int64
	if limits.CPULimit > 0 {
		nanoCPUs = int64(limits.CPULimit * 1e9)
	}
	_, err := c.cli.ContainerUpdate(ctx, id, container.UpdateConfig{
		Resources: container.Resources{
			Memory:            limits.MemoryLimit,
			NanoCPUs:          nanoCPUs,
			CPUShares:         limits.CPUShares,
			CpusetCpus:        limits.CpusetCpus,
			MemoryReservation: limits.MemoryReservation,
			MemorySwap:        limits.MemorySwap,
			MemorySwappiness:  limits.Swappiness,
		},
	})
	if err != nil {
		if isNotFound(err) {
			return ErrNoSuchContainer
		}
		return fmt.Errorf("update container resources: %w", err)
	}
	return nil
}

// RemoveContainer deletes a container, forcing removal if still running.
func (c *Client) RemoveContainer(ctx context.Context, id string) error {
	if err := c.cli.ContainerRemove(ctx, id, container.RemoveOptions{Force: true, RemoveVolumes: false}); err != nil {
		if isNotFound(err) {
			return nil
		}
		return fmt.Errorf("remove container: %w", err)
	}
	return nil
}

// ContainerByName resolves a container id by its managed name.
func (c *Client) ContainerByName(ctx context.Context, name string) (*ContainerInfo, error) {
	list, err := c.cli.ContainerList(ctx, container.ListOptions{
		All:     true,
		Filters: filters.NewArgs(filters.Arg("name", containerName(name))),
	})
	if err != nil {
		return nil, err
	}
	for _, item := range list {
		for _, n := range item.Names {
			if strings.TrimPrefix(n, "/") == containerName(name) {
				return toContainerInfo(item), nil
			}
		}
	}
	return nil, nil
}

// ListContainers returns containers carrying a managed label. An empty
// labelKey skips the extra label filter.
func (c *Client) ListContainers(ctx context.Context, labelKey, labelValue string) ([]*ContainerInfo, error) {
	args := filters.NewArgs(filters.Arg("label", "meghify.managed=true"))
	if labelKey != "" {
		args.Add("label", labelKey+"="+labelValue)
	}
	return c.listContainers(ctx, args)
}

// ListAllContainers returns every container on the engine, including ones the
// panel did not create. The terminal target picker needs them; normal resource
// management stays scoped to ListContainers.
func (c *Client) ListAllContainers(ctx context.Context) ([]*ContainerInfo, error) {
	return c.listContainers(ctx, filters.NewArgs())
}

func (c *Client) listContainers(ctx context.Context, args filters.Args) ([]*ContainerInfo, error) {
	list, err := c.cli.ContainerList(ctx, container.ListOptions{All: true, Filters: args})
	if err != nil {
		return nil, err
	}
	out := make([]*ContainerInfo, 0, len(list))
	for _, item := range list {
		out = append(out, toContainerInfo(item))
	}
	return out, nil
}

func toContainerInfo(item container.Summary) *ContainerInfo {
	ports := make([]string, 0, len(item.Ports))
	for _, p := range item.Ports {
		if p.PublicPort > 0 {
			ports = append(ports, fmt.Sprintf("%s:%d->%d/%s", p.IP, p.PublicPort, p.PrivatePort, p.Type))
			continue
		}
		ports = append(ports, fmt.Sprintf("%d/%s", p.PrivatePort, p.Type))
	}
	mounts := make([]ContainerMount, 0, len(item.Mounts))
	for _, m := range item.Mounts {
		mounts = append(mounts, ContainerMount{
			Type:        string(m.Type),
			Name:        m.Name,
			Source:      m.Source,
			Destination: m.Destination,
		})
	}
	return &ContainerInfo{
		ID:      item.ID,
		Name:    strings.TrimPrefix(firstName(item.Names), "/"),
		Image:   item.Image,
		ImageID: item.ImageID,
		State:   item.State,
		Status:  item.Status,
		Labels:  item.Labels,
		Ports:   ports,
		Created: item.Created,
		Mounts:  mounts,
	}
}

func firstName(names []string) string {
	if len(names) == 0 {
		return ""
	}
	return names[0]
}

// InspectContainer returns full inspection data for a container.
func (c *Client) InspectContainer(ctx context.Context, id string) (*container.InspectResponse, error) {
	info, err := c.cli.ContainerInspect(ctx, id)
	if err != nil {
		if isNotFound(err) {
			return nil, ErrNoSuchContainer
		}
		return nil, fmt.Errorf("inspect container: %w", err)
	}
	return &info, nil
}

// ContainerLogs streams a container's output. Follow blocks until the context ends.
// With timestamps set, Docker prepends an RFC3339Nano timestamp to every line.
func (c *Client) ContainerLogs(ctx context.Context, id string, tail string, follow bool, timestamps bool) (io.ReadCloser, error) {
	reader, err := c.cli.ContainerLogs(ctx, id, container.LogsOptions{
		ShowStdout: true,
		ShowStderr: true,
		Follow:     follow,
		Timestamps: timestamps,
		Tail:       tail,
	})
	if err != nil {
		return nil, fmt.Errorf("container logs: %w", err)
	}
	return reader, nil
}

// CopyFileToContainer writes one file into a container that has been
// created but not started yet (the archive API works pre-start, which is
// exactly when panel-managed file mounts are applied). destDir is the
// in-container directory; the file lands at destDir/name with mode perm.
func (c *Client) CopyFileToContainer(ctx context.Context, id, destDir, name string, content []byte, perm os.FileMode) error {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: int64(perm), Size: int64(len(content))}); err != nil {
		return fmt.Errorf("copy file to container: %w", err)
	}
	if _, err := tw.Write(content); err != nil {
		return fmt.Errorf("copy file to container: %w", err)
	}
	if err := tw.Close(); err != nil {
		return fmt.Errorf("copy file to container: %w", err)
	}
	if err := c.cli.CopyToContainer(ctx, id, destDir, &buf, container.CopyToContainerOptions{}); err != nil {
		if isNotFound(err) {
			return ErrNoSuchContainer
		}
		return fmt.Errorf("copy file to container: %w", err)
	}
	return nil
}

// ContainerEndpoint is one container's name and IP on a network, the raw
// material for build-time --add-host entries.
type ContainerEndpoint struct {
	Name string
	IP   string
}

// NetworkContainers lists running containers attached to a network with their
// IPs on that network. Builds run against the default bridge of the target
// engine (or the build sandbox), where user-defined-network DNS for
// application containers is invisible; Coolify passes the same name/IP
// mapping to every build so a build can reach a database service by name.
func (c *Client) NetworkContainers(ctx context.Context, networkName string) ([]ContainerEndpoint, error) {
	list, err := c.cli.ContainerList(ctx, container.ListOptions{
		Filters: filters.NewArgs(filters.Arg("network", networkName)),
	})
	if err != nil {
		return nil, fmt.Errorf("list containers on %s: %w", networkName, err)
	}
	out := make([]ContainerEndpoint, 0, len(list))
	for _, item := range list {
		entry, ok := item.NetworkSettings.Networks[networkName]
		if !ok || entry.IPAddress == "" {
			continue
		}
		name := ""
		for _, n := range item.Names {
			if trimmed := strings.TrimPrefix(n, "/"); trimmed != "" {
				name = trimmed
				break
			}
		}
		if name == "" {
			continue
		}
		out = append(out, ContainerEndpoint{Name: name, IP: entry.IPAddress})
	}
	return out, nil
}

// TailContainerLogs returns the demultiplexed tail of a container's output,
// bounded to limit bytes. Release failures print it into the deployment log,
// so a container that dies at startup explains itself instead of leaving the
// domain answering the proxy's bare 404.
func (c *Client) TailContainerLogs(ctx context.Context, id, tail string, limit int64) (string, error) {
	reader, err := c.ContainerLogs(ctx, id, tail, false, false)
	if err != nil {
		return "", err
	}
	defer reader.Close()
	capped := &cappedWriter{left: limit}
	// best effort: a partial log is still more useful than no log
	_, _ = stdcopy.StdCopy(capped, capped, reader)
	out := strings.TrimRight(capped.buf.String(), "\n")
	if capped.dropped {
		return out + "\n... (log truncated)", nil
	}
	return out, nil
}

// cappedWriter keeps at most left bytes and remembers whether the rest was.
type cappedWriter struct {
	buf     bytes.Buffer
	left    int64
	dropped bool
}

func (w *cappedWriter) Write(p []byte) (int, error) {
	if w.left <= 0 {
		w.dropped = true
		return len(p), nil
	}
	keep := len(p)
	if int64(keep) > w.left {
		keep = int(w.left)
		w.dropped = true
	}
	w.buf.Write(p[:keep])
	w.left -= int64(keep)
	return len(p), nil
}

// ExecOptions describes an interactive exec session.
type ExecOptions struct {
	ContainerID string
	Cmd         []string
	Rows        uint
	Cols        uint
}

// ExecSession is an interactive shell attached to a container.
type ExecSession struct {
	ID   string
	Conn io.ReadWriteCloser
}

// ExecInteractive creates an exec session and attaches a TTY.
func (c *Client) ExecInteractive(ctx context.Context, opts ExecOptions) (*ExecSession, error) {
	cmd := opts.Cmd
	if len(cmd) == 0 {
		cmd = []string{"/bin/sh"}
	}
	create, err := c.cli.ContainerExecCreate(ctx, opts.ContainerID, container.ExecOptions{
		Cmd:          cmd,
		AttachStdout: true,
		AttachStderr: true,
		AttachStdin:  true,
		Tty:          true,
	})
	if err != nil {
		return nil, fmt.Errorf("exec create: %w", err)
	}

	answer, err := c.cli.ContainerExecAttach(ctx, create.ID, container.ExecAttachOptions{Tty: true})
	if err != nil {
		return nil, fmt.Errorf("exec attach: %w", err)
	}

	resize := c.cli.ContainerExecResize
	if err := resize(ctx, create.ID, container.ResizeOptions{
		Height: opts.RowsOr(24),
		Width:  opts.ColsOr(80),
	}); err != nil {
		answer.Close()
		return nil, fmt.Errorf("exec resize: %w", err)
	}

	return &ExecSession{ID: create.ID, Conn: answer.Conn}, nil
}

// ResizeExec updates the TTY dimensions of an interactive exec session.
func (c *Client) ResizeExec(ctx context.Context, execID string, rows, cols uint) error {
	return c.cli.ContainerExecResize(ctx, execID, container.ResizeOptions{
		Height: rows,
		Width:  cols,
	})
}

// CopyToContainer streams a tar archive into a path inside a container. It is
// how build contexts reach helper containers without a shared filesystem.
func (c *Client) CopyToContainer(ctx context.Context, containerID, dstPath string, content io.Reader) error {
	if err := c.cli.CopyToContainer(ctx, containerID, dstPath, content, container.CopyToContainerOptions{}); err != nil {
		return fmt.Errorf("copy to container: %w", err)
	}
	return nil
}

// ExecResult is a running non-interactive exec with a stream of its output.
type ExecResult struct {
	Output io.ReadCloser

	client *Client
	execID string
}

// Wait blocks until the exec finishes and returns its exit code.
func (r *ExecResult) Wait(ctx context.Context) (int, error) {
	for {
		inspect, err := r.client.cli.ContainerExecInspect(ctx, r.execID)
		if err != nil {
			return -1, fmt.Errorf("exec inspect: %w", err)
		}
		if !inspect.Running {
			return inspect.ExitCode, nil
		}
		select {
		case <-ctx.Done():
			return -1, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// RunExec runs a command in a container and streams its demultiplexed output.
// The returned reader must be drained; call Wait for the exit code.
func (c *Client) RunExec(ctx context.Context, containerID string, cmd, env []string) (*ExecResult, error) {
	create, err := c.cli.ContainerExecCreate(ctx, containerID, container.ExecOptions{
		Cmd:          cmd,
		Env:          env,
		AttachStdout: true,
		AttachStderr: true,
	})
	if err != nil {
		return nil, fmt.Errorf("exec create: %w", err)
	}

	attach, err := c.cli.ContainerExecAttach(ctx, create.ID, container.ExecAttachOptions{})
	if err != nil {
		return nil, fmt.Errorf("exec attach: %w", err)
	}

	// The hijacked stream carries stdout and stderr with 8-byte frame headers;
	// stdcopy splits them and both are forwarded to the same pipe.
	reader, writer := io.Pipe()
	go func() {
		_, err := stdcopy.StdCopy(writer, writer, attach.Reader)
		attach.Close()
		writer.CloseWithError(err)
	}()

	return &ExecResult{Output: reader, client: c, execID: create.ID}, nil
}

// RowsOr returns the configured terminal height, defaulting to 24.
func (o ExecOptions) RowsOr(def uint) uint {
	if o.Rows == 0 {
		return def
	}
	return o.Rows
}

// ColsOr returns the configured terminal width, defaulting to 80.
func (o ExecOptions) ColsOr(def uint) uint {
	if o.Cols == 0 {
		return def
	}
	return o.Cols
}

// --- images ---

// PullImage pulls an image and streams progress lines to the writer.
func (c *Client) PullImage(ctx context.Context, ref string, sink io.Writer) error {
	reader, err := c.cli.ImagePull(ctx, ref, image.PullOptions{})
	if err != nil {
		return fmt.Errorf("pull %s: %w", ref, err)
	}
	defer reader.Close()
	if sink == nil {
		sink = io.Discard
	}
	if _, err := readBuildStream(reader, sink); err != nil {
		return fmt.Errorf("pull stream %s: %w", ref, err)
	}
	return nil
}

// PullImageRetry pulls an image, retrying once on failure. Engines with the
// containerd image store (Docker 29's default) occasionally abort the final
// layer commit of a pull ("failed commit on ref … no such file"); the retry
// finds every blob already in the store and completes in seconds.
func (c *Client) PullImageRetry(ctx context.Context, ref string, sink io.Writer) error {
	err := c.PullImage(ctx, ref, sink)
	if err == nil {
		return nil
	}
	if sink != nil {
		sink.Write([]byte("[!] " + ref + " pull failed, retrying once: " + err.Error() + "\n"))
	}
	return c.PullImage(ctx, ref, sink)
}

// ListImages returns images present on the node.
func (c *Client) ListImages(ctx context.Context) ([]image.Summary, error) {
	list, err := c.cli.ImageList(ctx, image.ListOptions{All: true})
	if err != nil {
		return nil, fmt.Errorf("list images: %w", err)
	}
	return list, nil
}

// RemoveImage deletes an image from the node.
func (c *Client) RemoveImage(ctx context.Context, ref string) error {
	if _, err := c.cli.ImageRemove(ctx, ref, image.RemoveOptions{Force: false, PruneChildren: true}); err != nil {
		if isNotFound(err) {
			return nil
		}
		return fmt.Errorf("remove image: %w", err)
	}
	return nil
}

// ImageExists reports whether a reference exists locally.
func (c *Client) ImageExists(ctx context.Context, ref string) (bool, error) {
	_, _, err := c.cli.ImageInspectWithRaw(ctx, ref)
	if err != nil {
		if isNotFound(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// LoadImage imports an image tar (optionally gzipped) into the node's image
// store. The build sandbox uses it to copy the image it built into the engine
// that runs the application.
func (c *Client) LoadImage(ctx context.Context, input io.Reader) error {
	response, err := c.cli.ImageLoad(ctx, input)
	if err != nil {
		return fmt.Errorf("load image: %w", err)
	}
	defer response.Body.Close()
	if _, err := io.Copy(io.Discard, response.Body); err != nil {
		return fmt.Errorf("read load response: %w", err)
	}
	return nil
}

// PruneImages removes dangling images. Returns bytes reclaimed.
func (c *Client) PruneImages(ctx context.Context) (int64, error) {
	report, err := c.cli.ImagesPrune(ctx, filters.NewArgs(filters.Arg("dangling", "true")))
	if err != nil {
		return 0, fmt.Errorf("prune images: %w", err)
	}
	return int64(report.SpaceReclaimed), nil
}

// PruneVolumesExcept removes unused panel-created volumes, always keeping the
// names in protect. The label filter keeps operator volumes outside the
// panel's namespace out of the sweep. Volumes attached to stopped containers
// are considered in use by the engine, so the UI warning about
// stopped-container data is accurate; the prune is done volume by volume (not
// via the daemon's prune call) precisely so protected volumes can be excluded
// even while their container is stopped or gone.
func (c *Client) PruneVolumesExcept(ctx context.Context, protect map[string]struct{}) (int64, int, error) {
	list, err := c.cli.VolumeList(ctx, volume.ListOptions{Filters: filters.NewArgs(
		filters.Arg("label", "meghify.managed=true"),
	)})
	if err != nil {
		return 0, 0, fmt.Errorf("list volumes: %w", err)
	}
	var reclaimed int64
	removed := 0
	for _, v := range selectVolumesToPrune(list.Volumes, protect) {
		var size int64
		if v.UsageData != nil {
			size = v.UsageData.Size
		}
		// A volume still referenced by any container fails here and is
		// skipped, matching the daemon prune's "unused only" rule.
		if err := c.cli.VolumeRemove(ctx, v.Name, false); err != nil {
			continue
		}
		// Size is -1 when the driver cannot report it; never subtract that
		// from the reclaimed total.
		if size > 0 {
			reclaimed += size
		}
		removed++
	}
	return reclaimed, removed, nil
}

// selectVolumesToPrune keeps protected volumes and volumes still referenced by
// a container. Pure and unit tested.
func selectVolumesToPrune(volumes []*volume.Volume, protect map[string]struct{}) []*volume.Volume {
	out := make([]*volume.Volume, 0, len(volumes))
	for _, v := range volumes {
		if v == nil {
			continue
		}
		if _, keep := protect[v.Name]; keep {
			continue
		}
		if v.UsageData != nil && v.UsageData.RefCount > 0 {
			continue
		}
		out = append(out, v)
	}
	return out
}

// PruneNetworks removes panel-created networks with no containers attached.
// Membership is checked explicitly instead of delegating to the daemon's
// prune: stopped containers (the idle build sandbox, stopped apps) must
// keep their networks, and the daemon happily deletes a network whose only
// endpoints belong to stopped containers — stranding those containers
// unable to ever start again ("network <id> not found").
func (c *Client) PruneNetworks(ctx context.Context) (int, error) {
	list, err := c.cli.NetworkList(ctx, network.ListOptions{Filters: filters.NewArgs(
		filters.Arg("label", "meghify.managed=true"),
	)})
	if err != nil {
		return 0, fmt.Errorf("list networks: %w", err)
	}
	removed := 0
	for _, n := range list {
		inspected, err := c.cli.NetworkInspect(ctx, n.ID, network.InspectOptions{})
		if err != nil {
			continue
		}
		if len(inspected.Containers) > 0 {
			continue
		}
		if err := c.RemoveNetwork(ctx, n.Name); err == nil {
			removed++
		}
	}
	return removed, nil
}

// --- networks ---

// EnsureNetwork creates a bridge network if it does not exist and returns its id.
func (c *Client) EnsureNetwork(ctx context.Context, name string, internal bool) (string, error) {
	args := filters.NewArgs(filters.Arg("name", name))
	list, err := c.cli.NetworkList(ctx, network.ListOptions{Filters: args})
	if err != nil {
		return "", fmt.Errorf("list networks: %w", err)
	}
	for _, n := range list {
		if n.Name == name {
			return n.ID, nil
		}
	}

	resp, err := c.cli.NetworkCreate(ctx, name, network.CreateOptions{
		Driver:   "bridge",
		Internal: internal,
		Labels:   map[string]string{"meghify.managed": "true"},
	})
	if err != nil {
		return "", fmt.Errorf("create network: %w", err)
	}
	if resp.Warning != "" {
		// Warnings are common and non-fatal (overlapping subnets).
		_ = resp.Warning
	}
	return resp.ID, nil
}

// RemoveNetwork deletes a network by name; a missing network is not an error.
func (c *Client) RemoveNetwork(ctx context.Context, name string) error {
	if err := c.cli.NetworkRemove(ctx, name); err != nil {
		if isNotFound(err) {
			return nil
		}
		return fmt.Errorf("remove network: %w", err)
	}
	return nil
}

// EnsureVolume creates a named volume when it does not exist and returns nil.
// Dynamic proxy configuration lives in one: the file a deployment writes
// through the Docker copy API survives proxy recreations, no matter where the
// panel itself runs.
func (c *Client) EnsureVolume(ctx context.Context, name string) error {
	if _, err := c.cli.VolumeInspect(ctx, name); err == nil {
		return nil
	} else if !isNotFound(err) {
		return fmt.Errorf("inspect volume %s: %w", name, err)
	}
	if _, err := c.cli.VolumeCreate(ctx, volume.CreateOptions{
		Name:   name,
		Labels: map[string]string{"meghify.managed": "true"},
	}); err != nil {
		return fmt.Errorf("create volume %s: %w", name, err)
	}
	return nil
}

// VolumeInfo reports whether a named volume exists and where the engine
// keeps it on disk (mountpoint). Used by the database Persistent storage
// section; a missing volume is (false, "", nil), not an error.
func (c *Client) VolumeInfo(ctx context.Context, name string) (bool, string, error) {
	info, err := c.cli.VolumeInspect(ctx, name)
	if err != nil {
		if isNotFound(err) {
			return false, "", nil
		}
		return false, "", fmt.Errorf("inspect volume %s: %w", name, err)
	}
	return true, info.Mountpoint, nil
}

// RemoveVolume deletes a named volume. A missing volume is not an error: the
// caller is usually tearing down an application that may have failed before
// its volume was created.
func (c *Client) RemoveVolume(ctx context.Context, name string) error {
	if err := c.cli.VolumeRemove(ctx, name, true); err != nil {
		if isNotFound(err) {
			return nil
		}
		return fmt.Errorf("remove volume %s: %w", name, err)
	}
	return nil
}

// PurgeComposeProject forcefully removes any remaining containers belonging
// to a Docker Compose project, plus its named volumes and project-scoped
// networks when requested. It is safe to run after `docker compose down -v`
// (or when compose down partially failed/timed out) to guarantee no
// leftovers. The flags mirror the delete dialog's data options: unchecked
// volumes/networks must survive the teardown.
func (c *Client) PurgeComposeProject(ctx context.Context, project string, removeVolumes, removeNetworks bool) error {
	project = strings.TrimSpace(project)
	if project == "" {
		return nil
	}
	var firstErr error
	record := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}

	// 1. Containers labeled with this compose project (including stopped/created).
	if containers, err := c.cli.ContainerList(ctx, container.ListOptions{
		All:     true,
		Filters: filters.NewArgs(filters.Arg("label", "com.docker.compose.project="+project)),
	}); err == nil {
		for _, ctr := range containers {
			if rerr := c.cli.ContainerRemove(ctx, ctr.ID, container.RemoveOptions{
				Force:         true,
				RemoveVolumes: removeVolumes,
			}); rerr != nil && !isNotFound(rerr) {
				record(fmt.Errorf("remove container %s: %w", ctr.ID, rerr))
			}
		}
	} else {
		record(fmt.Errorf("list project containers: %w", err))
	}

	// 2. Named volumes labeled with this project OR prefixed "<project>_".
	if removeVolumes {
		if list, err := c.cli.VolumeList(ctx, volume.ListOptions{}); err == nil {
			prefix := project + "_"
			for _, v := range list.Volumes {
				if v == nil {
					continue
				}
				if v.Labels["com.docker.compose.project"] == project || strings.HasPrefix(v.Name, prefix) {
					if rerr := c.RemoveVolume(ctx, v.Name); rerr != nil {
						record(rerr)
					}
				}
			}
		} else {
			record(fmt.Errorf("list volumes: %w", err))
		}
	}

	// 3. Project-scoped networks (never remove shared or built-in networks).
	if removeNetworks {
		if nets, err := c.cli.NetworkList(ctx, network.ListOptions{
			Filters: filters.NewArgs(filters.Arg("label", "com.docker.compose.project="+project)),
		}); err == nil {
			for _, n := range nets {
				switch n.Name {
				case "bridge", "host", "none", "meghify":
					continue
				}
				if rerr := c.RemoveNetwork(ctx, n.Name); rerr != nil {
					record(rerr)
				}
			}
		} else {
			record(fmt.Errorf("list project networks: %w", err))
		}
	}

	return firstErr
}

// Close releases the underlying HTTP connections.
func (c *Client) Close() error { return c.cli.Close() }

func isNotFound(err error) bool {
	if err == nil {
		return false
	}
	// Daemon wording varies by version ("No such volume", "no such
	// volume", "not found") — match case-insensitively.
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "no such") ||
		strings.Contains(msg, "not found") ||
		strings.Contains(msg, "404")
}
