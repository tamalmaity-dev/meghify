// Package api wires HTTP routes to the panel's domain services.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/tamalmaity-dev/meghify/internal/auth"
	"github.com/tamalmaity-dev/meghify/internal/config"
	"github.com/tamalmaity-dev/meghify/internal/db"
	"github.com/tamalmaity-dev/meghify/internal/deploy"
	"github.com/tamalmaity-dev/meghify/internal/docker"
	"github.com/tamalmaity-dev/meghify/internal/jobs"
	"github.com/tamalmaity-dev/meghify/internal/malwarescan"
	"github.com/tamalmaity-dev/meghify/internal/node"
	"github.com/tamalmaity-dev/meghify/internal/notify"
	"github.com/tamalmaity-dev/meghify/internal/realtime"
	"github.com/tamalmaity-dev/meghify/internal/version"
)

// ResourceGuardResetter lets the API clear a cached protection decision when
// an operator changes limits or per-application policy.
type ResourceGuardResetter interface {
	ResetApplication(appID string)
	ResetAll()
}

// Server holds every dependency the HTTP layer needs.
type Server struct {
	cfg      *config.Config
	store    *db.Store
	auth     *auth.Service
	authMW   *auth.Middleware
	hub      *realtime.Hub
	jobs     *jobs.Runner
	pipeline *deploy.Pipeline
	docker   *docker.Client
	nodes    *node.Registry
	guard    ResourceGuardResetter
	spa      *SPAHandler
	logger   *slog.Logger
	started  time.Time
	// notifier sends email notifications (nil = disabled). Set from main;
	// handlers that need it outside the server lifecycle build an ephemeral
	// one from store+auth (see emailService).
	notifier *notify.Service

	// Docker's disk-usage endpoint walks every image, volume and build-cache
	// record in the engine; on a small VPS that is a visible CPU spike. The
	// dashboard keeps the answer for a few minutes and the manual refresh
	// bypasses the cache.
	dockerUsageMu         sync.Mutex
	dockerUsageLoadMu     sync.Mutex
	dockerUsage           *dockerDiskUsagePayload
	dockerUsageAt         time.Time
	dockerUsageRefreshing bool

	// panelBackupMu serialises control-plane backups: one dump at a time, and
	// the helper container has a single fixed name. The attempt timestamp
	// backs off the scheduler after a failure instead of retrying every minute.
	panelBackupMu        sync.Mutex
	panelBackupAttemptMu sync.Mutex
	panelBackupAttemptAt time.Time

	// malwareMu serialises scan launches; hostScanner is a test seam
	// (nil means the production host sweep). malwareRemoving is the
	// single-flight slot for removal passes; hostRemediator is its seam.
	malwareMu       sync.Mutex
	hostScanner     func(ctx context.Context) (*malwarescan.Report, error)
	malwareRemoveMu sync.Mutex
	malwareRemoving bool
	hostRemediator  func(ctx context.Context, findings []malwarescan.Finding, opts malwarescan.RemediationOptions) ([]malwarescan.RemovalResult, error)
}

// Options builds a Server.
type Options struct {
	Config   *config.Config
	Store    *db.Store
	Auth     *auth.Service
	AuthMW   *auth.Middleware
	Hub      *realtime.Hub
	Jobs     *jobs.Runner
	Pipeline *deploy.Pipeline
	Docker   *docker.Client
	Nodes    *node.Registry
	Guard    ResourceGuardResetter
	SPA      *SPAHandler
	Logger   *slog.Logger
	// Notifier is the email notification service (optional).
	Notifier *notify.Service
}

// NewServer builds the HTTP server.
func NewServer(opts Options) *Server {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	return &Server{
		cfg:      opts.Config,
		store:    opts.Store,
		auth:     opts.Auth,
		authMW:   opts.AuthMW,
		hub:      opts.Hub,
		jobs:     opts.Jobs,
		pipeline: opts.Pipeline,
		docker:   opts.Docker,
		nodes:    opts.Nodes,
		guard:    opts.Guard,
		spa:      opts.SPA,
		logger:   opts.Logger,
		notifier: opts.Notifier,
		started:  time.Now(),
	}
}

// Router builds the full route tree.
func (s *Server) Router() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.Recoverer)
	r.Use(s.logRequests)
	r.Use(s.securityHeaders)
	r.Use(middleware.Compress(5, "application/json", "text/event-stream"))

	r.Get("/api/health", s.health)
	r.Get("/api/version", s.versionInfo)

	// GitHub delivers app webhooks straight to the panel. Those requests are
	// authenticated by the app's webhook signature, not a session cookie, so
	// the endpoint must sit outside the authenticated API group.
	r.Post("/api/webhooks/github", s.gitHubWebhook)

	r.Route("/api/auth", func(r chi.Router) {
		// Resolve the caller when a session cookie is present so /session can
		// report who is signed in and /logout can revoke the right session.
		// Anonymous requests still pass through — bootstrap and login must stay
		// reachable without a session.
		r.Use(s.authMW.Authenticate)

		r.Post("/bootstrap", s.bootstrap)
		r.Post("/login", s.login)
		r.Post("/logout", s.logout)
		r.Post("/forgot-password", s.forgotPassword)
		r.Post("/reset-password", s.resetPassword)
		r.Get("/session", s.session)
	})

	r.Route("/api", func(r chi.Router) {
		r.Use(s.authMW.Authenticate)
		r.Use(s.authMW.RequireAuth)

		r.Get("/me", s.me)
		r.Put("/me", s.updateProfile)
		r.Put("/me/password", s.changePassword)
		r.Post("/me/verify-password", s.verifyPassword)
		r.Get("/me/totp", s.totpEnroll)
		r.Post("/me/totp", s.totpConfirm)
		r.Delete("/me/totp", s.totpDisable)
		r.Get("/stats", s.stats)
		r.Get("/search", s.search)
		// Settings shows whether a newer release exists. The check is cached
		// server-side and never exposes credentials.
		r.Get("/update/check", s.updateCheck)
		r.Get("/update/changelog", s.updateChangelog)
		// Self-update progress written by the `meghify update` CLI.
		r.Get("/update/status", s.updateProgress)
		// The updater's captured output, shown as a terminal beside the bar.
		r.Get("/update/log", s.updateLog)
		// Applying an update is a root-level action, so it stays admin-only.
		r.Group(func(r chi.Router) {
			r.Use(s.authMW.RequireAdmin)
			r.Post("/update/apply", s.applyUpdate)
			r.Post("/update/reset", s.resetUpdate)
		})

		// SSE lives behind the session gate: build output can quote source
		// paths and environment names, so anonymous listeners have no business
		// replaying it.
		s.hub.Mount(r)

		r.Route("/users", func(r chi.Router) {
			r.Use(s.authMW.RequireAdmin)
			r.Get("/", s.listUsers)
			r.Post("/", s.createUser)
			r.Put("/{id}", s.updateUser)
			r.Delete("/{id}", s.deleteUser)
		})

		r.Route("/tokens", func(r chi.Router) {
			r.Get("/", s.listTokens)
			r.Post("/", s.createToken)
			r.Delete("/{id}", s.deleteToken)
		})

		r.Route("/projects", func(r chi.Router) {
			r.Get("/", s.listProjects)
			r.Get("/{id}", s.getProject)
			r.Get("/{id}/environments", s.listEnvironments)
			r.Group(func(r chi.Router) {
				r.Use(s.authMW.RequireAdmin)
				r.Post("/", s.createProject)
				r.Put("/{id}", s.updateProject)
				r.Delete("/{id}", s.deleteProject)
				r.Post("/{id}/environments", s.createEnvironment)
				r.Delete("/environments/{id}", s.deleteEnvironment)
				r.Post("/{id}/s3-storages", s.createS3Storage)
			})
		})

		r.Route("/nodes", func(r chi.Router) {
			r.Use(s.authMW.RequireAdmin)
			r.Get("/", s.listNodes)
			r.Post("/", s.createNode)
			r.Get("/{id}", s.getNode)
			r.Patch("/{id}", s.updateNode)
			r.Delete("/{id}", s.deleteNode)
			r.Post("/{id}/provision", s.provisionNode)
			r.Post("/{id}/validate", s.validateNode)
			r.Get("/{id}/metrics", s.nodeMetrics)
			r.Get("/{id}/containers", s.nodeContainers)
			r.Get("/{id}/containers/{containerId}/terminal", s.containerTerminal)
			r.Get("/{id}/terminal", s.nodeTerminal)
		})

		r.Route("/ssh-keys", func(r chi.Router) {
			r.Use(s.authMW.RequireAdmin)
			r.Get("/", s.listSSHKeys)
			r.Post("/", s.createSSHKey)
			r.Delete("/{id}", s.deleteSSHKey)
		})

		r.Route("/applications", func(r chi.Router) {
			// Reading and operating an existing application is available to
			// every signed-in member. Mutating infrastructure (creating an
			// application, changing its build, domains, environment, volumes or
			// deleting it) is an admin action until project-level ACLs exist.
			r.Get("/", s.listApplications)
			r.Get("/{id}", s.getApplication)
			r.Post("/{id}/deploy", s.deployApplication)
			r.Post("/{id}/restart", s.restartApplication)
			r.Post("/{id}/stop", s.stopApplication)
			r.Get("/{id}/logs", s.applicationLogs)
			r.Get("/{id}/metrics", s.applicationMetrics)
			r.Get("/{id}/files", s.applicationFilesList)
			r.Get("/{id}/deployments", s.listDeployments)
			r.Get("/{id}/labels", s.applicationLabels)
			r.Get("/{id}/domains", s.listDomains)
			r.Post("/{id}/domains/check", s.checkApplicationDomains)
			r.Get("/{id}/suggest-domain", s.suggestDomain)
			r.Post("/domains/{domainID}/check", s.checkDomain)
			r.Post("/domains/{domainID}/certificate", s.checkDomainCertificate)
			r.Get("/{id}/env", s.listEnvVars)
			r.Get("/{id}/volumes", s.listVolumes)

			r.Group(func(r chi.Router) {
				r.Use(s.authMW.RequireAdmin)
				r.Post("/", s.createApplication)
				r.Put("/{id}", s.updateApplication)
				r.Patch("/{id}", s.updateApplication)
				r.Post("/{id}/apply-limits", s.applyApplicationLimitsNow)
				r.Delete("/{id}", s.deleteApplication)
				r.Get("/{id}/terminal", s.terminalSession)
				r.Get("/{id}/files/read", s.applicationFileRead)
				r.Get("/{id}/files/download", s.applicationFileDownload)
				r.Put("/{id}/files", s.applicationFileWrite)
				r.Post("/{id}/files/mkdir", s.applicationFileMkdir)
				r.Post("/{id}/files/upload", s.applicationFileUpload)
				r.Delete("/{id}/files", s.applicationFileDelete)
				r.Delete("/{id}/deployments", s.clearDeployments)

				r.Post("/{id}/domains", s.createDomain)
				r.Patch("/domains/{domainID}", s.updateDomain)
				r.Delete("/domains/{domainID}", s.deleteDomain)

				r.Put("/{id}/env", s.upsertEnvVar)
				r.Delete("/env/{envID}", s.deleteEnvVar)
				// Raw .env text round-trips values, so it stays admin-only
				// while the values-hidden list above is member-readable.
				r.Get("/{id}/env/raw", s.getEnvRaw)
				r.Put("/{id}/env/raw", s.putEnvRaw)

				r.Post("/{id}/volumes", s.createVolume)
				r.Put("/{id}/volumes/{volumeID}", s.updateVolume)
				r.Get("/{id}/volumes/{volumeID}/content", s.volumeContent)
				r.Delete("/volumes/{volumeID}", s.deleteVolume)
			})
		})

		r.Route("/databases", func(r chi.Router) {
			r.Get("/", s.listDatabases)
			r.Get("/{id}", s.getDatabase)
			r.Get("/{id}/backups", s.listBackups)
			r.Get("/{id}/metrics", s.databaseMetrics)
			r.Get("/{id}/logs", s.databaseLogs)
			r.Get("/{id}/storage", s.databaseStorage)
			r.Get("/{id}/files", s.databaseFilesList)
			r.Group(func(r chi.Router) {
				r.Use(s.authMW.RequireAdmin)
				r.Post("/", s.createDatabase)
				r.Put("/{id}", s.updateDatabase)
				r.Get("/{id}/credentials", s.getDatabaseCredentials)
				r.Get("/operations/latest", s.latestOperationAnywhere)
				r.Get("/{id}/operations", s.listDatabaseOperations)
				r.Get("/{id}/operations/latest", s.latestDatabaseOperation)
				r.Delete("/{id}", s.deleteDatabase)
				r.Get("/{id}/terminal", s.databaseTerminalSession)
				r.Get("/{id}/files/read", s.databaseFileRead)
				r.Get("/{id}/files/download", s.databaseFileDownload)
				r.Put("/{id}/files", s.databaseFileWrite)
				r.Post("/{id}/files/mkdir", s.databaseFileMkdir)
				r.Post("/{id}/files/upload", s.databaseFileUpload)
				r.Delete("/{id}/files", s.databaseFileDelete)
				r.Post("/{id}/start", s.startDatabase)
				r.Post("/{id}/stop", s.stopDatabase)
				r.Post("/{id}/restart", s.restartDatabase)
				r.Post("/{id}/backups", s.createBackup)
				r.Delete("/backups/{backupID}", s.deleteBackup)
			})
		})

		r.Route("/s3-storages", func(r chi.Router) {
			r.Get("/", s.listS3Storages)
			r.Get("/{id}", s.getS3Storage)
			r.Get("/{id}/logs", s.s3StorageLogs)
			r.Get("/{id}/metrics", s.s3StorageMetrics)
			r.Get("/{id}/compose", s.s3StorageCompose)
			r.Get("/{id}/files", s.s3StorageFilesList)
			r.Get("/{id}/buckets", s.listS3Buckets)
			r.Get("/{id}/buckets/{bucketId}/keys", s.listS3Keys)
			r.Group(func(r chi.Router) {
				r.Use(s.authMW.RequireAdmin)
				r.Put("/{id}", s.updateS3Storage)
				r.Delete("/{id}", s.deleteS3Storage)
				r.Post("/{id}/start", s.startS3Storage)
				r.Post("/{id}/stop", s.stopS3Storage)
				r.Post("/{id}/restart", s.restartS3Storage)
				r.Get("/{id}/terminal", s.s3StorageTerminal)
				r.Get("/{id}/files/read", s.s3StorageFileRead)
				r.Get("/{id}/files/download", s.s3StorageFileDownload)
				r.Put("/{id}/files", s.s3StorageFileWrite)
				r.Post("/{id}/files/mkdir", s.s3StorageFileMkdir)
				r.Post("/{id}/files/upload", s.s3StorageFileUpload)
				r.Delete("/{id}/files", s.s3StorageFileDelete)
				r.Get("/{id}/admin-secret", s.s3StorageAdminSecret)
				r.Post("/{id}/buckets", s.createS3Bucket)
				r.Delete("/{id}/buckets/{bucketId}", s.deleteS3Bucket)
				r.Post("/{id}/buckets/{bucketId}/keys", s.createS3Key)
				r.Delete("/{id}/keys/{keyId}", s.revokeS3Key)
				r.Get("/{id}/keys/{keyId}/secret", s.revealS3Key)
				r.Post("/{id}/keys/{keyId}/attach", s.attachS3Key)
			})
		})

		r.Route("/services", func(r chi.Router) {
			// Members can see the service list and runtime logs; mutating
			// managed infrastructure and reading secrets stay admin-only.
			r.Get("/", s.listServices)
			r.Get("/catalog", s.listServiceCatalog)
			r.Get("/{id}", s.getService)
			r.Get("/{id}/logs", s.serviceLogs)
			r.Get("/{id}/metrics", s.serviceMetrics)
			r.Post("/{id}/check-domain", s.checkServiceDomain)
			r.Post("/{id}/certificate", s.checkServiceCertificate)
			r.Group(func(r chi.Router) {
				r.Use(s.authMW.RequireAdmin)
				r.Post("/", s.createService)
				r.Put("/{id}", s.updateService)
				r.Delete("/{id}", s.deleteService)
				r.Post("/{id}/deploy", s.deployService)
				r.Post("/{id}/stop", s.stopService)
				r.Get("/{id}/terminal", s.serviceTerminal)
				r.Get("/{id}/configuration", s.serviceConfiguration)
				r.Post("/{id}/regenerate-host", s.regenerateServiceHost)
				r.Get("/{id}/credentials", s.serviceCredentials)
				r.Get("/{id}/compose", s.serviceCompose)
				r.Get("/{id}/deploy-log", s.serviceDeployLog)
			})
		})

		// The Docker estate the panel owns on this node: a storage breakdown
		// for the dashboard card and a manual cleanup pass.
		r.Route("/docker", func(r chi.Router) {
			r.Use(s.authMW.RequireAdmin)
			r.Get("/df", s.dockerDiskUsage)
			r.Get("/containers/usage", s.dockerContainerUsage)
			r.Get("/images", s.dockerImageInventory)
			r.Post("/images/remove", s.dockerImageRemove)
			r.Get("/limits", s.dockerLimits)
			r.Post("/sandbox/stop", s.dockerStopSandbox)
			r.Get("/sandbox-settings", s.dockerSandboxSettings)
			r.Put("/sandbox-settings", s.updateDockerSandboxSettings)
			r.Get("/cleanup", s.dockerCleanupSettings)
			r.Put("/cleanup", s.updateDockerCleanupSettings)
			r.Post("/cleanup", s.dockerCleanup)
			r.Get("/cleanup/history", s.dockerCleanupHistory)
		})

		// Panel-wide protection against runaway application containers. The
		// scheduler samples every managed engine; these endpoints edit the
		// policy and read the durable action history.
		r.Route("/resource-guard", func(r chi.Router) {
			r.Use(s.authMW.RequireAdmin)
			r.Get("/settings", s.resourceGuardSettings)
			r.Put("/settings", s.updateResourceGuardSettings)
			r.Get("/events", s.resourceGuardEvents)
		})

		// Instance (General) settings: public URL, instance name and
		// public network addresses. The URL override applies immediately.
		r.Route("/settings", func(r chi.Router) {
			r.Use(s.authMW.RequireAdmin)
			r.Get("/general", s.instanceSettings)
			r.Put("/general", s.updateInstanceSettings)
			r.Post("/network/detect", s.detectNetworkAddresses)
			r.Get("/email", s.emailSettings)
			r.Put("/email", s.updateEmailSettings)
			r.Post("/email/test", s.testEmailSettings)
			r.Post("/email/dkim", s.generateDKIM)
		})

		// Backups of the panel's own control-plane database (Settings ->
		// Backups): create a snapshot, list, download and delete it.
		r.Route("/panel-backups", func(r chi.Router) {
			r.Use(s.authMW.RequireAdmin)
			r.Get("/", s.listPanelBackups)
			r.Delete("/", s.deleteAllPanelBackups)
			r.Post("/", s.createPanelBackup)
			r.Get("/settings", s.panelBackupSettings)
			r.Put("/settings", s.updatePanelBackupSettings)
			r.Get("/{name}", s.downloadPanelBackup)
			r.Delete("/{name}", s.deletePanelBackup)
		})

		// Host malware scans and removal: sweeps with a durable report
		// history, an automatic-removal policy, and a reversible quarantine.
		r.Route("/malware", func(r chi.Router) {
			r.Use(s.authMW.RequireAdmin)
			r.Post("/scans", s.startMalwareScan)
			r.Get("/scans", s.listMalwareScans)
			r.Get("/scans/{id}", s.getMalwareScan)
			r.Delete("/scans/{id}", s.deleteMalwareScan)
			r.Post("/scans/{id}/remediate", s.remediateMalwareScan)
			r.Get("/settings", s.malwareSettings)
			r.Put("/settings", s.updateMalwareSettings)
			r.Get("/removals", s.listMalwareRemovals)
			r.Get("/quarantine", s.listMalwareQuarantine)
			r.Post("/quarantine/{id}/restore", s.restoreMalwareQuarantine)
			r.Delete("/quarantine/{id}", s.purgeMalwareQuarantine)
		})

		// OS package patching for the local server.
		r.Route("/patching", func(r chi.Router) {
			r.Use(s.authMW.RequireAdmin)
			r.Get("/status", s.patchStatus)
			r.Put("/settings", s.updatePatchSettings)
			r.Post("/check", s.startPatchCheck)
			r.Post("/apply", s.startPatchApply)
			r.Post("/unused", s.listUnusedPackages)
			r.Post("/remove-unused", s.startRemoveUnused)
			r.Get("/runs", s.listPatchRuns)
			r.Get("/runs/{id}", s.getPatchRun)
		})

		r.Route("/deployments", func(r chi.Router) {
			r.Get("/{id}", s.getDeployment)
			r.Get("/{id}/logs", s.deploymentLogs)
			r.Delete("/{id}", s.cancelDeployment)
		})

		r.Route("/jobs", func(r chi.Router) {
			r.Use(s.authMW.RequireAdmin)
			r.Get("/", s.listJobs)
			r.Delete("/{id}", s.retryJob)
		})

		// GitHub App sources: registration (manifest flow), installations and
		// the repository lists the deployment picker reads.
		r.Route("/github", func(r chi.Router) {
			r.Use(s.authMW.RequireAdmin)
			r.Get("/apps", s.listGitHubApps)
			r.Post("/apps", s.createGitHubApp)
			r.Get("/apps/{id}", s.getGitHubApp)
			r.Get("/apps/{id}/secrets", s.getGitHubAppSecrets)
			r.Get("/apps/{id}/manifest", s.gitHubAppManifest)
			r.Post("/apps/{id}/credentials", s.setGitHubAppCredentials)
			r.Post("/apps/{id}/sync", s.syncGitHubAppInstallations)
			r.Delete("/apps/{id}", s.deleteGitHubApp)

			r.Get("/installations", s.listGitHubInstallations)
			r.Post("/installations/sync", s.syncGitHubInstallations)
			r.Get("/installations/{installationId}/repositories", s.listGitHubRepositories)

			// GitHub redirects the user's browser to these during the manifest
			// and installation flows; the session cookie authorizes them.
			r.Get("/callback", s.gitHubCallback)
			r.Get("/setup", s.gitHubSetup)
		})
	})

	// Anything unmatched falls through to the embedded SPA.
	r.NotFound(s.notFound)
	r.MethodNotAllowed(s.notFound)
	return r
}

func (s *Server) notFound(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		writeError(w, http.StatusNotFound, "endpoint not found")
		return
	}
	s.serveSPA(w, r)
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"uptime": time.Since(s.started).Round(time.Second).String(),
	})
}

func (s *Server) versionInfo(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"version": version.Version,
		"commit":  version.Commit,
		"date":    version.Date,
	})
}

func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		next.ServeHTTP(ww, r)
		s.logger.Debug("request",
			"method", r.Method, "path", r.URL.Path,
			"status", ww.Status(), "duration", time.Since(start))
	})
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		if s.cfg.IsProduction() {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		next.ServeHTTP(w, r)
	})
}

// --- helpers shared by every handler ---

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if body == nil {
		return
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(body)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

// decode reads a JSON body into dst, rejecting unknown fields and bodies larger
// than 1 MB.
func decode(r *http.Request, dst any) error {
	if r.Body == nil {
		return errors.New("request body is required")
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	dec.DisallowUnknownFields()
	return dec.Decode(dst)
}

// mapError translates repository errors into HTTP status codes.
func mapError(w http.ResponseWriter, err error) {
	switch {
	case err == nil:
		return
	case errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusNotFound, "resource not found")
	case errors.Is(err, errNoEngine), errors.Is(err, docker.ErrEngineUnavailable):
		writeError(w, http.StatusServiceUnavailable, err.Error())
	case errors.Is(err, auth.ErrInvalidCredentials):
		writeError(w, http.StatusUnauthorized, "invalid credentials")
	case errors.Is(err, auth.ErrTOTPRequired):
		// The login form switches to its code field on the machine-readable
		// code; a message-only response left users with 2FA stuck at the
		// password step.
		writeJSON(w, http.StatusUnauthorized, map[string]string{
			"error": "totp code required",
			"code":  "totp_required",
		})
	case errors.Is(err, auth.ErrUserExists):
		writeError(w, http.StatusConflict, "user already exists")
	case errors.Is(err, auth.ErrSignupDisabled):
		writeError(w, http.StatusForbidden, "registration is disabled")
	case errors.Is(err, auth.ErrForbidden):
		writeError(w, http.StatusForbidden, "forbidden")
	case errors.Is(err, auth.ErrRateLimited):
		w.Header().Set("Retry-After", "900")
		writeError(w, http.StatusTooManyRequests, "too many login attempts; try again later")
	default:
		writeError(w, http.StatusInternalServerError, err.Error())
	}
}

// ctxKey carries a request scoped actor.
type ctxKey struct{}

// audit records a privileged action. Audit failures never break the request.
func (s *Server) audit(ctx context.Context, r *http.Request, action, entityType, entityID string, meta map[string]any) {
	user := auth.UserFrom(ctx)
	blob, _ := json.Marshal(meta)
	entry := &db.AuditLog{
		ID:         db.NewID(),
		Action:     action,
		EntityType: entityType,
		EntityID:   entityID,
		Metadata:   string(blob),
		IP:         s.clientIP(r),
	}
	if user != nil {
		entry.UserID = user.ID
	}
	if err := s.store.Audit(ctx, entry); err != nil {
		s.logger.Warn("audit write failed", "action", action, "error", err)
	}
}

// clientIP returns the address recorded in audit logs and used for rate
// limiting. Forwarded headers are only trusted when TRUST_PROXY is enabled:
// otherwise any direct client could choose its own audit identity.
func (s *Server) clientIP(r *http.Request) string {
	if s.cfg != nil && s.cfg.TrustProxy {
		if forwarded := r.Header.Get("X-Forwarded-For"); forwarded != "" {
			first, _, _ := strings.Cut(forwarded, ",")
			if ip := validIP(strings.TrimSpace(first)); ip != "" {
				return ip
			}
		}
		if ip := validIP(strings.TrimSpace(r.Header.Get("X-Real-IP"))); ip != "" {
			return ip
		}
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err == nil {
		return host
	}
	return strings.TrimSpace(r.RemoteAddr)
}

func validIP(value string) string {
	if ip := net.ParseIP(value); ip != nil {
		return ip.String()
	}
	return ""
}
