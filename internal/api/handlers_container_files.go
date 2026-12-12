package api

// Container file browsing/editing for the Files sections (applications and
// databases). Listing goes through a tar stream of one directory level —
// `tar` exists in virtually every workload image and its output is parseable
// without shell-output guessing. Reads are `cat` execs capped at 2 MiB with
// a NUL-byte binary check; writes stream a one-entry tar back through
// CopyToContainer. Everything requires a running container (exec) and
// resolves the workload's current slot container by label name.

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/tamalmaity-dev/meghify/internal/deploy"
	"github.com/tamalmaity-dev/meghify/internal/docker"
)

const containerFileMaxBytes = 2 << 20

var (
	errContainerFileTooLarge  = errors.New("file is too large to edit here (max 2 MiB)")
	errContainerFileBinary    = errors.New("binary file — cannot edit as text")
	errContainerFileNotFound  = errors.New("file not found")
	errContainerFileMalformed = errors.New("invalid container path")
)

type containerFileEntry struct {
	Name       string `json:"name"`
	Dir        bool   `json:"dir"`
	Size       int64  `json:"size"`
	ModifiedAt int64  `json:"modifiedAt"`
}

type containerFilesTarget struct {
	client      *docker.Client
	containerID string
}

// cleanContainerPath normalizes a requested in-container path: always
// absolute, dot segments resolved against the root, never escapable.
func cleanContainerPath(p string) string {
	if strings.TrimSpace(p) == "" {
		return "/"
	}
	return path.Clean("/" + p)
}

// containerFilesTargetFor resolves the running slot container for a workload
// kind ("application" or "database"), writing the error response itself on
// failure.
func (s *Server) containerFilesTargetFor(w http.ResponseWriter, r *http.Request, kind, id string) (*containerFilesTarget, bool) {
	ctx := r.Context()
	var (
		client        *docker.Client
		containerName string
		err           error
	)
	switch kind {
	case "application":
		app, err := s.store.Applications.ApplicationByID(ctx, id)
		if err != nil {
			mapError(w, err)
			return nil, false
		}
		client, err = s.clientForNode(ctx, app.NodeID)
		containerName = deploy.ContainerName(app)
	case "database":
		database, err := s.store.Resources.DatabaseByID(ctx, id)
		if err != nil {
			mapError(w, err)
			return nil, false
		}
		client, err = s.clientForNode(ctx, database.NodeID)
		containerName = databaseContainerName(database)
	default:
		writeError(w, http.StatusBadRequest, "unknown workload kind")
		return nil, false
	}
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return nil, false
	}
	container, err := client.ContainerByName(ctx, containerName)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return nil, false
	}
	if container == nil {
		writeError(w, http.StatusNotFound, "container not found (is the workload deployed?)")
		return nil, false
	}
	if container.State != "running" {
		writeError(w, http.StatusConflict, "container is not running")
		return nil, false
	}
	return &containerFilesTarget{client: client, containerID: container.ID}, true
}

// listContainerDir scans one directory level with a portable sh loop
// (stat with wc/date fallbacks) emitting TSV rows: type, size, mtime, name.
// Archiving the whole directory with tar was tried first and fails on
// real root filesystems (proc/sys/dev entries make tar exit non-zero).
func listContainerDir(ctx context.Context, target *containerFilesTarget, dir string) ([]containerFileEntry, error) {
	script := `cd "$1" || exit 1
for f in * .[!.]* ..?*; do
  [ -e "$f" ] || [ -L "$f" ] || continue
  if [ -L "$f" ]; then t=link; elif [ -d "$f" ]; then t=dir; else t=file; fi
  s=$(stat -c %s -- "$f" 2>/dev/null || wc -c < "$f" 2>/dev/null || echo 0)
  m=$(stat -c %Y -- "$f" 2>/dev/null || date -r "$f" +%s 2>/dev/null || echo 0)
  printf '%s\t%s\t%s\t%s\n' "$t" "$s" "$m" "$f"
done`
	result, err := target.client.RunExec(ctx, target.containerID, []string{"sh", "-c", script, "sh", dir}, nil)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(result.Output, 4<<20))
	result.Output.Close()
	if err != nil {
		return nil, err
	}
	code, err := result.Wait(ctx)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, errContainerFileNotFound
	}
	entries := []containerFileEntry{}
	for _, line := range strings.Split(strings.TrimRight(string(data), "\n"), "\n") {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 4)
		if len(parts) != 4 {
			continue
		}
		size, _ := strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64)
		mtime, _ := strconv.ParseInt(strings.TrimSpace(parts[2]), 10, 64)
		entries = append(entries, containerFileEntry{
			Name:       parts[3],
			Dir:        parts[0] == "dir",
			Size:       size,
			ModifiedAt: mtime,
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Dir != entries[j].Dir {
			return entries[i].Dir
		}
		return entries[i].Name < entries[j].Name
	})
	return entries, nil
}

func readContainerFile(ctx context.Context, target *containerFilesTarget, filePath string) ([]byte, error) {
	result, err := target.client.RunExec(ctx, target.containerID, []string{"cat", filePath}, nil)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(result.Output, containerFileMaxBytes+1))
	result.Output.Close()
	if err != nil {
		return nil, err
	}
	code, err := result.Wait(ctx)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, errContainerFileNotFound
	}
	if len(data) > containerFileMaxBytes {
		return nil, errContainerFileTooLarge
	}
	if bytes.Contains(data, []byte{0}) {
		return nil, errContainerFileBinary
	}
	return data, nil
}

func writeContainerFile(ctx context.Context, target *containerFilesTarget, filePath string, content []byte) error {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	header := &tar.Header{
		Name: strings.TrimPrefix(filePath, "/"),
		Mode: 0o644,
		Size: int64(len(content)),
	}
	if err := tw.WriteHeader(header); err != nil {
		return err
	}
	if _, err := tw.Write(content); err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return target.client.CopyToContainer(ctx, target.containerID, "/", &buf)
}

func (s *Server) listContainerFiles(w http.ResponseWriter, r *http.Request, kind string) {
	target, ok := s.containerFilesTargetFor(w, r, kind, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	dir := cleanContainerPath(r.URL.Query().Get("path"))
	entries, err := listContainerDir(r.Context(), target, dir)
	if err != nil {
		if errors.Is(err, errContainerFileNotFound) {
			writeError(w, http.StatusNotFound, "directory not found: "+dir)
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": dir, "entries": entries})
}

func (s *Server) readContainerFileHandler(w http.ResponseWriter, r *http.Request, kind string) {
	target, ok := s.containerFilesTargetFor(w, r, kind, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	filePath := cleanContainerPath(r.URL.Query().Get("path"))
	if filePath == "/" {
		writeError(w, http.StatusBadRequest, "path must name a file")
		return
	}
	data, err := readContainerFile(r.Context(), target, filePath)
	if err != nil {
		switch {
		case errors.Is(err, errContainerFileNotFound):
			writeError(w, http.StatusNotFound, "file not found: "+filePath)
		case errors.Is(err, errContainerFileTooLarge), errors.Is(err, errContainerFileBinary):
			writeError(w, http.StatusUnprocessableEntity, err.Error())
		default:
			writeError(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":    filePath,
		"content": string(data),
		"size":    len(data),
	})
}

func (s *Server) writeContainerFileHandler(w http.ResponseWriter, r *http.Request, kind string) {
	target, ok := s.containerFilesTargetFor(w, r, kind, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	filePath := cleanContainerPath(r.URL.Query().Get("path"))
	if filePath == "/" {
		writeError(w, http.StatusBadRequest, "path must name a file")
		return
	}
	var body struct {
		Content string `json:"content"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, containerFileMaxBytes+4096))
	if err != nil {
		writeError(w, http.StatusBadRequest, "file content too large (max 2 MiB)")
		return
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if len(body.Content) > containerFileMaxBytes {
		writeError(w, http.StatusBadRequest, "file content too large (max 2 MiB)")
		return
	}
	if err := writeContainerFile(r.Context(), target, filePath, []byte(body.Content)); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r.Context(), r, "container.file_write", kind, chi.URLParam(r, "id"), map[string]any{
		"path": filePath, "bytes": len(body.Content),
	})
	writeJSON(w, http.StatusOK, map[string]any{"path": filePath, "size": len(body.Content)})
}

func (s *Server) applicationFilesList(w http.ResponseWriter, r *http.Request) {
	s.listContainerFiles(w, r, "application")
}

func (s *Server) applicationFileRead(w http.ResponseWriter, r *http.Request) {
	s.readContainerFileHandler(w, r, "application")
}

func (s *Server) applicationFileWrite(w http.ResponseWriter, r *http.Request) {
	s.writeContainerFileHandler(w, r, "application")
}

func (s *Server) databaseFilesList(w http.ResponseWriter, r *http.Request) {
	s.listContainerFiles(w, r, "database")
}

func (s *Server) databaseFileRead(w http.ResponseWriter, r *http.Request) {
	s.readContainerFileHandler(w, r, "database")
}

func (s *Server) databaseFileWrite(w http.ResponseWriter, r *http.Request) {
	s.writeContainerFileHandler(w, r, "database")
}
