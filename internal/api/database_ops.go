package api

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/tamalmaity-dev/meghify/internal/db"
	"github.com/tamalmaity-dev/meghify/internal/docker"
)


// databaseOpWriter captures streamed output (image pull progress, lifecycle
// lines) into a capped tail, flushing to the operation row at most every
// 400ms so the UI can poll live logs during a long pull.
type databaseOpWriter struct {
	mu        sync.Mutex
	tail      string
	lastFlush time.Time
	flush     func(string)
}

func (w *databaseOpWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.tail += string(p)
	if len(w.tail) > 64_000 {
		w.tail = w.tail[len(w.tail)-64_000:]
	}
	if time.Since(w.lastFlush) >= 400*time.Millisecond {
		w.flushLocked()
	}
	return len(p), nil
}

func (w *databaseOpWriter) flushLocked() {
	if w.flush != nil {
		w.flush(w.tail)
	}
	w.lastFlush = time.Now()
}

// Flush persists the current tail immediately.
func (w *databaseOpWriter) Flush() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.flushLocked()
}

func (w *databaseOpWriter) tailText() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.tail
}

// databaseOperationRun tracks one recorded lifecycle operation and its log.
type databaseOperationRun struct {
	server  *Server
	id      string
	writer  *databaseOpWriter
	started time.Time
}

func (s *Server) beginDatabaseOperation(ctx context.Context, databaseID, action string) *databaseOperationRun {
	op := &db.DatabaseOperation{
		ID: db.NewID(), DatabaseID: databaseID, Action: action,
		Status: db.DBOpRunning, StartedAt: time.Now().UTC(),
	}
	_ = s.store.Resources.CreateDatabaseOperation(ctx, op)
	run := &databaseOperationRun{server: s, id: op.ID, started: op.StartedAt}
	run.writer = &databaseOpWriter{
		flush: func(tail string) {
			_ = s.store.Resources.UpdateDatabaseOperationOutput(context.Background(), op.ID, tail)
		},
	}
	return run
}

func (r *databaseOperationRun) log(line string) {
	if r == nil || r.writer == nil {
		return
	}
	_, _ = r.writer.Write([]byte(line + "\n"))
}

func (r *databaseOperationRun) finish(errText string) {
	if r == nil {
		return
	}
	r.writer.Flush()
	finished := time.Now().UTC()
	_ = r.server.store.Resources.FinishDatabaseOperation(context.Background(), r.id,
		finished, finished.Sub(r.started).Milliseconds(), r.writer.tailText(), errText)
}

// pullProgressLine matches daemon layer-progress lines
// ("1645cfdb7f22 Downloading 67.11MB") which stay unindented in the log.
var pullProgressLinePattern = regexp.MustCompile(`^(?:sha256:)?[0-9a-f]{12,64} (Downloading|Download complete|Extracting|Pull complete|Already exists|Verifying Checksum|Waiting|Retrying)( |$)`)

// pullLogWriter reshapes raw pull output into the familiar startup-log
// format: a summary "Image <ref> Pulling" line, layer progress lines kept
// verbatim, other daemon lines indented, and the noisy Digest/Status tail
// dropped (the caller logs the "Pulled" summary itself).
type pullLogWriter struct {
	op        *databaseOperationRun
	ref       string
	buf       string
	announced bool
}

func newPullLogWriter(op *databaseOperationRun, ref string) io.Writer {
	if op == nil {
		return io.Discard
	}
	return &pullLogWriter{op: op, ref: ref}
}

func (w *pullLogWriter) Write(p []byte) (int, error) {
	w.buf += string(p)
	for {
		idx := strings.IndexByte(w.buf, '\n')
		if idx < 0 {
			break
		}
		line := w.buf[:idx]
		w.buf = w.buf[idx+1:]
		if out := w.transform(line); out != "" {
			w.op.log(out)
		}
	}
	return len(p), nil
}

func (w *pullLogWriter) transform(line string) string {
	t := strings.TrimRight(line, "\r")
	if strings.HasPrefix(t, "Digest:") || strings.HasPrefix(t, "sha256:") ||
		strings.HasPrefix(t, "Status: Image is up to date") {
		return ""
	}
	if strings.Contains(t, "Pulling from ") {
		if w.announced {
			return ""
		}
		w.announced = true
		return "  Image " + w.ref + " Pulling"
	}
	if pullProgressLinePattern.MatchString(t) {
		return t
	}
	return "  " + t
}

// databaseStoredCredentials reads the sealed credential variables back. The
// kind default user fills in when nothing was stored (legacy rows).
func (s *Server) databaseStoredCredentials(ctx context.Context, database *db.Database) databaseCredentials {
	creds := databaseCredentials{User: specForDatabase(database).User}
	if vars, err := s.store.Applications.EnvVarsByTarget(ctx, db.TargetDatabase, database.ID); err == nil {
		for _, variable := range vars {
			plain, oerr := s.auth.Open(variable.ValueEnc)
			if oerr != nil {
				continue
			}
			switch variable.Key {
			case "ROOT_PASSWORD":
				creds.Password = plain
			case "DATABASE_USER":
				creds.User = plain
			case "DATABASE_NAME":
				creds.InitialDatabase = plain
			case "INITDB_ARGS":
				creds.InitArgs = plain
			case "HOST_AUTH_METHOD":
				creds.HostAuthMethod = plain
			case "SSL_ENABLED":
				creds.SSLEnabled = plain == "true"
			case "SSL_MODE":
				creds.SSLMode = plain
			}
		}
	}
	if creds.SSLMode == "" {
		creds.SSLMode = "require"
	}
	return creds
}

// createDatabaseContainer (re)creates and starts the container for a stored
// database definition, pulling its image first. Data volume and credentials
// always come from the stored record.
func (s *Server) createDatabaseContainer(ctx context.Context, database *db.Database, op *databaseOperationRun) error {
	client, err := s.clientForNode(ctx, database.NodeID)
	if err != nil {
		return err
	}
	defaults := specForDatabase(database)
	var sink io.Writer = io.Discard
	if op != nil {
		sink = newPullLogWriter(op, defaults.Image)
		op.log("Starting database.")
		op.log("Pulling " + defaults.Image + " image.")
	}
	if err := client.PullImage(ctx, defaults.Image, sink); err != nil {
		return fmt.Errorf("pull image: %w", err)
	}
	if op != nil {
		op.log("  Image " + defaults.Image + " Pulled")
		op.log("Volume " + databaseVolumeName(database) + " Creating")
	}
	creds := s.databaseStoredCredentials(ctx, database)
	containerID, err := client.CreateContainer(ctx, dockerSpec{
		Name:              databaseContainerName(database),
		Image:             defaults.Image,
		Env:               databaseEnv(database.Kind, creds),
		Cmd:               databaseCmd(database.Kind, creds),
		Labels:            map[string]string{"meghify.resource": "database", "meghify.database": database.ID},
		Ports:             map[int]int{defaults.Port: database.PublicPort},
		Restart:           "unless-stopped",
		Volumes:           []mountSpec{{Source: databaseVolumeName(database), Target: defaults.DataPath}},
		CPULimit:          database.CPULimit,
		MemoryLimit:       database.MemoryLimitBytes,
		CPUShares:         specCPUSharesFor(database.CPUShares),
		CpusetCpus:        database.CpusetCpus,
		MemoryReservation: database.MemoryReservationBytes,
		MemorySwap:        database.MemorySwapBytes,
		Swappiness:        specSwappinessFor(database.Swappiness),
	}.toDocker())
	if err != nil {
		return err
	}
	if op != nil {
		op.log("Volume " + databaseVolumeName(database) + " Created")
		op.log("Container " + databaseContainerName(database) + " Creating")
		op.log("Container " + databaseContainerName(database) + " Created")
		op.log("Container " + databaseContainerName(database) + " Starting")
	}
	if err := client.StartContainer(ctx, containerID); err != nil {
		return err
	}
	if op != nil {
		op.log("Database started.")
		op.log("  Container " + databaseContainerName(database) + " Started")
	}
	// StartContainer returning only means the process launched â€” an image
	// whose entrypoint rejects its configuration (e.g. Postgres 18 with a
	// pre-18 volume path) exits a moment later and restart-loops, which used
	// to leave the record claiming "running" while Terminal/Files/Metrics
	// all (correctly) reported a dead container. Verify briefly and fail
	// loudly with the container's own output instead.
	if err := confirmDatabaseStartup(ctx, client, containerID); err != nil {
		if op != nil {
			op.log("Container failed to stay running: " + err.Error())
			if tail, terr := client.TailContainerLogs(ctx, containerID, "40", 8*1024); terr == nil && strings.TrimSpace(tail) != "" {
				op.log("Recent container output:\n" + tail)
			}
		}
		s.store.Resources.PatchDatabaseStatus(ctx, database.ID, db.StatusError)
		return fmt.Errorf("container failed to stay running: %w (see Startup logs)", err)
	}
	s.store.Resources.PatchDatabaseStatus(ctx, database.ID, db.StatusRunning)
	return nil
}

// confirmDatabaseStartup polls the freshly started container for a short
// window, failing on exit/death/restart-loop. Mirrors the deploy pipeline's
// confirmStartup, with a shorter window suited to synchronous start actions.
func confirmDatabaseStartup(ctx context.Context, client *docker.Client, containerID string) error {
	deadline := time.Now().Add(4 * time.Second)
	for {
		info, err := client.InspectContainer(ctx, containerID)
		if err != nil {
			return err
		}
		if info.State != nil {
			status := info.State.Status
			if status == "exited" || status == "dead" || status == "restarting" || info.RestartCount > 0 {
				reason := status
				if info.RestartCount > 0 {
					reason = fmt.Sprintf("restart loop (%d restarts)", info.RestartCount)
				}
				if info.State.OOMKilled {
					reason += "; killed because its memory limit was reached"
				}
				if info.State.ExitCode != 0 && status == "exited" {
					reason += fmt.Sprintf(" (exit %d)", info.State.ExitCode)
				}
				return fmt.Errorf("container %s", reason)
			}
		}
		if time.Now().After(deadline) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(400 * time.Millisecond):
		}
	}
}

// removeDatabaseContainer stops and deletes the container (never the data
// volume), so the next start recreates it from the current record.
func (s *Server) removeDatabaseContainer(ctx context.Context, database *db.Database) error {
	client, err := s.clientForNode(ctx, database.NodeID)
	if err != nil {
		return err
	}
	container, err := client.ContainerByName(ctx, databaseContainerName(database))
	if err != nil || container == nil {
		return err
	}
	_ = client.StopContainer(ctx, container.ID, 20*time.Second)
	return client.RemoveContainer(ctx, container.ID)
}

