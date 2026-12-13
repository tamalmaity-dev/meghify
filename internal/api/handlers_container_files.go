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
	"mime"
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
	Perms      string `json:"perms"`
	Owner      string `json:"owner"`
	Group      string `json:"group"`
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
	case "s3storage":
		storage, err := s.store.ObjectStorage.S3StorageByID(ctx, id)
		if err != nil {
			mapError(w, err)
			return nil, false
		}
		client, err = s.clientForNode(ctx, storage.NodeID)
		containerName = s3ContainerName(storage)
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
		writeError(w, http.StatusConflict, "container is not running (state: "+container.State+") — check Startup logs, or Restart the database to recreate it")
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
  o=$(stat -c '%A|%U|%G' -- "$f" 2>/dev/null)
  printf '%s\t%s\t%s\t%s\t%s\n' "$t" "$s" "$m" "$o" "$f"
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
		parts := strings.SplitN(line, "\t", 5)
		if len(parts) != 5 {
			continue
		}
		size, _ := strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64)
		mtime, _ := strconv.ParseInt(strings.TrimSpace(parts[2]), 10, 64)
		meta := strings.Split(parts[3], "|")
		for len(meta) < 3 {
			meta = append(meta, "")
		}
		entries = append(entries, containerFileEntry{
			Name:       parts[4],
			Dir:        parts[0] == "dir",
			Size:       size,
			ModifiedAt: mtime,
			Perms:      meta[0],
			Owner:      meta[1],
			Group:      meta[2],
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
	if r.URL.Query().Get("create") == "1" {
		if code, err := runContainerExec(r.Context(), target, "test", "-e", filePath); err == nil && code == 0 {
			writeError(w, http.StatusConflict, "file already exists: "+filePath)
			return
		}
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

// runContainerExecOutput runs one argv command in the container and returns
// its captured stdout (capped) with the exit code.
func runContainerExecOutput(ctx context.Context, target *containerFilesTarget, cmd ...string) (string, int, error) {
	result, err := target.client.RunExec(ctx, target.containerID, cmd, nil)
	if err != nil {
		return "", -1, err
	}
	data, err := io.ReadAll(io.LimitReader(result.Output, 64<<10))
	result.Output.Close()
	if err != nil {
		return "", -1, err
	}
	code, err := result.Wait(ctx)
	return string(data), code, err
}

// runContainerExec runs one argv command in the container, discarding its
// output, and returns the exit code.
func runContainerExec(ctx context.Context, target *containerFilesTarget, cmd ...string) (int, error) {
	result, err := target.client.RunExec(ctx, target.containerID, cmd, nil)
	if err != nil {
		return -1, err
	}
	_, _ = io.Copy(io.Discard, result.Output)
	result.Output.Close()
	return result.Wait(ctx)
}

func (s *Server) mkdirContainerFile(w http.ResponseWriter, r *http.Request, kind string) {
	target, ok := s.containerFilesTargetFor(w, r, kind, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	dir := cleanContainerPath(r.URL.Query().Get("path"))
	if dir == "/" {
		writeError(w, http.StatusBadRequest, "path must name a new folder")
		return
	}
	code, err := runContainerExec(r.Context(), target, "mkdir", "--", dir)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if code != 0 {
		writeError(w, http.StatusConflict, "could not create folder (already exists, or parent directory missing): "+dir)
		return
	}
	s.audit(r.Context(), r, "container.folder_create", kind, chi.URLParam(r, "id"), map[string]any{"path": dir})
	writeJSON(w, http.StatusOK, map[string]any{"path": dir})
}

func (s *Server) deleteContainerFile(w http.ResponseWriter, r *http.Request, kind string) {
	target, ok := s.containerFilesTargetFor(w, r, kind, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	filePath := cleanContainerPath(r.URL.Query().Get("path"))
	if filePath == "/" {
		writeError(w, http.StatusBadRequest, "refusing to delete the container root")
		return
	}
	code, err := runContainerExec(r.Context(), target, "rm", "-rf", "--", filePath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if code != 0 {
		writeError(w, http.StatusInternalServerError, "delete failed: "+filePath)
		return
	}
	s.audit(r.Context(), r, "container.file_delete", kind, chi.URLParam(r, "id"), map[string]any{"path": filePath})
	writeJSON(w, http.StatusOK, map[string]any{"path": filePath})
}

const containerUploadMaxBytes = 64 << 20

func (s *Server) uploadContainerFile(w http.ResponseWriter, r *http.Request, kind string) {
	target, ok := s.containerFilesTargetFor(w, r, kind, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	dir := cleanContainerPath(r.URL.Query().Get("path"))
	r.Body = http.MaxBytesReader(w, r.Body, containerUploadMaxBytes+(1<<20))
	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "expected a multipart file upload")
		return
	}
	defer file.Close()
	name := path.Base(strings.ReplaceAll(header.Filename, "\\", "/"))
	if name == "" || name == "." || name == "/" {
		writeError(w, http.StatusBadRequest, "invalid file name")
		return
	}
	data, err := io.ReadAll(io.LimitReader(file, containerUploadMaxBytes+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "could not read upload")
		return
	}
	if len(data) > containerUploadMaxBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "upload too large (max 64 MiB)")
		return
	}
	dest := cleanContainerPath(path.Join(dir, name))
	if err := writeContainerFile(r.Context(), target, dest, data); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r.Context(), r, "container.file_upload", kind, chi.URLParam(r, "id"), map[string]any{
		"path": dest, "bytes": len(data),
	})
	writeJSON(w, http.StatusOK, map[string]any{"path": dest, "size": len(data)})
}

const containerDownloadMaxBytes = 256 << 20

func (s *Server) downloadContainerFile(w http.ResponseWriter, r *http.Request, kind string) {
	target, ok := s.containerFilesTargetFor(w, r, kind, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	filePath := cleanContainerPath(r.URL.Query().Get("path"))
	if filePath == "/" {
		writeError(w, http.StatusBadRequest, "path must name a file")
		return
	}
	ctx := r.Context()
	if code, err := runContainerExec(ctx, target, "test", "-d", filePath); err == nil && code == 0 {
		writeError(w, http.StatusBadRequest, "path is a directory: "+filePath)
		return
	}
	statResult, err := target.client.RunExec(ctx, target.containerID, []string{"stat", "-c", "%s", "--", filePath}, nil)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	rawSize, _ := io.ReadAll(io.LimitReader(statResult.Output, 64))
	statResult.Output.Close()
	code, err := statResult.Wait(ctx)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if code != 0 {
		writeError(w, http.StatusNotFound, "file not found: "+filePath)
		return
	}
	size, _ := strconv.ParseInt(strings.TrimSpace(string(rawSize)), 10, 64)
	if size > containerDownloadMaxBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "file too large to download here (max 256 MiB)")
		return
	}
	result, err := target.client.RunExec(ctx, target.containerID, []string{"cat", filePath}, nil)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer result.Output.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{
		"filename": path.Base(filePath),
	}))
	if size > 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	}
	_, _ = io.Copy(w, io.LimitReader(result.Output, containerDownloadMaxBytes+1))
	_, _ = result.Wait(ctx)
}

func (s *Server) applicationFileDownload(w http.ResponseWriter, r *http.Request) {
	s.downloadContainerFile(w, r, "application")
}

func (s *Server) databaseFileDownload(w http.ResponseWriter, r *http.Request) {
	s.downloadContainerFile(w, r, "database")
}

func (s *Server) applicationFileMkdir(w http.ResponseWriter, r *http.Request) {
	s.mkdirContainerFile(w, r, "application")
}

func (s *Server) databaseFileMkdir(w http.ResponseWriter, r *http.Request) {
	s.mkdirContainerFile(w, r, "database")
}

func (s *Server) applicationFileUpload(w http.ResponseWriter, r *http.Request) {
	s.uploadContainerFile(w, r, "application")
}

func (s *Server) databaseFileUpload(w http.ResponseWriter, r *http.Request) {
	s.uploadContainerFile(w, r, "database")
}

func (s *Server) applicationFileDelete(w http.ResponseWriter, r *http.Request) {
	s.deleteContainerFile(w, r, "application")
}

func (s *Server) databaseFileDelete(w http.ResponseWriter, r *http.Request) {
	s.deleteContainerFile(w, r, "database")
}
