package resourceguard

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/tamalmaity-dev/meghify/internal/config"
	"github.com/tamalmaity-dev/meghify/internal/db"
	"github.com/tamalmaity-dev/meghify/internal/deploy"
	"github.com/tamalmaity-dev/meghify/internal/docker"
)

type fakeEngine struct {
	containers    []*docker.ContainerInfo
	allContainers []*docker.ContainerInfo
	usage         *docker.ContainerUsage
	usageByID     map[string]*docker.ContainerUsage
	usageErr      error
	storageSizes  map[string]int64
	volumeSizes   map[string]int64
	storageCalls  int
	stopped       bool
	stoppedIDs    []string
	updated       bool
	cpu           float64
	memory        int64
	updates       []struct {
		cpu    float64
		memory int64
	}
}

func (f *fakeEngine) ListContainers(context.Context, string, string) ([]*docker.ContainerInfo, error) {
	return f.containers, nil
}

func (f *fakeEngine) ListAllContainers(context.Context) ([]*docker.ContainerInfo, error) {
	if f.allContainers != nil {
		return f.allContainers, nil
	}
	return f.containers, nil
}

func (f *fakeEngine) ContainerUsage(_ context.Context, id string) (*docker.ContainerUsage, error) {
	if f.usageErr != nil {
		return nil, f.usageErr
	}
	if f.usageByID != nil {
		if usage, ok := f.usageByID[id]; ok {
			return usage, nil
		}
	}
	return f.usage, nil
}

func (f *fakeEngine) ContainerStorageSizes(context.Context) (map[string]int64, map[string]int64, error) {
	f.storageCalls++
	return f.storageSizes, f.volumeSizes, nil
}

func (f *fakeEngine) UpdateContainerResources(_ context.Context, _ string, cpuLimit float64, memoryLimit int64) error {
	f.updated = true
	f.cpu = cpuLimit
	f.memory = memoryLimit
	f.updates = append(f.updates, struct {
		cpu    float64
		memory int64
	}{cpuLimit, memoryLimit})
	return nil
}

func (f *fakeEngine) StopContainer(_ context.Context, id string, _ time.Duration) error {
	f.stopped = true
	f.stoppedIDs = append(f.stoppedIDs, id)
	return nil
}

func guardTestApp(t *testing.T, store *db.Store, memoryLimit int64) *db.Application {
	t.Helper()
	ctx := context.Background()
	project := &db.Project{ID: db.NewID(), Name: "guard"}
	if err := store.Projects.CreateProject(ctx, project); err != nil {
		t.Fatalf("project: %v", err)
	}
	env := &db.Environment{ID: db.NewID(), ProjectID: project.ID, Name: "production"}
	if err := store.Projects.CreateEnvironment(ctx, env); err != nil {
		t.Fatalf("environment: %v", err)
	}
	app := &db.Application{
		ID:                   db.NewID(),
		EnvironmentID:        env.ID,
		Name:                 "worker",
		Port:                 3000,
		Status:               db.StatusRunning,
		MemoryLimit:          memoryLimit,
		ResourceGuardEnabled: true,
	}
	if err := store.Applications.CreateApplication(ctx, app); err != nil {
		t.Fatalf("application: %v", err)
	}
	return app
}

func guardTestStore(t *testing.T) *db.Store {
	t.Helper()
	handle, err := db.OpenPath("file:" + t.TempDir() + "/guard.db?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = handle.Close() })
	store := db.OpenStore(handle)
	ctx := context.Background()
	if err := store.Nodes.EnsureLocalNode(ctx); err != nil {
		t.Fatalf("local node: %v", err)
	}
	if err := store.Nodes.UpdateLocalNodeFacts(ctx, "", "", "", "", 4, 8<<30, nil); err != nil {
		t.Fatalf("node facts: %v", err)
	}
	if err := store.Nodes.InsertMetric(ctx, &db.NodeMetrics{
		ID:         db.NewID(),
		NodeID:     db.LocalNodeID,
		MemUsed:    1 << 30,
		MemTotal:   8 << 30,
		RecordedAt: time.Now().UTC().Add(-time.Minute),
	}); err != nil {
		t.Fatalf("metric: %v", err)
	}
	return store
}

func runGuardTwice(t *testing.T, guard *Guard, now *time.Time) {
	t.Helper()
	ctx := context.Background()
	if err := guard.Run(ctx); err != nil {
		t.Fatalf("first pass: %v", err)
	}
	*now = now.Add(2 * time.Second)
	if err := guard.Run(ctx); err != nil {
		t.Fatalf("second pass: %v", err)
	}
}

func TestGuardStopsOnSustainedMemory(t *testing.T) {
	store := guardTestStore(t)
	app := guardTestApp(t, store, 1000)
	now := time.Now().UTC()
	engine := &fakeEngine{
		containers: []*docker.ContainerInfo{{
			ID:      "container-1",
			Name:    docker.ManagedName(deploy.ContainerNameByID(app.ID)),
			State:   "running",
			Created: now.Add(-time.Hour).Unix(),
		}},
		usage: &docker.ContainerUsage{MemoryBytes: 950, MemoryLimit: 1000},
	}
	settings, err := store.ResourceGuard.Settings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	settings.Enabled = true
	settings.CPUEnabled = false
	settings.MemoryEnabled = true
	settings.MemoryPercent = 90
	settings.MemoryDurationSeconds = 1
	settings.MemoryAction = db.GuardActionStop
	settings.HostMemoryEnabled = false
	settings.GraceSeconds = 0
	settings.CooldownSeconds = 0
	if err := store.ResourceGuard.SaveSettings(context.Background(), settings); err != nil {
		t.Fatal(err)
	}

	guard := New(Options{
		Store: store,
		Resolve: func(context.Context, string) (Engine, error) {
			return engine, nil
		},
		Now: func() time.Time { return now },
	})
	runGuardTwice(t, guard, &now)
	if !engine.stopped {
		t.Fatal("memory guard did not stop the container")
	}
	loaded, err := store.Applications.ApplicationByID(context.Background(), app.ID)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Status != db.StatusStopped {
		t.Fatalf("application status = %q, want stopped", loaded.Status)
	}
	events, err := store.ResourceGuard.Events(context.Background(), app.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Metric != db.GuardMetricMemory ||
		events[0].Action != db.GuardActionStop || events[0].Status != db.GuardStatusSuccess {
		t.Fatalf("unexpected events: %+v", events)
	}
}

func TestGuardStopsLargestAppOnHostMemoryEmergency(t *testing.T) {
	store := guardTestStore(t)
	app := guardTestApp(t, store, 0)
	now := time.Now().UTC()
	engine := &fakeEngine{
		containers: []*docker.ContainerInfo{{
			ID:      "container-1",
			Name:    docker.ManagedName(deploy.ContainerNameByID(app.ID)),
			State:   "running",
			Created: now.Add(-time.Hour).Unix(),
		}},
		usage: &docker.ContainerUsage{MemoryBytes: 7 << 30},
	}
	// The host is at 97.5% (7.8 GiB of 8 GiB), above the emergency threshold.
	if err := store.Nodes.InsertMetric(context.Background(), &db.NodeMetrics{
		ID:         db.NewID(),
		NodeID:     db.LocalNodeID,
		MemUsed:    (7 << 30) + (800 << 20),
		MemTotal:   8 << 30,
		RecordedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	settings, err := store.ResourceGuard.Settings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	settings.Enabled = true
	settings.CPUEnabled = false
	settings.MemoryEnabled = false
	settings.HostMemoryEnabled = true
	settings.HostMemoryPercent = 95
	settings.HostMemoryDurationSecs = 1
	settings.GraceSeconds = 0
	settings.CooldownSeconds = 0
	if err := store.ResourceGuard.SaveSettings(context.Background(), settings); err != nil {
		t.Fatal(err)
	}

	guard := New(Options{
		Store: store,
		Resolve: func(context.Context, string) (Engine, error) {
			return engine, nil
		},
		Now: func() time.Time { return now },
	})
	runGuardTwice(t, guard, &now)
	if !engine.stopped {
		t.Fatal("host memory emergency did not stop the largest application")
	}
	events, err := store.ResourceGuard.Events(context.Background(), app.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Metric != db.GuardMetricHostMemory ||
		events[0].Action != db.GuardActionStop || events[0].Status != db.GuardStatusSuccess {
		t.Fatalf("unexpected events: %+v", events)
	}
}

func TestGuardThrottlesSustainedCPU(t *testing.T) {
	store := guardTestStore(t)
	app := guardTestApp(t, store, 0)
	now := time.Now().UTC()
	engine := &fakeEngine{
		containers: []*docker.ContainerInfo{{
			ID:      "container-1",
			Name:    docker.ManagedName(deploy.ContainerNameByID(app.ID)),
			State:   "running",
			Created: now.Add(-time.Hour).Unix(),
		}},
		usage: &docker.ContainerUsage{CPUPercent: 20},
	}
	settings, err := store.ResourceGuard.Settings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	settings.Enabled = true
	settings.CPUEnabled = true
	settings.CPUPercent = 10
	settings.CPUDurationSeconds = 1
	settings.CPUAction = db.GuardActionThrottle
	settings.CPUThrottlePercent = 5
	settings.MemoryEnabled = false
	settings.HostMemoryEnabled = false
	settings.GraceSeconds = 0
	settings.CooldownSeconds = 0
	if err := store.ResourceGuard.SaveSettings(context.Background(), settings); err != nil {
		t.Fatal(err)
	}

	guard := New(Options{
		Store: store,
		Resolve: func(context.Context, string) (Engine, error) {
			return engine, nil
		},
		Now: func() time.Time { return now },
	})
	runGuardTwice(t, guard, &now)
	if !engine.updated {
		t.Fatal("CPU guard did not update the container")
	}
	if engine.cpu != 0.2 {
		t.Fatalf("throttle CPU = %v, want 0.2 cores (5%% of 4 CPUs)", engine.cpu)
	}
	events, err := store.ResourceGuard.Events(context.Background(), app.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Metric != db.GuardMetricCPU ||
		events[0].Action != db.GuardActionThrottle || events[0].Status != db.GuardStatusSuccess {
		t.Fatalf("unexpected events: %+v", events)
	}
}

// TestGuardDefaultCatchesOneCoreOnTwoCoreVPS is the regression for the field
// report: a container pegging one core of a 2-core VPS shows ~50% of host CPU
// (Docker reports ~99.97% per-core), which the old 90% default never caught.
// The default policy must throttle it to a quarter of the host (half a core).
func TestGuardDefaultCatchesOneCoreOnTwoCoreVPS(t *testing.T) {
	store := guardTestStore(t)
	ctx := context.Background()
	if err := store.Nodes.UpdateLocalNodeFacts(ctx, "", "", "", "", 2, 8<<30, nil); err != nil {
		t.Fatalf("node facts: %v", err)
	}
	app := guardTestApp(t, store, 0)
	now := time.Now().UTC()
	engine := &fakeEngine{
		containers: []*docker.ContainerInfo{{
			ID:      "container-1",
			Name:    docker.ManagedName(deploy.ContainerNameByID(app.ID)),
			State:   "running",
			Created: now.Add(-time.Hour).Unix(),
		}},
		// One full core of two = 50% of host CPU.
		usage: &docker.ContainerUsage{CPUPercent: 50},
	}

	// Keep the shipped CPU threshold/throttle; only shorten the windows so the
	// test does not wait ten minutes.
	settings, err := store.ResourceGuard.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	settings.CPUDurationSeconds = 1
	settings.MemoryEnabled = false
	settings.HostMemoryEnabled = false
	settings.GraceSeconds = 0
	settings.CooldownSeconds = 0
	if err := store.ResourceGuard.SaveSettings(ctx, settings); err != nil {
		t.Fatal(err)
	}

	guard := New(Options{
		Store: store,
		Resolve: func(context.Context, string) (Engine, error) {
			return engine, nil
		},
		Now: func() time.Time { return now },
	})
	runGuardTwice(t, guard, &now)
	if !engine.updated {
		t.Fatalf("default policy did not catch 50%% host CPU with threshold %d%%", settings.CPUPercent)
	}
	if engine.cpu != 0.5 {
		t.Fatalf("throttle CPU = %v, want 0.5 cores (25%% of 2 CPUs)", engine.cpu)
	}
}

// throttleTestGuard builds a guard with a 60s CPU window and throttle action
// so escalation/restore can be driven by advancing the injected clock.
func throttleTestGuard(t *testing.T, store *db.Store, engine *fakeEngine, now *time.Time) *Guard {
	t.Helper()
	ctx := context.Background()
	settings, err := store.ResourceGuard.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	settings.Enabled = true
	settings.CPUEnabled = true
	settings.CPUPercent = 40
	settings.CPUDurationSeconds = 60
	settings.CPUAction = db.GuardActionThrottle
	settings.CPUThrottlePercent = 25
	settings.MemoryEnabled = false
	settings.HostMemoryEnabled = false
	settings.HostCPUEnabled = false
	settings.GraceSeconds = 0
	settings.CooldownSeconds = 0
	if err := store.ResourceGuard.SaveSettings(ctx, settings); err != nil {
		t.Fatal(err)
	}
	return New(Options{
		Store: store,
		Resolve: func(context.Context, string) (Engine, error) {
			return engine, nil
		},
		Now: func() time.Time { return *now },
	})
}

func passAt(t *testing.T, guard *Guard) {
	t.Helper()
	if err := guard.Run(context.Background()); err != nil {
		t.Fatalf("guard pass: %v", err)
	}
}

func TestGuardEscalatesThrottleToStop(t *testing.T) {
	store := guardTestStore(t)
	app := guardTestApp(t, store, 0)
	now := time.Now().UTC()
	engine := &fakeEngine{
		containers: []*docker.ContainerInfo{{
			ID:      "container-1",
			Name:    docker.ManagedName(deploy.ContainerNameByID(app.ID)),
			State:   "running",
			Created: now.Add(-time.Hour).Unix(),
		}},
		usage: &docker.ContainerUsage{CPUPercent: 55},
	}
	guard := throttleTestGuard(t, store, engine, &now)

	passAt(t, guard) // window opens
	now = now.Add(61 * time.Second)
	passAt(t, guard) // window 1 over -> throttle
	if !engine.updated || engine.stopped {
		t.Fatalf("after window 1: updated=%v stopped=%v, want throttled only", engine.updated, engine.stopped)
	}
	now = now.Add(61 * time.Second)
	passAt(t, guard) // window 2 still over -> escalate to stop
	if !engine.stopped {
		t.Fatal("sustained CPU after throttling did not escalate to stop")
	}
	events, err := store.ResourceGuard.Events(context.Background(), app.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 {
		t.Fatalf("events = %+v, want throttle then stop", events)
	}
	// Events are newest first.
	if events[0].Action != db.GuardActionStop || !strings.Contains(events[0].Message, "even after throttling") {
		t.Fatalf("stop event = %+v", events[0])
	}
	if events[1].Action != db.GuardActionThrottle {
		t.Fatalf("throttle event = %+v", events[1])
	}
}

func TestGuardRestoresLimitAfterCalmWindow(t *testing.T) {
	store := guardTestStore(t)
	app := guardTestApp(t, store, 0)
	now := time.Now().UTC()
	engine := &fakeEngine{
		containers: []*docker.ContainerInfo{{
			ID:      "container-1",
			Name:    docker.ManagedName(deploy.ContainerNameByID(app.ID)),
			State:   "running",
			Created: now.Add(-time.Hour).Unix(),
		}},
		usage: &docker.ContainerUsage{CPUPercent: 55},
	}
	guard := throttleTestGuard(t, store, engine, &now)

	passAt(t, guard)
	now = now.Add(61 * time.Second)
	passAt(t, guard) // throttled
	if !engine.updated || len(engine.updates) != 1 {
		t.Fatalf("updates after throttle = %+v", engine.updates)
	}
	engine.usage = &docker.ContainerUsage{CPUPercent: 5}
	now = now.Add(9 * time.Second)
	passAt(t, guard) // first calm sample in the new window
	now = now.Add(61 * time.Second)
	passAt(t, guard) // calm window completes -> restore saved limit (0 cores)

	if engine.stopped {
		t.Fatal("calm application was stopped")
	}
	if len(engine.updates) != 2 || engine.updates[1].cpu != 0 {
		t.Fatalf("updates = %+v, want throttle then restore to saved 0 (unlimited)", engine.updates)
	}
	events, err := store.ResourceGuard.Events(context.Background(), app.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0].Action != db.GuardActionRestore {
		t.Fatalf("events = %+v, want restore newest", events)
	}
}

func TestGuardHostCPUStopsLargestConsumer(t *testing.T) {
	store := guardTestStore(t)
	app := guardTestApp(t, store, 0)
	now := time.Now().UTC()
	engine := &fakeEngine{
		containers: []*docker.ContainerInfo{{
			ID:      "container-1",
			Name:    docker.ManagedName(deploy.ContainerNameByID(app.ID)),
			State:   "running",
			Created: now.Add(-time.Hour).Unix(),
		}},
		usage: &docker.ContainerUsage{CPUPercent: 65},
	}
	if err := store.Nodes.InsertMetric(context.Background(), &db.NodeMetrics{
		ID:         db.NewID(),
		NodeID:     db.LocalNodeID,
		CPUPercent: 97,
		MemUsed:    1 << 30,
		MemTotal:   8 << 30,
		RecordedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	settings, err := store.ResourceGuard.Settings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	settings.Enabled = true
	settings.CPUEnabled = false
	settings.MemoryEnabled = false
	settings.HostMemoryEnabled = false
	settings.HostCPUEnabled = true
	settings.HostCPUPercent = 95
	settings.HostCPUDurationSecs = 1
	settings.GraceSeconds = 0
	settings.CooldownSeconds = 0
	if err := store.ResourceGuard.SaveSettings(context.Background(), settings); err != nil {
		t.Fatal(err)
	}
	guard := New(Options{
		Store: store,
		Resolve: func(context.Context, string) (Engine, error) {
			return engine, nil
		},
		Now: func() time.Time { return now },
	})
	runGuardTwice(t, guard, &now)
	if !engine.stopped {
		t.Fatal("host CPU emergency did not stop the largest consumer")
	}
	events, err := store.ResourceGuard.Events(context.Background(), app.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Metric != db.GuardMetricHostCPU || events[0].Action != db.GuardActionStop {
		t.Fatalf("events = %+v", events)
	}
}

func TestGuardStopsOnProjectedMemoryLeak(t *testing.T) {
	store := guardTestStore(t)
	app := guardTestApp(t, store, 1000)
	now := time.Now().UTC()
	engine := &fakeEngine{
		containers: []*docker.ContainerInfo{{
			ID:      "container-1",
			Name:    docker.ManagedName(deploy.ContainerNameByID(app.ID)),
			State:   "running",
			Created: now.Add(-time.Hour).Unix(),
		}},
		usage: &docker.ContainerUsage{MemoryBytes: 500, MemoryLimit: 1000},
	}
	settings, err := store.ResourceGuard.Settings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	settings.Enabled = true
	settings.CPUEnabled = false
	settings.MemoryEnabled = true
	settings.MemoryPercent = 90
	settings.MemoryDurationSeconds = 3600 // threshold window must not be what fires
	settings.MemoryAction = db.GuardActionStop
	settings.HostMemoryEnabled = false
	settings.HostCPUEnabled = false
	settings.GraceSeconds = 0
	settings.CooldownSeconds = 0
	if err := store.ResourceGuard.SaveSettings(context.Background(), settings); err != nil {
		t.Fatal(err)
	}
	guard := New(Options{
		Store: store,
		Resolve: func(context.Context, string) (Engine, error) {
			return engine, nil
		},
		Now: func() time.Time { return now },
	})
	passAt(t, guard)
	engine.usage = &docker.ContainerUsage{MemoryBytes: 700, MemoryLimit: 1000}
	now = now.Add(3 * time.Minute)
	passAt(t, guard)
	if !engine.stopped {
		t.Fatal("projected memory leak did not stop the container before the threshold")
	}
	events, err := store.ResourceGuard.Events(context.Background(), app.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Metric != db.GuardMetricMemoryGrowth {
		t.Fatalf("events = %+v, want one memory_growth stop", events)
	}
}

func TestGuardStatsErrorDoesNotResetWindow(t *testing.T) {
	store := guardTestStore(t)
	app := guardTestApp(t, store, 1000)
	now := time.Now().UTC()
	engine := &fakeEngine{
		containers: []*docker.ContainerInfo{{
			ID:      "container-1",
			Name:    docker.ManagedName(deploy.ContainerNameByID(app.ID)),
			State:   "running",
			Created: now.Add(-time.Hour).Unix(),
		}},
		usage: &docker.ContainerUsage{MemoryBytes: 950, MemoryLimit: 1000},
	}
	settings, err := store.ResourceGuard.Settings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	settings.Enabled = true
	settings.CPUEnabled = false
	settings.MemoryEnabled = true
	settings.MemoryPercent = 90
	settings.MemoryDurationSeconds = 10
	settings.MemoryAction = db.GuardActionStop
	settings.HostMemoryEnabled = false
	settings.HostCPUEnabled = false
	settings.GraceSeconds = 0
	settings.CooldownSeconds = 0
	if err := store.ResourceGuard.SaveSettings(context.Background(), settings); err != nil {
		t.Fatal(err)
	}
	guard := New(Options{
		Store: store,
		Resolve: func(context.Context, string) (Engine, error) {
			return engine, nil
		},
		Now: func() time.Time { return now },
	})
	passAt(t, guard) // window opens at 95%
	engine.usageErr = errors.New("stats timeout")
	now = now.Add(5 * time.Second)
	passAt(t, guard) // failed sample: window pauses, must not reset
	engine.usageErr = nil
	now = now.Add(6 * time.Second)
	passAt(t, guard) // sustained credit survives the error -> stop
	if !engine.stopped {
		t.Fatal("stats error forgave a sustained breach")
	}
}

func guardTestEnv(t *testing.T, store *db.Store) string {
	t.Helper()
	ctx := context.Background()
	project := &db.Project{ID: db.NewID(), Name: "guard"}
	if err := store.Projects.CreateProject(ctx, project); err != nil {
		t.Fatalf("project: %v", err)
	}
	env := &db.Environment{ID: db.NewID(), ProjectID: project.ID, Name: "production"}
	if err := store.Projects.CreateEnvironment(ctx, env); err != nil {
		t.Fatalf("environment: %v", err)
	}
	return env.ID
}

func saveGuardSettings(t *testing.T, store *db.Store, mutate func(*db.ResourceGuardSettings)) {
	t.Helper()
	ctx := context.Background()
	settings, err := store.ResourceGuard.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	settings.Enabled = true
	settings.CPUEnabled = false
	settings.MemoryEnabled = false
	settings.HostMemoryEnabled = false
	settings.HostCPUEnabled = false
	settings.HostDiskEnabled = false
	settings.GraceSeconds = 0
	settings.CooldownSeconds = 0
	mutate(settings)
	if err := store.ResourceGuard.SaveSettings(ctx, settings); err != nil {
		t.Fatal(err)
	}
}

func TestGuardStopsDatabaseOnSustainedMemory(t *testing.T) {
	store := guardTestStore(t)
	envID := guardTestEnv(t, store)
	ctx := context.Background()
	database := &db.Database{
		ID: db.NewID(), EnvironmentID: envID, Name: "cache", Kind: "redis",
		Status: db.StatusRunning,
	}
	if err := store.Resources.CreateDatabase(ctx, database); err != nil {
		t.Fatalf("database: %v", err)
	}
	now := time.Now().UTC()
	engine := &fakeEngine{
		containers: []*docker.ContainerInfo{{
			ID:      "db-container-1",
			Name:    docker.ManagedName("db-" + database.ID),
			State:   "running",
			Created: now.Add(-time.Hour).Unix(),
			Labels:  map[string]string{"meghify.database": database.ID},
		}},
		usage: &docker.ContainerUsage{MemoryBytes: 5 << 30},
	}
	saveGuardSettings(t, store, func(s *db.ResourceGuardSettings) {
		s.MemoryEnabled = true
		s.MemoryPercent = 50
		s.MemoryDurationSeconds = 1
		s.MemoryAction = db.GuardActionStop
	})
	guard := New(Options{
		Store: store,
		Resolve: func(context.Context, string) (Engine, error) {
			return engine, nil
		},
		Now: func() time.Time { return now },
	})
	runGuardTwice(t, guard, &now)
	if !engine.stopped {
		t.Fatal("guard did not stop the runaway database container")
	}
	loaded, err := store.Resources.DatabaseByID(ctx, database.ID)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Status != db.StatusStopped {
		t.Fatalf("database status = %q, want stopped", loaded.Status)
	}
	events, err := store.ResourceGuard.Events(ctx, database.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].WorkloadKind != db.GuardWorkloadDatabase ||
		events[0].Metric != db.GuardMetricMemory {
		t.Fatalf("events = %+v", events)
	}
}

func TestGuardStopsWholeServiceStack(t *testing.T) {
	store := guardTestStore(t)
	envID := guardTestEnv(t, store)
	ctx := context.Background()
	service := &db.Service{
		ID: db.NewID(), EnvironmentID: envID, Name: "stack", Kind: "compose",
		Status: db.StatusRunning,
	}
	if err := store.Resources.CreateService(ctx, service); err != nil {
		t.Fatalf("service: %v", err)
	}
	now := time.Now().UTC()
	project := deploy.ComposeServiceProject(service)
	web := &docker.ContainerInfo{
		ID: "svc-web", Name: project + "-web-1", State: "running",
		Created: now.Add(-time.Hour).Unix(),
		Labels:  map[string]string{"com.docker.compose.project": project},
	}
	worker := &docker.ContainerInfo{
		ID: "svc-worker", Name: project + "-worker-1", State: "running",
		Created: now.Add(-time.Hour).Unix(),
		Labels:  map[string]string{"com.docker.compose.project": project},
	}
	engine := &fakeEngine{
		allContainers: []*docker.ContainerInfo{web, worker},
		usageByID: map[string]*docker.ContainerUsage{
			"svc-worker": {MemoryBytes: 7 << 30},
		},
	}
	saveGuardSettings(t, store, func(s *db.ResourceGuardSettings) {
		s.MemoryEnabled = true
		s.MemoryPercent = 50
		s.MemoryDurationSeconds = 1
		s.MemoryAction = db.GuardActionStop
	})
	guard := New(Options{
		Store: store,
		Resolve: func(context.Context, string) (Engine, error) {
			return engine, nil
		},
		Now: func() time.Time { return now },
	})
	runGuardTwice(t, guard, &now)
	if len(engine.stoppedIDs) != 2 {
		t.Fatalf("stopped containers = %v, want the whole stack (web+worker)", engine.stoppedIDs)
	}
	loaded, err := store.Resources.ServiceByID(ctx, service.ID)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Status != db.StatusStopped {
		t.Fatalf("service status = %q, want stopped", loaded.Status)
	}
	events, err := store.ResourceGuard.Events(ctx, service.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].WorkloadKind != db.GuardWorkloadService {
		t.Fatalf("events = %+v", events)
	}
}

func TestGuardHostEmergencyStopsSandboxInsteadOfApp(t *testing.T) {
	store := guardTestStore(t)
	app := guardTestApp(t, store, 0)
	ctx := context.Background()
	now := time.Now().UTC()
	appContainer := &docker.ContainerInfo{
		ID:      "app-container",
		Name:    docker.ManagedName(deploy.ContainerNameByID(app.ID)),
		State:   "running",
		Created: now.Add(-time.Hour).Unix(),
	}
	sandbox := &docker.ContainerInfo{
		ID:      "sandbox-1",
		Name:    docker.ManagedName("buildd"),
		State:   "running",
		Created: now.Add(-time.Hour).Unix(),
		Labels:  map[string]string{"meghify.role": "build-sandbox"},
	}
	engine := &fakeEngine{
		containers: []*docker.ContainerInfo{appContainer, sandbox},
		usageByID: map[string]*docker.ContainerUsage{
			"app-container": {MemoryBytes: 100 << 20},
			"sandbox-1":     {MemoryBytes: 7 << 30},
		},
	}
	if err := store.Nodes.InsertMetric(ctx, &db.NodeMetrics{
		ID:         db.NewID(),
		NodeID:     db.LocalNodeID,
		MemUsed:    (7 << 30) + (800 << 20),
		MemTotal:   8 << 30,
		RecordedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	saveGuardSettings(t, store, func(s *db.ResourceGuardSettings) {
		s.HostMemoryEnabled = true
		s.HostMemoryPercent = 95
		s.HostMemoryDurationSecs = 1
	})
	guard := New(Options{
		Store: store,
		Resolve: func(context.Context, string) (Engine, error) {
			return engine, nil
		},
		Now: func() time.Time { return now },
	})
	runGuardTwice(t, guard, &now)
	if len(engine.stoppedIDs) != 1 || engine.stoppedIDs[0] != "sandbox-1" {
		t.Fatalf("stopped = %v, want only the sandbox", engine.stoppedIDs)
	}
	events, err := store.ResourceGuard.Events(ctx, sandboxWorkloadID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].WorkloadKind != db.GuardWorkloadSandbox {
		t.Fatalf("events = %+v", events)
	}
}

func TestGuardSandboxSustainedCPUNotStopped(t *testing.T) {
	store := guardTestStore(t)
	now := time.Now().UTC()
	sandbox := &docker.ContainerInfo{
		ID:      "sandbox-1",
		Name:    docker.ManagedName("buildd"),
		State:   "running",
		Created: now.Add(-time.Hour).Unix(),
		Labels:  map[string]string{"meghify.role": "build-sandbox"},
	}
	engine := &fakeEngine{
		containers: []*docker.ContainerInfo{sandbox},
		usage:      &docker.ContainerUsage{CPUPercent: 90, MemoryBytes: 100 << 20, MemoryLimit: 4 << 30},
	}
	saveGuardSettings(t, store, func(s *db.ResourceGuardSettings) {
		s.CPUEnabled = true
		s.CPUPercent = 10
		s.CPUDurationSeconds = 1
		s.CPUAction = db.GuardActionStop
	})
	guard := New(Options{
		Store: store,
		Resolve: func(context.Context, string) (Engine, error) {
			return engine, nil
		},
		Now: func() time.Time { return now },
	})
	// No applications exist in this store, so the node loop has no targets
	// to build; the sandbox alone must not be stopped by sustained CPU.
	runGuardTwice(t, guard, &now)
	if engine.stopped {
		t.Fatal("sandbox was stopped by sustained CPU detection")
	}
}

func TestGuardFastHostMemoryPathBypassesSlowWindow(t *testing.T) {
	store := guardTestStore(t)
	app := guardTestApp(t, store, 0)
	ctx := context.Background()
	now := time.Now().UTC()
	engine := &fakeEngine{
		containers: []*docker.ContainerInfo{{
			ID:      "container-1",
			Name:    docker.ManagedName(deploy.ContainerNameByID(app.ID)),
			State:   "running",
			Created: now.Add(-time.Hour).Unix(),
		}},
		usage: &docker.ContainerUsage{MemoryBytes: 100 << 20},
	}
	if err := store.Nodes.InsertMetric(ctx, &db.NodeMetrics{
		ID:         db.NewID(),
		NodeID:     db.LocalNodeID,
		MemUsed:    (8 << 30) - (50 << 20), // ~99.4% of 8 GiB
		MemTotal:   8 << 30,
		RecordedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	saveGuardSettings(t, store, func(s *db.ResourceGuardSettings) {
		s.HostMemoryEnabled = true
		s.HostMemoryPercent = 90
		s.HostMemoryDurationSecs = 120 // slow window cannot fire in this test
	})
	guard := New(Options{
		Store: store,
		Resolve: func(context.Context, string) (Engine, error) {
			return engine, nil
		},
		Now: func() time.Time { return now },
	})
	passAt(t, guard)
	now = now.Add(31 * time.Second)
	passAt(t, guard)
	if !engine.stopped {
		t.Fatal("fast host-memory path did not stop the largest workload at 99% host memory")
	}
	events, err := store.ResourceGuard.Events(ctx, app.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].ThresholdPercent != 98 || events[0].DurationSeconds != 30 {
		t.Fatalf("events = %+v, want the 98%%/30s fast-path stop", events)
	}
}

func TestGuardHostDiskStopsLargestWriter(t *testing.T) {
	store := guardTestStore(t)
	app := guardTestApp(t, store, 0)
	ctx := context.Background()
	now := time.Now().UTC()
	engine := &fakeEngine{
		containers: []*docker.ContainerInfo{{
			ID:      "container-1",
			Name:    docker.ManagedName(deploy.ContainerNameByID(app.ID)),
			State:   "running",
			Created: now.Add(-time.Hour).Unix(),
		}},
		usage: &docker.ContainerUsage{WriteBytes: 0},
	}
	if err := store.Nodes.InsertMetric(ctx, &db.NodeMetrics{
		ID:         db.NewID(),
		NodeID:     db.LocalNodeID,
		MemUsed:    1 << 30,
		MemTotal:   8 << 30,
		DiskUsed:   970,
		DiskTotal:  1000,
		RecordedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	saveGuardSettings(t, store, func(s *db.ResourceGuardSettings) {
		s.HostDiskEnabled = true
		s.HostDiskPercent = 95
		s.HostDiskDurationSecs = 1
	})
	guard := New(Options{
		Store: store,
		Resolve: func(context.Context, string) (Engine, error) {
			return engine, nil
		},
		Now: func() time.Time { return now },
	})
	passAt(t, guard) // establishes the blkio baseline
	engine.usage = &docker.ContainerUsage{WriteBytes: 10 << 20}
	now = now.Add(2 * time.Second)
	passAt(t, guard) // 5 MiB/s writer with the disk at 97%
	if !engine.stopped {
		t.Fatal("host disk guard did not stop the largest writer")
	}
	events, err := store.ResourceGuard.Events(ctx, app.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Metric != db.GuardMetricHostDisk {
		t.Fatalf("events = %+v", events)
	}
}

// Metric rows must carry each container's storage footprint — writable
// layer plus its named volumes, with a volume shared inside one workload
// charged only once — and the engine walk behind it must be throttled to
// the storage interval, not repeated on every 30s metric row.
func TestRecordMetricsCarriesCombinedStorage(t *testing.T) {
	store := guardTestStore(t)
	engine := &fakeEngine{
		storageSizes: map[string]int64{"c1": 100, "c2": 200},
		volumeSizes:  map[string]int64{"shared": 1000, "only-c1": 500},
	}
	guard := &Guard{store: store, logger: slog.Default()}
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	targets := []*target{
		{
			kind: db.GuardWorkloadService, id: "svc-1", name: "stack", nodeID: db.LocalNodeID, client: engine,
			container: &docker.ContainerInfo{ID: "c1", Name: "c1", State: "running", Mounts: []docker.ContainerMount{
				{Type: "volume", Name: "shared", Destination: "/shared"},
				{Type: "volume", Name: "only-c1", Destination: "/mine"},
				{Type: "bind", Source: "/host", Destination: "/host"},
			}},
			usage: &docker.ContainerUsage{CPUPercent: 10, MemoryBytes: 100},
		},
		{
			kind: db.GuardWorkloadService, id: "svc-1", name: "stack", nodeID: db.LocalNodeID, client: engine,
			container: &docker.ContainerInfo{ID: "c2", Name: "c2", State: "running", Mounts: []docker.ContainerMount{
				{Type: "volume", Name: "shared", Destination: "/shared"},
			}},
			usage: &docker.ContainerUsage{CPUPercent: 30, MemoryBytes: 300},
		},
	}

	ctx := context.Background()
	guard.recordMetrics(ctx, targets, now)
	if engine.storageCalls != 1 {
		t.Fatalf("storage walks = %d, want 1", engine.storageCalls)
	}
	guard.recordMetrics(ctx, targets, now.Add(30*time.Second))
	if engine.storageCalls != 1 {
		t.Fatalf("storage walks after second row = %d, want still 1 (cached)", engine.storageCalls)
	}

	points, err := store.ResourceGuard.ContainerMetricPoints(
		ctx, db.GuardWorkloadService, "svc-1", now.Add(-time.Second), 60, config.DialectSQLite, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(points) != 1 {
		t.Fatalf("points = %+v, want one combined point", points)
	}
	point := points[0]
	// Combined: cpu 10+30, memory 100+300, storage (100+1000+500) + 200.
	if point.CPUPercent != 40 || point.MemoryBytes != 400 || point.StorageBytes != 1800 {
		t.Fatalf("point = %+v, want combined 40 / 400 / 1800", point)
	}
	if point.Containers != 2 {
		t.Fatalf("containers = %v, want 2", point.Containers)
	}
}
