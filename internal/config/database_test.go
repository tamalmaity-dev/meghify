package config

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// clearDatabaseEnv pins every database-related variable so the tests never
// inherit a developer's shell configuration.
func clearDatabaseEnv(t *testing.T) {
	t.Helper()
	t.Setenv("DB_DRIVER", "")
	t.Setenv("DB_DSN", "")
	t.Setenv("DATABASE_URL", "")
}

func TestLoadFreshInstallNeedsSetup(t *testing.T) {
	clearDatabaseEnv(t)
	dir := t.TempDir()
	t.Setenv("DATA_DIR", dir)

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.NeedsDatabaseSetup() {
		t.Fatalf("Dialect = %q, want the setup state", cfg.Dialect)
	}
	if cfg.DSN != "" {
		t.Fatalf("DSN = %q, want empty", cfg.DSN)
	}
}

func TestLoadExplicitDriverWins(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		clearDatabaseEnv(t)
		dir := t.TempDir()
		t.Setenv("DATA_DIR", dir)
		t.Setenv("DB_DRIVER", "sqlite")

		cfg, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Dialect != DialectSQLite || cfg.DSN != filepath.Join(dir, "meghify.db") {
			t.Fatalf("got dialect=%q dsn=%q", cfg.Dialect, cfg.DSN)
		}
	})

	t.Run("postgres from DATABASE_URL", func(t *testing.T) {
		clearDatabaseEnv(t)
		t.Setenv("DATA_DIR", t.TempDir())
		t.Setenv("DB_DRIVER", "postgres")
		t.Setenv("DATABASE_URL", "postgres://u:p@db:5432/meghify")

		cfg, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Dialect != DialectPostgres || cfg.DSN != "postgres://u:p@db:5432/meghify" {
			t.Fatalf("got dialect=%q dsn=%q", cfg.Dialect, cfg.DSN)
		}
	})
}

func TestLoadDSNShapeSelectsDriver(t *testing.T) {
	t.Run("postgres url", func(t *testing.T) {
		clearDatabaseEnv(t)
		t.Setenv("DATA_DIR", t.TempDir())
		t.Setenv("DB_DSN", "postgresql://u:p@db:5432/meghify")

		cfg, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Dialect != DialectPostgres {
			t.Fatalf("Dialect = %q, want postgres", cfg.Dialect)
		}
	})

	t.Run("sqlite path", func(t *testing.T) {
		clearDatabaseEnv(t)
		t.Setenv("DATA_DIR", t.TempDir())
		t.Setenv("DB_DSN", "/tmp/custom.db")

		cfg, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Dialect != DialectSQLite || cfg.DSN != "/tmp/custom.db" {
			t.Fatalf("got dialect=%q dsn=%q", cfg.Dialect, cfg.DSN)
		}
	})
}

func TestLoadSavedSelection(t *testing.T) {
	clearDatabaseEnv(t)
	dir := t.TempDir()
	t.Setenv("DATA_DIR", dir)
	want := DatabaseSelection{
		Dialect: DialectPostgres,
		DSN:     "postgres://meghify:secret@127.0.0.1:5432/meghify?sslmode=disable",
		Managed: true,
	}
	if err := SaveDatabaseSelection(dir, want); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Dialect != want.Dialect || cfg.DSN != want.DSN {
		t.Fatalf("got dialect=%q dsn=%q", cfg.Dialect, cfg.DSN)
	}
}

func TestLoadSelectionBeatsLegacySQLiteFile(t *testing.T) {
	clearDatabaseEnv(t)
	dir := t.TempDir()
	t.Setenv("DATA_DIR", dir)
	if err := os.WriteFile(filepath.Join(dir, "meghify.db"), []byte("legacy"), 0o600); err != nil {
		t.Fatal(err)
	}
	dsn := "postgres://u:p@db:5432/meghify"
	if err := SaveDatabaseSelection(dir, DatabaseSelection{Dialect: DialectPostgres, DSN: dsn}); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Dialect != DialectPostgres || cfg.DSN != dsn {
		t.Fatalf("got dialect=%q dsn=%q, want the saved postgres selection", cfg.Dialect, cfg.DSN)
	}
}

func TestLoadLegacySQLiteUpgrade(t *testing.T) {
	clearDatabaseEnv(t)
	dir := t.TempDir()
	t.Setenv("DATA_DIR", dir)
	path := filepath.Join(dir, "meghify.db")
	if err := os.WriteFile(path, []byte("legacy"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Dialect != DialectSQLite || cfg.DSN != path {
		t.Fatalf("got dialect=%q dsn=%q, want the existing sqlite file", cfg.Dialect, cfg.DSN)
	}
	if cfg.NeedsDatabaseSetup() {
		t.Fatal("legacy install asked for setup")
	}
}

func TestLoadEnvBeatsSavedSelection(t *testing.T) {
	clearDatabaseEnv(t)
	dir := t.TempDir()
	t.Setenv("DATA_DIR", dir)
	if err := SaveDatabaseSelection(dir, DatabaseSelection{Dialect: DialectSQLite, DSN: filepath.Join(dir, "meghify.db")}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DATABASE_URL", "postgres://u:p@db:5432/meghify")

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Dialect != DialectPostgres {
		t.Fatalf("Dialect = %q, want postgres from DATABASE_URL", cfg.Dialect)
	}
}

func TestLoadCorruptSelectionFails(t *testing.T) {
	clearDatabaseEnv(t)
	dir := t.TempDir()
	t.Setenv("DATA_DIR", dir)
	if err := os.WriteFile(DatabaseSelectionPath(dir), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(); err == nil {
		t.Fatal("Load() = nil error, want a corrupt-selection error")
	}
}

func TestDatabaseSelectionRoundTrip(t *testing.T) {
	dir := t.TempDir()
	want := DatabaseSelection{Dialect: DialectPostgres, DSN: "postgres://u:p@db:5432/meghify", Managed: true}
	if err := SaveDatabaseSelection(dir, want); err != nil {
		t.Fatal(err)
	}
	got, ok, err := LoadDatabaseSelection(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !ok || got != want {
		t.Fatalf("LoadDatabaseSelection() = %+v, %v; want %+v, true", got, ok, want)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(DatabaseSelectionPath(dir))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("selection file mode = %o, want 600", info.Mode().Perm())
		}
	}
}

func TestLoadDatabaseSelectionMissingIsNotAnError(t *testing.T) {
	got, ok, err := LoadDatabaseSelection(t.TempDir())
	if err != nil || ok || got.Dialect != "" {
		t.Fatalf("LoadDatabaseSelection() = %+v, %v, %v; want zero, false, nil", got, ok, err)
	}
}
