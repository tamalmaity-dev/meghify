// Package resourceguard protects a host from runaway containers.
//
// The guard is deliberately a backstop, not a replacement for cgroup limits:
// every workload can carry its own CPU and memory ceiling, and those are
// enforced by Docker continuously. The guard adds three layers on top:
//
//   - Sustained-usage detection per workload — applications, databases and
//     compose services. A window only counts as abusive when the metric
//     stayed over threshold for most of the window (or averaged over it):
//     a single dip no longer forgives ten minutes of pegged CPU, and a
//     short spike never fires.
//   - Progressive response. CPU pressure throttles first and stops only if
//     usage stays high through another full window; a throttled workload
//     that calms down gets its saved limit back. Memory pressure stops
//     directly, and a leak detector projects steady growth to the limit
//     and acts before the threshold is crossed.
//   - Host emergencies. Sustained host-memory, host-CPU or host-disk
//     saturation stops the largest offending workload on that server —
//     including the build sandbox, which is otherwise only emergency-
//     eligible — protecting the panel and every other project on the
//     machine. A fast path (98% for 30s) bypasses the slow windows when
//     the host is about to die.
package resourceguard

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/tamalmaity-dev/meghify/internal/db"
	"github.com/tamalmaity-dev/meghify/internal/deploy"
	"github.com/tamalmaity-dev/meghify/internal/docker"
	"github.com/tamalmaity-dev/meghify/internal/realtime"
)

const (
	// A few samples per run are plenty for a self-hosted panel. Keeping the
	// worker count bounded avoids opening a burst of stats streams on a busy
	// engine while still making a 30-second pass practical for dozens of apps.
	sampleWorkers = 4

	// If the panel could not sample a node for this long, a streak is stale and
	// must not fire the moment the engine reconnects.
	metricStaleAfter = 2 * time.Minute

	// A sampling gap longer than this discards a window: the guard cannot
	// claim usage was sustained across a silence it did not observe.
	windowStaleGap = 2 * time.Minute

	// Stop gracefully so applications can flush work before the cgroup dies.
	stopTimeout = 20 * time.Second

	// Memory-leak detection: steady growth is judged over at least this
	// long, from at least half the limit, and only when the current growth
	// rate projects reaching the limit within leakProjectHorizon.
	leakMinWindow        = 2 * time.Minute
	leakProjectHorizon   = 10 * time.Minute
	leakStartShare       = 0.5
	leakMinGrowthShare   = 0.05
	hostCPUMinShare      = 20.0 // %-points of host CPU a host-CPU candidate must hold
	sustainedDutyCeiling = 0.75

	// Fast emergency path: at this host saturation the slow windows are a
	// luxury — act after half a minute instead of minutes.
	fastHostPercent = 98.0
	fastHostWindow  = 30 * time.Second

	// A disk-emergency candidate must be writing at at least this rate;
	// below it the full disk is somebody else's problem (images, cache).
	minDiskWriteRate = 1 << 20 // 1 MiB/s

	// The build sandbox's engine-side identity (see deploy's sandboxName).
	sandboxLogicalName = "buildd"
	sandboxWorkloadID  = "build-sandbox"
	sandboxDisplayName = "build sandbox"
)

// Engine is the subset of the Docker client the guard needs. Keeping it an
// interface makes the action flow testable without a Docker daemon.
type Engine interface {
	ListContainers(ctx context.Context, labelKey, labelValue string) ([]*docker.ContainerInfo, error)
	ListAllContainers(ctx context.Context) ([]*docker.ContainerInfo, error)
	ContainerUsage(ctx context.Context, id string) (*docker.ContainerUsage, error)
	// ContainerStorageSizes returns writable-layer bytes per container ID
	// and on-disk bytes per volume name. The engine walks its stores to
	// answer, so the guard calls it at most once per storage interval.
	ContainerStorageSizes(ctx context.Context) (containers map[string]int64, volumes map[string]int64, err error)
	UpdateContainerResources(ctx context.Context, id string, cpuLimit float64, memoryLimit int64) error
	StopContainer(ctx context.Context, id string, timeout time.Duration) error
}

// ClientResolver returns an engine client for a node. "local" and the empty
// string mean the engine the panel itself runs on.
type ClientResolver func(ctx context.Context, nodeID string) (Engine, error)

// Options wire the guard to the panel's stores and event bus.
type Options struct {
	Store   *db.Store
	Resolve ClientResolver
	Hub     *realtime.Hub
	Logger  *slog.Logger
	Now     func() time.Time
	// OnAction, when set, is called after each recorded guard event
	// (for notifications). Optional.
	OnAction func(event *db.ResourceGuardEvent)
}

// Guard samples managed workloads and applies the saved policy. It keeps
// only in-memory windows; the durable record is the event history.
type Guard struct {
	store    *db.Store
	resolve  ClientResolver
	hub      *realtime.Hub
	logger   *slog.Logger
	now      func() time.Time
	onAction func(event *db.ResourceGuardEvent)

	mu        sync.Mutex
	running   bool
	apps      map[string]*appState // keyed by workload kind/id/container
	cooldowns map[string]*actionTimes
	nodes     map[string]*nodeState

	// lastMetricAt throttles persisting history rows. The guard samples every
	// 10s for enforcement, but charts only need a 30s cadence; cutting the
	// inserts by two thirds keeps the metrics tables (and the database behind
	// them) small with no visible loss on any chart range.
	lastMetricAt time.Time

	// storageByNode caches the last engine storage walk per node. Measuring
	// writable layers and volume sizes (`docker system df` scoped to
	// containers + volumes) is far too expensive for every 30s metric row,
	// so one walk per node is reused for containerStorageInterval.
	storageByNode map[string]*storageSnapshot
}

// storageSnapshot is one engine storage measurement for a node: writable
// layer bytes per container ID and on-disk bytes per volume name.
type storageSnapshot struct {
	at         time.Time
	containers map[string]int64
	volumes    map[string]int64
}

type actionTimes struct {
	cpu    time.Time
	memory time.Time
	disk   time.Time
}

type appState struct {
	ContainerID string
	CPU         sustainedWindow
	Memory      sustainedWindow
	Leak        leakTracker
	// Throttled records that the live container carries a guard-applied CPU
	// cap below the workload's saved limit. It clears on restore, on stop,
	// and when the container is replaced (a fresh container starts from the
	// saved spec).
	Throttled      bool
	ThrottleCores  float64
	LastWriteBytes uint64
	LastWriteTime  time.Time
	LastSeen       time.Time
}

type nodeState struct {
	Memory         sustainedWindow
	CPU            sustainedWindow
	Disk           sustainedWindow
	FastMemory     sustainedWindow
	FastCPU        sustainedWindow
	LastActionMem  time.Time
	LastActionCPU  time.Time
	LastActionDisk time.Time
}

// New builds a guard. A nil logger is replaced with slog.Default; a nil clock
// uses the wall clock. Tests can inject both.
func New(opts Options) *Guard {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return &Guard{
		store:     opts.Store,
		resolve:   opts.Resolve,
		hub:       opts.Hub,
		logger:    logger,
		now:       now,
		onAction:  opts.OnAction,
		apps:      map[string]*appState{},
		cooldowns: map[string]*actionTimes{},
		nodes:     map[string]*nodeState{},
	}
}

// RunScheduled performs one pass with a bounded context. The cron wrapper has
// a 30-second deadline; the guard stops a little earlier so its Docker calls
// fail cleanly rather than being cancelled mid-response.
func (g *Guard) RunScheduled() {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	if err := g.Run(ctx); err != nil {
		g.logger.Warn("resource guard pass failed", "error", err)
	}
}

// Run executes one sampling and enforcement pass. Concurrent invocations are
// coalesced: a slow engine must not stack passes on top of each other.
func (g *Guard) Run(ctx context.Context) error {
	if g == nil || g.store == nil {
		return nil
	}
	g.mu.Lock()
	if g.running {
		g.mu.Unlock()
		return nil
	}
	g.running = true
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		g.running = false
		g.mu.Unlock()
	}()

	settings, err := g.store.ResourceGuard.Settings(ctx)
	if err != nil {
		return err
	}
	if !settings.Enabled {
		g.mu.Lock()
		g.apps = map[string]*appState{}
		g.cooldowns = map[string]*actionTimes{}
		g.nodes = map[string]*nodeState{}
		g.storageByNode = map[string]*storageSnapshot{}
		g.mu.Unlock()
		return nil
	}

	apps, err := g.store.Applications.ListApplications(ctx)
	if err != nil {
		return fmt.Errorf("list applications for resource guard: %w", err)
	}
	databases, err := g.store.Resources.ListDatabases(ctx)
	if err != nil {
		return fmt.Errorf("list databases for resource guard: %w", err)
	}
	services, err := g.store.Resources.ListServices(ctx)
	if err != nil {
		return fmt.Errorf("list services for resource guard: %w", err)
	}
	s3Storages, err := g.store.ObjectStorage.ListS3Storages(ctx)
	if err != nil {
		return fmt.Errorf("list s3 storages for resource guard: %w", err)
	}
	nodes, err := g.store.Nodes.ListNodes(ctx)
	if err != nil {
		return fmt.Errorf("list nodes for resource guard: %w", err)
	}
	if g.resolve == nil {
		return nil
	}

	now := g.now().UTC()
	appsByNode := make(map[string][]*db.Application)
	for _, app := range apps {
		if app != nil {
			appsByNode[normalizeNodeID(app.NodeID)] = append(appsByNode[normalizeNodeID(app.NodeID)], app)
		}
	}
	databasesByNode := make(map[string][]*db.Database)
	for _, database := range databases {
		if database != nil {
			databasesByNode[normalizeNodeID(database.NodeID)] = append(databasesByNode[normalizeNodeID(database.NodeID)], database)
		}
	}
	servicesByNode := make(map[string][]*db.Service)
	for _, service := range services {
		if service != nil {
			servicesByNode[normalizeNodeID(service.NodeID)] = append(servicesByNode[normalizeNodeID(service.NodeID)], service)
		}
	}
	s3ByNode := make(map[string][]*db.S3Storage)
	for _, storage := range s3Storages {
		if storage != nil {
			s3ByNode[normalizeNodeID(storage.NodeID)] = append(s3ByNode[normalizeNodeID(storage.NodeID)], storage)
		}
	}
	needsAllContainers := func(nodeID string) bool {
		if len(servicesByNode[nodeID]) > 0 {
			return true
		}
		for _, app := range appsByNode[nodeID] {
			if app != nil && app.BuildPack == db.BuildCompose {
				return true
			}
		}
		return false
	}

	targets := make([]*target, 0, len(apps)+len(databases)+len(services))
	nodeMetrics := make(map[string]*db.NodeMetrics, len(nodes))
	seenStates := map[string]bool{}
	nodesWithTargets := map[string]bool{}

	for _, node := range nodes {
		if node == nil {
			continue
		}
		nodeID := normalizeNodeID(node.ID)
		nodeApps := appsByNode[nodeID]
		nodeDatabases := databasesByNode[nodeID]
		nodeServices := servicesByNode[nodeID]
		nodeS3Storages := s3ByNode[nodeID]
		// No early continue for workload-free nodes: the build sandbox may
		// still be running (and eating the host) on an otherwise idle node.
		client, err := g.resolve(ctx, nodeID)
		if err != nil || client == nil {
			g.logger.Debug("resource guard: engine unavailable", "node", nodeID, "error", err)
			continue
		}

		metric, err := g.store.Nodes.LatestMetric(ctx, nodeID)
		if err != nil {
			g.logger.Debug("resource guard: metric unavailable", "node", nodeID, "error", err)
		}
		nodeMetrics[nodeID] = metric

		containers, err := client.ListContainers(ctx, "", "")
		if err != nil {
			g.logger.Debug("resource guard: could not list containers", "node", nodeID, "error", err)
			continue
		}
		byName := make(map[string]*docker.ContainerInfo, len(containers))
		for _, container := range containers {
			if container != nil && container.State == "running" {
				byName[container.Name] = container
			}
		}
		nodeMemory := node.MemoryBytes
		if metric != nil && metric.MemTotal > 0 {
			nodeMemory = metric.MemTotal
		}
		base := target{
			node: node, nodeID: nodeID, nodeMemory: nodeMemory, client: client,
		}
		addTarget := func(t *target) {
			targets = append(targets, t)
			seenStates[t.stateKey()] = true
			nodesWithTargets[nodeID] = true
		}

		// Compose stacks (services and compose applications) are created by
		// docker compose, so their containers do not carry the panel's
		// managed label. Fetch the full list only on nodes that have any.
		var allContainers []*docker.ContainerInfo
		if needsAllContainers(nodeID) {
			if all, err := client.ListAllContainers(ctx); err == nil {
				allContainers = all
			} else {
				g.logger.Debug("resource guard: could not list all containers", "node", nodeID, "error", err)
			}
		}
		composeContainers := func(project string) []*docker.ContainerInfo {
			var out []*docker.ContainerInfo
			for _, c := range allContainers {
				if c != nil && c.State == "running" && c.Labels["com.docker.compose.project"] == project {
					out = append(out, c)
				}
			}
			return out
		}

		for _, app := range nodeApps {
			if app == nil {
				continue
			}
			cpuPercent := app.ResourceGuardCPUPercent
			if cpuPercent <= 0 {
				cpuPercent = settings.CPUPercent
			}
			memPercent := app.ResourceGuardMemoryPercent
			if memPercent <= 0 {
				memPercent = settings.MemoryPercent
			}
			cpuAction := effectiveAction(app.ResourceGuardCPUAction, settings.CPUAction)
			memAction := effectiveAction(app.ResourceGuardMemoryAction, settings.MemoryAction)
			if memAction == db.GuardActionThrottle {
				memAction = db.GuardActionNotify
			}
			if memAction == "" {
				memAction = db.GuardActionStop
			}
			policy := policy{
				guardEnabled: app.ResourceGuardEnabled,
				cpuPercent:   cpuPercent, cpuAction: cpuAction,
				memPercent: memPercent, memAction: memAction,
				cpuLimit: app.CPULimit, memoryLimit: app.MemoryLimit,
				deploying: app.Status == db.StatusDeploying,
			}
			appID := app.ID
			onStopped := func(ctx context.Context) error {
				return g.store.Applications.PatchApplicationStatus(ctx, appID, db.StatusStopped)
			}

			if app.BuildPack == db.BuildCompose {
				stack := composeContainers(deploy.ComposeProjectName(app))
				for _, container := range stack {
					t := base
					t.kind, t.id, t.name = db.GuardWorkloadApplication, app.ID, app.Name
					t.container, t.siblings = container, siblingsOf(stack, container)
					t.policy, t.onStopped = policy, onStopped
					addTarget(&t)
				}
				continue
			}
			finalName := docker.ManagedName(deploy.ContainerNameByID(app.ID))
			container := byName[finalName]
			if container == nil {
				continue
			}
			t := base
			t.kind, t.id, t.name = db.GuardWorkloadApplication, app.ID, app.Name
			t.container = container
			t.policy, t.onStopped = policy, onStopped
			addTarget(&t)
		}

		for _, database := range nodeDatabases {
			if database == nil {
				continue
			}
			var container *docker.ContainerInfo
			for _, candidate := range containers {
				if candidate != nil && candidate.State == "running" &&
					candidate.Labels["meghify.database"] == database.ID {
					container = candidate
					break
				}
			}
			if container == nil {
				container = byName[docker.ManagedName("db-"+database.ID)]
			}
			if container == nil {
				continue
			}
			dbID := database.ID
			t := base
			t.kind, t.id, t.name = db.GuardWorkloadDatabase, database.ID, database.Name
			t.container = container
			t.policy = panelPolicy(settings, database.Status == db.StatusDeploying)
			t.onStopped = func(ctx context.Context) error {
				return g.store.Resources.PatchDatabaseStatus(ctx, dbID, db.StatusStopped)
			}
			addTarget(&t)
		}

		for _, storage := range nodeS3Storages {
			if storage == nil {
				continue
			}
			var container *docker.ContainerInfo
			for _, candidate := range containers {
				if candidate != nil && candidate.State == "running" &&
					candidate.Labels["meghify.s3_storage"] == storage.ID {
					container = candidate
					break
				}
			}
			if container == nil {
				container = byName[docker.ManagedName("s3-"+storage.ID)]
			}
			if container == nil {
				continue
			}
			storageID := storage.ID
			t := base
			t.kind, t.id, t.name = db.GuardWorkloadS3Storage, storage.ID, storage.Name
			t.container = container
			t.policy = panelPolicy(settings, storage.Status == db.StatusDeploying)
			t.onStopped = func(ctx context.Context) error {
				return g.store.ObjectStorage.PatchS3StorageStatus(ctx, storageID, db.StatusStopped)
			}
			addTarget(&t)
		}

		for _, service := range nodeServices {
			if service == nil {
				continue
			}
			stack := composeContainers(deploy.ComposeServiceProject(service))
			svcID := service.ID
			for _, container := range stack {
				t := base
				t.kind, t.id, t.name = db.GuardWorkloadService, service.ID, service.Name
				t.container, t.siblings = container, siblingsOf(stack, container)
				t.policy = panelPolicy(settings, service.Status == db.StatusDeploying)
				t.onStopped = func(ctx context.Context) error {
					return g.store.Resources.PatchServiceStatus(ctx, svcID, db.StatusStopped)
				}
				addTarget(&t)
			}
		}

		// The build sandbox: emergency-eligible only. Builds legitimately
		// peg CPU, so it never joins sustained detection; when the host is
		// dying it is disposable (an in-flight build fails and can retry).
		var sandbox *docker.ContainerInfo
		for _, candidate := range containers {
			if candidate != nil && candidate.State == "running" &&
				candidate.Labels["meghify.role"] == "build-sandbox" {
				sandbox = candidate
				break
			}
		}
		if sandbox == nil {
			sandbox = byName[docker.ManagedName(sandboxLogicalName)]
		}
		if sandbox != nil {
			t := base
			t.kind, t.id, t.name = db.GuardWorkloadSandbox, sandboxWorkloadID, sandboxDisplayName
			t.container = sandbox
			t.policy = policy{memPercent: settings.MemoryPercent, memAction: db.GuardActionStop}
			addTarget(&t)
		}
	}

	g.sample(ctx, targets)
	for _, t := range targets {
		if t.usage != nil {
			t.writeRate = g.stateFor(t).observeWrite(now, t.usage.WriteBytes)
		}
	}
	g.recordMetrics(ctx, targets, now)

	targetsByNode := make(map[string][]*target)
	for _, t := range targets {
		targetsByNode[t.nodeID] = append(targetsByNode[t.nodeID], t)
		g.evaluateApp(ctx, settings, t, now)
	}
	g.evaluateHostMemory(ctx, settings, targetsByNode, nodeMetrics, now)
	g.evaluateHostCPU(ctx, settings, targetsByNode, nodeMetrics, now)
	g.evaluateHostDisk(ctx, settings, targetsByNode, nodeMetrics, now)

	g.mu.Lock()
	for key, state := range g.apps {
		if !seenStates[key] && now.Sub(state.LastSeen) > time.Hour {
			delete(g.apps, key)
		}
	}
	for id := range g.nodes {
		if !nodesWithTargets[id] {
			delete(g.nodes, id)
		}
	}
	g.mu.Unlock()
	return nil
}

// policy is the resolved guard configuration for one workload.
type policy struct {
	guardEnabled bool
	cpuPercent   int
	cpuAction    string
	memPercent   int
	memAction    string
	cpuLimit     float64
	memoryLimit  int64
	deploying    bool
}

// panelPolicy is the panel-wide policy applied to workloads without their
// own overrides (databases and services).
func panelPolicy(settings *db.ResourceGuardSettings, deploying bool) policy {
	memAction := effectiveAction("", settings.MemoryAction)
	if memAction == db.GuardActionThrottle {
		memAction = db.GuardActionNotify
	}
	if memAction == "" {
		memAction = db.GuardActionStop
	}
	return policy{
		guardEnabled: true,
		cpuPercent:   settings.CPUPercent, cpuAction: effectiveAction("", settings.CPUAction),
		memPercent: settings.MemoryPercent, memAction: memAction,
		deploying: deploying,
	}
}

// target is one running workload container plus its engine and node facts.
// Compose stacks produce one target per container; siblings are the other
// containers of the same stack, stopped together with this one.
type target struct {
	kind       string
	id         string
	name       string
	nodeID     string
	node       *db.Node
	nodeMemory int64
	client     Engine
	container  *docker.ContainerInfo
	siblings   []*docker.ContainerInfo
	policy
	onStopped func(ctx context.Context) error

	usage     *docker.ContainerUsage
	err       error
	stopped   bool
	writeRate float64 // bytes/sec, from consecutive blkio samples
}

func (t *target) workloadKey() string { return t.kind + "/" + t.id }
func (t *target) stateKey() string    { return t.workloadKey() + "/" + t.container.ID }

// emergencyEligible: host emergencies may stop any guarded workload plus
// the sandbox (which is disposable). A workload whose operator disabled
// the guard is respected even in an emergency; sustained detection
// additionally requires guardEnabled, which the sandbox never sets.
func (t *target) emergencyEligible() bool {
	if t.kind == db.GuardWorkloadSandbox {
		return true
	}
	return t.guardEnabled
}

func siblingsOf(stack []*docker.ContainerInfo, self *docker.ContainerInfo) []*docker.ContainerInfo {
	var out []*docker.ContainerInfo
	for _, c := range stack {
		if c != nil && c != self {
			out = append(out, c)
		}
	}
	return out
}

// containerMetricInterval is how often the guard persists chart samples.
// Enforcement still observes every 10s pass; only the history rows are
// thinned out.
const containerMetricInterval = 30 * time.Second

// containerStorageInterval is how often a node's storage walk (writable
// layers + volume sizes) is refreshed for the Metrics charts. Storage
// changes slowly next to CPU/RAM, and the walk is the expensive part, so
// samples in between reuse the last measurement.
const containerStorageInterval = 5 * time.Minute

// recordMetrics persists this pass's samples for the per-container
// Metrics charts. Best-effort: a failed insert must never break guarding.
func (g *Guard) recordMetrics(ctx context.Context, targets []*target, now time.Time) {
	if len(targets) > 0 && !g.lastMetricAt.IsZero() && now.Sub(g.lastMetricAt) < containerMetricInterval {
		return
	}
	storage := g.storageSnapshots(ctx, targets, now)
	// A volume shared by several containers of one workload must be
	// charged once, or the combined chart would count it per container.
	seenVolumes := map[string]map[string]bool{}
	rows := make([]*db.ContainerMetric, 0, len(targets))
	for _, t := range targets {
		if t.err != nil || t.usage == nil {
			continue
		}
		var storageBytes int64
		if snapshot := storage[t.nodeID]; snapshot != nil {
			storageBytes = snapshot.containers[t.container.ID]
			for _, mount := range t.container.Mounts {
				if mount.Type != "volume" || mount.Name == "" {
					continue
				}
				charged := seenVolumes[t.workloadKey()]
				if charged == nil {
					charged = map[string]bool{}
					seenVolumes[t.workloadKey()] = charged
				}
				if charged[mount.Name] {
					continue
				}
				charged[mount.Name] = true
				storageBytes += snapshot.volumes[mount.Name]
			}
		}
		rows = append(rows, &db.ContainerMetric{
			ID:            db.NewID(),
			WorkloadKind:  t.kind,
			WorkloadID:    t.id,
			WorkloadName:  t.name,
			ContainerID:   t.container.ID,
			ContainerName: t.container.Name,
			NodeID:        t.nodeID,
			CPUPercent:    t.usage.CPUPercent,
			MemoryBytes:   t.usage.MemoryBytes,
			StorageBytes:  storageBytes,
			RecordedAt:    now,
		})
	}
	if err := g.store.ResourceGuard.InsertContainerMetrics(ctx, rows); err != nil {
		g.logger.Debug("resource guard: could not persist container metrics", "error", err)
		return
	}
	if len(rows) > 0 {
		g.lastMetricAt = now
	}
}

// storageSnapshots returns the cached storage measurement per node,
// refreshing any measurement older than containerStorageInterval (or not
// yet taken) with one engine walk. A failed walk keeps the previous
// measurement but still stamps the attempt, so a struggling engine is not
// walked on every guard pass.
func (g *Guard) storageSnapshots(ctx context.Context, targets []*target, now time.Time) map[string]*storageSnapshot {
	out := make(map[string]*storageSnapshot)
	clients := make(map[string]Engine)
	for _, t := range targets {
		if t.client != nil {
			clients[t.nodeID] = t.client
		}
	}

	g.mu.Lock()
	if g.storageByNode == nil {
		g.storageByNode = map[string]*storageSnapshot{}
	}
	for nodeID := range clients {
		if snapshot := g.storageByNode[nodeID]; snapshot != nil && now.Sub(snapshot.at) < containerStorageInterval {
			out[nodeID] = snapshot
		}
	}
	missing := make(map[string]*storageSnapshot, len(clients)-len(out))
	for nodeID := range clients {
		if _, ok := out[nodeID]; !ok {
			missing[nodeID] = g.storageByNode[nodeID]
		}
	}
	g.mu.Unlock()

	for nodeID, previous := range missing {
		snapshot := &storageSnapshot{at: now}
		if previous != nil {
			snapshot.containers, snapshot.volumes = previous.containers, previous.volumes
		}
		measureCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		containers, volumes, err := clients[nodeID].ContainerStorageSizes(measureCtx)
		cancel()
		if err != nil {
			g.logger.Debug("resource guard: storage measurement failed", "node", nodeID, "error", err)
		} else {
			snapshot.containers, snapshot.volumes = containers, volumes
		}
		g.mu.Lock()
		g.storageByNode[nodeID] = snapshot
		g.mu.Unlock()
		out[nodeID] = snapshot
	}
	return out
}

func (g *Guard) sample(ctx context.Context, targets []*target) {
	if len(targets) == 0 {
		return
	}
	sem := make(chan struct{}, sampleWorkers)
	var wg sync.WaitGroup
	for _, item := range targets {
		item := item
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			item.usage, item.err = item.client.ContainerUsage(ctx, item.container.ID)
		}()
	}
	wg.Wait()
}

func (g *Guard) evaluateApp(ctx context.Context, settings *db.ResourceGuardSettings, t *target, now time.Time) {
	state := g.stateFor(t)
	state.LastSeen = now
	if t.kind != db.GuardWorkloadSandbox && !t.guardEnabled {
		state.reset()
		return
	}
	if t.deploying || inGrace(t.container, now, settings.GraceSeconds) {
		state.reset()
		return
	}
	if t.err != nil || t.usage == nil {
		// A failed sample pauses the windows instead of forgiving them: on a
		// saturated host stats are exactly the calls most likely to time
		// out, and resetting here would let the worst offender off the hook.
		// A window still expires on its own after windowStaleGap of silence.
		if t.err != nil {
			g.logger.Debug("resource guard: container stats failed",
				"workload", t.workloadKey(), "container", t.container.ID, "error", t.err)
		}
		return
	}

	if t.kind == db.GuardWorkloadSandbox {
		g.evaluateSandboxMemory(ctx, settings, t, state, now)
		return
	}

	if settings.CPUEnabled {
		threshold := t.cpuPercent
		action := t.cpuAction
		if action == "" {
			action = db.GuardActionNotify
		}
		duration := time.Duration(settings.CPUDurationSeconds) * time.Second
		verdict := state.CPU.observe(now, t.usage.CPUPercent, float64(threshold), duration)
		switch {
		case verdict.Complete && verdict.Over:
			if g.cpuInCooldown(t, now, settings.CooldownSeconds) {
				break
			}
			if state.Throttled {
				// The cap did not relieve the pressure across a whole
				// further window. Escalate: stop the container.
				g.act(ctx, t, state, db.GuardMetricCPU, db.GuardActionStop,
					t.usage.CPUPercent, threshold, settings.CPUDurationSeconds,
					0, 0, 0, verdict.Peak, verdict.Avg, now)
				if t.stopped {
					return
				}
				break
			}
			throttlePercent := settings.CPUThrottlePercent
			if threshold > 0 && throttlePercent >= threshold {
				throttlePercent = threshold / 2
				if throttlePercent < 1 {
					throttlePercent = 1
				}
			}
			cores := throttleCores(t.node.CPUs, throttlePercent, t.cpuLimit)
			g.act(ctx, t, state, db.GuardMetricCPU, action,
				t.usage.CPUPercent, threshold, settings.CPUDurationSeconds,
				0, 0, cores, verdict.Peak, verdict.Avg, now)
			if t.stopped {
				return
			}
		case verdict.Complete && !verdict.Over && state.Throttled:
			g.act(ctx, t, state, db.GuardMetricCPU, db.GuardActionRestore,
				t.usage.CPUPercent, threshold, settings.CPUDurationSeconds,
				0, 0, t.cpuLimit, verdict.Peak, verdict.Avg, now)
		}
	}

	if settings.MemoryEnabled {
		threshold := t.memPercent
		limit := t.memoryLimit
		if limit <= 0 {
			limit = t.nodeMemory
		}
		observed := percentOf(t.usage.MemoryBytes, limit)
		action := t.memAction
		if action == "" {
			action = db.GuardActionStop
		}
		duration := time.Duration(settings.MemoryDurationSeconds) * time.Second
		verdict := state.Memory.observe(now, observed, float64(threshold), duration)
		acted := false
		if verdict.Complete && verdict.Over {
			if !g.memInCooldown(t, now, settings.CooldownSeconds) {
				g.act(ctx, t, state, db.GuardMetricMemory, action,
					observed, threshold, settings.MemoryDurationSeconds,
					t.usage.MemoryBytes, limit, 0, verdict.Peak, verdict.Avg, now)
				acted = true
			}
		}
		if t.stopped {
			return
		}
		// Leak trend: steady growth projected to reach the limit soon acts
		// before the percentage threshold is crossed — by the time a slow
		// leak crosses the threshold and waits out its sustained window,
		// the kernel OOM killer may already have chosen a victim.
		if !acted && state.Leak.observe(now, t.usage.MemoryBytes, limit) {
			state.Leak.reset()
			if !g.memInCooldown(t, now, settings.CooldownSeconds) {
				g.act(ctx, t, state, db.GuardMetricMemoryGrowth, action,
					observed, threshold, settings.MemoryDurationSeconds,
					t.usage.MemoryBytes, limit, 0, observed, observed, now)
			}
		}
	}
}

// evaluateSandboxMemory is the sandbox's only sustained check: its memory
// against its own cgroup limit (builds legitimately peg CPU, and the cgroup
// already caps both; a sandbox pinned at its memory ceiling for a whole
// window is wedged, not building).
func (g *Guard) evaluateSandboxMemory(ctx context.Context, settings *db.ResourceGuardSettings, t *target, state *appState, now time.Time) {
	if !settings.MemoryEnabled || t.usage.MemoryLimit <= 0 {
		return
	}
	threshold := settings.MemoryPercent
	if threshold <= 0 {
		return
	}
	limit := t.usage.MemoryLimit
	observed := percentOf(t.usage.MemoryBytes, limit)
	duration := time.Duration(settings.MemoryDurationSeconds) * time.Second
	verdict := state.Memory.observe(now, observed, float64(threshold), duration)
	if verdict.Complete && verdict.Over && !g.memInCooldown(t, now, settings.CooldownSeconds) {
		g.act(ctx, t, state, db.GuardMetricMemory, db.GuardActionStop,
			observed, threshold, settings.MemoryDurationSeconds,
			t.usage.MemoryBytes, limit, 0, verdict.Peak, verdict.Avg, now)
	}
}

func (g *Guard) evaluateHostMemory(
	ctx context.Context,
	settings *db.ResourceGuardSettings,
	targetsByNode map[string][]*target,
	nodeMetrics map[string]*db.NodeMetrics,
	now time.Time,
) {
	if !settings.HostMemoryEnabled {
		return
	}
	for nodeID, targets := range targetsByNode {
		metric := nodeMetrics[nodeID]
		if metric == nil || metric.MemTotal <= 0 {
			continue
		}
		state := g.nodeStateFor(nodeID)
		if now.Sub(metric.RecordedAt) > metricStaleAfter {
			state.Memory.reset()
			state.FastMemory.reset()
			continue
		}
		hostPercent := percentOf(metric.MemUsed, metric.MemTotal)
		fast := state.FastMemory.observe(now, hostPercent, fastHostPercent, fastHostWindow)
		duration := time.Duration(settings.HostMemoryDurationSecs) * time.Second
		slow := state.Memory.observe(now, hostPercent, float64(settings.HostMemoryPercent), duration)

		if fast.Complete && fast.Over {
			// Imminent host death: bypass node/candidate cooldowns.
			if candidate := largestMemory(targets, now, settings.GraceSeconds); candidate != nil {
				g.act(ctx, candidate, g.stateFor(candidate), db.GuardMetricHostMemory,
					db.GuardActionStop, hostPercent, int(fastHostPercent),
					int(fastHostWindow.Seconds()), candidate.usage.MemoryBytes, metric.MemTotal,
					0, fast.Peak, fast.Avg, now)
				state.LastActionMem = now
			}
			continue
		}
		if !slow.Complete || !slow.Over {
			continue
		}
		if g.inCooldown(state.LastActionMem, now, settings.CooldownSeconds) {
			continue
		}
		candidate := largestMemory(targets, now, settings.GraceSeconds)
		if candidate == nil {
			continue
		}
		if g.memInCooldown(candidate, now, settings.CooldownSeconds) {
			continue
		}
		g.act(ctx, candidate, g.stateFor(candidate), db.GuardMetricHostMemory,
			db.GuardActionStop, hostPercent, settings.HostMemoryPercent,
			settings.HostMemoryDurationSecs, candidate.usage.MemoryBytes, metric.MemTotal,
			0, slow.Peak, slow.Avg, now)
		state.LastActionMem = now
	}
}

func (g *Guard) evaluateHostCPU(
	ctx context.Context,
	settings *db.ResourceGuardSettings,
	targetsByNode map[string][]*target,
	nodeMetrics map[string]*db.NodeMetrics,
	now time.Time,
) {
	if !settings.HostCPUEnabled {
		return
	}
	for nodeID, targets := range targetsByNode {
		metric := nodeMetrics[nodeID]
		if metric == nil || metric.MemTotal <= 0 {
			continue
		}
		state := g.nodeStateFor(nodeID)
		if now.Sub(metric.RecordedAt) > metricStaleAfter {
			state.CPU.reset()
			state.FastCPU.reset()
			continue
		}
		fast := state.FastCPU.observe(now, metric.CPUPercent, fastHostPercent, fastHostWindow)
		duration := time.Duration(settings.HostCPUDurationSecs) * time.Second
		slow := state.CPU.observe(now, metric.CPUPercent, float64(settings.HostCPUPercent), duration)

		if fast.Complete && fast.Over {
			if candidate := largestCPU(targets, now, settings.GraceSeconds); candidate != nil {
				g.act(ctx, candidate, g.stateFor(candidate), db.GuardMetricHostCPU,
					db.GuardActionStop, metric.CPUPercent, int(fastHostPercent),
					int(fastHostWindow.Seconds()), 0, 0, 0, fast.Peak, fast.Avg, now)
				state.LastActionCPU = now
			}
			continue
		}
		if !slow.Complete || !slow.Over {
			continue
		}
		if g.inCooldown(state.LastActionCPU, now, settings.CooldownSeconds) {
			continue
		}
		candidate := largestCPU(targets, now, settings.GraceSeconds)
		if candidate == nil {
			// Host CPU is saturated but no single protected workload
			// dominates it. Stopping an innocent workload would not help.
			continue
		}
		if g.cpuInCooldown(candidate, now, settings.CooldownSeconds) {
			continue
		}
		g.act(ctx, candidate, g.stateFor(candidate), db.GuardMetricHostCPU,
			db.GuardActionStop, metric.CPUPercent, settings.HostCPUPercent,
			settings.HostCPUDurationSecs, 0, 0, 0, slow.Peak, slow.Avg, now)
		state.LastActionCPU = now
	}
}

func (g *Guard) evaluateHostDisk(
	ctx context.Context,
	settings *db.ResourceGuardSettings,
	targetsByNode map[string][]*target,
	nodeMetrics map[string]*db.NodeMetrics,
	now time.Time,
) {
	if !settings.HostDiskEnabled {
		return
	}
	for nodeID, targets := range targetsByNode {
		metric := nodeMetrics[nodeID]
		if metric == nil || metric.DiskTotal <= 0 {
			continue
		}
		state := g.nodeStateFor(nodeID)
		if now.Sub(metric.RecordedAt) > metricStaleAfter {
			state.Disk.reset()
			continue
		}
		hostPercent := percentOf(metric.DiskUsed, metric.DiskTotal)
		duration := time.Duration(settings.HostDiskDurationSecs) * time.Second
		verdict := state.Disk.observe(now, hostPercent, float64(settings.HostDiskPercent), duration)
		if !verdict.Complete || !verdict.Over {
			continue
		}
		if g.inCooldown(state.LastActionDisk, now, settings.CooldownSeconds) {
			continue
		}
		candidate := largestDiskWriter(targets, now, settings.GraceSeconds)
		if candidate == nil {
			// Disk is full but no protected workload is writing hard;
			// images/cache cleanup is the fix, not a victim stop.
			continue
		}
		if g.diskInCooldown(candidate, now, settings.CooldownSeconds) {
			continue
		}
		g.act(ctx, candidate, g.stateFor(candidate), db.GuardMetricHostDisk,
			db.GuardActionStop, hostPercent, settings.HostDiskPercent,
			settings.HostDiskDurationSecs, 0, metric.DiskTotal, 0, verdict.Peak, verdict.Avg, now)
		state.LastActionDisk = now
	}
}

func (g *Guard) act(
	ctx context.Context,
	t *target,
	state *appState,
	metric, action string,
	observed float64,
	threshold, durationSeconds int,
	usageBytes, limitBytes int64,
	cores float64,
	peak, avg float64,
	now time.Time,
) {
	g.markAction(t, metric, now)
	event := &db.ResourceGuardEvent{
		ID:               db.NewID(),
		ApplicationID:    t.id,
		ApplicationName:  t.name,
		WorkloadKind:     t.kind,
		NodeID:           t.nodeID,
		ContainerID:      t.container.ID,
		ContainerName:    t.container.Name,
		Metric:           metric,
		Action:           action,
		Status:           db.GuardStatusSuccess,
		ObservedPercent:  round1(observed),
		ThresholdPercent: threshold,
		DurationSeconds:  durationSeconds,
		UsageBytes:       usageBytes,
		LimitBytes:       limitBytes,
		CreatedAt:        now,
	}

	switch action {
	case db.GuardActionNotify:
		event.Message = notifyMessage(metric, observed, threshold, durationSeconds, limitBytes, peak, avg)
	case db.GuardActionRestore:
		if !state.Throttled {
			return
		}
		if err := t.client.UpdateContainerResources(ctx, t.container.ID, t.cpuLimit, t.memoryLimit); err != nil {
			event.Status = db.GuardStatusFailed
			event.Error = err.Error()
			event.Message = fmt.Sprintf("CPU stayed below %d%% for %s; restoring the saved CPU limit failed (still capped at %.2f cores)",
				threshold, humanDuration(durationSeconds), state.ThrottleCores)
			break
		}
		previous := state.ThrottleCores
		state.Throttled = false
		state.ThrottleCores = 0
		event.Message = fmt.Sprintf("CPU stayed below %d%% of host capacity for %s; restored the saved CPU limit (was capped at %.2f cores)",
			threshold, humanDuration(durationSeconds), previous)
	case db.GuardActionThrottle:
		if state.Throttled {
			return
		}
		if cores <= 0 {
			event.Status = db.GuardStatusFailed
			event.Error = "calculated throttle limit is zero"
			event.Message = notifyMessage(metric, observed, threshold, durationSeconds, limitBytes, peak, avg)
			break
		}
		if err := t.client.UpdateContainerResources(ctx, t.container.ID, cores, t.memoryLimit); err != nil {
			event.Status = db.GuardStatusFailed
			event.Error = err.Error()
			event.Message = fmt.Sprintf("CPU stayed above %d%% for %s; throttling failed",
				threshold, humanDuration(durationSeconds))
			break
		}
		state.Throttled = true
		state.ThrottleCores = cores
		event.Message = fmt.Sprintf("CPU stayed above %d%% of host capacity for %s%s; capped at %.2f CPU",
			threshold, humanDuration(durationSeconds), windowStatsSuffix(peak, avg), cores)
	case db.GuardActionStop:
		wasThrottled := state.Throttled
		primaryErr := t.client.StopContainer(ctx, t.container.ID, stopTimeout)
		stoppedAny := primaryErr == nil
		var stopErrs []string
		if primaryErr != nil {
			stopErrs = append(stopErrs, primaryErr.Error())
		}
		for _, sibling := range t.siblings {
			if err := t.client.StopContainer(ctx, sibling.ID, stopTimeout); err == nil {
				stoppedAny = true
			} else {
				stopErrs = append(stopErrs, err.Error())
			}
		}
		if primaryErr == nil {
			t.stopped = true
		}
		state.Throttled = false
		state.ThrottleCores = 0
		state.CPU.reset()
		state.Memory.reset()
		state.Leak.reset()
		if stoppedAny {
			if t.onStopped != nil {
				if err := t.onStopped(ctx); err != nil {
					g.logger.Warn("resource guard: workload stopped but status update failed",
						"workload", t.workloadKey(), "error", err)
				}
			}
		}
		if !stoppedAny {
			event.Status = db.GuardStatusFailed
			event.Error = strings.Join(stopErrs, "; ")
			event.Message = fmt.Sprintf("%s threshold exceeded; stopping the container failed",
				metricLabel(metric))
			break
		}
		if wasThrottled && metric == db.GuardMetricCPU {
			event.Message = fmt.Sprintf("CPU stayed above %d%% for %s even after throttling%s; container stopped",
				threshold, humanDuration(durationSeconds), windowStatsSuffix(peak, avg))
		} else {
			event.Message = stopMessage(metric, observed, threshold, durationSeconds, t.name, usageBytes, peak, avg, t.writeRate)
		}
		if primaryErr != nil {
			event.Message += " (primary container stop failed; stack siblings were stopped)"
		}
	default:
		return
	}

	if err := g.store.ResourceGuard.AddEvent(ctx, event); err != nil {
		g.logger.Warn("resource guard: could not record event", "workload", t.workloadKey(), "error", err)
	}
	if g.onAction != nil {
		g.onAction(event)
	}
	level := slog.LevelInfo
	if event.Status == db.GuardStatusFailed {
		level = slog.LevelWarn
	}
	g.logger.Log(ctx, level, "resource guard action",
		"workload", t.workloadKey(),
		"container", t.container.ID,
		"metric", metric,
		"action", action,
		"status", event.Status,
		"observed", event.ObservedPercent,
		"error", event.Error)
	if g.hub != nil && t.kind == db.GuardWorkloadApplication {
		payload := map[string]any{
			"applicationId":   t.id,
			"event":           "resource_guard",
			"metric":          metric,
			"action":          action,
			"status":          event.Status,
			"observedPercent": event.ObservedPercent,
			"message":         event.Message,
			"at":              now,
		}
		if action == db.GuardActionStop && event.Status == db.GuardStatusSuccess {
			payload["applicationStatus"] = db.StatusStopped
		}
		g.hub.BroadcastApplication(t.id, payload)
	}
}

// markAction stamps the per-family cooldown clock for the workload. CPU,
// memory and disk actions cool down independently: a CPU notification must
// never delay a needed memory stop (or vice versa).
func (g *Guard) markAction(t *target, metric string, now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	times := g.cooldowns[t.workloadKey()]
	if times == nil {
		times = &actionTimes{}
		g.cooldowns[t.workloadKey()] = times
	}
	switch metric {
	case db.GuardMetricCPU, db.GuardMetricHostCPU:
		times.cpu = now
	case db.GuardMetricMemory, db.GuardMetricMemoryGrowth, db.GuardMetricHostMemory:
		times.memory = now
	case db.GuardMetricHostDisk:
		times.disk = now
	}
}

func (g *Guard) cooldownFor(t *target) *actionTimes {
	g.mu.Lock()
	defer g.mu.Unlock()
	if times := g.cooldowns[t.workloadKey()]; times != nil {
		return times
	}
	return &actionTimes{}
}

func (g *Guard) cpuInCooldown(t *target, now time.Time, seconds int) bool {
	return g.inCooldown(g.cooldownFor(t).cpu, now, seconds)
}

func (g *Guard) memInCooldown(t *target, now time.Time, seconds int) bool {
	return g.inCooldown(g.cooldownFor(t).memory, now, seconds)
}

func (g *Guard) diskInCooldown(t *target, now time.Time, seconds int) bool {
	return g.inCooldown(g.cooldownFor(t).disk, now, seconds)
}

// ResetApplication clears the in-memory window and throttle state for one
// application. The API calls this when saved CPU/memory limits are applied or
// the per-application guard policy changes, so the next pass evaluates the new
// configuration from a clean slate.
func (g *Guard) ResetApplication(appID string) {
	if g == nil || appID == "" {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	prefix := db.GuardWorkloadApplication + "/" + appID + "/"
	for key := range g.apps {
		if strings.HasPrefix(key, prefix) {
			delete(g.apps, key)
		}
	}
	delete(g.cooldowns, db.GuardWorkloadApplication+"/"+appID)
}

// ResetAll clears every window after the panel-wide policy changes.
func (g *Guard) ResetAll() {
	if g == nil {
		return
	}
	g.mu.Lock()
	g.apps = map[string]*appState{}
	g.cooldowns = map[string]*actionTimes{}
	g.nodes = map[string]*nodeState{}
	g.storageByNode = map[string]*storageSnapshot{}
	g.mu.Unlock()
}

func (g *Guard) stateFor(t *target) *appState {
	g.mu.Lock()
	defer g.mu.Unlock()
	key := t.stateKey()
	state := g.apps[key]
	if state == nil || state.ContainerID != t.container.ID {
		state = &appState{ContainerID: t.container.ID}
		g.apps[key] = state
	}
	return state
}

func (g *Guard) nodeStateFor(nodeID string) *nodeState {
	g.mu.Lock()
	defer g.mu.Unlock()
	state := g.nodes[nodeID]
	if state == nil {
		state = &nodeState{}
		g.nodes[nodeID] = state
	}
	return state
}

func (s *appState) reset() {
	s.CPU.reset()
	s.Memory.reset()
	s.Leak.reset()
}

// observeWrite derives the container's recent disk-write rate (bytes/sec)
// from consecutive cumulative blkio counters. The first sample (or a counter
// reset after container recreation) only establishes the baseline.
func (s *appState) observeWrite(now time.Time, cumulative uint64) float64 {
	if s.LastWriteTime.IsZero() || cumulative < s.LastWriteBytes {
		s.LastWriteBytes = cumulative
		s.LastWriteTime = now
		return 0
	}
	dt := now.Sub(s.LastWriteTime).Seconds()
	previous := s.LastWriteBytes
	s.LastWriteBytes = cumulative
	s.LastWriteTime = now
	if dt <= 0 || cumulative <= previous {
		return 0
	}
	return float64(cumulative-previous) / dt
}

func (g *Guard) inCooldown(last, now time.Time, seconds int) bool {
	if last.IsZero() || seconds <= 0 {
		return false
	}
	return now.Sub(last) < time.Duration(seconds)*time.Second
}

// windowVerdict is the outcome of one completed sustained-usage window.
type windowVerdict struct {
	Complete bool
	Over     bool
	Peak     float64
	Avg      float64
	Duty     float64 // share of window time at/above threshold
}

// sustainedWindow judges usage over a rolling fixed-length window. Unlike a
// consecutive-sample streak, one dip below threshold does not forgive the
// whole window: the window completes when its duration elapses and counts
// as over when at least 75% of its time was at/above threshold, or its
// time-weighted average reached the threshold. A completed window (over or
// calm) resets immediately, so repeated abuse re-fires window after window
// (subject to cooldown) — that is what lets a throttle escalate to a stop.
// Windows also expire after windowStaleGap of missing samples.
type sustainedWindow struct {
	since    time.Time
	last     time.Time
	prev     float64
	started  bool
	samples  int
	total    time.Duration
	over     time.Duration
	peak     float64
	weighted float64 // sum(value * dtSeconds)
}

func (w *sustainedWindow) reset() { *w = sustainedWindow{} }

func (w *sustainedWindow) start(now time.Time, value float64) {
	w.since = now
	w.last = now
	w.prev = value
	w.started = true
	w.samples = 1
	w.peak = value
}

func (w *sustainedWindow) observe(now time.Time, value, threshold float64, duration time.Duration) windowVerdict {
	if !w.started || now.Sub(w.last) > windowStaleGap {
		w.reset()
		w.start(now, value)
		if duration <= 0 {
			return windowVerdict{Complete: true, Over: value >= threshold, Peak: value, Avg: value}
		}
		return windowVerdict{}
	}
	dt := now.Sub(w.last)
	if dt < 0 {
		dt = 0
	}
	w.total += dt
	if w.prev >= threshold {
		w.over += dt
	}
	w.weighted += w.prev * dt.Seconds()
	if value > w.peak {
		w.peak = value
	}
	w.samples++
	w.last = now
	w.prev = value

	if duration > 0 && (now.Sub(w.since) < duration || w.total < duration*4/5 || w.samples < 2) {
		return windowVerdict{}
	}
	avg := value
	duty := 0.0
	if w.total > 0 {
		avg = w.weighted / w.total.Seconds()
		duty = float64(w.over) / float64(w.total)
	} else if value >= threshold {
		duty = 1
	}
	verdict := windowVerdict{
		Complete: true,
		Over:     duty >= sustainedDutyCeiling || avg >= threshold,
		Peak:     w.peak,
		Avg:      avg,
		Duty:     duty,
	}
	w.reset()
	w.start(now, value)
	return verdict
}

// leakTracker watches for steady memory growth. It keeps a baseline (the
// lowest reading since the window opened) and the peak; a material drop
// (e.g. a GC cycle freeing most of the growth) restarts the window.
type leakTracker struct {
	start    time.Time
	baseline int64
	peak     int64
	last     int64
}

func (l *leakTracker) reset() { *l = leakTracker{} }

func (l *leakTracker) observe(now time.Time, bytes, limit int64) bool {
	if l.start.IsZero() || limit <= 0 {
		l.start = now
		l.baseline = bytes
		l.peak = bytes
		l.last = bytes
		return false
	}
	l.last = bytes
	if bytes < l.baseline {
		l.baseline = bytes
	}
	if bytes > l.peak {
		l.peak = bytes
	}
	if l.peak > l.baseline && bytes <= l.baseline+(l.peak-l.baseline)/4 {
		l.start = now
		l.baseline = bytes
		l.peak = bytes
		return false
	}
	elapsed := now.Sub(l.start)
	if elapsed < leakMinWindow {
		return false
	}
	growth := l.peak - l.baseline
	if float64(growth) < float64(limit)*leakMinGrowthShare {
		return false
	}
	if float64(l.last) < float64(limit)*leakStartShare {
		return false
	}
	rate := float64(growth) / elapsed.Seconds()
	if rate <= 0 {
		return false
	}
	remaining := float64(limit - l.peak)
	if remaining < 0 {
		remaining = 0
	}
	return time.Duration(remaining/rate*float64(time.Second)) <= leakProjectHorizon
}

func effectiveAction(override, fallback string) string {
	switch override {
	case db.GuardActionNotify, db.GuardActionThrottle, db.GuardActionStop:
		return override
	}
	switch fallback {
	case db.GuardActionNotify, db.GuardActionThrottle, db.GuardActionStop:
		return fallback
	}
	return db.GuardActionNotify
}

func throttleCores(hostCPUs, throttlePercent int, appLimit float64) float64 {
	if hostCPUs <= 0 {
		hostCPUs = 1
	}
	if throttlePercent <= 0 {
		throttlePercent = 50
	}
	cores := float64(hostCPUs) * float64(throttlePercent) / 100
	if cores < 0.05 {
		cores = 0.05
	}
	if appLimit > 0 && appLimit < cores {
		// Preserve an already tighter application limit exactly instead of
		// rounding a small value down to zero (which Docker would treat as
		// "unlimited").
		if appLimit < 0.001 {
			return 0.001
		}
		return appLimit
	}
	return math.Round(cores*100) / 100
}

func eligible(t *target, now time.Time, graceSeconds int) bool {
	if t == nil || t.stopped || t.deploying || !t.emergencyEligible() || t.usage == nil {
		return false
	}
	return !inGrace(t.container, now, graceSeconds)
}

func largestMemory(targets []*target, now time.Time, graceSeconds int) *target {
	candidates := make([]*target, 0, len(targets))
	for _, t := range targets {
		if !eligible(t, now, graceSeconds) || t.usage.MemoryBytes <= 0 {
			continue
		}
		candidates = append(candidates, t)
	}
	sort.Slice(candidates, func(i, j int) bool {
		return candidates[i].usage.MemoryBytes > candidates[j].usage.MemoryBytes
	})
	if len(candidates) == 0 {
		return nil
	}
	return candidates[0]
}

// largestCPU picks the protected workload holding the most host CPU. A
// candidate must hold at least hostCPUMinShare percentage points of the
// host; below that, host saturation is not this workload's fault alone.
func largestCPU(targets []*target, now time.Time, graceSeconds int) *target {
	var best *target
	for _, t := range targets {
		if !eligible(t, now, graceSeconds) || t.usage.CPUPercent < hostCPUMinShare {
			continue
		}
		if best == nil || t.usage.CPUPercent > best.usage.CPUPercent {
			best = t
		}
	}
	return best
}

// largestDiskWriter picks the workload writing hardest to disk right now.
func largestDiskWriter(targets []*target, now time.Time, graceSeconds int) *target {
	var best *target
	for _, t := range targets {
		if !eligible(t, now, graceSeconds) || t.writeRate < minDiskWriteRate {
			continue
		}
		if best == nil || t.writeRate > best.writeRate {
			best = t
		}
	}
	return best
}

func inGrace(container *docker.ContainerInfo, now time.Time, graceSeconds int) bool {
	if graceSeconds <= 0 || container == nil || container.Created <= 0 {
		return false
	}
	created := time.Unix(container.Created, 0)
	return now.Sub(created) < time.Duration(graceSeconds)*time.Second
}

func normalizeNodeID(nodeID string) string {
	if nodeID == "" || nodeID == "local" {
		return db.LocalNodeID
	}
	return nodeID
}

func percentOf(value, total int64) float64 {
	if total <= 0 || value <= 0 {
		return 0
	}
	return float64(value) / float64(total) * 100
}

func round1(value float64) float64 {
	return math.Round(value*10) / 10
}

func metricLabel(metric string) string {
	switch metric {
	case db.GuardMetricCPU:
		return "CPU"
	case db.GuardMetricHostMemory:
		return "Host memory"
	case db.GuardMetricHostCPU:
		return "Host CPU"
	case db.GuardMetricHostDisk:
		return "Host disk"
	case db.GuardMetricMemoryGrowth:
		return "Memory growth"
	default:
		return "Memory"
	}
}

func windowStatsSuffix(peak, avg float64) string {
	if peak <= 0 {
		return ""
	}
	return fmt.Sprintf(" (peak %.1f%%, average %.1f%%)", peak, avg)
}

func notifyMessage(metric string, observed float64, threshold, durationSeconds int, limitBytes int64, peak, avg float64) string {
	suffix := windowStatsSuffix(peak, avg)
	switch metric {
	case db.GuardMetricCPU:
		return fmt.Sprintf("CPU stayed above %d%% of host capacity for %s (observed %.1f%%)%s",
			threshold, humanDuration(durationSeconds), observed, suffix)
	case db.GuardMetricHostMemory:
		return fmt.Sprintf("Host memory stayed above %d%% for %s (observed %.1f%%)%s",
			threshold, humanDuration(durationSeconds), observed, suffix)
	case db.GuardMetricHostCPU:
		return fmt.Sprintf("Host CPU stayed above %d%% for %s (observed %.1f%%)%s",
			threshold, humanDuration(durationSeconds), observed, suffix)
	case db.GuardMetricMemoryGrowth:
		return fmt.Sprintf("Memory is growing steadily toward its limit (%s limit); acted before the %d%% threshold (observed %.1f%%)%s",
			formatBytes(limitBytes), threshold, observed, suffix)
	default:
		if limitBytes > 0 {
			return fmt.Sprintf("Memory stayed above %d%% of the %s limit for %s (observed %.1f%%)%s",
				threshold, formatBytes(limitBytes), humanDuration(durationSeconds), observed, suffix)
		}
		return fmt.Sprintf("Memory stayed above %d%% for %s (observed %.1f%%)%s",
			threshold, humanDuration(durationSeconds), observed, suffix)
	}
}

func stopMessage(metric string, observed float64, threshold, durationSeconds int, name string, usageBytes int64, peak, avg float64, writeRate float64) string {
	suffix := windowStatsSuffix(peak, avg)
	switch metric {
	case db.GuardMetricHostMemory:
		return fmt.Sprintf("Host memory stayed above %d%% for %s%s; stopped %s (using %s)",
			threshold, humanDuration(durationSeconds), suffix, name, formatBytes(usageBytes))
	case db.GuardMetricHostCPU:
		return fmt.Sprintf("Host CPU stayed above %d%% for %s%s; stopped %s (using %.1f%% of host CPU)",
			threshold, humanDuration(durationSeconds), suffix, name, observed)
	case db.GuardMetricHostDisk:
		return fmt.Sprintf("Host disk stayed above %d%% full for %s%s; stopped %s (writing %.1f MB/s)",
			threshold, humanDuration(durationSeconds), suffix, name, writeRate/float64(1<<20))
	case db.GuardMetricMemoryGrowth:
		return fmt.Sprintf("Memory was growing steadily toward its limit and projected to fill it soon (observed %.1f%%); container stopped",
			observed)
	default:
		return fmt.Sprintf("%s stayed above %d%% for %s (observed %.1f%%)%s; container stopped",
			metricLabel(metric), threshold, humanDuration(durationSeconds), observed, suffix)
	}
}

func humanDuration(seconds int) string {
	if seconds <= 0 {
		return "a sustained period"
	}
	if seconds%3600 == 0 {
		hours := seconds / 3600
		if hours == 1 {
			return "1 hour"
		}
		return fmt.Sprintf("%d hours", hours)
	}
	if seconds%60 == 0 {
		minutes := seconds / 60
		if minutes == 1 {
			return "1 minute"
		}
		return fmt.Sprintf("%d minutes", minutes)
	}
	return fmt.Sprintf("%d seconds", seconds)
}

func formatBytes(bytes int64) string {
	if bytes <= 0 {
		return "0 B"
	}
	const (
		kib = 1024
		mib = 1024 * kib
		gib = 1024 * mib
	)
	switch {
	case bytes >= gib:
		return fmt.Sprintf("%.1f GB", float64(bytes)/gib)
	case bytes >= mib:
		return fmt.Sprintf("%.1f MB", float64(bytes)/mib)
	case bytes >= kib:
		return fmt.Sprintf("%.1f KB", float64(bytes)/kib)
	default:
		return fmt.Sprintf("%d B", bytes)
	}
}
