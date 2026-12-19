package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// DatabaseSelectionFile is the file inside DATA_DIR that remembers the
// database chosen in the first-run UI. It contains the full DSN for Postgres,
// including the generated password, so it is written with mode 0600.
const DatabaseSelectionFile = "database.json"

// PanelPostgresVolume is the named Docker volume that holds a locally managed
// PostgreSQL control-plane database. It is shared with the cleanup protection
// so no prune pass (even with unused-volume removal enabled) can delete the
// panel's own store while its container is stopped or being recreated.
const PanelPostgresVolume = "meghify-postgres-data"

// DatabaseSelection is the persisted result of the database chooser.
type DatabaseSelection struct {
	Dialect Dialect `json:"dialect"`
	DSN     string  `json:"dsn"`
	// Managed is true when the panel provisioned the local PostgreSQL
	// container itself. Purely informational for operators inspecting the file.
	Managed bool `json:"managed,omitempty"`
}

// DatabaseSelectionPath returns the selection file path for a data directory.
func DatabaseSelectionPath(dataDir string) string {
	if strings.TrimSpace(dataDir) == "" {
		dataDir = "/data"
	}
	return filepath.Join(dataDir, DatabaseSelectionFile)
}

// LoadDatabaseSelection reads the persisted database choice. A missing file is
// (zero, false, nil); a malformed file is an error so a corrupt selection is
// never silently replaced with a fresh database.
func LoadDatabaseSelection(dataDir string) (DatabaseSelection, bool, error) {
	path := DatabaseSelectionPath(dataDir)
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return DatabaseSelection{}, false, nil
		}
		return DatabaseSelection{}, false, fmt.Errorf("read %s: %w", path, err)
	}
	var sel DatabaseSelection
	if err := json.Unmarshal(raw, &sel); err != nil {
		return DatabaseSelection{}, false, fmt.Errorf("parse %s: %w", path, err)
	}
	sel.DSN = strings.TrimSpace(sel.DSN)
	switch sel.Dialect {
	case DialectSQLite, DialectPostgres:
	default:
		return DatabaseSelection{}, false, fmt.Errorf("%s has unsupported database driver %q", path, sel.Dialect)
	}
	if sel.DSN == "" {
		return DatabaseSelection{}, false, fmt.Errorf("%s is missing the database connection string", path)
	}
	return sel, true, nil
}

// SaveDatabaseSelection atomically writes the chosen database. The temporary
// file and the final file are owner-only because Postgres DSNs carry a password.
func SaveDatabaseSelection(dataDir string, sel DatabaseSelection) error {
	if strings.TrimSpace(dataDir) == "" {
		dataDir = "/data"
	}
	sel.DSN = strings.TrimSpace(sel.DSN)
	if sel.DSN == "" {
		return errors.New("database connection string is required")
	}
	if sel.Dialect != DialectSQLite && sel.Dialect != DialectPostgres {
		return fmt.Errorf("unsupported database driver %q", sel.Dialect)
	}
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return fmt.Errorf("create data dir: %w", err)
	}
	body, err := json.MarshalIndent(sel, "", "  ")
	if err != nil {
		return err
	}
	body = append(body, '\n')

	tmp, err := os.CreateTemp(dataDir, ".database-*.tmp")
	if err != nil {
		return fmt.Errorf("create database selection temp file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}
	if err := tmp.Chmod(0o600); err != nil {
		cleanup()
		return fmt.Errorf("secure database selection temp file: %w", err)
	}
	if _, err := tmp.Write(body); err != nil {
		cleanup()
		return fmt.Errorf("write database selection: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("sync database selection: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("close database selection: %w", err)
	}

	path := DatabaseSelectionPath(dataDir)
	// os.Rename replaces atomically on Unix. Windows refuses an existing
	// destination, so remove it first; the file is small and only rewritten
	// during an explicit setup action.
	_ = os.Remove(path)
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("install database selection: %w", err)
	}
	_ = os.Chmod(path, 0o600)
	return nil
}
