// Package updateprogress carries self-update progress between the
// `meghify update` CLI (a shell script installed beside the panel binary)
// and the panel API that Settings polls.
//
// The CLI writes one small JSON document as it moves through resolve →
// download → extract → install → restart → health-check. The panel reads it
// back in GET /api/update/status. The file lives next to the panel binary, so
// both sides agree on the location without configuration:
// $MEGHIFY_UPDATE_STATUS_FILE overrides it.
package updateprogress

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// Status values written by the CLI. "idle" is synthesised by the API when no
// progress file exists.
const (
	StatusIdle        = "idle"
	StatusDownloading = "downloading"
	StatusExtracting  = "extracting"
	StatusInstalling  = "installing"
	StatusRestarting  = "restarting"
	StatusHealthcheck = "healthcheck"
	StatusBuilding    = "building"
	StatusDone        = "done"
	StatusFailed      = "failed"
)

// State is one progress snapshot. Percent is -1 when the total size is
// unknown (indeterminate progress bar).
type State struct {
	Status      string `json:"status"`
	Percent     int    `json:"percent"`
	Message     string `json:"message,omitempty"`
	FromVersion string `json:"fromVersion,omitempty"`
	ToVersion   string `json:"toVersion,omitempty"`
	UpdatedAt   string `json:"updatedAt,omitempty"`
}

// Dir returns the directory holding the status file (the panel binary's
// install directory, which is also the PANEL_DIR the CLI was generated for).
func Dir() string {
	return filepath.Dir(Path())
}

// Path returns the status file location shared with the CLI.
func Path() string {
	if override := os.Getenv("MEGHIFY_UPDATE_STATUS_FILE"); override != "" {
		return override
	}
	exe, err := os.Executable()
	if err != nil {
		return "update-status.json"
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return filepath.Join(filepath.Dir(exe), "update-status.json")
}

// Write atomically replaces the status file (tmp file + rename, so a reader
// never observes a torn write).
func Write(state State) error {
	if state.UpdatedAt == "" {
		state.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	path := Path()
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Read loads the current snapshot. The second result is false when no usable
// file exists (never updated, or a corrupt write).
func Read() (State, bool) {
	data, err := os.ReadFile(Path())
	if err != nil {
		return State{}, false
	}
	var state State
	if err := json.Unmarshal(data, &state); err != nil || state.Status == "" {
		return State{}, false
	}
	return state, true
}

// Stale reports whether a snapshot is too old to describe a live update. The
// CLI writes at least every second while downloading and at every phase
// change, so a few minutes without a write means the updater is gone.
func (s State) Stale(now time.Time) bool {
	if s.UpdatedAt == "" {
		return true
	}
	updated, err := time.Parse(time.RFC3339, s.UpdatedAt)
	if err != nil {
		return true
	}
	// Terminal states stay meaningful a little longer so the UI can show the
	// outcome; an in-flight state without writes for 4 minutes is stalled.
	limit := 4 * time.Minute
	if s.Status == StatusDone || s.Status == StatusFailed {
		limit = 30 * time.Minute
	}
	return now.Sub(updated) > limit
}
