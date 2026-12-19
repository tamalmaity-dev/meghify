package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/tamalmaity-dev/meghify/internal/config"
	"github.com/tamalmaity-dev/meghify/internal/db"
)

func TestPanelBackupPathRejectsTraversal(t *testing.T) {
	dir := t.TempDir()
	for _, bad := range []string{
		"",
		".",
		"..",
		"evil.txt",
		"../panel-20260101-120000.sql",
		"panel-20260101-120000.sql/../../x",
		"panel-20260101-120000.sqlx",
		"/etc/passwd",
		`panel-20260101-120000.sql\..\x`,
	} {
		if _, err := panelBackupPath(dir, bad); err == nil {
			t.Fatalf("panelBackupPath(%q) = nil error, want rejection", bad)
		}
	}
	good := "panel-20260101-120000.sql"
	path, err := panelBackupPath(dir, good)
	if err != nil {
		t.Fatalf("panelBackupPath(%q) = %v", good, err)
	}
	if want := filepath.Join(dir, "backups", "panel", good); path != want {
		t.Fatalf("path = %q, want %q", path, want)
	}
}

func TestListPanelBackupFiles(t *testing.T) {
	dir := t.TempDir()
	backupDir := panelBackupDirectory(dir)
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"panel-20260101-100000.sql",
		"panel-20260102-100000.db",
		"notes.txt",
		".panel-backup-123.tmp",
	} {
		if err := os.WriteFile(filepath.Join(backupDir, name), []byte("data"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	files, err := listPanelBackupFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 {
		t.Fatalf("files = %+v, want only the two backups", files)
	}
	// Newest first.
	if files[0].Name != "panel-20260102-100000.db" || files[0].Kind != "sqlite" {
		t.Fatalf("files[0] = %+v", files[0])
	}
	if files[1].Kind != "postgres" {
		t.Fatalf("files[1] = %+v", files[1])
	}

	empty, err := listPanelBackupFiles(t.TempDir())
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("missing directory = %+v, %v; want an empty slice", empty, err)
	}
}

func TestPrunePanelBackups(t *testing.T) {
	dir := t.TempDir()
	backupDir := panelBackupDirectory(dir)
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	write := func(name string, age time.Duration) {
		path := filepath.Join(backupDir, name)
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		at := now.Add(-age)
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	write("panel-20260101-100000.sql", 5*24*time.Hour) // expired
	write("panel-20260102-100000.sql", 2*24*time.Hour) // kept
	write("panel-20260103-100000.sql", time.Hour)      // kept

	prunePanelBackups(dir, 3)
	files, err := listPanelBackupFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 {
		t.Fatalf("kept %d backups, want 2: %+v", len(files), files)
	}

	// Retention 0 keeps everything (no new files expire).
	prunePanelBackups(dir, 0)
	if files, _ := listPanelBackupFiles(dir); len(files) != 2 {
		t.Fatalf("retention 0 pruned files: %+v", files)
	}
}

func TestPrunePanelBackupsHardCap(t *testing.T) {
	dir := t.TempDir()
	backupDir := panelBackupDirectory(dir)
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < panelBackupHardCap+5; i++ {
		name := fmt.Sprintf("panel-20260101-%06d.sql", i)
		if err := os.WriteFile(filepath.Join(backupDir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	prunePanelBackups(dir, 0)
	files, err := listPanelBackupFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != panelBackupHardCap {
		t.Fatalf("kept %d backups, want the hard cap %d", len(files), panelBackupHardCap)
	}
	if files[0].Name != fmt.Sprintf("panel-20260101-%06d.sql", panelBackupHardCap+4) {
		t.Fatalf("newest backup was pruned: %+v", files[0])
	}
}

func TestCapturePanelBackupSQLite(t *testing.T) {
	dir := t.TempDir()
	handle, err := db.OpenPath(filepath.Join(dir, "meghify.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	store := db.OpenStore(handle)
	ctx := context.Background()
	if err := store.SetSetting(ctx, "backup.probe", "present"); err != nil {
		t.Fatal(err)
	}

	server := &Server{
		cfg:   &config.Config{DataDir: dir, Dialect: config.DialectSQLite},
		store: store,
	}
	backup, err := server.capturePanelBackup(ctx)
	if err != nil {
		t.Fatalf("capturePanelBackup: %v", err)
	}
	if backup.Kind != "sqlite" || !strings.HasSuffix(backup.Name, ".db") || backup.SizeBytes == 0 {
		t.Fatalf("backup = %+v", backup)
	}

	path, err := panelBackupPath(dir, backup.Name)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("backup mode = %o, want 600", info.Mode().Perm())
		}
	}

	snapshot, err := db.OpenPath(path)
	if err != nil {
		t.Fatalf("open snapshot: %v", err)
	}
	defer snapshot.Close()
	value, err := db.OpenStore(snapshot).GetSetting(ctx, "backup.probe")
	if err != nil || value != "present" {
		t.Fatalf("snapshot setting = %q, %v; want present", value, err)
	}
}

func TestCapturePanelBackupUnsupportedDriver(t *testing.T) {
	server := &Server{cfg: &config.Config{DataDir: t.TempDir(), Dialect: "mysql"}}
	if _, err := server.capturePanelBackup(context.Background()); err == nil {
		t.Fatal("capturePanelBackup() = nil error for an unsupported driver")
	}
}

func TestPanelBackupSettingsValidate(t *testing.T) {
	if err := defaultPanelBackupSettings().validate(); err != nil {
		t.Fatalf("default settings rejected: %v", err)
	}
	for name, bad := range map[string]panelBackupSettings{
		"bad cron":         {Schedule: "not a cron"},
		"negative retain":  {Schedule: "0 3 * * *", RetentionDays: -1},
		"excessive retain": {Schedule: "0 3 * * *", RetentionDays: 366},
	} {
		if err := bad.validate(); err == nil {
			t.Fatalf("%s settings were accepted", name)
		}
	}
}

func TestPanelBackupSettingsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	handle, err := db.OpenPath(filepath.Join(dir, "meghify.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	s := &Server{
		cfg:   &config.Config{DataDir: dir, Dialect: config.DialectSQLite},
		store: db.OpenStore(handle),
	}
	ctx := context.Background()

	got, err := s.loadPanelBackupSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got != defaultPanelBackupSettings() {
		t.Fatalf("defaults = %+v", got)
	}

	custom := panelBackupSettings{Enabled: true, Schedule: "0 */6 * * *", RetentionDays: 7}
	if err := s.savePanelBackupSettings(ctx, custom); err != nil {
		t.Fatal(err)
	}
	if got, err = s.loadPanelBackupSettings(ctx); err != nil || got != custom {
		t.Fatalf("round trip = %+v, %v", got, err)
	}

	// A malformed row falls back to the defaults instead of breaking the page.
	if err := s.store.SetSetting(ctx, panelBackupSettingsKey, "{not json"); err != nil {
		t.Fatal(err)
	}
	if got, err = s.loadPanelBackupSettings(ctx); err != nil || got != defaultPanelBackupSettings() {
		t.Fatalf("malformed row = %+v, %v", got, err)
	}
}

func TestRunScheduledPanelBackup(t *testing.T) {
	dir := t.TempDir()
	handle, err := db.OpenPath(filepath.Join(dir, "meghify.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	s := &Server{
		cfg:    &config.Config{DataDir: dir, Dialect: config.DialectSQLite},
		store:  db.OpenStore(handle),
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	ctx := context.Background()

	if err := s.savePanelBackupSettings(ctx, panelBackupSettings{
		Enabled: true, Schedule: "0 3 * * *", RetentionDays: 3,
	}); err != nil {
		t.Fatal(err)
	}

	// No backups yet: the first tick creates one.
	s.RunScheduledPanelBackup(ctx)
	files, err := listPanelBackupFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 {
		t.Fatalf("backups after first tick = %d, want 1", len(files))
	}

	// Not due again immediately.
	s.RunScheduledPanelBackup(ctx)
	if files, _ := listPanelBackupFiles(dir); len(files) != 1 {
		t.Fatalf("a second backup ran before the schedule was due: %+v", files)
	}

	// Retention is enforced even while automatic backups are disabled.
	old := filepath.Join(panelBackupDirectory(dir), "panel-20200101-000000.sql")
	if err := os.WriteFile(old, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-10 * 24 * time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	if err := s.savePanelBackupSettings(ctx, panelBackupSettings{
		Enabled: false, Schedule: "0 3 * * *", RetentionDays: 3,
	}); err != nil {
		t.Fatal(err)
	}
	s.RunScheduledPanelBackup(ctx)
	if _, err := os.Stat(old); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expired backup still exists: %v", err)
	}
}

func TestParsePostgresConn(t *testing.T) {
	conn, err := parsePostgresConn("postgres://user:p%40ss@db.example.com:6543/meghify?sslmode=require")
	if err != nil {
		t.Fatal(err)
	}
	if conn.Host != "db.example.com" || conn.Port != "6543" || conn.User != "user" ||
		conn.Password != "p@ss" || conn.Database != "meghify" || conn.SSLMode != "require" {
		t.Fatalf("conn = %+v", conn)
	}

	defaults, err := parsePostgresConn("postgresql://meghify:secret@127.0.0.1/panel")
	if err != nil {
		t.Fatal(err)
	}
	if defaults.Port != "5432" || defaults.SSLMode != "prefer" || defaults.Database != "panel" {
		t.Fatalf("defaults = %+v", defaults)
	}
}

func TestPostgresConnEnv(t *testing.T) {
	conn := postgresConn{Host: "db", Port: "5432", User: "u", Password: "p", Database: "d", SSLMode: "disable"}
	env := strings.Join(conn.env(), " ")
	for _, want := range []string{"PGHOST=db", "PGPORT=5432", "PGUSER=u", "PGPASSWORD=p", "PGDATABASE=d", "PGSSLMODE=disable"} {
		if !strings.Contains(env, want) {
			t.Fatalf("env %q missing %q", env, want)
		}
	}
}

func TestShellQuote(t *testing.T) {
	if got := shellQuote("meghify"); got != "'meghify'" {
		t.Fatalf("shellQuote = %q", got)
	}
	if got := shellQuote("it's"); got != `'it'\''s'` {
		t.Fatalf("shellQuote = %q", got)
	}
}

func TestIsLoopbackHost(t *testing.T) {
	for _, host := range []string{"127.0.0.1", "localhost", "::1", "LOCALHOST"} {
		if !isLoopbackHost(host) {
			t.Fatalf("isLoopbackHost(%q) = false", host)
		}
	}
	for _, host := range []string{"db.example.com", "10.0.0.5", ""} {
		if isLoopbackHost(host) {
			t.Fatalf("isLoopbackHost(%q) = true", host)
		}
	}
}
