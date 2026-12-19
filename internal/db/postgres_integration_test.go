package db

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/tamalmaity-dev/meghify/internal/config"
)

// TestPostgresMigrationsAndRepos runs the whole migration set and a slice of
// the repositories against a real PostgreSQL server. It is skipped unless
// TEST_POSTGRES_DSN points at a DISPOSABLE, EMPTY database - the test creates
// the panel schema and rows in it and never cleans up.
//
//	TEST_POSTGRES_DSN='postgres://meghify:secret@127.0.0.1:5432/meghify_test?sslmode=disable' go test ./internal/db -run TestPostgresMigrationsAndRepos
func TestPostgresMigrationsAndRepos(t *testing.T) {
	dsn := os.Getenv("TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set TEST_POSTGRES_DSN to a disposable empty PostgreSQL database")
	}
	handle, err := OpenPath(dsn)
	if err != nil {
		t.Fatalf("open/migrate postgres: %v", err)
	}
	defer handle.Close()
	store := OpenStore(handle)
	ctx := context.Background()

	// The migration set must be complete and re-runnable.
	if _, err := handle.Exec(`SELECT 1`); err != nil {
		t.Fatal(err)
	}
	if err := store.Nodes.EnsureLocalNode(ctx); err != nil {
		t.Fatalf("ensure local node: %v", err)
	}
	// Regression: >=2 GiB memory values must not trigger SQLSTATE 22003 (int4 overflow).
	boot := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	if err := store.Nodes.UpdateLocalNodeFacts(ctx, "Ubuntu", "6.8.0", "amd64", "27.0", 4, 8327639040, &boot); err != nil {
		t.Fatalf("update local node facts with >2 GiB RAM: %v", err)
	}

	// Bucketed history uses a Postgres-specific epoch expression and scans
	// TIMESTAMPTZ into the panel's string convention.
	now := time.Now().UTC().Truncate(time.Second)
	for i, cpu := range []float64{12.5, 22.5} {
		if err := store.Nodes.InsertMetric(ctx, &NodeMetrics{
			ID: NewID(), NodeID: LocalNodeID, CPUPercent: cpu,
			MemUsed: int64(100 + i*100), MemTotal: 1000,
			DiskUsed: int64(50 + i*50), DiskTotal: 500,
			NetRx: int64(10 * (i + 1)), NetTx: int64(5 * (i + 1)),
			RecordedAt: now.Add(time.Duration(i) * 15 * time.Second),
		}); err != nil {
			t.Fatalf("insert metric: %v", err)
		}
	}
	buckets, err := store.Nodes.MetricsBucketed(ctx, LocalNodeID, now.Add(-time.Minute), time.Minute, config.DialectPostgres, 10)
	if err != nil {
		t.Fatalf("bucketed metrics: %v", err)
	}
	if len(buckets) != 1 || buckets[0].CPUPercent != 17.5 || buckets[0].NetRx != 20 {
		t.Fatalf("bucketed metrics = %+v", buckets)
	}

	// Container metric charts use the same epoch-bucket aggregation on
	// Postgres, including the numeric AVG cast back to BIGINT memory bytes.
	// Two containers at the first instant must SUM into the combined point
	// (this also guards the bare-column GROUP BY Postgres rejects), then
	// buckets average the combined instants.
	containerBase := time.Now().UTC().Truncate(time.Minute)
	var metricRows []*ContainerMetric
	for i, cpu := range []float64{12.5, 22.5} {
		metricRows = append(metricRows, &ContainerMetric{
			ID: NewID(), WorkloadKind: GuardWorkloadApplication, WorkloadID: "pg-app", ContainerID: "c1",
			CPUPercent: cpu, MemoryBytes: int64(100 + i*100), StorageBytes: int64(i * 10),
			RecordedAt: containerBase.Add(time.Duration(i) * 15 * time.Second),
		})
	}
	metricRows = append(metricRows, &ContainerMetric{
		ID: NewID(), WorkloadKind: GuardWorkloadApplication, WorkloadID: "pg-app", ContainerID: "c2",
		CPUPercent: 7.5, MemoryBytes: 50, StorageBytes: 10, RecordedAt: containerBase,
	})
	if err := store.ResourceGuard.InsertContainerMetrics(ctx, metricRows); err != nil {
		t.Fatalf("insert container metrics: %v", err)
	}
	metricPoints, err := store.ResourceGuard.ContainerMetricPoints(ctx,
		GuardWorkloadApplication, "pg-app", containerBase.Add(-time.Second), 30, config.DialectPostgres, 10)
	if err != nil {
		t.Fatalf("container metric points: %v", err)
	}
	// Combined instants: t0 = 20% / 150 / 10 across 2 containers,
	// t+15 = 22.5% / 200 / 10 across 1 -> bucket averages 21.25 / 175 / 10.
	if len(metricPoints) != 1 || metricPoints[0].CPUPercent != 21.25 ||
		metricPoints[0].MemoryBytes != 175 || metricPoints[0].StorageBytes != 10 || metricPoints[0].Containers != 1.5 {
		t.Fatalf("container metric points = %+v", metricPoints)
	}

	user := &User{ID: NewID(), Email: "pg@example.com", PasswordHash: "hash", Name: "PG", Role: "admin"}
	if err := store.Users.CreateUser(ctx, user); err != nil {
		t.Fatalf("create user: %v", err)
	}
	loaded, err := store.Users.UserByEmail(ctx, user.Email)
	if err != nil {
		t.Fatalf("load user: %v", err)
	}
	if loaded.ID != user.ID || loaded.TOTPEnabled {
		t.Fatalf("user = %+v", loaded)
	}

	if err := store.SetSetting(ctx, "pg.test", "value"); err != nil {
		t.Fatalf("set setting: %v", err)
	}
	if value, err := store.GetSetting(ctx, "pg.test"); err != nil || value != "value" {
		t.Fatalf("get setting = %q, %v", value, err)
	}

	// Nullable timestamps must round-trip as NULL, not an empty string.
	deployment := &Deployment{
		ID: NewID(), ApplicationID: "app-" + NewID(), Status: "queued",
		Trigger: "manual", QueuedAt: time.Now().UTC(),
	}
	project := &Project{ID: NewID(), Name: "pg-project"}
	if err := store.Projects.CreateProject(ctx, project); err != nil {
		t.Fatalf("create project: %v", err)
	}
	environment := &Environment{ID: NewID(), ProjectID: project.ID, Name: "production"}
	if err := store.Projects.CreateEnvironment(ctx, environment); err != nil {
		t.Fatalf("create environment: %v", err)
	}
	app := &Application{
		ID: NewID(), EnvironmentID: environment.ID, Name: "pg-app", Port: 3000,
		BuildPack: "dockerfile", Dockerfile: "Dockerfile", BaseDirectory: "/",
		HealthCheck: "/", Status: "idle", GitBranch: "main",
		ResourceGuardEnabled: true,
	}
	if err := store.Applications.CreateApplication(ctx, app); err != nil {
		t.Fatalf("create application: %v", err)
	}
	deployment.ApplicationID = app.ID
	if err := store.Deployments.CreateDeployment(ctx, deployment); err != nil {
		t.Fatalf("create deployment: %v", err)
	}
	history, err := store.Deployments.DeploymentsByApplication(ctx, app.ID, 10)
	if err != nil {
		t.Fatalf("list deployments: %v", err)
	}
	if len(history) != 1 || history[0].StartedAt != nil || history[0].FinishedAt != nil {
		t.Fatalf("deployments = %+v", history)
	}

	job, err := store.Jobs.Enqueue(ctx, "test", "{}", time.Now().UTC(), 3)
	if err != nil {
		t.Fatalf("enqueue job: %v", err)
	}
	claimed, err := store.Jobs.Claim(ctx)
	if err != nil || claimed == nil || claimed.ID != job.ID || claimed.LockedAt == nil {
		t.Fatalf("claim = %+v, %v", claimed, err)
	}
	if err := store.Jobs.Complete(ctx, job.ID); err != nil {
		t.Fatalf("complete job: %v", err)
	}

	guard, err := store.ResourceGuard.Settings(ctx)
	if err != nil {
		t.Fatalf("resource guard settings: %v", err)
	}
	guard.Enabled = false
	if err := store.ResourceGuard.SaveSettings(ctx, guard); err != nil {
		t.Fatalf("save resource guard settings: %v", err)
	}
	reloaded, err := store.ResourceGuard.Settings(ctx)
	if err != nil || reloaded.Enabled {
		t.Fatalf("reloaded guard = %+v, %v", reloaded, err)
	}

	malware, err := store.MalwareScans.Settings(ctx)
	if err != nil {
		t.Fatalf("malware settings: %v", err)
	}
	malware.AutoRemove = true
	if err := store.MalwareScans.SaveSettings(ctx, malware); err != nil {
		t.Fatalf("save malware settings: %v", err)
	}
	if _, err := store.Patching.Settings(ctx); err != nil {
		t.Fatalf("patch settings: %v", err)
	}
	if _, err := store.DockerCleanup.Settings(ctx); err != nil {
		t.Fatalf("docker cleanup settings: %v", err)
	}
	if _, err := store.BuildResources.Settings(ctx); err != nil {
		t.Fatalf("build resource settings: %v", err)
	}

	envVar := &EnvVar{ID: NewID(), Target: "application", TargetID: app.ID, Key: "PG_TEST", ValueEnc: "cipher", IsSecret: true}
	if err := store.Applications.UpsertEnvVar(ctx, envVar); err != nil {
		t.Fatalf("upsert env var: %v", err)
	}
	vars, err := store.Applications.EnvVarsByTarget(ctx, "application", app.ID)
	if err != nil || len(vars) != 1 || !vars[0].IsSecret {
		t.Fatalf("env vars = %+v, %v", vars, err)
	}
}
