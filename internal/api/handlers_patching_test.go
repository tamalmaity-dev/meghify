package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/tamalmaity-dev/meghify/internal/db"
)

func TestPatchSettingsValidationAndStatus(t *testing.T) {
	handle, err := db.OpenPath("file:" + filepath.ToSlash(filepath.Join(t.TempDir(), "patch.db")))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = handle.Close() })
	server := &Server{store: db.OpenStore(handle), logger: slog.Default()}

	router := chi.NewRouter()
	router.Get("/patching/status", server.patchStatus)
	router.Put("/patching/settings", server.updatePatchSettings)

	// Status works before anything is configured (defaults, honest manager).
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/patching/status", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", recorder.Code, recorder.Body.String())
	}
	var payload struct {
		Settings struct {
			CheckFrequency string `json:"checkFrequency"`
		} `json:"settings"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Settings.CheckFrequency != db.PatchFrequencyWeekly {
		t.Fatalf("default frequency = %q, want weekly", payload.Settings.CheckFrequency)
	}

	put := func(body string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPut, "/patching/settings", strings.NewReader(body)))
		return recorder
	}
	if recorder := put(`{"checkFrequency":"hourly"}`); recorder.Code != http.StatusBadRequest {
		t.Fatalf("bad frequency status = %d, want 400", recorder.Code)
	}
	if recorder := put(`{"maintenanceWindow":"25:99"}`); recorder.Code != http.StatusBadRequest {
		t.Fatalf("bad window status = %d, want 400", recorder.Code)
	}
	recorder = put(`{"checkFrequency":"daily","maintenanceWindow":"03:30","autoSecurity":false}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("valid put status = %d: %s", recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), `"checkFrequency":"daily"`) ||
		!strings.Contains(recorder.Body.String(), `"maintenanceWindow":"03:30"`) {
		t.Fatalf("saved settings not reflected: %s", recorder.Body.String())
	}
}
