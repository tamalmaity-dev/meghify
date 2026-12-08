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

	"github.com/tamalmaity-dev/meghify/internal/config"
	"github.com/tamalmaity-dev/meghify/internal/db"
)

func volumeTestServer(t *testing.T) (*Server, string) {
	t.Helper()
	handle, err := db.OpenPath("file:" + filepath.ToSlash(filepath.Join(t.TempDir(), "volumes.db")))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = handle.Close() })
	store := db.OpenStore(handle)
	server := &Server{store: store, logger: slog.Default(), cfg: &config.Config{}}

	ctx := context.Background()
	project := &db.Project{ID: db.NewID(), Name: "p"}
	if err := store.Projects.CreateProject(ctx, project); err != nil {
		t.Fatal(err)
	}
	env := &db.Environment{ID: db.NewID(), ProjectID: project.ID, Name: "production"}
	if err := store.Projects.CreateEnvironment(ctx, env); err != nil {
		t.Fatal(err)
	}
	app := &db.Application{
		ID: db.NewID(), EnvironmentID: env.ID, Name: "worker",
		Port: 3000, Status: db.StatusRunning,
	}
	if err := store.Applications.CreateApplication(ctx, app); err != nil {
		t.Fatal(err)
	}
	return server, app.ID
}

func volumeRouter(server *Server) http.Handler {
	router := chi.NewRouter()
	router.Post("/applications/{id}/volumes", server.createVolume)
	router.Put("/applications/{id}/volumes/{volumeID}", server.updateVolume)
	router.Get("/applications/{id}/volumes/{volumeID}/content", server.volumeContent)
	router.Delete("/applications/volumes/{volumeID}", server.deleteVolume)
	router.Get("/applications/{id}/volumes", server.listVolumes)
	return router
}

func doVolume(t *testing.T, router http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	var reader *strings.Reader
	if body != "" {
		reader = strings.NewReader(body)
	} else {
		reader = strings.NewReader("")
	}
	router.ServeHTTP(recorder, httptest.NewRequest(method, path, reader))
	return recorder
}

func TestVolumeFileMountLifecycle(t *testing.T) {
	server, appID := volumeTestServer(t)
	router := volumeRouter(server)

	recorder := doVolume(t, router, http.MethodPost, "/applications/"+appID+"/volumes",
		`{"kind":"file","mountPath":"/app/config.json","content":"{\"debug\":false}","readOnly":true}`)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("create file mount: %d %s", recorder.Code, recorder.Body.String())
	}
	var created db.Volume
	if err := json.Unmarshal(recorder.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Kind != db.VolumeKindFile || created.Name != "config.json" {
		t.Fatalf("created = %+v, want file kind with derived name", created)
	}
	if strings.Contains(recorder.Body.String(), "debug") {
		t.Fatalf("create response leaked file content: %s", recorder.Body.String())
	}

	// Duplicate mount path is refused.
	recorder = doVolume(t, router, http.MethodPost, "/applications/"+appID+"/volumes",
		`{"kind":"volume","name":"data","mountPath":"/app/config.json"}`)
	if recorder.Code != http.StatusConflict {
		t.Fatalf("duplicate mount path: %d %s, want 409", recorder.Code, recorder.Body.String())
	}

	// Content endpoint returns the stored payload for the editor.
	recorder = doVolume(t, router, http.MethodGet,
		"/applications/"+appID+"/volumes/"+created.ID+"/content", "")
	var contentResp struct {
		Content string `json:"content"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &contentResp); err != nil {
		t.Fatal(err)
	}
	if recorder.Code != http.StatusOK || contentResp.Content != `{"debug":false}` {
		t.Fatalf("content: %d %s", recorder.Code, recorder.Body.String())
	}

	// Update the content.
	recorder = doVolume(t, router, http.MethodPut, "/applications/"+appID+"/volumes/"+created.ID,
		`{"mountPath":"/app/config.json","content":"{\"debug\":true}","readOnly":false}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("update file mount: %d %s", recorder.Code, recorder.Body.String())
	}
	recorder = doVolume(t, router, http.MethodGet,
		"/applications/"+appID+"/volumes/"+created.ID+"/content", "")
	if err := json.Unmarshal(recorder.Body.Bytes(), &contentResp); err != nil {
		t.Fatal(err)
	}
	if contentResp.Content != `{"debug":true}` {
		t.Fatalf("updated content not stored: %s", recorder.Body.String())
	}

	// Kind is immutable.
	recorder = doVolume(t, router, http.MethodPut, "/applications/"+appID+"/volumes/"+created.ID,
		`{"kind":"volume","name":"x","mountPath":"/data"}`)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("kind change: %d %s, want 400", recorder.Code, recorder.Body.String())
	}

	// List must not leak content.
	recorder = doVolume(t, router, http.MethodGet, "/applications/"+appID+"/volumes", "")
	if strings.Contains(recorder.Body.String(), "debug") {
		t.Fatalf("list leaked file content: %s", recorder.Body.String())
	}
}

func TestVolumeKindValidation(t *testing.T) {
	server, appID := volumeTestServer(t)
	router := volumeRouter(server)
	cases := []struct {
		name string
		body string
	}{
		{"volume needs name", `{"kind":"volume","mountPath":"/data"}`},
		{"unknown kind", `{"kind":"bogus","name":"x","mountPath":"/data"}`},
		{"host source relative", `{"kind":"host_dir","sourcePath":"srv/data","mountPath":"/data"}`},
		{"host source root", `{"kind":"host_dir","sourcePath":"/","mountPath":"/data"}`},
		{"host source proc", `{"kind":"host_dir","sourcePath":"/proc/self","mountPath":"/data"}`},
		{"file mount is dir", `{"kind":"file","mountPath":"/app/config/","content":"x"}`},
		{"file content too big", `{"kind":"file","mountPath":"/app/big.bin","content":"` + strings.Repeat("x", (1<<20)+1) + `"}`},
	}
	for _, tc := range cases {
		recorder := doVolume(t, router, http.MethodPost, "/applications/"+appID+"/volumes", tc.body)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400 (%s)", tc.name, recorder.Code, recorder.Body.String())
		}
	}

	// A valid host directory mount.
	recorder := doVolume(t, router, http.MethodPost, "/applications/"+appID+"/volumes",
		`{"kind":"host_dir","sourcePath":"/srv/app-data/","mountPath":"/data","readOnly":true}`)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("host_dir create: %d %s", recorder.Code, recorder.Body.String())
	}
	var created db.Volume
	if err := json.Unmarshal(recorder.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.SourcePath != "/srv/app-data" || created.Name != "app-data" {
		t.Fatalf("host_dir normalized = %+v", created)
	}

	// Deleting a host mount deletes only the record (no engine needed).
	recorder = doVolume(t, router, http.MethodDelete, "/applications/volumes/"+created.ID, "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("host_dir delete: %d %s", recorder.Code, recorder.Body.String())
	}
}
