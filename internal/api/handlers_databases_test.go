package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/tamalmaity-dev/meghify/internal/auth"
	"github.com/tamalmaity-dev/meghify/internal/config"
	"github.com/tamalmaity-dev/meghify/internal/db"
)

func TestGenerateStrongPassword(t *testing.T) {
	for range 200 {
		pw, err := generateStrongPassword()
		if err != nil {
			t.Fatal(err)
		}
		if len(pw) != 32 {
			t.Fatalf("len = %d, want 32 (%q)", len(pw), pw)
		}
		var lower, upper, digit bool
		for _, r := range pw {
			switch {
			case r >= 'a' && r <= 'z':
				lower = true
			case r >= 'A' && r <= 'Z':
				upper = true
			case r >= '0' && r <= '9':
				digit = true
			default:
				t.Fatalf("password %q contains non-alphanumeric %q", pw, r)
			}
		}
		if !lower || !upper || !digit {
			t.Fatalf("password %q missing a character class (lower=%v upper=%v digit=%v)", pw, lower, upper, digit)
		}
	}
}

// PostgreSQL 18+ images refuse to start when the volume is mounted at the
// pre-18 path /var/lib/postgresql/data (their PGDATA moved to
// /var/lib/postgresql/<major>/docker). The spec must mount one level up for
// 18+ and keep the classic path for older majors.
func TestPostgresDataPathByMajorVersion(t *testing.T) {
	cases := []struct {
		image    string
		wantPath string
	}{
		{"postgres:18-alpine", "/var/lib/postgresql"},
		{"postgres:18", "/var/lib/postgresql"},
		{"postgres:19-alpine", "/var/lib/postgresql"},
		{"postgres:17-alpine", "/var/lib/postgresql/data"},
		{"postgres:16-alpine", "/var/lib/postgresql/data"},
		{"postgis/postgis:17-3.5", "/var/lib/postgresql/data"},
		{"pgvector/pgvector:pg17", "/var/lib/postgresql/data"},
		{"pgvector/pgvector:pg18", "/var/lib/postgresql"},
	}
	for _, tc := range cases {
		spec := databaseSpec(db.DBPostgres, "", tc.image)
		if spec.DataPath != tc.wantPath {
			t.Errorf("%s: DataPath = %q, want %q", tc.image, spec.DataPath, tc.wantPath)
		}
	}
	// Non-postgres kinds are unaffected.
	if spec := databaseSpec(db.DBMySQL, "", "mysql:8.4"); spec.DataPath != "/var/lib/mysql" {
		t.Errorf("mysql DataPath = %q, want /var/lib/mysql", spec.DataPath)
	}
	// The default catalog image (PostgreSQL 18) must use the 18+ layout.
	if spec := databaseSpec(db.DBPostgres, "", ""); spec.DataPath != "/var/lib/postgresql" {
		t.Errorf("default postgres DataPath = %q, want /var/lib/postgresql", spec.DataPath)
	}
}

func TestDatabaseCatalogConsistency(t *testing.T) {
	for kind, variants := range databaseCatalog {
		if _, ok := databaseKindDefaults[kind]; !ok {
			t.Fatalf("catalog kind %q has no defaults", kind)
		}
		defaults := 0
		for _, variant := range variants {
			if variant.Image == "" || imageTag(variant.Image) == "" {
				t.Fatalf("%s variant %+v has no usable image", kind, variant)
			}
			if !databaseImageAllowed(kind, variant.Image) {
				t.Fatalf("%s variant %q not recognised by allowlist", kind, variant.Image)
			}
			if variant.Default {
				defaults++
			}
		}
		if defaults != 1 {
			t.Fatalf("%s has %d default variants, want 1", kind, defaults)
		}
		if databaseDefaultImage(kind) == "" {
			t.Fatalf("%s has no default image", kind)
		}
	}
	// Every provisionable kind is in the catalog.
	for kind := range databaseKindDefaults {
		if len(databaseCatalog[kind]) == 0 {
			t.Fatalf("kind %q missing from catalog", kind)
		}
	}
}

func TestDatabaseEnvAndCmd(t *testing.T) {
	pg := databaseEnv(db.DBPostgres, databaseCredentials{
		User: "appuser", Password: "pw", InitialDatabase: "appdb",
		InitArgs: "--data-checksums", HostAuthMethod: "scram-sha-256",
	})
	joined := strings.Join(pg, "\n")
	for _, want := range []string{
		"POSTGRES_PASSWORD=pw", "POSTGRES_USER=appuser", "POSTGRES_DB=appdb",
		"POSTGRES_INITDB_ARGS=--data-checksums", "POSTGRES_HOST_AUTH_METHOD=scram-sha-256",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("postgres env missing %q in %q", want, joined)
		}
	}

	my := databaseEnv(db.DBMySQL, databaseCredentials{User: "blog", Password: "pw", InitialDatabase: "blogdb"})
	joined = strings.Join(my, "\n")
	for _, want := range []string{"MYSQL_ROOT_PASSWORD=pw", "MYSQL_USER=blog", "MYSQL_PASSWORD=pw", "MYSQL_DATABASE=blogdb"} {
		if !strings.Contains(joined, want) {
			t.Errorf("mysql env missing %q in %q", want, joined)
		}
	}
	// Root user: no MYSQL_USER emitted (the image would refuse it).
	rootOnly := strings.Join(databaseEnv(db.DBMySQL, databaseCredentials{User: "root", Password: "pw"}), "\n")
	if strings.Contains(rootOnly, "MYSQL_USER=") {
		t.Errorf("root mysql env = %q, want no MYSQL_USER", rootOnly)
	}

	redisCmd := databaseCmd(db.DBRedis, databaseCredentials{Password: "pw"})
	if len(redisCmd) == 0 || redisCmd[0] != "--requirepass" || redisCmd[1] != "pw" {
		t.Errorf("redis cmd = %v", redisCmd)
	}
	dragonflyCmd := databaseCmd(db.DBDragonfly, databaseCredentials{Password: "pw"})
	found := false
	for _, arg := range dragonflyCmd {
		if arg == "--authkey=pw" {
			found = true
		}
	}
	if !found {
		t.Errorf("dragonfly cmd = %v, want --authkey=pw", dragonflyCmd)
	}
	if cmd := databaseCmd(db.DBPostgres, databaseCredentials{Password: "pw"}); cmd != nil {
		t.Errorf("postgres cmd = %v, want nil (env driven)", cmd)
	}
}

func TestSpecForDatabase(t *testing.T) {
	legacy := specForDatabase(&db.Database{Kind: db.DBPostgres, Version: "17-alpine"})
	if legacy.Image != "postgres:17-alpine" || legacy.Version != "17-alpine" {
		t.Fatalf("legacy spec = %+v", legacy)
	}
	variant := specForDatabase(&db.Database{Kind: db.DBPostgres, Version: "pg17", Image: "pgvector/pgvector:pg17"})
	if variant.Image != "pgvector/pgvector:pg17" || variant.Version != "pg17" {
		t.Fatalf("variant spec = %+v", variant)
	}
	valkey := specForDatabase(&db.Database{Kind: db.DBRedis, Image: "valkey/valkey:8-alpine"})
	if valkey.Image != "valkey/valkey:8-alpine" || valkey.Port != 6379 {
		t.Fatalf("valkey spec = %+v", valkey)
	}
}

func TestDatabaseCredentialsAndUpdate(t *testing.T) {
	handle, err := db.OpenPath("file:" + filepath.ToSlash(filepath.Join(t.TempDir(), "db-detail.db")))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = handle.Close() })
	store := db.OpenStore(handle)
	box, err := auth.NewSecretBox("test-secret-at-least-16-chars")
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{
		store:  store,
		auth:   auth.NewService(store, box, &config.Config{}),
		logger: slog.Default(),
	}
	ctx := context.Background()
	if err := store.Projects.CreateProject(ctx, &db.Project{ID: "project-1", Name: "Tools"}); err != nil {
		t.Fatal(err)
	}
	if err := store.Projects.CreateEnvironment(ctx, &db.Environment{ID: "env-1", ProjectID: "project-1", Name: "production"}); err != nil {
		t.Fatal(err)
	}
	database := &db.Database{
		ID: "db-1", EnvironmentID: "env-1", Name: "Tools DB", Kind: db.DBPostgres,
		Version: "18-alpine", Image: "postgres:18-alpine", Status: db.StatusRunning,
	}
	if err := store.Resources.CreateDatabase(ctx, database); err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{
		"ROOT_PASSWORD": "initial-pw", "DATABASE_USER": "kodexlab_admin", "DATABASE_NAME": "kodexlab_tool_db",
	} {
		sealed, err := server.auth.Seal(value)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Applications.UpsertEnvVar(ctx, &db.EnvVar{
			ID: db.NewID(), Target: db.TargetDatabase, TargetID: "db-1",
			Key: key, ValueEnc: sealed, IsSecret: true,
		}); err != nil {
			t.Fatal(err)
		}
	}

	router := chi.NewRouter()
	router.Get("/databases/{id}/credentials", server.getDatabaseCredentials)
	router.Put("/databases/{id}", server.updateDatabase)
	router.Get("/databases/{id}/operations/latest", server.latestDatabaseOperation)

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/databases/db-1/credentials", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("credentials status = %d: %s", recorder.Code, recorder.Body.String())
	}
	var creds struct {
		User            string `json:"user"`
		Password        string `json:"password"`
		InitialDatabase string `json:"initialDatabase"`
		InternalURL     string `json:"internalUrl"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &creds); err != nil {
		t.Fatal(err)
	}
	if creds.User != "kodexlab_admin" || creds.Password != "initial-pw" || creds.InitialDatabase != "kodexlab_tool_db" {
		t.Fatalf("credentials = %+v", creds)
	}
	if !strings.Contains(creds.InternalURL, "postgresql://kodexlab_admin:initial-pw@db-db-1:5432/kodexlab_tool_db") {
		t.Fatalf("internalUrl = %q", creds.InternalURL)
	}

	put := func(body string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPut, "/databases/db-1", strings.NewReader(body)))
		return recorder
	}

	// Image changes are refused while running.
	if recorder := put(`{"image":"postgres:17-alpine"}`); recorder.Code != http.StatusConflict {
		t.Fatalf("image change while running = %d: %s", recorder.Code, recorder.Body.String())
	}
	// Unknown images are refused outright.
	if recorder := put(`{"image":"bogus/img:1"}`); recorder.Code != http.StatusBadRequest {
		t.Fatalf("bogus image = %d: %s", recorder.Code, recorder.Body.String())
	}

	// Rename + rotate the stored password.
	recorder = put(`{"name":"Renamed DB","description":"Tools","password":"rotated-pw-123"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("update status = %d: %s", recorder.Code, recorder.Body.String())
	}
	stored, err := store.Resources.DatabaseByID(ctx, "db-1")
	if err != nil {
		t.Fatal(err)
	}
	if stored.Name != "Renamed DB" || stored.Description != "Tools" {
		t.Fatalf("stored = %+v", stored)
	}
	rotated := server.databaseStoredCredentials(ctx, stored)
	if rotated.Password != "rotated-pw-123" || rotated.User != "kodexlab_admin" {
		t.Fatalf("rotated creds = %+v", rotated)
	}

	// A later update without a password keeps the rotated one.
	if recorder := put(`{"name":"Again"}`); recorder.Code != http.StatusOK {
		t.Fatalf("second update = %d: %s", recorder.Code, recorder.Body.String())
	}
	if got := server.databaseStoredCredentials(ctx, stored); got.Password != "rotated-pw-123" {
		t.Fatalf("password after blank update = %q", got.Password)
	}

	// SSL settings cannot change while running, but can when stopped.
	if recorder := put(`{"sslEnabled":true}`); recorder.Code != http.StatusConflict {
		t.Fatalf("ssl while running = %d: %s", recorder.Code, recorder.Body.String())
	}
	if err := store.Resources.PatchDatabaseStatus(ctx, "db-1", db.StatusStopped); err != nil {
		t.Fatal(err)
	}
	if recorder := put(`{"sslEnabled":true,"sslMode":"require"}`); recorder.Code != http.StatusOK {
		t.Fatalf("ssl update = %d: %s", recorder.Code, recorder.Body.String())
	}
	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/databases/db-1/credentials", nil))
	var sslCreds struct {
		SSLEnabled bool   `json:"sslEnabled"`
		SSLMode    string `json:"sslMode"`
		Internal   string `json:"internalUrl"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &sslCreds); err != nil {
		t.Fatal(err)
	}
	if !sslCreds.SSLEnabled || sslCreds.SSLMode != "require" || !strings.Contains(sslCreds.Internal, "sslmode=require") {
		t.Fatalf("ssl creds = %+v", sslCreds)
	}

	// Operation log lifecycle: begin, stream pull lines, finish, latest wins.
	op := server.beginDatabaseOperation(ctx, "db-1", db.DBOpRestart)
	op.log("Pulling image postgres:18-alpine…")
	_, _ = op.writer.Write([]byte("abc123 Downloading 1.234MB\n"))
	op.finish("")
	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/databases/db-1/operations/latest", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("latest op status = %d: %s", recorder.Code, recorder.Body.String())
	}
	var latest struct {
		Action     string `json:"action"`
		Status     string `json:"status"`
		OutputTail string `json:"outputTail"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &latest); err != nil {
		t.Fatal(err)
	}
	if latest.Action != "restart" || latest.Status != db.DBOpCompleted ||
		!strings.Contains(latest.OutputTail, "Downloading 1.234MB") {
		t.Fatalf("latest op = %+v", latest)
	}
}

func TestDatabaseConnectionURL(t *testing.T) {
	got := databaseConnectionURL("postgresql", "app", "p@ss/word", "db-123", 5432, "appdb")
	want := "postgresql://app:p%40ss%2Fword@db-123:5432/appdb"
	if got != want {
		t.Fatalf("url = %q, want %q", got, want)
	}
	redis := databaseConnectionURL("redis", "", "pw", "db-1", 6379, "")
	if redis != "redis://:pw@db-1:6379" {
		t.Fatalf("redis url = %q", redis)
	}
}

func TestPullLogWriterTransform(t *testing.T) {
	base := &databaseOpWriter{}
	op := &databaseOperationRun{writer: base}
	pw := newPullLogWriter(op, "postgres:18-alpine")
	for _, line := range []string{
		"18-alpine Pulling from library/postgres\n",
		"1645cfdb7f22 Downloading 2.097MB\n",
		"Digest: sha256:abc123\n",
		"sha256:deadbeef\n",
		"Status: Image is up to date for postgres:18-alpine\n",
	} {
		if _, err := pw.Write([]byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	tail := base.tailText()
	for _, want := range []string{"  Image postgres:18-alpine Pulling", "1645cfdb7f22 Downloading 2.097MB"} {
		if !strings.Contains(tail, want) {
			t.Errorf("tail missing %q:\n%s", want, tail)
		}
	}
	for _, unwanted := range []string{"Digest:", "sha256:deadbeef", "Status: Image is up to date"} {
		if strings.Contains(tail, unwanted) {
			t.Errorf("tail contains %q:\n%s", unwanted, tail)
		}
	}
}
