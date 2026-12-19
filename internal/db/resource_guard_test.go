package db_test

import (
	"context"
	"testing"
	"time"

	"github.com/tamalmaity-dev/meghify/internal/config"
	"github.com/tamalmaity-dev/meghify/internal/db"
)

func TestResourceGuardSettingsRoundTrip(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	settings, err := store.ResourceGuard.Settings(ctx)
	if err != nil {
		t.Fatalf("defaults: %v", err)
	}
	if !settings.Enabled || settings.CPUAction != db.GuardActionThrottle ||
		settings.MemoryAction != db.GuardActionStop || settings.CPUPercent != 40 ||
		settings.CPUThrottlePercent != 25 || settings.GraceSeconds != 60 {
		t.Fatalf("unexpected defaults: %+v", settings)
	}
	if !settings.HostCPUEnabled || settings.HostCPUPercent != 90 || settings.HostCPUDurationSecs != 120 {
		t.Fatalf("unexpected host CPU defaults: %+v", settings)
	}
	if !settings.HostDiskEnabled || settings.HostDiskPercent != 95 || settings.HostDiskDurationSecs != 60 {
		t.Fatalf("unexpected host disk defaults: %+v", settings)
	}

	settings.Enabled = false
	settings.CPUAction = db.GuardActionStop
	settings.CPUPercent = 75
	settings.CPUThrottlePercent = 40
	settings.MemoryPercent = 80
	settings.HostMemoryPercent = 92
	settings.HostCPUPercent = 88
	settings.HostCPUDurationSecs = 180
	settings.HostDiskPercent = 93
	settings.HostDiskDurationSecs = 45
	settings.GraceSeconds = 120
	settings.CooldownSeconds = 60
	if err := store.ResourceGuard.SaveSettings(ctx, settings); err != nil {
		t.Fatalf("save: %v", err)
	}

	loaded, err := store.ResourceGuard.Settings(ctx)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if loaded.Enabled || loaded.CPUAction != db.GuardActionStop ||
		loaded.CPUPercent != 75 || loaded.CPUThrottlePercent != 40 ||
		loaded.MemoryPercent != 80 || loaded.HostMemoryPercent != 92 ||
		loaded.HostCPUPercent != 88 || loaded.HostCPUDurationSecs != 180 ||
		loaded.HostDiskPercent != 93 || loaded.HostDiskDurationSecs != 45 ||
		loaded.GraceSeconds != 120 || loaded.CooldownSeconds != 60 {
		t.Fatalf("round trip mismatch: %+v", loaded)
	}
	if loaded.UpdatedAt.IsZero() {
		t.Fatal("updatedAt was not populated")
	}
}

func TestResourceGuardEventsAreNewestFirstAndFilterable(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	now := time.Now().UTC()

	for i, appID := range []string{"app-a", "app-b", "app-a"} {
		event := &db.ResourceGuardEvent{
			ID:               db.NewID(),
			ApplicationID:    appID,
			ApplicationName:  appID,
			NodeID:           db.LocalNodeID,
			Metric:           db.GuardMetricCPU,
			Action:           db.GuardActionNotify,
			Status:           db.GuardStatusSuccess,
			ObservedPercent:  91.5,
			ThresholdPercent: 90,
			DurationSeconds:  600,
			Message:          "test",
			CreatedAt:        now.Add(time.Duration(i) * time.Second),
		}
		if err := store.ResourceGuard.AddEvent(ctx, event); err != nil {
			t.Fatalf("add event %d: %v", i, err)
		}
	}

	all, err := store.ResourceGuard.Events(ctx, "", 10)
	if err != nil {
		t.Fatalf("list all: %v", err)
	}
	if len(all) != 3 || all[0].ApplicationID != "app-a" {
		t.Fatalf("unexpected order: %+v", all)
	}

	filtered, err := store.ResourceGuard.Events(ctx, "app-a", 10)
	if err != nil {
		t.Fatalf("filter: %v", err)
	}
	if len(filtered) != 2 {
		t.Fatalf("filtered length = %d, want 2", len(filtered))
	}
}

func TestContainerMetricsRoundTripBucketsAndPrune(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	base := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	rows := []*db.ContainerMetric{}
	for i := 0; i < 4; i++ {
		rows = append(rows, &db.ContainerMetric{
			ID: db.NewID(), WorkloadKind: db.GuardWorkloadApplication, WorkloadID: "app-1",
			WorkloadName: "worker", CPUPercent: float64(10 * (i + 1)),
			MemoryBytes: int64((i + 1) << 20), RecordedAt: base.Add(time.Duration(i) * 10 * time.Second),
		})
	}
	// A sample for another workload must not leak into app-1's series.
	rows = append(rows, &db.ContainerMetric{
		ID: db.NewID(), WorkloadKind: db.GuardWorkloadApplication, WorkloadID: "app-2",
		CPUPercent: 99, MemoryBytes: 1 << 30, RecordedAt: base,
	})
	if err := store.ResourceGuard.InsertContainerMetrics(ctx, rows); err != nil {
		t.Fatalf("insert: %v", err)
	}

	points, err := store.ResourceGuard.ContainerMetricPoints(ctx, db.GuardWorkloadApplication, "app-1", base, 20, config.DialectSQLite, 100)
	if err != nil {
		t.Fatalf("points: %v", err)
	}
	if len(points) != 2 {
		t.Fatalf("points = %+v, want 2 buckets of 20s", points)
	}
	if points[0].CPUPercent != 15 || points[0].MemoryBytes != (3<<20)/2 {
		t.Fatalf("first bucket = %+v, want avg cpu 15 / mem 1.5MiB", points[0])
	}
	if points[1].CPUPercent != 35 {
		t.Fatalf("second bucket cpu = %v, want 35", points[1].CPUPercent)
	}

	pruned, err := store.ResourceGuard.PruneContainerMetrics(ctx, base.Add(time.Hour))
	if err != nil {
		t.Fatalf("prune: %v", err)
	}
	if pruned != 5 {
		t.Fatalf("pruned = %d, want 5", pruned)
	}
}

func TestResourceGuardEventPrune(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()
	old := &db.ResourceGuardEvent{
		ID: db.NewID(), ApplicationID: "old", Metric: db.GuardMetricMemory,
		Action: db.GuardActionStop, Status: db.GuardStatusSuccess,
		CreatedAt: time.Now().UTC().Add(-100 * 24 * time.Hour),
	}
	recent := &db.ResourceGuardEvent{
		ID: db.NewID(), ApplicationID: "recent", Metric: db.GuardMetricMemory,
		Action: db.GuardActionStop, Status: db.GuardStatusSuccess,
		CreatedAt: time.Now().UTC(),
	}
	for _, event := range []*db.ResourceGuardEvent{old, recent} {
		if err := store.ResourceGuard.AddEvent(ctx, event); err != nil {
			t.Fatalf("add: %v", err)
		}
	}
	if _, err := store.ResourceGuard.PruneEvents(ctx, time.Now().AddDate(0, 0, -90)); err != nil {
		t.Fatalf("prune: %v", err)
	}
	events, err := store.ResourceGuard.Events(ctx, "", 10)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(events) != 1 || events[0].ApplicationID != "recent" {
		t.Fatalf("events after prune = %+v", events)
	}
}

func TestApplicationResourceGuardDefaultsAndRoundTrip(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	project := &db.Project{ID: db.NewID(), Name: "guard"}
	if err := store.Projects.CreateProject(ctx, project); err != nil {
		t.Fatalf("create project: %v", err)
	}
	env := &db.Environment{ID: db.NewID(), ProjectID: project.ID, Name: "production"}
	if err := store.Projects.CreateEnvironment(ctx, env); err != nil {
		t.Fatalf("create environment: %v", err)
	}
	app := &db.Application{
		ID:                   db.NewID(),
		EnvironmentID:        env.ID,
		Name:                 "api",
		Port:                 3000,
		Status:               db.StatusIdle,
		ResourceGuardEnabled: true,
	}
	if err := store.Applications.CreateApplication(ctx, app); err != nil {
		t.Fatalf("create application: %v", err)
	}

	loaded, err := store.Applications.ApplicationByID(ctx, app.ID)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !loaded.ResourceGuardEnabled {
		t.Fatal("new applications must be protected by default")
	}
	if loaded.ResourceGuardCPUAction != "" || loaded.ResourceGuardMemoryAction != "" {
		t.Fatal("new applications should inherit the panel actions")
	}

	loaded.ResourceGuardEnabled = false
	loaded.ResourceGuardCPUAction = db.GuardActionStop
	loaded.ResourceGuardMemoryAction = db.GuardActionNotify
	loaded.ResourceGuardCPUPercent = 80
	loaded.ResourceGuardMemoryPercent = 70
	if err := store.Applications.UpdateApplication(ctx, loaded); err != nil {
		t.Fatalf("update: %v", err)
	}
	reloaded, err := store.Applications.ApplicationByID(ctx, app.ID)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if reloaded.ResourceGuardEnabled || reloaded.ResourceGuardCPUAction != db.GuardActionStop ||
		reloaded.ResourceGuardMemoryAction != db.GuardActionNotify ||
		reloaded.ResourceGuardCPUPercent != 80 || reloaded.ResourceGuardMemoryPercent != 70 {
		t.Fatalf("guard override round trip mismatch: %+v", reloaded)
	}
}

// Container metrics now aggregate in SQL; the SQLite path uses strftime on
// RFC3339Nano text, so fractional seconds must not break the bucket key.
func TestContainerMetricPointsBucketedSQLite(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	// Anchor on a minute boundary, with a sub-second fraction like real rows.
	minute := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC).Unix()
	base := time.Unix(minute, 500_000_000).UTC()
	var rows []*db.ContainerMetric
	for i := 0; i < 4; i++ {
		rows = append(rows, &db.ContainerMetric{
			ID:           db.NewID(),
			WorkloadKind: db.GuardWorkloadApplication,
			WorkloadID:   "app-1",
			CPUPercent:   float64(i * 10),
			MemoryBytes:  int64(100 + i*10),
			RecordedAt:   base.Add(time.Duration(i) * 15 * time.Second),
		})
	}
	if err := store.ResourceGuard.InsertContainerMetrics(ctx, rows); err != nil {
		t.Fatalf("insert: %v", err)
	}

	points, err := store.ResourceGuard.ContainerMetricPoints(
		ctx, db.GuardWorkloadApplication, "app-1", base.Add(-time.Second), 30, config.DialectSQLite, 10)
	if err != nil {
		t.Fatalf("points: %v", err)
	}
	if len(points) != 2 {
		t.Fatalf("points = %d, want 2 (buckets must not collapse on fractional seconds)", len(points))
	}
	if points[0].CPUPercent != 5 || points[0].MemoryBytes != 105 {
		t.Fatalf("first bucket = %+v, want averages 5 / 105", points[0])
	}
	if points[1].CPUPercent != 25 || points[1].MemoryBytes != 125 {
		t.Fatalf("second bucket = %+v, want averages 25 / 125", points[1])
	}

	limited, err := store.ResourceGuard.ContainerMetricPoints(
		ctx, db.GuardWorkloadApplication, "app-1", base.Add(-time.Second), 30, config.DialectSQLite, 1)
	if err != nil {
		t.Fatalf("limited points: %v", err)
	}
	if len(limited) != 1 {
		t.Fatalf("limited points = %d, want 1", len(limited))
	}
}

// Multi-container workloads (compose stacks, managed services) record one
// row per container at each sample instant. The chart query must sum those
// rows into the combined total the service used — then average buckets —
// for CPU, memory and storage alike, instead of averaging containers.
func TestContainerMetricPointsCombinedContainers(t *testing.T) {
	store := openStore(t)
	ctx := context.Background()

	minute := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC).Unix()
	base := time.Unix(minute, 500_000_000).UTC()
	row := func(container string, at time.Time, cpu float64, mem, storage int64) *db.ContainerMetric {
		return &db.ContainerMetric{
			ID: db.NewID(), WorkloadKind: db.GuardWorkloadService, WorkloadID: "svc-1",
			ContainerID: container, CPUPercent: cpu, MemoryBytes: mem,
			StorageBytes: storage, RecordedAt: at,
		}
	}
	rows := []*db.ContainerMetric{
		// t0: two containers -> combined 40% / 400 / 4000.
		row("c1", base, 10, 100, 1000),
		row("c2", base, 30, 300, 3000),
		// t+15: combined 60% / 600 / 6000.
		row("c1", base.Add(15*time.Second), 20, 200, 2000),
		row("c2", base.Add(15*time.Second), 40, 400, 4000),
		// t+30: c2 stopped -> combined is just c1: 50% / 500 / 5000.
		row("c1", base.Add(30*time.Second), 50, 500, 5000),
	}
	if err := store.ResourceGuard.InsertContainerMetrics(ctx, rows); err != nil {
		t.Fatalf("insert: %v", err)
	}

	points, err := store.ResourceGuard.ContainerMetricPoints(
		ctx, db.GuardWorkloadService, "svc-1", base.Add(-time.Second), 30, config.DialectSQLite, 10)
	if err != nil {
		t.Fatalf("points: %v", err)
	}
	if len(points) != 2 {
		t.Fatalf("points = %d, want 2 buckets", len(points))
	}
	first := points[0]
	if first.CPUPercent != 50 || first.MemoryBytes != 500 || first.StorageBytes != 5000 {
		t.Fatalf("first bucket = %+v, want combined averages 50 / 500 / 5000", first)
	}
	if first.Containers != 2 {
		t.Fatalf("first bucket containers = %v, want 2", first.Containers)
	}
	second := points[1]
	if second.CPUPercent != 50 || second.MemoryBytes != 500 || second.StorageBytes != 5000 || second.Containers != 1 {
		t.Fatalf("second bucket = %+v, want single-container 50 / 500 / 5000 / 1", second)
	}
}
