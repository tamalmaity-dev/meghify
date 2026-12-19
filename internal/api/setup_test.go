package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/tamalmaity-dev/meghify/internal/config"
)

const setupTestDSN = "postgres://meghify:supersecret@127.0.0.1:5432/meghify?sslmode=disable"

func newTestSetupServer(t *testing.T) (*SetupServer, string, *[]config.DatabaseSelection) {
	t.Helper()
	dir := t.TempDir()
	cfg := &config.Config{DataDir: dir, Env: "development"}
	var selections []config.DatabaseSelection
	s := NewSetupServer(SetupOptions{
		Config: cfg,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		OnComplete: func(sel config.DatabaseSelection) {
			selections = append(selections, sel)
		},
	})
	s.pingPostgres = func(context.Context, string) (string, error) { return "16.4", nil }
	s.openSetupDB = func(*config.Config) error { return nil }
	s.checkLocalPostgres = func(context.Context, *config.Config) (bool, string) { return true, "" }
	s.provisionLocalPostgres = func(context.Context, *config.Config, *slog.Logger) (string, error) {
		return setupTestDSN, nil
	}
	return s, dir, &selections
}

func setupRequest(t *testing.T, s *SetupServer, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	s.Router().ServeHTTP(rec, req)
	return rec
}

func decodeBody[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	return out
}

func TestSetupSessionReportsSetup(t *testing.T) {
	s, _, _ := newTestSetupServer(t)
	rec := setupRequest(t, s, http.MethodGet, "/api/auth/session", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := decodeBody[map[string]any](t, rec)
	if body["needsSetup"] != true || body["authenticated"] != false {
		t.Fatalf("session = %v, want needsSetup true and authenticated false", body)
	}
	if _, ok := body["needsBootstrap"]; !ok {
		t.Fatalf("session = %v, want needsBootstrap present", body)
	}
}

func TestSetupStatusReportsOptions(t *testing.T) {
	s, dir, _ := newTestSetupServer(t)
	s.checkLocalPostgres = func(context.Context, *config.Config) (bool, string) {
		return false, "Docker engine is not reachable"
	}
	rec := setupRequest(t, s, http.MethodGet, "/api/setup/status", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := decodeBody[setupStatusResponse](t, rec)
	if !body.NeedsSetup || body.Recommended != "postgres" {
		t.Fatalf("status = %+v, want needsSetup and postgres recommendation", body)
	}
	if body.LocalPostgresAvailable || body.LocalPostgresReason == "" {
		t.Fatalf("local postgres = %v (%q), want unavailable with a reason", body.LocalPostgresAvailable, body.LocalPostgresReason)
	}
	if body.DataDir != dir || !strings.HasSuffix(body.SQLitePath, "meghify.db") {
		t.Fatalf("paths = %q / %q", body.DataDir, body.SQLitePath)
	}
	if body.LocalPostgresImage == "" || body.LocalPostgresVolume == "" {
		t.Fatalf("local postgres metadata missing: %+v", body)
	}
}

func TestSetupTestConnection(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		s, _, _ := newTestSetupServer(t)
		rec := setupRequest(t, s, http.MethodPost, "/api/setup/test", `{"dsn":"`+setupTestDSN+`"}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d (%s), want 200", rec.Code, rec.Body.String())
		}
		body := decodeBody[map[string]any](t, rec)
		if body["ok"] != true || body["version"] != "16.4" {
			t.Fatalf("body = %v", body)
		}
	})

	t.Run("invalid dsn", func(t *testing.T) {
		s, _, _ := newTestSetupServer(t)
		rec := setupRequest(t, s, http.MethodPost, "/api/setup/test", `{"dsn":"not a url"}`)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", rec.Code)
		}
	})

	t.Run("error is sanitized", func(t *testing.T) {
		s, _, _ := newTestSetupServer(t)
		s.pingPostgres = func(_ context.Context, dsn string) (string, error) {
			return "", fmt.Errorf("connect to %s failed: password supersecret rejected", dsn)
		}
		rec := setupRequest(t, s, http.MethodPost, "/api/setup/test", `{"dsn":"`+setupTestDSN+`"}`)
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("status = %d, want 502", rec.Code)
		}
		if strings.Contains(rec.Body.String(), "supersecret") || strings.Contains(rec.Body.String(), setupTestDSN) {
			t.Fatalf("response leaked credentials: %s", rec.Body.String())
		}
	})
}

func TestSetupCompleteSQLite(t *testing.T) {
	s, dir, selections := newTestSetupServer(t)
	var opened *config.Config
	s.openSetupDB = func(cfg *config.Config) error {
		opened = cfg
		return nil
	}

	rec := setupRequest(t, s, http.MethodPost, "/api/setup/complete", `{"driver":"sqlite"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s), want 200", rec.Code, rec.Body.String())
	}
	body := decodeBody[map[string]any](t, rec)
	if body["driver"] != "sqlite" || body["ok"] != true {
		t.Fatalf("body = %v", body)
	}
	if opened == nil || opened.Dialect != config.DialectSQLite || !strings.HasSuffix(opened.DSN, "meghify.db") {
		t.Fatalf("opened config = %+v", opened)
	}
	sel, ok, err := config.LoadDatabaseSelection(dir)
	if err != nil || !ok || sel.Dialect != config.DialectSQLite {
		t.Fatalf("saved selection = %+v, %v, %v", sel, ok, err)
	}
	if len(*selections) != 1 {
		t.Fatalf("onComplete calls = %d, want 1", len(*selections))
	}

	// A second submission must not re-run setup.
	again := setupRequest(t, s, http.MethodPost, "/api/setup/complete", `{"driver":"sqlite"}`)
	if again.Code != http.StatusConflict {
		t.Fatalf("second status = %d, want 409", again.Code)
	}
}

func TestSetupCompleteExternalPostgres(t *testing.T) {
	s, dir, selections := newTestSetupServer(t)
	var opened *config.Config
	s.openSetupDB = func(cfg *config.Config) error {
		opened = cfg
		return nil
	}

	rec := setupRequest(t, s, http.MethodPost, "/api/setup/complete",
		`{"driver":"postgres","mode":"external","dsn":"`+setupTestDSN+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s), want 200", rec.Code, rec.Body.String())
	}
	if opened == nil || opened.Dialect != config.DialectPostgres || opened.DSN != setupTestDSN {
		t.Fatalf("opened config = %+v", opened)
	}
	sel, ok, err := config.LoadDatabaseSelection(dir)
	if err != nil || !ok || sel.Dialect != config.DialectPostgres || sel.DSN != setupTestDSN || sel.Managed {
		t.Fatalf("saved selection = %+v, %v, %v", sel, ok, err)
	}
	if len(*selections) != 1 || (*selections)[0].Dialect != config.DialectPostgres {
		t.Fatalf("onComplete selections = %+v", *selections)
	}
}

func TestSetupCompleteLocalPostgres(t *testing.T) {
	s, dir, _ := newTestSetupServer(t)
	if err := saveLocalPostgresPending(dir, localPostgresState{Password: "pending-secret", Port: 54329}); err != nil {
		t.Fatal(err)
	}

	rec := setupRequest(t, s, http.MethodPost, "/api/setup/complete", `{"driver":"postgres","mode":"local"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d (%s), want 200", rec.Code, rec.Body.String())
	}
	sel, ok, err := config.LoadDatabaseSelection(dir)
	if err != nil || !ok || !sel.Managed || sel.DSN != setupTestDSN {
		t.Fatalf("saved selection = %+v, %v, %v", sel, ok, err)
	}
	if _, err := os.Stat(localPostgresPendingPath(dir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("pending file still exists: %v", err)
	}
}

func TestSetupCompleteLocalPostgresNeedsDocker(t *testing.T) {
	s, dir, _ := newTestSetupServer(t)
	s.checkLocalPostgres = func(context.Context, *config.Config) (bool, string) { return false, "no docker" }

	rec := setupRequest(t, s, http.MethodPost, "/api/setup/complete", `{"driver":"postgres","mode":"local"}`)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	if _, ok, _ := config.LoadDatabaseSelection(dir); ok {
		t.Fatal("selection was saved although local postgres is unavailable")
	}
}

func TestSetupCompleteOpenFailureSavesNothing(t *testing.T) {
	s, dir, selections := newTestSetupServer(t)
	s.openSetupDB = func(*config.Config) error { return errors.New("migration exploded") }

	rec := setupRequest(t, s, http.MethodPost, "/api/setup/complete", `{"driver":"sqlite"}`)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", rec.Code)
	}
	if _, ok, _ := config.LoadDatabaseSelection(dir); ok {
		t.Fatal("selection was saved although the database could not be opened")
	}
	if len(*selections) != 0 {
		t.Fatalf("onComplete called %d times, want 0", len(*selections))
	}
}

func TestSetupCompleteRejectsBadRequests(t *testing.T) {
	cases := []string{
		`{"driver":"mysql"}`,
		`{"driver":"postgres","mode":"external"}`,
		`{"driver":"postgres","mode":"sideways"}`,
		`{"driver":"postgres","mode":"external","dsn":"not-a-url"}`,
		`{"driver":"sqlite","unknown":true}`,
	}
	for _, body := range cases {
		s, _, _ := newTestSetupServer(t)
		rec := setupRequest(t, s, http.MethodPost, "/api/setup/complete", body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("body %s: status = %d, want 400", body, rec.Code)
		}
	}
}

func TestSanitizeSetupError(t *testing.T) {
	err := fmt.Errorf("connect to %s failed: password supersecret rejected", setupTestDSN)
	got := sanitizeSetupError(err, setupTestDSN)
	if strings.Contains(got, "supersecret") || strings.Contains(got, setupTestDSN) {
		t.Fatalf("sanitizeSetupError() = %q, still contains credentials", got)
	}
	if !strings.Contains(got, "[redacted]") {
		t.Fatalf("sanitizeSetupError() = %q, want redaction markers", got)
	}
}
