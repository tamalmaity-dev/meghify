package api

import (
	"strings"
	"testing"

	"github.com/tamalmaity-dev/meghify/internal/db"
)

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
