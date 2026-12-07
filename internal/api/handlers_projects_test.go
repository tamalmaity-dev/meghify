package api

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/tamalmaity-dev/meghify/internal/db"
)

func TestProjectDuplicateNameRejected(t *testing.T) {
	handle, err := db.OpenPath("file:" + filepath.ToSlash(filepath.Join(t.TempDir(), "projects.db")))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = handle.Close() })
	store := db.OpenStore(handle)
	server := &Server{store: store, logger: slog.Default()}
	ctx := context.Background()

	if err := store.Projects.CreateProject(ctx, &db.Project{ID: "p-roopsa", Name: "Roopsa"}); err != nil {
		t.Fatal(err)
	}
	if err := store.Projects.CreateProject(ctx, &db.Project{ID: "p-other", Name: "OrchidOaks"}); err != nil {
		t.Fatal(err)
	}

	router := chi.NewRouter()
	router.Post("/projects", server.createProject)
	router.Put("/projects/{id}", server.updateProject)

	post := func(body string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/projects", strings.NewReader(body)))
		return recorder
	}
	put := func(id, body string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPut, "/projects/"+id, strings.NewReader(body)))
		return recorder
	}

	// Same name in different case is a duplicate.
	if recorder := post(`{"name":"roopsa"}`); recorder.Code != http.StatusConflict {
		t.Fatalf("duplicate create = %d: %s", recorder.Code, recorder.Body.String())
	}
	if recorder := post(`{"name":"  Roopsa  "}`); recorder.Code != http.StatusConflict {
		t.Fatalf("padded duplicate create = %d: %s", recorder.Code, recorder.Body.String())
	}
	// A fresh name works.
	if recorder := post(`{"name":"KodexLab"}`); recorder.Code != http.StatusCreated {
		t.Fatalf("fresh create = %d: %s", recorder.Code, recorder.Body.String())
	}
	// Renaming another project onto a taken name is refused…
	if recorder := put("p-other", `{"name":"ROOPSA"}`); recorder.Code != http.StatusConflict {
		t.Fatalf("rename onto taken = %d: %s", recorder.Code, recorder.Body.String())
	}
	// …but renaming a project to its own name (any case) is fine.
	if recorder := put("p-roopsa", `{"name":"ROOPSA"}`); recorder.Code != http.StatusOK {
		t.Fatalf("self rename = %d: %s", recorder.Code, recorder.Body.String())
	}
}
