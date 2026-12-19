package db

import (
	"io/fs"
	"strings"
	"testing"
)

func TestRebindPostgres(t *testing.T) {
	cases := []struct {
		name  string
		query string
		want  string
	}{
		{"no placeholders", `SELECT 1`, `SELECT 1`},
		{
			"sequential placeholders",
			`SELECT * FROM users WHERE id = ? AND email = ?`,
			`SELECT * FROM users WHERE id = $1 AND email = $2`,
		},
		{
			"question mark inside single quotes",
			`SELECT '?' AS q, id FROM t WHERE id = ?`,
			`SELECT '?' AS q, id FROM t WHERE id = $1`,
		},
		{
			"escaped single quote",
			`SELECT 'it''s ?' AS q FROM t WHERE id = ?`,
			`SELECT 'it''s ?' AS q FROM t WHERE id = $1`,
		},
		{
			"question mark inside double quotes",
			`SELECT "?" FROM t WHERE id = ?`,
			`SELECT "?" FROM t WHERE id = $1`,
		},
		{
			"line comment",
			"SELECT 1 -- is this ?\nFROM t WHERE id = ?",
			"SELECT 1 -- is this ?\nFROM t WHERE id = $1",
		},
		{
			"block comment",
			`SELECT /* ? */ 1 FROM t WHERE id = ?`,
			`SELECT /* ? */ 1 FROM t WHERE id = $1`,
		},
		{
			"dollar quote",
			`DO $$ BEGIN PERFORM '?'; END $$; SELECT ?`,
			`DO $$ BEGIN PERFORM '?'; END $$; SELECT $1`,
		},
		{
			"tagged dollar quote",
			`SELECT $tag$ ? $tag$, ?`,
			`SELECT $tag$ ? $tag$, $1`,
		},
		{
			"existing positional parameter is left alone",
			`SELECT $1::text, ?`,
			`SELECT $1::text, $1`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := rebindPostgres(tc.query); got != tc.want {
				t.Fatalf("rebindPostgres(%q) = %q, want %q", tc.query, got, tc.want)
			}
		})
	}
}

func TestPostgresDSNAddsSimpleProtocol(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			"url",
			"postgres://user:pass@db:5432/meghify",
			"postgres://user:pass@db:5432/meghify?default_query_exec_mode=simple_protocol&application_name=meghify",
		},
		{
			"url with query",
			"postgres://user:pass@db:5432/meghify?sslmode=require",
			"postgres://user:pass@db:5432/meghify?sslmode=require&default_query_exec_mode=simple_protocol&application_name=meghify",
		},
		{
			"keyword form",
			"host=db user=meghify dbname=meghify",
			"host=db user=meghify dbname=meghify default_query_exec_mode=simple_protocol application_name=meghify",
		},
		{
			"already set",
			"postgres://db/meghify?default_query_exec_mode=exec",
			"postgres://db/meghify?default_query_exec_mode=exec&application_name=meghify",
		},
		{"empty", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := postgresDSN(tc.in); got != tc.want {
				t.Fatalf("postgresDSN(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestValidatePostgresDSN(t *testing.T) {
	valid := "postgres://meghify:secret@127.0.0.1:5432/meghify?sslmode=disable"
	if err := ValidatePostgresDSN(valid); err != nil {
		t.Fatalf("ValidatePostgresDSN(valid) = %v", err)
	}
	for _, bad := range []string{
		"",
		"meghify.db",
		"http://example.com/db",
		"postgres://user:pass@/meghify",
		"postgres://example.com/meghify",
		"postgres://user:pass@example.com",
		"postgres://user:pass@example.com/db\nsecond line",
	} {
		if err := ValidatePostgresDSN(bad); err == nil {
			t.Fatalf("ValidatePostgresDSN(%q) = nil, want an error", bad)
		}
	}
}

// Every migration must exist for both dialects. A missing postgres file would
// silently skip a schema change on postgres installs.
func TestMigrationFilesArePaired(t *testing.T) {
	sqlite, err := fs.Glob(migrationFS, "migrations/*.sqlite.sql")
	if err != nil {
		t.Fatal(err)
	}
	if len(sqlite) == 0 {
		t.Fatal("no sqlite migrations embedded")
	}
	for _, name := range sqlite {
		want := strings.TrimSuffix(name, ".sqlite.sql") + ".postgres.sql"
		if _, err := fs.Stat(migrationFS, want); err != nil {
			t.Errorf("missing postgres migration for %s: %v", name, err)
		}
	}
	postgres, err := fs.Glob(migrationFS, "migrations/*.postgres.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range postgres {
		want := strings.TrimSuffix(name, ".postgres.sql") + ".sqlite.sql"
		if _, err := fs.Stat(migrationFS, want); err != nil {
			t.Errorf("missing sqlite migration for %s: %v", name, err)
		}
	}
}
