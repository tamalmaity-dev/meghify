package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tamalmaity-dev/meghify/internal/db"
	"github.com/tamalmaity-dev/meghify/internal/updateprogress"
)

func TestFetchLatestRelease(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"tag_name":"v0.8.0","html_url":"https://example.test/release","published_at":"2026-01-01T00:00:00Z"}`))
	}))
	defer server.Close()

	previous := latestReleaseURL
	latestReleaseURL = server.URL
	defer func() { latestReleaseURL = previous }()

	release, err := fetchLatestRelease(context.Background())
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if release.TagName != "v0.8.0" {
		t.Fatalf("tag = %q, want v0.8.0", release.TagName)
	}
	if release.HTMLURL != "https://example.test/release" {
		t.Fatalf("url = %q", release.HTMLURL)
	}
}

func TestFetchLatestReleaseRejectsHTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "rate limited", http.StatusForbidden)
	}))
	defer server.Close()

	previous := latestReleaseURL
	latestReleaseURL = server.URL
	defer func() { latestReleaseURL = previous }()

	if _, err := fetchLatestRelease(context.Background()); err == nil {
		t.Fatal("expected an error for a non-200 response")
	}
}

// --- apply update -----------------------------------------------------------

func resetUpdateTestState(t *testing.T) {
	t.Helper()
	clear := func() {
		updateCacheMu.Lock()
		updateCache = nil
		updateCacheAt = time.Time{}
		updateCacheMu.Unlock()

		updateStartedMu.Lock()
		updateStartedAt = time.Time{}
		updateStartedMu.Unlock()
	}
	clear()
	t.Cleanup(clear)
}

func seedUpdateCache(status updateStatus) {
	updateCacheMu.Lock()
	updateCache = &status
	updateCacheAt = time.Now()
	updateCacheMu.Unlock()
}

func applyUpdateRequest(t *testing.T, server *Server) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/update/apply", nil)
	server.applyUpdate(recorder, request)
	return recorder
}

func TestApplyUpdateRejectsWhenUpToDate(t *testing.T) {
	resetUpdateTestState(t)
	seedUpdateCache(updateStatus{
		Current: "v0.7.2", Latest: "v0.7.2", Available: false,
		CheckedAt: time.Now().Format(time.RFC3339),
	})

	if got := applyUpdateRequest(t, &Server{}).Code; got != http.StatusConflict {
		t.Fatalf("status = %d, want %d", got, http.StatusConflict)
	}
}

func TestApplyUpdateRejectsWhileRunning(t *testing.T) {
	resetUpdateTestState(t)
	seedUpdateCache(updateStatus{
		Current: "v0.7.2", Latest: "v0.8.0", Available: true,
		CheckedAt: time.Now().Format(time.RFC3339),
	})
	markUpdateStarted()

	if got := applyUpdateRequest(t, &Server{}).Code; got != http.StatusConflict {
		t.Fatalf("status = %d, want %d", got, http.StatusConflict)
	}
}

func TestApplyUpdateRejectsInsideContainer(t *testing.T) {
	resetUpdateTestState(t)
	seedUpdateCache(updateStatus{
		Current: "v0.7.2", Latest: "v0.8.0", Available: true,
		CheckedAt: time.Now().Format(time.RFC3339),
	})

	previous := isContainer
	isContainer = func() bool { return true }
	t.Cleanup(func() { isContainer = previous })

	if got := applyUpdateRequest(t, &Server{}).Code; got != http.StatusConflict {
		t.Fatalf("status = %d, want %d", got, http.StatusConflict)
	}
}

func TestApplyUpdateStartsSystemdUnit(t *testing.T) {
	resetUpdateTestState(t)
	seedUpdateCache(updateStatus{
		Current: "v0.7.2", Latest: "v0.8.0", Available: true,
		CheckedAt: time.Now().Format(time.RFC3339),
	})

	unit := filepath.Join(t.TempDir(), "meghify.service")
	if err := os.WriteFile(unit, []byte("[Unit]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cli := filepath.Join(t.TempDir(), "meghify")
	if err := os.WriteFile(cli, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	previousContainer := isContainer
	previousLookPath := lookPath
	previousStart := startUpdateUnit
	previousUnit := meghifyUnitPath
	previousCLI := meghifyCLIPath
	previousRefresh := refreshCLI
	t.Cleanup(func() {
		isContainer = previousContainer
		lookPath = previousLookPath
		startUpdateUnit = previousStart
		meghifyUnitPath = previousUnit
		meghifyCLIPath = previousCLI
		refreshCLI = previousRefresh
	})
	// No network in tests: stub the CLI refresh fetch.
	refreshCLI = func(context.Context, string) {}

	isContainer = func() bool { return false }
	meghifyUnitPath = unit
	meghifyCLIPath = cli
	lookPath = func(name string) (string, error) {
		if name == "systemd-run" {
			return "/usr/bin/systemd-run", nil
		}
		return "", os.ErrNotExist
	}
	var startedWith string
	startUpdateUnit = func(path string) error {
		startedWith = path
		return nil
	}

	handle, err := db.OpenPath("file:" + filepath.ToSlash(filepath.Join(t.TempDir(), "update.db")))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = handle.Close() })
	server := &Server{store: db.OpenStore(handle), logger: slog.Default()}

	recorder := applyUpdateRequest(t, server)
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want %d: %s", recorder.Code, http.StatusAccepted, recorder.Body.String())
	}
	if startedWith != cli {
		t.Fatalf("started %q, want %q", startedWith, cli)
	}
	if !updateInProgress() {
		t.Fatal("update was not marked as in progress")
	}
}

func TestIsNewerVersion(t *testing.T) {
	cases := []struct {
		latest, current string
		want            bool
	}{
		{"v0.8.0", "v0.7.2", true},
		{"v0.7.2", "v0.7.2", false},
		{"v0.7.1", "v0.7.2", false},
		{"v0.10.0", "v0.9.0", true},
		{"v1.0.0", "v0.99.99", true},
		{"0.8.0", "0.7.2", true},
		{"v0.7.2-3-gabc123", "v0.7.2", false},
		{"v0.8.0", "dev", false},
		{"v0.8.0", "", false},
		{"dev", "v0.7.2", false},
	}
	for _, tc := range cases {
		if got := isNewerVersion(tc.latest, tc.current); got != tc.want {
			t.Errorf("isNewerVersion(%q, %q) = %v, want %v",
				tc.latest, tc.current, got, tc.want)
		}
	}
}

func TestVersionParts(t *testing.T) {
	cases := []struct {
		in   string
		want []int
		ok   bool
	}{
		{"v0.7.2", []int{0, 7, 2}, true},
		{"0.7.2", []int{0, 7, 2}, true},
		{"V1.2", []int{1, 2}, true},
		{"v0.7.2-3-gabc123", []int{0, 7, 2}, true},
		{"dev", nil, false},
		{"unknown", nil, false},
		{"", nil, false},
		{"release-candidate", nil, false},
	}
	for _, tc := range cases {
		got, ok := versionParts(tc.in)
		if ok != tc.ok {
			t.Errorf("versionParts(%q) ok = %v, want %v", tc.in, ok, tc.ok)
			continue
		}
		if !ok {
			continue
		}
		if len(got) != len(tc.want) {
			t.Errorf("versionParts(%q) = %v, want %v", tc.in, got, tc.want)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("versionParts(%q) = %v, want %v", tc.in, got, tc.want)
				break
			}
		}
	}
}

func TestRefreshInstalledCLI(t *testing.T) {
	installer := "#!/usr/bin/env bash\n" +
		"cat > /usr/local/bin/meghify <<'CLI'\n" +
		"#!/usr/bin/env bash\n" +
		"DIR=\"{{PANEL_DIR}}\"\n" +
		"echo cli\n" +
		"CLI\n" +
		"echo done\n"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(installer))
	}))
	defer server.Close()

	previousBase := releaseAssetBaseURL
	previousCLI := meghifyCLIPath
	dest := filepath.Join(t.TempDir(), "meghify")
	releaseAssetBaseURL = server.URL
	meghifyCLIPath = dest
	t.Cleanup(func() {
		releaseAssetBaseURL = previousBase
		meghifyCLIPath = previousCLI
	})

	refreshInstalledCLI(context.Background(), "v0.17.2")

	data, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("refreshed CLI not written: %v", err)
	}
	content := string(data)
	if strings.Contains(content, "{{PANEL_DIR}}") {
		t.Fatalf("placeholder not substituted: %q", content)
	}
	if !strings.Contains(content, "DIR=\""+updateprogress.Dir()+"\"") {
		t.Fatalf("DIR not set to panel dir: %q", content)
	}
	if !strings.HasPrefix(content, "#!/usr/bin/env bash\n") {
		t.Fatalf("unexpected CLI content: %q", content)
	}
}

func TestExtractCLISectionMissing(t *testing.T) {
	if _, ok := extractCLISection("no markers here\n"); ok {
		t.Fatal("expected extraction failure")
	}
}

func TestUpdateProgressEndpoint(t *testing.T) {
	t.Setenv("MEGHIFY_UPDATE_STATUS_FILE", filepath.Join(t.TempDir(), "update-status.json"))
	server := &Server{}

	get := func() map[string]any {
		t.Helper()
		recorder := httptest.NewRecorder()
		server.updateProgress(recorder, httptest.NewRequest(http.MethodGet, "/api/update/status", nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("status = %d: %s", recorder.Code, recorder.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body
	}

	// No file yet: idle, not an error.
	if body := get(); body["status"] != "idle" {
		t.Fatalf("empty state = %v", body)
	}

	if err := updateprogress.Write(updateprogress.State{
		Status: updateprogress.StatusDownloading, Percent: 42,
		Message: "Downloading…", ToVersion: "v0.13.0",
	}); err != nil {
		t.Fatal(err)
	}
	body := get()
	if body["status"] != "downloading" || body["percent"] != float64(42) || body["stale"] != false {
		t.Fatalf("live state = %v", body)
	}
	if body["toVersion"] != "v0.13.0" {
		t.Fatalf("toVersion = %v", body["toVersion"])
	}

	// A frozen panel-seeded snapshot (an updater that never writes progress)
	// degrades to honest indeterminate downloading instead of a stuck bar.
	if err := updateprogress.Write(updateprogress.State{
		Status: updateprogress.StatusDownloading, Percent: 5,
		Message:   "Starting the updater…",
		UpdatedAt: time.Now().Add(-60 * time.Second).Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}
	body = get()
	if body["status"] != "downloading" || body["percent"] != float64(-1) ||
		!strings.Contains(body["message"].(string), "Downloading the new release") {
		t.Fatalf("frozen seed state = %v", body)
	}

	// An abandoned in-flight state reads as idle.
	if err := updateprogress.Write(updateprogress.State{
		Status:    updateprogress.StatusDownloading,
		Percent:   42,
		UpdatedAt: time.Now().Add(-2 * time.Hour).Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}
	if body := get(); body["status"] != "idle" || body["stale"] != true {
		t.Fatalf("stale state = %v", body)
	}
}

func TestUpdateChangelogCached(t *testing.T) {
	var hits int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"tag_name":"v0.27.0","name":"Release v0.27.0","html_url":"https://example.test/r","published_at":"2026-12-09T00:00:00Z","body":"## Highlights\n- thing one\n"}`))
	}))
	defer server.Close()

	previous := latestReleaseURL
	latestReleaseURL = server.URL
	defer func() { latestReleaseURL = previous }()

	// No local notes file here: the docs fetch 404s, so the GitHub body stands.
	docs404 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer docs404.Close()
	previousDocs := rawDocsBaseURL
	rawDocsBaseURL = docs404.URL
	defer func() { rawDocsBaseURL = previousDocs }()

	reset := func() {
		changelogMu.Lock()
		changelogCache, changelogError, changelogAt = nil, "", time.Time{}
		changelogMu.Unlock()
	}
	reset()
	t.Cleanup(reset)

	s := &Server{}
	get := func(path string) map[string]any {
		t.Helper()
		recorder := httptest.NewRecorder()
		s.updateChangelog(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("status = %d: %s", recorder.Code, recorder.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body
	}

	first := get("/update/changelog")
	if first["tag"] != "v0.27.0" || !strings.Contains(first["body"].(string), "thing one") {
		t.Fatalf("first = %v", first)
	}
	second := get("/update/changelog")
	if second["tag"] != "v0.27.0" {
		t.Fatalf("second = %v", second)
	}
	if hits != 1 {
		t.Fatalf("github hits = %d, want 1 (cached)", hits)
	}
}

func TestUpdateChangelogFallsBackToLocalNotes(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"tag_name":"v0.27.0","html_url":"https://example.test/r","published_at":"2026-12-09T00:00:00Z","body":"## What's Changed\n\n**Full Changelog**: https://github.com/tamalmaity-dev/meghify/compare/v0.26.4...v0.27.0\n"}`))
	})
	mux.HandleFunc("/v0.27.0/docs/update-versions/0.27.0.md", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("# v0.27.0 - Title\n\n**Released:** 2026-12-09 · **Tag:** `v0.27.0`\n\n## Update\n\n```bash\nmeghify update\n```\n\n## What changed\n\n- **Two-step Railpack builds.** Stuff happened.\n- **What's new card** shows notes.\n"))
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	previousURL, previousDocs := latestReleaseURL, rawDocsBaseURL
	latestReleaseURL = server.URL + "/releases/latest"
	rawDocsBaseURL = server.URL
	defer func() { latestReleaseURL, rawDocsBaseURL = previousURL, previousDocs }()

	changelogMu.Lock()
	changelogCache, changelogError, changelogAt = nil, "", time.Time{}
	changelogMu.Unlock()
	t.Cleanup(func() {
		changelogMu.Lock()
		changelogCache, changelogError, changelogAt = nil, "", time.Time{}
		changelogMu.Unlock()
	})

	s := &Server{}
	recorder := httptest.NewRecorder()
	s.updateChangelog(recorder, httptest.NewRequest(http.MethodGet, "/update/changelog", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", recorder.Code, recorder.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	text, _ := body["body"].(string)
	if !strings.Contains(text, "Two-step Railpack builds") {
		t.Fatalf("body did not fall back to local notes: %q", text)
	}
	if strings.Contains(text, "meghify update\n```") || strings.Contains(text, "**Released:**") {
		t.Fatalf("body kept release boilerplate: %q", text)
	}
}

func TestUpdateLogEndpoint(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MEGHIFY_UPDATE_STATUS_FILE", filepath.Join(dir, "update-status.json"))
	server := &Server{}

	get := func() string {
		t.Helper()
		recorder := httptest.NewRecorder()
		server.updateLog(recorder, httptest.NewRequest(http.MethodGet, "/api/update/log", nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("status = %d: %s", recorder.Code, recorder.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		text, _ := body["log"].(string)
		return text
	}

	// No transcript yet: empty, not an error.
	if got := get(); got != "" {
		t.Fatalf("empty log = %q", got)
	}

	content := "==> meghify-linux-amd64.tar.gz (1234 bytes)\nDownloading Meghify v0.50.0...\nupdated to v0.50.0\n"
	if err := os.WriteFile(filepath.Join(dir, "update.log"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := get(); got != content {
		t.Fatalf("log = %q, want %q", got, content)
	}

	// Oversized transcripts keep only the tail, starting on a line boundary.
	big := strings.Repeat("old line\n", 20<<10) + "LAST LINE\n"
	if err := os.WriteFile(filepath.Join(dir, "update.log"), []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}
	got := get()
	if len(got) > 48<<10 || !strings.HasSuffix(got, "LAST LINE\n") || !strings.HasPrefix(got, "old line") {
		t.Fatalf("tail log len = %d, head = %q", len(got), got[:min(12, len(got))])
	}
}

func TestPosixQuote(t *testing.T) {
	cases := map[string]string{
		"/usr/local/bin/meghify": "'/usr/local/bin/meghify'",
		"/opt/it's here":         `'/opt/it'\''s here'`,
	}
	for in, want := range cases {
		if got := posixQuote(in); got != want {
			t.Fatalf("posixQuote(%q) = %q, want %q", in, got, want)
		}
	}
}

