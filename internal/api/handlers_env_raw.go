package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/tamalmaity-dev/meghify/internal/db"
)

// --- raw env text (Developer View) ------------------------------------------
//
// The Normal view lists variables without values. The Developer View edits
// them as one raw .env block, which means values must round-trip through the
// API. These two handlers are therefore admin-only (registered inside the
// RequireAdmin group): an admin already controls the application and can read
// its containers, so revealing its own variables to that admin adds no new
// power, while members keep the values-hidden list.

// getEnvRaw renders the application's variables as raw .env text.
func (s *Server) getEnvRaw(w http.ResponseWriter, r *http.Request) {
	rows, err := s.decryptedEnvRows(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"text": renderEnvText(rows)})
}

// putEnvRaw replaces the application's whole variable set from raw .env text.
// Lines removed from the text delete their variables. A parse problem rejects
// the entire save and leaves the stored set untouched.
func (s *Server) putEnvRaw(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Text string `json:"text"`
	}
	if err := decode(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	appID := chi.URLParam(r, "id")

	entries, problems := parseEnvText(req.Text)
	if len(problems) > 0 {
		if len(problems) > 10 {
			problems = append(problems[:10], "and more")
		}
		writeError(w, http.StatusBadRequest, strings.Join(problems, "; "))
		return
	}
	rows := expandEnvEntries(entries)
	if len(rows) > 1000 {
		writeError(w, http.StatusBadRequest, "too many variables (maximum 1000)")
		return
	}

	vars := make([]*db.EnvVar, 0, len(rows))
	for _, row := range rows {
		sealed, err := s.auth.Seal(row.Value)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		vars = append(vars, &db.EnvVar{
			ID:       db.NewID(),
			Target:   db.TargetApplication,
			TargetID: appID,
			Key:      row.Key,
			ValueEnc: sealed,
			IsSecret: row.IsSecret,
			IsBuild:  row.IsBuild,
		})
	}
	if err := s.store.Applications.ReplaceEnvVars(r.Context(), db.TargetApplication, appID, vars); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	s.audit(r.Context(), r, "env.replace", "application", appID, map[string]any{
		"variables": len(vars),
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"status":    "ok",
		"count":     len(vars),
		"text":      renderEnvText(rows),
		"variables": vars,
	})
}

// decryptedEnvRows loads a target's variables with plaintext values for the
// raw editor.
func (s *Server) decryptedEnvRows(ctx context.Context, targetID string) ([]envRow, error) {
	stored, err := s.store.Applications.EnvVarsByTarget(ctx, db.TargetApplication, targetID)
	if err != nil {
		return nil, err
	}
	rows := make([]envRow, 0, len(stored))
	for _, v := range stored {
		plain, err := s.auth.Open(v.ValueEnc)
		if err != nil {
			return nil, err
		}
		rows = append(rows, envRow{Key: v.Key, Value: plain, IsBuild: v.IsBuild, IsSecret: v.IsSecret})
	}
	return rows, nil
}
