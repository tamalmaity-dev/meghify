package api

import (
	"context"
	"crypto/rand"
	"encoding/json"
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
	"github.com/robfig/cron/v3"

	"github.com/tamalmaity-dev/meghify/internal/config"
	"github.com/tamalmaity-dev/meghify/internal/docker"
)

// The panel's own store is backed up as plain files under
// DATA_DIR/backups/panel: a .db snapshot for SQLite, a .sql pg_dump for
// PostgreSQL. Keeping the list on disk (instead of a table in the database
// being backed up) means the backups survive losing the database itself.
const (
	panelBackupSubdir   = "panel"
	panelBackupHelper   = "panel-db-dump"
	panelBackupHelperID = "panel-backup"

	panelBackupSettingsKey     = "panel_backup.settings"
	panelBackupDefaultSchedule = "0 3 * * *"
	// panelBackupHardCap bounds the directory when retention is disabled; the
	// operator's day-based retention is applied first.
	panelBackupHardCap = 100
)

// errPanelBackupBusy is returned when another backup (manual or scheduled) is
// already running.
var errPanelBackupBusy = errors.New("a backup is already in progress")

// panelBackupSettings is the operator's automatic-backup policy. It lives in
// the panel database (unlike the backup files themselves) so it survives
// restarts and is restored with a backup.
type panelBackupSettings struct {
	Enabled bool `json:"enabled"`
	// Schedule is a standard five-field cron expression in the server's
	// timezone.
	Schedule string `json:"schedule"`
	// RetentionDays deletes backups older than N days after every run; 0
	// keeps everything (up to the hard cap).
	RetentionDays int `json:"retentionDays"`
}

func defaultPanelBackupSettings() panelBackupSettings {
	return panelBackupSettings{
		Enabled:       false,
		Schedule:      panelBackupDefaultSchedule,
		RetentionDays: 3,
	}
}

func (p panelBackupSettings) validate() error {
	if _, err := cron.ParseStandard(strings.TrimSpace(p.Schedule)); err != nil {
		return fmt.Errorf("schedule must be a five-field cron expression: %v", err)
	}
	if p.RetentionDays < 0 || p.RetentionDays > 365 {
		return errors.New("retention must be between 0 and 365 days (0 keeps everything)")
	}
	return nil
}

// panelBackupName is both the accepted filename shape and the path-traversal
// guard. Accepts the current descriptive format (pg-dump-meghify-<unix>-<id>.sql
// or sqlite-meghify-<unix>-<id>.db) as well as legacy panel-YYYYMMDD-HHMMSS files.
var panelBackupName = regexp.MustCompile(`^(?:(?:pg-dump|sqlite)-meghify-\d+-[a-z0-9]+|panel-\d{8}-\d{6})\.(sql|db)$`)

func backupToken(n int) string {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	buf := make([]byte, n)
	_, _ = rand.Read(buf)
	for i := range buf {
		buf[i] = alphabet[int(buf[i])%len(alphabet)]
	}
	return string(buf)
}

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

// prunePanelBackups applies the retention policy: artifacts older than
// retentionDays are removed (0 keeps everything) and the hard cap always keeps
// the newest ones. It runs after every backup and on every scheduler tick, so
// lowering the retention takes effect within a minute even with no new backup.
func prunePanelBackups(dataDir string, retentionDays int) {
	files, err := listPanelBackupFiles(dataDir)
	if err != nil {
		return
	}
	cutoff := time.Time{}
	if retentionDays > 0 {
		cutoff = time.Now().UTC().AddDate(0, 0, -retentionDays)
	}
	dir := panelBackupDirectory(dataDir)
	for i, file := range files {
		expired := !cutoff.IsZero() && file.CreatedAt.Before(cutoff)
		overCap := i >= panelBackupHardCap
		if expired || overCap {
			_ = os.Remove(filepath.Join(dir, file.Name))
		}
	}
}

// loadPanelBackupSettings reads the policy from the panel database, falling
// back to the defaults for an absent or malformed row.
func (s *Server) loadPanelBackupSettings(ctx context.Context) (panelBackupSettings, error) {
	out := defaultPanelBackupSettings()
	if s.store == nil {
		return out, nil
	}
	raw, err := s.store.GetSetting(ctx, panelBackupSettingsKey)
	if err != nil {
		return out, err
	}
	if strings.TrimSpace(raw) == "" {
		return out, nil
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return defaultPanelBackupSettings(), nil
	}
	if strings.TrimSpace(out.Schedule) == "" {
		out.Schedule = panelBackupDefaultSchedule
	}
	return out, nil
}

func (s *Server) savePanelBackupSettings(ctx context.Context, settings panelBackupSettings) error {
	raw, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	return s.store.SetSetting(ctx, panelBackupSettingsKey, string(raw))
}

// RunScheduledPanelBackup is the once-a-minute scheduler hook. It enforces the
// retention policy and starts a backup when the cron schedule is due. The
// newest artifact's timestamp is the last-run marker, so no extra state is
// needed - deleting backups simply makes the next run sooner.
func (s *Server) RunScheduledPanelBackup(ctx context.Context) {
	if s.cfg == nil {
		return
	}
	settings, err := s.loadPanelBackupSettings(ctx)
	if err != nil {
		if s.logger != nil {
			s.logger.Warn("panel backup: could not read settings", "error", err)
		}
		return
	}
	prunePanelBackups(s.cfg.DataDir, settings.RetentionDays)
	if !settings.Enabled {
		return
	}
	schedule, err := cron.ParseStandard(settings.Schedule)
	if err != nil {
		if s.logger != nil {
			s.logger.Warn("panel backup: invalid schedule", "schedule", settings.Schedule, "error", err)
		}
		return
	}
	files, err := listPanelBackupFiles(s.cfg.DataDir)
	if err != nil {
		if s.logger != nil {
			s.logger.Warn("panel backup: could not list backups", "error", err)
		}
		return
	}
	// Cron fields are in the server's local timezone; the artifact timestamp
	// is UTC, so convert before asking for the next occurrence.
	if len(files) > 0 && schedule.Next(files[0].CreatedAt.Local()).After(time.Now()) {
		return
	}
	// A failing backup is retried every minute otherwise (the cron tick),
	// which can be expensive (image pulls, broken connections). Back off 10
	// minutes between scheduled attempts; manual backups are not affected.
	s.panelBackupAttemptMu.Lock()
	recentAttempt := time.Since(s.panelBackupAttemptAt) < 10*time.Minute
	if !recentAttempt {
		s.panelBackupAttemptAt = time.Now()
	}
	s.panelBackupAttemptMu.Unlock()
	if recentAttempt {
		return
	}
	backup, err := s.capturePanelBackup(ctx)
	if err != nil {
		if errors.Is(err, errPanelBackupBusy) {
			return
		}
		if s.logger != nil {
			s.logger.Warn("panel backup: scheduled run failed", "error", err)
		}
		return
	}
	if s.logger != nil {
		s.logger.Info("panel backup: scheduled backup created",
			"name", backup.Name, "sizeBytes", backup.SizeBytes)
	}
}

// capturePanelBackup writes one consistent snapshot of the panel store. A
// single backup runs at a time: two pg_dumps on a small VPS would only fight
// for IO, and the helper container has one fixed name.
func (s *Server) capturePanelBackup(ctx context.Context) (*panelBackupFile, error) {
	if s.cfg == nil {
		return nil, errors.New("configuration is unavailable")
	}
	if !s.panelBackupMu.TryLock() {
		return nil, errPanelBackupBusy
	}
	defer s.panelBackupMu.Unlock()

	dir := panelBackupDirectory(s.cfg.DataDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create backup directory: %w", err)
	}

	ext := ".sql"
	prefix := "pg-dump-meghify"
	if s.cfg.Dialect == config.DialectSQLite {
		ext = ".db"
		prefix = "sqlite-meghify"
	}
	name := fmt.Sprintf("%s-%d-%s%s", prefix, time.Now().UTC().Unix(), backupToken(16), ext)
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
	if settings, err := s.loadPanelBackupSettings(ctx); err == nil {
		prunePanelBackups(s.cfg.DataDir, settings.RetentionDays)
	}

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

func (s *Server) panelBackupSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := s.loadPanelBackupSettings(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, settings)
}

func (s *Server) updatePanelBackupSettings(w http.ResponseWriter, r *http.Request) {
	var body panelBackupSettings
	if err := decode(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	body.Schedule = strings.TrimSpace(body.Schedule)
	if err := body.validate(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.savePanelBackupSettings(r.Context(), body); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// Apply a lowered retention immediately instead of waiting for the tick.
	prunePanelBackups(s.cfg.DataDir, body.RetentionDays)
	s.audit(r.Context(), r, "backup.settings", "panel_backup", "", map[string]any{
		"enabled":       body.Enabled,
		"schedule":      body.Schedule,
		"retentionDays": body.RetentionDays,
	})
	writeJSON(w, http.StatusOK, body)
}

func (s *Server) createPanelBackup(w http.ResponseWriter, r *http.Request) {
	backup, err := s.capturePanelBackup(r.Context())
	if err != nil {
		if errors.Is(err, errPanelBackupBusy) {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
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

func (s *Server) deleteAllPanelBackups(w http.ResponseWriter, r *http.Request) {
	files, err := listPanelBackupFiles(s.cfg.DataDir)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	removed := 0
	for _, file := range files {
		path, err := panelBackupPath(s.cfg.DataDir, file.Name)
		if err != nil {
			continue
		}
		if err := os.Remove(path); err == nil {
			removed++
		}
	}
	s.audit(r.Context(), r, "backup.delete_all", "panel_backup", "", map[string]any{
		"removed": removed,
	})
	writeJSON(w, http.StatusOK, map[string]int{"removed": removed})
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
