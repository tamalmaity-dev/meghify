package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/tamalmaity-dev/meghify/internal/config"
	"github.com/tamalmaity-dev/meghify/internal/docker"
)

// The panel's own store is backed up as plain files under
// DATA_DIR/backups/panel: a .db snapshot for SQLite, a .sql pg_dump for
// PostgreSQL. Keeping the list on disk (instead of a table in the database
// being backed up) means the backups survive losing the database itself.
const (
	panelBackupSubdir   = "panel"
	panelBackupKeep     = 10
	panelBackupHelper   = "panel-db-dump"
	panelBackupHelperID = "panel-backup"
)

// panelBackupName is both the accepted filename shape and the path-traversal
// guard: no separators, no leading dot, only the timestamp and extension.
var panelBackupName = regexp.MustCompile(`^panel-\d{8}-\d{6}\.(sql|db)$`)

// panelBackupFile is one stored artifact rendered in Settings -> Backups.
type panelBackupFile struct {
	Name      string    `json:"name"`
	Kind      string    `json:"kind"` // postgres | sqlite
	SizeBytes int64     `json:"sizeBytes"`
	CreatedAt time.Time `json:"createdAt"`
}

type panelBackupList struct {
	Driver  string            `json:"driver"`
	Backups []panelBackupFile `json:"backups"`
}

func panelBackupDirectory(dataDir string) string {
	if strings.TrimSpace(dataDir) == "" {
		dataDir = "/data"
	}
	return filepath.Join(dataDir, "backups", panelBackupSubdir)
}

func panelBackupKind(name string) string {
	if strings.HasSuffix(name, ".db") {
		return "sqlite"
	}
	return "postgres"
}

// panelBackupPath resolves a stored backup, rejecting anything that is not an
// exact backup filename inside the backup directory.
func panelBackupPath(dataDir, name string) (string, error) {
	if !panelBackupName.MatchString(name) {
		return "", errors.New("invalid backup name")
	}
	dir := panelBackupDirectory(dataDir)
	path := filepath.Join(dir, name)
	rel, err := filepath.Rel(dir, path)
	if err != nil || rel != name {
		return "", errors.New("invalid backup path")
	}
	return path, nil
}

func listPanelBackupFiles(dataDir string) ([]panelBackupFile, error) {
	dir := panelBackupDirectory(dataDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []panelBackupFile{}, nil
		}
		return nil, err
	}
	out := make([]panelBackupFile, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !panelBackupName.MatchString(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		out = append(out, panelBackupFile{
			Name:      entry.Name(),
			Kind:      panelBackupKind(entry.Name()),
			SizeBytes: info.Size(),
			CreatedAt: info.ModTime().UTC(),
		})
	}
	// The timestamp in the name sorts chronologically; newest first.
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	return out, nil
}

// prunePanelBackups keeps the newest panelBackupKeep artifacts.
func prunePanelBackups(dataDir string) {
	files, err := listPanelBackupFiles(dataDir)
	if err != nil {
		return
	}
	dir := panelBackupDirectory(dataDir)
	for i, file := range files {
		if i < panelBackupKeep {
			continue
		}
		_ = os.Remove(filepath.Join(dir, file.Name))
	}
}

// capturePanelBackup writes one consistent snapshot of the panel store. A
// single backup runs at a time: two pg_dumps on a small VPS would only fight
// for IO, and the helper container has one fixed name.
func (s *Server) capturePanelBackup(ctx context.Context) (*panelBackupFile, error) {
	if s.cfg == nil {
		return nil, errors.New("configuration is unavailable")
	}
	s.panelBackupMu.Lock()
	defer s.panelBackupMu.Unlock()

	dir := panelBackupDirectory(s.cfg.DataDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create backup directory: %w", err)
	}

	ext := ".sql"
	if s.cfg.Dialect == config.DialectSQLite {
		ext = ".db"
	}
	name := "panel-" + time.Now().UTC().Format("20060102-150405") + ext
	finalPath := filepath.Join(dir, name)
	if _, err := os.Stat(finalPath); err == nil {
		return nil, fmt.Errorf("a backup named %s already exists; try again in a second", name)
	}

	tmp, err := os.CreateTemp(dir, ".panel-backup-*.tmp")
	if err != nil {
		return nil, fmt.Errorf("create backup file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}

	switch s.cfg.Dialect {
	case config.DialectSQLite:
		// VACUUM INTO refuses an existing target, and it writes a consistent,
		// fully-checkpointed copy while the panel keeps using the database.
		if err := tmp.Close(); err != nil {
			_ = os.Remove(tmpPath)
			return nil, err
		}
		if err := os.Remove(tmpPath); err != nil {
			return nil, err
		}
		if err := s.snapshotSQLite(ctx, tmpPath); err != nil {
			_ = os.Remove(tmpPath)
			return nil, err
		}
	case config.DialectPostgres:
		if err := s.dumpPostgres(ctx, tmp); err != nil {
			cleanup()
			return nil, err
		}
		if err := tmp.Sync(); err != nil {
			cleanup()
			return nil, err
		}
		if err := tmp.Close(); err != nil {
			_ = os.Remove(tmpPath)
			return nil, err
		}
	default:
		cleanup()
		return nil, fmt.Errorf("unsupported database driver %q", s.cfg.Dialect)
	}

	if err := os.Chmod(tmpPath, 0o600); err != nil {
		_ = os.Remove(tmpPath)
		return nil, err
	}
	if err := os.Rename(tmpPath, finalPath); err != nil {
		_ = os.Remove(tmpPath)
		return nil, fmt.Errorf("install backup: %w", err)
	}
	prunePanelBackups(s.cfg.DataDir)

	info, err := os.Stat(finalPath)
	if err != nil {
		return nil, err
	}
	return &panelBackupFile{
		Name:      name,
		Kind:      panelBackupKind(name),
		SizeBytes: info.Size(),
		CreatedAt: info.ModTime().UTC(),
	}, nil
}

func (s *Server) snapshotSQLite(ctx context.Context, path string) error {
	if s.store == nil {
		return errors.New("the panel database is unavailable")
	}
	quoted := strings.ReplaceAll(path, "'", "''")
	if _, err := s.store.Handle().ExecContext(ctx, `VACUUM INTO '`+quoted+`'`); err != nil {
		return fmt.Errorf("snapshot the SQLite database: %w", err)
	}
	return nil
}

func (s *Server) dumpPostgres(ctx context.Context, out io.Writer) error {
	dsn := strings.TrimSpace(s.cfg.DSN)
	if dsn == "" {
		return errors.New("no PostgreSQL connection string is configured")
	}
	client, err := docker.NewClient(s.cfg.DockerHost)
	if err != nil {
		return fmt.Errorf("Docker engine is unavailable: %w", err)
	}
	defer client.Close()

	// When the panel provisioned its own PostgreSQL, pg_dump already exists
	// inside that container and can use the local socket-free TCP path.
	selection, ok, selErr := config.LoadDatabaseSelection(s.cfg.DataDir)
	if selErr == nil && ok && selection.Managed && selection.DSN == dsn {
		name := docker.ManagedName(localPostgresName)
		if info, ierr := client.InspectContainer(ctx, name); ierr == nil && info.State != nil && info.State.Running {
			return s.execManagedDump(ctx, client, info.ID, dsn, out)
		}
	}
	return s.helperDump(ctx, client, dsn, out)
}

// execManagedDump runs pg_dump inside the managed PostgreSQL container. stderr
// is redirected to a file so the SQL stream stays clean even when pg_dump
// prints a warning; on failure the file is read back for the error message.
func (s *Server) execManagedDump(ctx context.Context, client *docker.Client, containerID, dsn string, out io.Writer) error {
	conn, err := parsePostgresConn(dsn)
	if err != nil {
		return err
	}
	command := "pg_dump -h 127.0.0.1 -U " + shellQuote(conn.User) +
		" -d " + shellQuote(conn.Database) +
		" --no-owner --no-privileges --format=plain 2>/tmp/meghify-pg-dump.err"
	result, err := client.RunExec(ctx, containerID, []string{"sh", "-c", command}, conn.env())
	if err != nil {
		return fmt.Errorf("start pg_dump: %w", err)
	}
	_, copyErr := io.Copy(out, result.Output)
	closeErr := result.Output.Close()
	code, waitErr := result.Wait(ctx)
	if waitErr != nil {
		return waitErr
	}
	if code != 0 {
		detail := s.readContainerFile(ctx, client, containerID, "/tmp/meghify-pg-dump.err")
		if detail == "" {
			detail = "no error output"
		}
		return fmt.Errorf("pg_dump failed (exit %d): %s", code, sanitizeSetupError(errors.New(detail), dsn))
	}
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}

func (s *Server) readContainerFile(ctx context.Context, client *docker.Client, containerID, path string) string {
	result, err := client.RunExec(ctx, containerID, []string{"cat", path}, nil)
	if err != nil {
		return ""
	}
	raw, _ := io.ReadAll(io.LimitReader(result.Output, 8192))
	_ = result.Output.Close()
	_, _ = result.Wait(ctx)
	return strings.TrimSpace(string(raw))
}

// helperDump runs pg_dump in a one-shot postgres container when the database
// is not managed by this panel (an external server). Host networking is used
// when the DSN points at loopback, because a bridge container cannot reach the
// host's 127.0.0.1.
func (s *Server) helperDump(ctx context.Context, client *docker.Client, dsn string, out io.Writer) error {
	conn, err := parsePostgresConn(dsn)
	if err != nil {
		return err
	}
	if exists, ierr := client.ImageExists(ctx, localPostgresImage); ierr != nil {
		return fmt.Errorf("inspect backup helper image: %w", ierr)
	} else if !exists {
		if err := client.PullImageRetry(ctx, localPostgresImage, io.Discard); err != nil {
			return fmt.Errorf("pull backup helper image: %w", err)
		}
	}

	// A crashed earlier backup may have left the helper behind. Only remove a
	// container carrying our own label.
	helperName := docker.ManagedName(panelBackupHelper)
	if info, ierr := client.InspectContainer(ctx, helperName); ierr == nil {
		labels := map[string]string{}
		if info.Config != nil {
			labels = info.Config.Labels
		}
		if labels["meghify.role"] != panelBackupHelperID {
			return fmt.Errorf("a container named %s already exists and is not a Meghify backup helper", helperName)
		}
		_ = client.StopContainer(ctx, info.ID, 5*time.Second)
		_ = client.RemoveContainer(ctx, info.ID)
	}

	spec := &docker.ContainerSpec{
		Name:  panelBackupHelper,
		Image: localPostgresImage,
		Cmd:   []string{"pg_dump", "--no-owner", "--no-privileges", "--format=plain"},
		Env:   conn.env(),
		Labels: map[string]string{
			"meghify.role": panelBackupHelperID,
		},
	}
	if isLoopbackHost(conn.Host) {
		spec.NetworkMode = "host"
	}
	code, stderr, err := client.RunOneShot(ctx, spec, out, 8192)
	if err != nil {
		return err
	}
	if code != 0 {
		detail := strings.TrimSpace(stderr)
		if detail == "" {
			detail = "no error output"
		}
		return fmt.Errorf("pg_dump failed (exit %d): %s", code, sanitizeSetupError(errors.New(detail), dsn))
	}
	return nil
}

// postgresConn is the subset of a DSN the client tools need.
type postgresConn struct {
	Host, Port, User, Password, Database, SSLMode string
}

func parsePostgresConn(dsn string) (postgresConn, error) {
	parsed, err := url.Parse(strings.TrimSpace(dsn))
	if err != nil {
		return postgresConn{}, fmt.Errorf("parse PostgreSQL URL: %w", err)
	}
	if scheme := strings.ToLower(parsed.Scheme); scheme != "postgres" && scheme != "postgresql" {
		return postgresConn{}, errors.New("database backups require a postgres:// connection URL")
	}
	conn := postgresConn{
		Host:     parsed.Hostname(),
		Port:     parsed.Port(),
		Database: strings.Trim(parsed.Path, "/"),
		SSLMode:  parsed.Query().Get("sslmode"),
	}
	if parsed.User != nil {
		conn.User = parsed.User.Username()
		conn.Password, _ = parsed.User.Password()
	}
	if conn.Port == "" {
		conn.Port = "5432"
	}
	if conn.SSLMode == "" {
		conn.SSLMode = "prefer"
	}
	return conn, nil
}

// env renders libpq environment variables. The password travels in the
// helper's environment, never on its command line.
func (c postgresConn) env() []string {
	env := []string{
		"PGHOST=" + c.Host,
		"PGPORT=" + c.Port,
		"PGDATABASE=" + c.Database,
		"PGSSLMODE=" + c.SSLMode,
	}
	if c.User != "" {
		env = append(env, "PGUSER="+c.User)
	}
	if c.Password != "" {
		env = append(env, "PGPASSWORD="+c.Password)
	}
	return env
}

func isLoopbackHost(host string) bool {
	switch strings.ToLower(host) {
	case "127.0.0.1", "localhost", "::1":
		return true
	}
	return false
}

// shellQuote wraps a value for a POSIX shell single-quoted string.
func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

// --- HTTP handlers -----------------------------------------------------------

func (s *Server) listPanelBackups(w http.ResponseWriter, r *http.Request) {
	files, err := listPanelBackupFiles(s.cfg.DataDir)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, panelBackupList{Driver: string(s.cfg.Dialect), Backups: files})
}

func (s *Server) createPanelBackup(w http.ResponseWriter, r *http.Request) {
	backup, err := s.capturePanelBackup(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	s.audit(r.Context(), r, "backup.create", "panel_backup", backup.Name, map[string]any{
		"sizeBytes": backup.SizeBytes,
		"kind":      backup.Kind,
	})
	writeJSON(w, http.StatusCreated, backup)
}

func (s *Server) downloadPanelBackup(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	path, err := panelBackupPath(s.cfg.DataDir, name)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, err := os.Stat(path); err != nil {
		writeError(w, http.StatusNotFound, "backup not found")
		return
	}
	s.audit(r.Context(), r, "backup.download", "panel_backup", name, nil)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeFile(w, r, path)
}

func (s *Server) deletePanelBackup(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	path, err := panelBackupPath(s.cfg.DataDir, name)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := os.Remove(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeError(w, http.StatusNotFound, "backup not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r.Context(), r, "backup.delete", "panel_backup", name, nil)
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
