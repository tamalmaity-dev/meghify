package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tamalmaity-dev/meghify/internal/updateprogress"
	"github.com/tamalmaity-dev/meghify/internal/version"
)

// The panel checks GitHub for the newest release so Settings can tell the
// operator an upgrade exists. The check is cached: a self-hosted panel must not
// spend the unauthenticated GitHub API budget (60 requests/hour per address) on
// every Settings page load.
const (
	updateCheckTTL = 15 * time.Minute
	updateErrorTTL = time.Minute
	// A manual refresh still respects this floor so the button cannot hammer
	// the GitHub API, while feeling immediate to an operator.
	updateForceFloor = 10 * time.Second
)

// A variable so tests can point the check at a local server.
var latestReleaseURL = "https://api.github.com/repos/tamalmaity-dev/meghify/releases/latest"

// releaseAssetBaseURL serves install.sh per release tag; a variable for tests.
var releaseAssetBaseURL = "https://github.com/tamalmaity-dev/meghify/releases/download"

// updateStatus is the shape Settings consumes. Errors are reported inside the
// body (with HTTP 200) so a network failure never breaks the page.
type updateStatus struct {
	Current     string `json:"current"`
	Latest      string `json:"latest,omitempty"`
	Available   bool   `json:"available"`
	ReleaseURL  string `json:"releaseUrl,omitempty"`
	PublishedAt string `json:"publishedAt,omitempty"`
	CheckedAt   string `json:"checkedAt"`
	Error       string `json:"error,omitempty"`
	// CanApply is true when this install can update itself from the panel
	// (systemd + the meghify CLI). Docker installs update from the host.
	CanApply           bool   `json:"canApply"`
	ApplyBlockedReason string `json:"applyBlockedReason,omitempty"`
}

type githubRelease struct {
	TagName     string `json:"tag_name"`
	Name        string `json:"name"`
	HTMLURL     string `json:"html_url"`
	PublishedAt string `json:"published_at"`
	Body        string `json:"body"`
}

var (
	updateCacheMu sync.Mutex
	updateCache   *updateStatus
	updateCacheAt time.Time
)

// updateCheck returns the cached or freshly fetched release status. force=1
// bypasses the hourly cache, but never more than once a minute.
func (s *Server) updateCheck(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("force") == "1"
	status := s.checkForUpdate(r.Context(), force)
	// Install mode is host state, not release state, so it is added to the
	// response rather than cached with the GitHub answer.
	status.ApplyBlockedReason = updateBlockedReason()
	status.CanApply = status.Available && status.ApplyBlockedReason == ""
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) checkForUpdate(ctx context.Context, force bool) updateStatus {
	current := version.Version
	now := time.Now().UTC()

	updateCacheMu.Lock()
	if updateCache != nil {
		ttl := updateCheckTTL
		if updateCache.Error != "" {
			ttl = updateErrorTTL
		}
		fresh := time.Since(updateCacheAt) < ttl
		if fresh && (!force || time.Since(updateCacheAt) < updateForceFloor) {
			cached := *updateCache
			updateCacheMu.Unlock()
			return cached
		}
	}
	updateCacheMu.Unlock()

	status := updateStatus{Current: current, CheckedAt: now.Format(time.RFC3339)}
	release, err := fetchLatestRelease(ctx)
	if err != nil {
		status.Error = err.Error()
		cacheUpdate(&status, now)
		return status
	}

	status.Latest = release.TagName
	status.ReleaseURL = release.HTMLURL
	status.PublishedAt = release.PublishedAt
	status.Available = isNewerVersion(release.TagName, current)
	cacheUpdate(&status, now)
	return status
}

func cacheUpdate(status *updateStatus, at time.Time) {
	updateCacheMu.Lock()
	updateCache = status
	updateCacheAt = at
	updateCacheMu.Unlock()
}

func fetchLatestRelease(ctx context.Context) (*githubRelease, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, latestReleaseURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "meghify/"+version.Version)

	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("github: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("github: %s", resp.Status)
	}

	var release githubRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&release); err != nil {
		return nil, fmt.Errorf("decode release: %w", err)
	}
	if strings.TrimSpace(release.TagName) == "" {
		return nil, errors.New("github: release has no tag")
	}
	return &release, nil
}

// isNewerVersion reports whether latest is a later release than current.
// Development builds (dev/unknown/empty) are never considered outdated.
func isNewerVersion(latest, current string) bool {
	latestParts, ok := versionParts(latest)
	if !ok {
		return false
	}
	currentParts, ok := versionParts(current)
	if !ok {
		return false
	}
	for i := 0; i < 3; i++ {
		a, b := 0, 0
		if i < len(latestParts) {
			a = latestParts[i]
		}
		if i < len(currentParts) {
			b = currentParts[i]
		}
		if a != b {
			return a > b
		}
	}
	return false
}

// versionParts extracts the numeric dotted prefix from a tag: "v0.7.2" and
// "v0.7.2-3-gabc123" both become [0, 7, 2]. "dev" is not a version.
func versionParts(v string) ([]int, bool) {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "v")
	v = strings.TrimPrefix(v, "V")
	if v == "" || v == "dev" || v == "unknown" {
		return nil, false
	}

	end := 0
	for end < len(v) {
		c := v[end]
		if (c < '0' || c > '9') && c != '.' {
			break
		}
		end++
	}
	v = strings.Trim(v[:end], ".")
	if v == "" {
		return nil, false
	}

	fields := strings.Split(v, ".")
	parts := make([]int, 0, len(fields))
	for _, field := range fields {
		n, err := strconv.Atoi(field)
		if err != nil {
			return nil, false
		}
		parts = append(parts, n)
	}
	if len(parts) == 0 {
		return nil, false
	}
	return parts, true
}

// --- applying an update -----------------------------------------------------

const updateLockout = 3 * time.Minute

// Injected so tests can avoid touching systemd or the host filesystem.
var (
	updateStartedMu sync.Mutex
	updateStartedAt time.Time

	meghifyUnitPath = "/etc/systemd/system/meghify.service"
	meghifyCLIPath  = "/usr/local/bin/meghify"

	isContainer     = runningInContainer
	lookPath        = exec.LookPath
	startUpdateUnit = runSystemdUpdate
)

// applyUpdate starts the installed `meghify update` CLI in a transient systemd
// unit and returns immediately. The CLI downloads the release, swaps the
// binary, restarts the panel and health-checks it, rolling back on failure.
//
// The transient unit is essential: the panel service runs with the default
// KillMode=control-group, so a plain child process would be killed by the
// `systemctl restart meghify` the CLI performs. systemd-run puts the updater in
// its own cgroup, where the restart cannot reach it.
func (s *Server) applyUpdate(w http.ResponseWriter, r *http.Request) {
	if updateInProgress() {
		writeError(w, http.StatusConflict, "an update is already in progress")
		return
	}

	status := s.checkForUpdate(r.Context(), false)
	if status.Error != "" {
		writeError(w, http.StatusBadGateway, "could not check for updates: "+status.Error)
		return
	}
	if !status.Available {
		writeError(w, http.StatusConflict, "this panel is already on the latest release")
		return
	}
	if reason := updateBlockedReason(); reason != "" {
		writeError(w, http.StatusConflict, reason)
		return
	}
	cli, err := meghifyCLI()
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	// Truncate the updater transcript panel-side: the terminal must show
	// THIS attempt, not the previous update's log. Older CLIs never
	// truncate (and the append redirect in runSystemdUpdate preserves
	// whatever is there), so clearing here is the reliable reset.
	_ = os.WriteFile(filepath.Join(updateprogress.Dir(), "update.log"), nil, 0o644)
	// Seed the progress file BEFORE starting the systemd unit so the CLI's
	// real progress writes can never be overwritten back to 5%.
	_ = updateprogress.Write(updateprogress.State{
		Status:      updateprogress.StatusDownloading,
		Percent:     5,
		Message:     "Starting the updater…",
		FromVersion: status.Current,
		ToVersion:   status.Latest,
	})
	// Binary updates never refresh the installed CLI script, so an old CLI
	// (e.g. one predating progress reporting) would run this update blind.
	// Reinstall it from the release being applied first; short timeout so a
	// slow GitHub fetch never stalls the button.
	refreshCtx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	refreshCLI(refreshCtx, status.Latest)
	cancel()
	if err := startUpdateUnit(cli); err != nil {
		_ = updateprogress.Write(updateprogress.State{
			Status:      updateprogress.StatusFailed,
			Percent:     -1,
			Message:     "Could not start the update: " + err.Error(),
			FromVersion: status.Current,
			ToVersion:   status.Latest,
		})
		writeError(w, http.StatusInternalServerError, "could not start the update: "+err.Error())
		return
	}

	markUpdateStarted()
	s.audit(r.Context(), r, "update.apply", "panel", "panel", map[string]any{
		"from": status.Current,
		"to":   status.Latest,
	})
	writeJSON(w, http.StatusAccepted, map[string]any{
		"status":  "started",
		"from":    status.Current,
		"to":      status.Latest,
		"message": "Updating to " + status.Latest + ". The panel restarts when the new binary is in place.",
	})
}

// resetUpdate clears a wedged update attempt: the progress snapshot, the
// transcript, and the in-memory apply lockout. Without the server-side
// half, "Reset status" only cleared browser storage — the stale progress
// file kept re-deriving the stalled banner and retry hit the lockout.
func (s *Server) resetUpdate(w http.ResponseWriter, r *http.Request) {
	_ = os.Remove(updateprogress.Path())
	_ = os.WriteFile(filepath.Join(updateprogress.Dir(), "update.log"), nil, 0o644)
	updateStartedMu.Lock()
	updateStartedAt = time.Time{}
	updateStartedMu.Unlock()
	s.audit(r.Context(), r, "update.reset", "panel", "panel", nil)
	writeJSON(w, http.StatusOK, map[string]any{"status": updateprogress.StatusIdle})
}

// --- latest release changelog (What's new) -----------------------------------

var (
	changelogMu    sync.Mutex
	changelogCache *githubRelease
	changelogAt    time.Time
	changelogError string
)

// updateChangelog returns the latest release's notes for the Updates page's
// "What's new" section. Cached like the version check (1 h, 5 min on
// error; force=1 respects the same one-minute floor) so browsing the page
// never spends extra GitHub API budget. Errors are reported in-body with
// HTTP 200, mirroring updateCheck.
func (s *Server) updateChangelog(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("force") == "1"
	now := time.Now().UTC()

	changelogMu.Lock()
	if changelogCache != nil || changelogError != "" {
		ttl := updateCheckTTL
		if changelogError != "" {
			ttl = updateErrorTTL
		}
		if time.Since(changelogAt) < ttl && (!force || time.Since(changelogAt) < updateForceFloor) {
			release, errText := changelogCache, changelogError
			changelogMu.Unlock()
			writeChangelog(w, release, errText)
			return
		}
	}
	changelogMu.Unlock()

	release, err := fetchLatestRelease(r.Context())
	if err == nil && release != nil {
		// Enrich once, at fetch time, so cached responses never refetch
		// the local notes file.
		release.Body = changelogBodyFor(r.Context(), release)
	}
	changelogMu.Lock()
	defer changelogMu.Unlock()
	changelogAt = now
	if err != nil {
		changelogCache, changelogError = nil, err.Error()
		writeChangelog(w, nil, changelogError)
		return
	}
	changelogCache, changelogError = release, ""
	writeChangelog(w, release, "")
}

// rawDocsBaseURL serves this repo's files at a tag, so the panel can load
// its own curated release notes (docs/update-versions/<version>.md, shipped
// in every release commit) when GitHub's auto-generated body is just a
// compare link. A variable so tests can point it at a local server.
var rawDocsBaseURL = "https://raw.githubusercontent.com/tamalmaity-dev/meghify"

// changelogBodyFor prefers a substantive GitHub release body, but falls
// back to the repo's docs/update-versions note for the tag — releases
// published by CI get only a "Full Changelog" compare link from
// generate_release_notes, which tells the operator nothing.
func changelogBodyFor(ctx context.Context, release *githubRelease) string {
	if release != nil && isRichChangelog(release.Body) {
		return release.Body
	}
	if release != nil {
		if local := fetchLocalReleaseNotes(ctx, release.TagName); local != "" {
			return local
		}
	}
	if release != nil {
		return release.Body
	}
	return ""
}

// isRichChangelog reports whether a GitHub release body carries actual
// notes beyond headings and the compare link.
func isRichChangelog(body string) bool {
	var meaningful []string
	for _, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") ||
			strings.Contains(trimmed, "Full Changelog") || strings.Contains(trimmed, "github.com/") {
			continue
		}
		meaningful = append(meaningful, trimmed)
	}
	return len(strings.Join(meaningful, " ")) > 120
}

func fetchLocalReleaseNotes(ctx context.Context, tag string) string {
	version := strings.TrimPrefix(strings.TrimSpace(tag), "v")
	if version == "" {
		return ""
	}
	url := rawDocsBaseURL + "/" + tag + "/docs/update-versions/" + version + ".md"
	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, url, nil)
	if err != nil {
		return ""
	}
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if err != nil {
		return ""
	}
	return extractLocalNotes(string(data))
}

// extractLocalNotes cuts a docs/update-versions file down to its "What
// changed" section (dropping the title, Released line and Update block).
func extractLocalNotes(content string) string {
	lines := strings.Split(content, "\n")
	start := -1
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "## What changed") || strings.HasPrefix(trimmed, "## Highlights") {
			start = i
			break
		}
	}
	if start < 0 {
		// No recognizable section: fall back to everything after the
		// Released line.
		for i, line := range lines {
			if strings.Contains(line, "**Released:**") {
				start = i + 1
				break
			}
		}
	}
	if start < 0 {
		return strings.TrimSpace(content)
	}
	return strings.TrimSpace(strings.Join(lines[start:], "\n"))
}

func writeChangelog(w http.ResponseWriter, release *githubRelease, errText string) {
	if release == nil {
		writeJSON(w, http.StatusOK, map[string]any{"error": errText})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"tag":         release.TagName,
		"name":        release.Name,
		"publishedAt": release.PublishedAt,
		"url":         release.HTMLURL,
		"body":        release.Body,
	})
}

// updateProgress reports the CLI updater's latest snapshot for Settings'
// progress bar. A missing or stale snapshot reads as idle; the browser also
// watches /api/version, which is how it notices the restart completed.
func (s *Server) updateProgress(w http.ResponseWriter, r *http.Request) {
	state, ok := updateprogress.Read()
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{
			"status":  updateprogress.StatusIdle,
			"percent": -1,
			"stale":   true,
		})
		return
	}
	stale := state.Stale(time.Now())
	status := state.Status
	percent := state.Percent
	message := state.Message
	stalled := false
	if stale {
		status = updateprogress.StatusIdle
	} else if status == updateprogress.StatusDownloading {
		if updated, err := time.Parse(time.RFC3339, state.UpdatedAt); err == nil {
			age := time.Since(updated)
			if age > 2*time.Minute {
				stalled = true
				percent = -1
				message = "Download appears stalled — retry the update or run `meghify update` from SSH."
			} else if percent >= 0 && percent <= 10 && age > 25*time.Second {
				// The panel seeds 5% at apply time. An older CLI never writes
				// again, leaving the seed frozen. Report honest indeterminate
				// downloading instead of a misleading frozen bar.
				percent = -1
				message = "Downloading the new release…"
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":      status,
		"percent":     percent,
		"message":     message,
		"fromVersion": state.FromVersion,
		"toVersion":   state.ToVersion,
		"updatedAt":   state.UpdatedAt,
		"stale":       stale,
		"stalled":     stalled,
	})
}

// refreshCLI is the apply-time CLI refresh, a variable so tests can stub
// out the network fetch.
var refreshCLI = refreshInstalledCLI

// refreshInstalledCLI downloads the target release's install.sh and
// reinstalls the embedded `meghify` CLI from it. Best-effort: any failure
// leaves the installed CLI untouched.
func refreshInstalledCLI(ctx context.Context, tag string) {
	if tag == "" || meghifyCLIPath == "" {
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		releaseAssetBaseURL+"/"+tag+"/install.sh", nil)
	if err != nil {
		return
	}
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return
	}
	script, ok := extractCLISection(string(body))
	if !ok {
		return
	}
	script = strings.ReplaceAll(script, "{{PANEL_DIR}}", updateprogress.Dir())
	tmp := meghifyCLIPath + ".tmp"
	if err := os.WriteFile(tmp, []byte(script), 0o755); err != nil {
		return
	}
	_ = os.Rename(tmp, meghifyCLIPath)
}

// extractCLISection pulls the embedded CLI heredoc out of install.sh: the
// lines between the `cat > /usr/local/bin/meghify <<'CLI'` opener and its
// closing CLI marker.
func extractCLISection(content string) (string, bool) {
	lines := strings.Split(content, "\n")
	start := -1
	for i, line := range lines {
		if strings.HasPrefix(line, "cat > /usr/local/bin/meghify <<'CLI'") {
			start = i + 1
			break
		}
	}
	if start < 0 {
		return "", false
	}
	for j := start; j < len(lines); j++ {
		if lines[j] == "CLI" {
			return strings.Join(lines[start:j], "\n") + "\n", true
		}
	}
	return "", false
}

// updateBlockedReason explains why the panel cannot update itself. Docker
// installs update from the host because the panel container is distroless and
// has no systemd; an unknown layout must not guess.
func updateBlockedReason() string {
	if isContainer() {
		return "this panel runs in Docker; update from the host with `meghify update`"
	}
	if _, err := os.Stat(meghifyUnitPath); err != nil {
		return "no systemd unit was found; update from a shell with `meghify update`"
	}
	if _, err := lookPath("systemd-run"); err != nil {
		return "systemd-run is unavailable; update from a shell with `meghify update`"
	}
	return ""
}

func meghifyCLI() (string, error) {
	if info, err := os.Stat(meghifyCLIPath); err == nil && !info.IsDir() {
		return meghifyCLIPath, nil
	}
	path, err := lookPath("meghify")
	if err != nil {
		return "", errors.New("the meghify CLI is not installed; run `meghify update` from a shell")
	}
	return path, nil
}

func runningInContainer() bool {
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return true
	}
	if _, err := os.Stat("/run/.containerenv"); err == nil {
		return true
	}
	return false
}

// runSystemdUpdate starts a transient unit. --no-block returns as soon as the
// unit is queued; --collect removes it once it exits. The updater's stdout and
// stderr are appended to update.log beside the progress file, so the Updates
// page can show a terminal of the download/install steps even when the CLI
// itself is an older version that only prints sparse messages.
func runSystemdUpdate(cli string) error {
	logPath := filepath.Join(updateprogress.Dir(), "update.log")
	script := fmt.Sprintf("%s update >> %s 2>&1", posixQuote(cli), posixQuote(logPath))
	cmd := exec.Command("systemd-run",
		"--unit=meghify-update",
		"--collect",
		"--no-block",
		"--description=Meghify panel update",
		"/bin/sh", "-c", script)
	return cmd.Run()
}

// posixQuote single-quotes a value for /bin/sh.
func posixQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// updateLog returns the tail of the updater transcript for the Updates page's
// terminal. Missing file reads as an empty log, not an error: an update that
// has not started (or a CLI that predates the transcript) simply has none.
func (s *Server) updateLog(w http.ResponseWriter, r *http.Request) {
	path := filepath.Join(updateprogress.Dir(), "update.log")
	const maxBytes = 48 << 10
	logText := ""
	if data, err := os.ReadFile(path); err == nil {
		if len(data) > maxBytes {
			data = data[len(data)-maxBytes:]
			// Drop a possibly torn first line after the cut.
			if newline := strings.IndexByte(string(data), '\n'); newline >= 0 {
				data = data[newline+1:]
			}
		}
		logText = string(data)
	}
	writeJSON(w, http.StatusOK, map[string]any{"log": logText})
}

func updateInProgress() bool {
	updateStartedMu.Lock()
	defer updateStartedMu.Unlock()
	if updateStartedAt.IsZero() || time.Since(updateStartedAt) >= updateLockout {
		return false
	}
	// If the CLI already finished, failed, or went stale, release the lockout
	// immediately so the operator can retry without waiting for the timer.
	if state, ok := updateprogress.Read(); ok {
		if state.Stale(time.Now()) || state.Status == updateprogress.StatusFailed || state.Status == updateprogress.StatusDone {
			updateStartedAt = time.Time{}
			return false
		}
	}
	return true
}

func markUpdateStarted() {
	updateStartedMu.Lock()
	updateStartedAt = time.Now()
	updateStartedMu.Unlock()
}
