package api

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/tamalmaity-dev/meghify/internal/config"
	"github.com/tamalmaity-dev/meghify/internal/db"
	"github.com/tamalmaity-dev/meghify/internal/docker"
	"github.com/tamalmaity-dev/meghify/internal/version"
)

// SetupServer is the tiny HTTP surface served on a fresh install before a
// database has been chosen. It serves the embedded SPA, the first-run session
// shape and the database chooser endpoints; once setup completes it hands the
// chosen configuration back to main, which shuts this server down and starts
// the full panel against that database.
type SetupServer struct {
	cfg    *config.Config
	logger *slog.Logger
	spa    *SPAHandler

	mu        sync.Mutex
	busy      bool
	completed bool

	onComplete             func(config.DatabaseSelection)
	pingPostgres           func(context.Context, string) (string, error)
	openSetupDB            func(*config.Config) error
	provisionLocalPostgres func(context.Context, *config.Config, *slog.Logger) (string, error)
	checkLocalPostgres     func(context.Context, *config.Config) (bool, string)
}

// SetupOptions configures the first-run setup server.
type SetupOptions struct {
	Config     *config.Config
	SPA        *SPAHandler
	Logger     *slog.Logger
	OnComplete func(config.DatabaseSelection)
}

// NewSetupServer builds the first-run setup server with production defaults.
func NewSetupServer(opts SetupOptions) *SetupServer {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &SetupServer{
		cfg:          opts.Config,
		logger:       logger,
		spa:          opts.SPA,
		onComplete:   opts.OnComplete,
		pingPostgres: db.TestPostgres,
		openSetupDB: func(cfg *config.Config) error {
			handle, err := db.Open(cfg)
			if err != nil {
				return err
			}
			return handle.Close()
		},
		provisionLocalPostgres: ensureLocalPostgres,
		checkLocalPostgres:     localPostgresAvailable,
	}
}

// Router builds the setup HTTP routes.
func (s *SetupServer) Router() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.Recoverer)
	r.Use(middleware.Compress(5, "application/json"))
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			start := time.Now()
			ww := middleware.NewWrapResponseWriter(w, req.ProtoMajor)
			next.ServeHTTP(ww, req)
			s.logger.Debug("setup request",
				"method", req.Method, "path", req.URL.Path,
				"status", ww.Status(), "duration", time.Since(start))
		})
	})
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			h := w.Header()
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("X-Frame-Options", "DENY")
			h.Set("Referrer-Policy", "same-origin")
			h.Set("Cross-Origin-Opener-Policy", "same-origin")
			if s.cfg.IsProduction() {
				h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
			}
			next.ServeHTTP(w, req)
		})
	})

	r.Get("/api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"status": "ok",
			"setup":  true,
		})
	})
	r.Get("/api/version", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{
			"version": version.Version,
			"commit":  version.Commit,
			"date":    version.Date,
		})
	})
	r.Get("/api/auth/session", s.session)
	r.Route("/api/setup", func(r chi.Router) {
		r.Get("/status", s.status)
		r.Post("/test", s.testConnection)
		r.Post("/complete", s.complete)
	})

	r.NotFound(func(w http.ResponseWriter, req *http.Request) {
		if strings.HasPrefix(req.URL.Path, "/api/") {
			if req.URL.Path == "/api/auth/login" || req.URL.Path == "/api/auth/bootstrap" {
				writeError(w, http.StatusConflict, "choose a database before creating the first admin account")
				return
			}
			writeError(w, http.StatusNotFound, "endpoint not found during initial setup")
			return
		}
		s.serveSPA(w, req)
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, req *http.Request) {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	})
	return r
}

func (s *SetupServer) serveSPA(w http.ResponseWriter, r *http.Request) {
	if s.spa == nil {
		writeError(w, http.StatusNotFound, "no frontend build is embedded")
		return
	}
	s.spa.StaticHandler(w, r)
}

func (s *SetupServer) session(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated":  false,
		"version":        version.Version,
		"needsSetup":     true,
		"needsBootstrap": false,
	})
}

type setupStatusResponse struct {
	NeedsSetup             bool   `json:"needsSetup"`
	Version                string `json:"version"`
	DataDir                string `json:"dataDir"`
	SQLitePath             string `json:"sqlitePath"`
	LocalPostgresAvailable bool   `json:"localPostgresAvailable"`
	LocalPostgresReason    string `json:"localPostgresReason,omitempty"`
	LocalPostgresImage     string `json:"localPostgresImage"`
	LocalPostgresVolume    string `json:"localPostgresVolume"`
	Recommended            string `json:"recommended"`
}

func (s *SetupServer) status(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	available, reason := s.checkLocalPostgres(ctx, s.cfg)
	resp := setupStatusResponse{
		NeedsSetup:             true,
		Version:                version.Version,
		DataDir:                s.cfg.DataDir,
		SQLitePath:             filepath.Join(s.cfg.DataDir, "meghify.db"),
		LocalPostgresAvailable: available,
		LocalPostgresReason:    reason,
		LocalPostgresImage:     localPostgresImage,
		LocalPostgresVolume:    localPostgresVolume,
		Recommended:            string(config.DialectPostgres),
	}
	writeJSON(w, http.StatusOK, resp)
}

type setupTestRequest struct {
	DSN string `json:"dsn"`
}

func (s *SetupServer) testConnection(w http.ResponseWriter, r *http.Request) {
	var req setupTestRequest
	if err := decode(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	dsn := strings.TrimSpace(req.DSN)
	if err := db.ValidatePostgresDSN(dsn); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 20*time.Second)
	defer cancel()
	serverVersion, err := s.pingPostgres(ctx, dsn)
	if err != nil {
		writeError(w, http.StatusBadGateway, "could not connect to PostgreSQL: "+sanitizeSetupError(err, dsn))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"version": serverVersion,
	})
}

type setupCompleteRequest struct {
	Driver string `json:"driver"`
	Mode   string `json:"mode"`
	DSN    string `json:"dsn"`
}

func (s *SetupServer) complete(w http.ResponseWriter, r *http.Request) {
	var req setupCompleteRequest
	if err := decode(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	s.mu.Lock()
	if s.completed {
		s.mu.Unlock()
		writeError(w, http.StatusConflict, "database setup is already complete")
		return
	}
	if s.busy {
		s.mu.Unlock()
		writeError(w, http.StatusConflict, "database setup is already in progress")
		return
	}
	s.busy = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.busy = false
		s.mu.Unlock()
	}()

	driver := strings.ToLower(strings.TrimSpace(req.Driver))
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	dsn := strings.TrimSpace(req.DSN)

	// The request may take minutes while a local Postgres image is pulled. Do
	// not abort halfway through provisioning just because the tab was closed.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Minute)
	defer cancel()

	var selection config.DatabaseSelection
	var clearPending bool

	switch driver {
	case string(config.DialectSQLite):
		path := filepath.Join(s.cfg.DataDir, "meghify.db")
		verify := &config.Config{Dialect: config.DialectSQLite, DSN: path, DataDir: s.cfg.DataDir}
		if err := s.openSetupDB(verify); err != nil {
			writeError(w, http.StatusBadGateway, "could not create the SQLite database: "+err.Error())
			return
		}
		selection = config.DatabaseSelection{Dialect: config.DialectSQLite, DSN: path}

	case string(config.DialectPostgres):
		switch mode {
		case "local":
			if !s.localPostgresReady(ctx) {
				writeError(w, http.StatusServiceUnavailable,
					"Docker is not reachable on this server, so a local PostgreSQL container cannot be started. Choose 'Connect existing server' or use SQLite.")
				return
			}
			provisionedDSN, err := s.provisionLocalPostgres(ctx, s.cfg, s.logger)
			if err != nil {
				writeError(w, http.StatusBadGateway, "could not start local PostgreSQL: "+err.Error())
				return
			}
			dsn = provisionedDSN
			clearPending = true
		case "external", "":
			if dsn == "" {
				writeError(w, http.StatusBadRequest, "PostgreSQL connection URL is required")
				return
			}
		default:
			writeError(w, http.StatusBadRequest, "PostgreSQL mode must be local or external")
			return
		}
		if err := db.ValidatePostgresDSN(dsn); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		verify := &config.Config{Dialect: config.DialectPostgres, DSN: dsn, DataDir: s.cfg.DataDir}
		if err := s.openSetupDB(verify); err != nil {
			writeError(w, http.StatusBadGateway, "could not initialize PostgreSQL: "+sanitizeSetupError(err, dsn))
			return
		}
		selection = config.DatabaseSelection{
			Dialect: config.DialectPostgres,
			DSN:     dsn,
			Managed: mode == "local",
		}

	default:
		writeError(w, http.StatusBadRequest, "database driver must be postgres or sqlite")
		return
	}

	if err := config.SaveDatabaseSelection(s.cfg.DataDir, selection); err != nil {
		writeError(w, http.StatusInternalServerError, "could not save the database selection: "+err.Error())
		return
	}
	if clearPending {
		clearLocalPostgresPending(s.cfg.DataDir)
	}

	s.mu.Lock()
	s.completed = true
	s.mu.Unlock()

	// Persist the effective settings in memory too, so anything inspecting
	// the config sees the chosen driver.
	s.cfg.Dialect = selection.Dialect
	s.cfg.DSN = selection.DSN

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"driver":  selection.Dialect,
		"managed": selection.Managed,
	})
	if s.onComplete != nil {
		s.onComplete(selection)
	}
}

func (s *SetupServer) localPostgresReady(ctx context.Context) bool {
	ok, _ := s.checkLocalPostgres(ctx, s.cfg)
	return ok
}

func localPostgresAvailable(ctx context.Context, cfg *config.Config) (bool, string) {
	client, err := docker.NewClient(cfg.DockerHost)
	if err != nil {
		return false, "Docker client is unavailable: " + err.Error()
	}
	defer client.Close()
	if err := client.Ping(ctx); err != nil {
		return false, "Docker engine is not reachable: " + err.Error()
	}
	return true, ""
}

// sanitizeSetupError removes the DSN and any embedded password from errors
// returned to the browser, so a failed connection never echoes credentials.
func sanitizeSetupError(err error, dsn string) string {
	msg := err.Error()
	if dsn != "" {
		msg = strings.ReplaceAll(msg, dsn, "[redacted connection URL]")
	}
	if parsed, perr := url.Parse(dsn); perr == nil && parsed.User != nil {
		if pass, ok := parsed.User.Password(); ok && pass != "" {
			msg = strings.ReplaceAll(msg, pass, "[redacted]")
			if escaped := url.QueryEscape(pass); escaped != pass {
				msg = strings.ReplaceAll(msg, escaped, "[redacted]")
			}
		}
	}
	return msg
}
