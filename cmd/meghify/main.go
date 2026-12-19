// Command panel runs the self-hosted control plane.
//
// Everything the panel needs is compiled into one static binary: the REST API,
// the job runner, and the compiled SPA (embedded with Go's embed package). Under
// normal operation the process holds about 60 MB of resident memory, which is
// the whole point of writing it in Go rather than PHP or Node.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/tamalmaity-dev/meghify/internal/api"
	"github.com/tamalmaity-dev/meghify/internal/auth"
	"github.com/tamalmaity-dev/meghify/internal/config"
	"github.com/tamalmaity-dev/meghify/internal/db"
	"github.com/tamalmaity-dev/meghify/internal/deploy"
	"github.com/tamalmaity-dev/meghify/internal/docker"
	"github.com/tamalmaity-dev/meghify/internal/github"
	"github.com/tamalmaity-dev/meghify/internal/jobs"
	"github.com/tamalmaity-dev/meghify/internal/node"
	"github.com/tamalmaity-dev/meghify/internal/notify"
	"github.com/tamalmaity-dev/meghify/internal/patching"
	"github.com/tamalmaity-dev/meghify/internal/realtime"
	"github.com/tamalmaity-dev/meghify/internal/resourceguard"
	"github.com/tamalmaity-dev/meghify/internal/version"
	"github.com/tamalmaity-dev/meghify/internal/webui"
)

func main() {
	// --version prints the baked build metadata and exits before any
	// configuration, database or socket is touched. Supports the bare
	// "version" spelling so `meghify version` works like a subcommand.
	for _, arg := range os.Args[1:] {
		switch arg {
		case "-v", "-version", "--version":
			fmt.Printf("meghify %s\n", version.String())
			return
		}
	}
	if len(os.Args) > 1 && os.Args[1] == "reset-password" {
		if err := runResetPassword(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
		return
	}
	if err := run(); err != nil {
		slog.Error("panel stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	logger := newLogger(cfg)

	// Handle shutdown signals from the very beginning so the first-run setup
	// server also exits cleanly on Ctrl-C or systemd stop.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// The auth secret encrypts secrets at rest. Production must supply a stable
	// value: generating a random one on every boot would silently break every
	// sealed SSH key, environment variable and TOTP seed after a restart.
	if strings.TrimSpace(cfg.AuthSecret) == "" {
		if cfg.IsProduction() {
			return errors.New("AUTH_SECRET must be set in production (generate one with: openssl rand -hex 32)")
		}
		secret, err := auth.RandomToken(32)
		if err != nil {
			return err
		}
		cfg.AuthSecret = secret
		logger.Warn("AUTH_SECRET not set, generated a development secret; stored secrets will not survive a restart",
			"hint", "persist it in your environment")
	}

	box, err := auth.NewSecretBox(cfg.AuthSecret)
	if err != nil {
		return err
	}

	// The compiled frontend is embedded so the panel ships as a single binary.
	// It is also needed by the first-run setup server before a database exists.
	var spa *api.SPAHandler
	if webui.AssetsReady() {
		built, err := api.NewSPAHandler(webui.Files())
		if err != nil {
			return err
		}
		spa = built
	} else {
		logger.Warn("no embedded frontend; serving the API only",
			"hint", "run the web build, then `go build -tags web_assets ./cmd/meghify`")
	}

	// A fresh install with no saved selection and no existing SQLite file
	// starts in setup mode: serve only the database chooser until the operator
	// picks PostgreSQL or SQLite, then continue into the full panel.
	if cfg.NeedsDatabaseSetup() {
		selectionCh := make(chan config.DatabaseSelection, 1)
		setup := api.NewSetupServer(api.SetupOptions{
			Config: cfg,
			SPA:    spa,
			Logger: logger,
			OnComplete: func(sel config.DatabaseSelection) {
				select {
				case selectionCh <- sel:
				default:
				}
			},
		})
		listener, err := net.Listen("tcp", cfg.Addr)
		if err != nil {
			return fmt.Errorf("listen for setup server on %s: %w", cfg.Addr, err)
		}
		setupHTTP := &http.Server{
			Handler:           setup.Router(),
			ReadHeaderTimeout: 10 * time.Second,
			IdleTimeout:       120 * time.Second,
		}
		setupErr := make(chan error, 1)
		go func() {
			if err := setupHTTP.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
				setupErr <- err
			}
		}()
		logger.Info("waiting for first-run database selection", "url", cfg.PublicURL, "addr", cfg.Addr)

		select {
		case selection := <-selectionCh:
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			if err := setupHTTP.Shutdown(shutdownCtx); err != nil {
				logger.Warn("setup server shutdown failed", "error", err)
			}
			cancel()
			cfg.Dialect = selection.Dialect
			cfg.DSN = selection.DSN
			logger.Info("database selected", "driver", selection.Dialect, "managed", selection.Managed)
		case err := <-setupErr:
			return fmt.Errorf("setup server failed: %w", err)
		case <-ctx.Done():
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			_ = setupHTTP.Shutdown(shutdownCtx)
			cancel()
			return nil
		}
	}

	// A managed local PostgreSQL must be running before the store opens; this
	// also covers a host reboot where the container is still starting.
	if err := api.EnsureManagedPostgres(ctx, cfg, logger); err != nil {
		return err
	}

	logger.Info("starting meghify",
		"version", version.String(),
		"driver", cfg.Dialect,
		"addr", cfg.Addr,
	)

	handle, err := db.Open(cfg)
	if err != nil {
		// A saved selection that can no longer be opened (the managed
		// PostgreSQL container was removed, the server is down, the file was
		// deleted) would otherwise fail every boot with no way back to the
		// chooser. Point at the file so the operator can fix or remove it.
		if _, saved, _ := config.LoadDatabaseSelection(cfg.DataDir); saved {
			return fmt.Errorf("open the database selected in %s: %w (repair it, or delete that file to choose again)",
				config.DatabaseSelectionPath(cfg.DataDir), err)
		}
		return err
	}
	defer handle.Close()
	store := db.OpenStore(handle)

	// The default server row backs the dashboard metrics and the Servers page.
	// Create it at boot so a fresh panel shows it immediately instead of after
	// the first metrics sample.
	if err := store.Nodes.EnsureLocalNode(context.Background()); err != nil {
		logger.Warn("ensure local node failed", "error", err)
	}

	// MALWARE_* env vars preset the automatic-removal policy on first boot
	// only; the row is afterwards owned by the panel UI.
	if err := store.MalwareScans.SeedSettings(context.Background(), &db.MalwareSettings{
		AutoRemove:        cfg.MalwareAutoRemove,
		MinSeverity:       strings.ToLower(cfg.MalwareMinSeverity),
		Schedule:          strings.ToLower(cfg.MalwareSchedule),
		KillProcesses:     true,
		RemovePersistence: true,
		QuarantineFiles:   true,
		RemoveContainers:  true,
	}); err != nil {
		logger.Warn("seed malware settings failed", "error", err)
	}

	authService := auth.NewService(store, box, cfg)
	authMW := auth.NewMiddleware(authService, cfg)
	hub := realtime.NewHub(200)

	localClient, err := docker.NewClient(cfg.DockerHost)
	if err != nil {
		// A missing engine is not fatal: remote nodes can still be managed and
		// the local features simply report unavailable.
		logger.Warn("local docker engine unavailable", "error", err, "host", cfg.DockerHost)
	}

	nodeRegistry := node.NewRegistry(box, localClient)
	node.SetKeySource(func(ctx context.Context, id string) (string, error) {
		key, err := store.Nodes.SSHKeyByID(ctx, id)
		if err != nil {
			return "", err
		}
		return key.PrivateKeyEnc, nil
	})
	node.SetHostKeySink(func(ctx context.Context, nodeID, fingerprint string) error {
		logger.Info("pinned ssh host key on first connection", "node", nodeID, "fingerprint", fingerprint)
		return store.Nodes.SetNodeHostKey(ctx, nodeID, fingerprint)
	})

	resolveClient := func(ctx context.Context, nodeID string) (*docker.Client, error) {
		if nodeID == "" || nodeID == "local" || nodeID == db.LocalNodeID {
			return nodeRegistry.ClientFor(ctx, nil)
		}
		n, err := store.Nodes.NodeByID(ctx, nodeID)
		if err != nil {
			return nil, err
		}
		return nodeRegistry.ClientFor(ctx, n)
	}

	// Email notifications (Settings → Email). One service shared by the
	// deploy pipeline, the resource guard and the API (malware scans).
	notifier := notify.New(store, box.Decrypt, box.Encrypt, logger)

	resourceGuard := resourceguard.New(resourceguard.Options{
		Store: store,
		Resolve: func(ctx context.Context, nodeID string) (resourceguard.Engine, error) {
			return resolveClient(ctx, nodeID)
		},
		Hub:    hub,
		Logger: logger,
		OnAction: func(event *db.ResourceGuardEvent) {
			if event.Action != db.GuardActionStop {
				return
			}
			body := fmt.Sprintf("The resource guard stopped a workload.\n\nWorkload: %s (%s)\nMetric: %s\nObserved: %.1f%% (threshold %d%%)\n\n%s\n",
				event.ApplicationName, event.WorkloadKind, event.Metric,
				event.ObservedPercent, event.ThresholdPercent, event.Message)
			if event.Error != "" {
				body += fmt.Sprintf("\nError: %s\n", event.Error)
			}
			notifier.Notify(context.Background(), notify.Event{
				Kind:    notify.EventResourceGuard,
				Subject: fmt.Sprintf("Meghify resource guard stopped %s", event.ApplicationName),
				Body:    body,
			})
		},
	})

	pipeline := deploy.NewPipeline(deploy.Options{
		Store:     store,
		Secrets:   box,
		Client:    localClient,
		ClientFor: resolveClient,
		DataDir:   cfg.DataDir,
		Registry: deploy.RegistryConfig{
			URL:  cfg.RegistryURL,
			User: cfg.RegistryUser,
			Pass: cfg.RegistryPass,
		},
		Emitter:          hub,
		GitToken:         gitHubCredential(store, authService, logger),
		HelperImage:      cfg.EffectiveHelperImage(),
		HelperSocket:     dockerSocketPath(cfg.DockerHost),
		ProxyImage:       cfg.ProxyImage,
		ProxyEmail:       cfg.ACMEEmail,
		ProxyHTTPPort:    cfg.ProxyHTTPPort,
		ProxyHTTPSPort:   cfg.ProxyHTTPSPort,
		BuildConcurrency: cfg.BuildConcurrency,
		BuildCPULimit:    cfg.BuildCPULimit,
		BuildMemoryLimit: parseByteSize(cfg.BuildMemoryLimit),

		SandboxMode:        cfg.BuildSandbox,
		SandboxImage:       cfg.BuildSandboxImage,
		DeployTimeout:      cfg.DeployTimeout,
		ImageKeep:          cfg.ImageKeep,
		BuildCacheKeep:     cfg.BuildCacheKeepBytes(),
		DefaultNodeVersion: cfg.BuildDefaultNodeVersion,
		OnDeploymentFinished: func(app *db.Application, deployment *db.Deployment, success bool, message string, elapsed time.Duration) {
			kind := notify.EventDeploymentSuccess
			verb := "succeeded"
			if !success {
				kind = notify.EventDeploymentFailure
				verb = "failed"
			}
			body := fmt.Sprintf("Deployment %s for %s.\n\nApplication: %s\nDeployment: %s\nDuration: %s\n",
				verb, app.Name, app.Name, deployment.ID, elapsed)
			if deployment.CommitSHA != "" {
				body += fmt.Sprintf("Commit: %s\n", deployment.CommitSHA)
			}
			if message != "" {
				body += fmt.Sprintf("\nError: %s\n", message)
			}
			notifier.Notify(context.Background(), notify.Event{
				Kind:    kind,
				Subject: fmt.Sprintf("Deployment %s: %s", verb, app.Name),
				Body:    body,
			})
		},
	})

	runner := jobs.NewRunner(jobs.Options{
		Store:       store,
		Concurrency: cfg.WorkerConcurrency,
		Logger:      logger,
	})
	registerJobs(runner, pipeline, store, hub, localClient, nodeRegistry, resolveClient, cfg, logger)

	// Resource protection runs on the cron sidecar rather than the durable job
	// queue: samples are cheap, frequent upkeep, not work an operator needs in
	// the job history. Ten seconds keeps the reaction time close to the
	// configured threshold window; the guard coalesces overlapping passes.
	runner.RegisterCronFunc("@every 10s", func(ctx context.Context) {
		resourceGuard.RunScheduled()
	})

	server := api.NewServer(api.Options{
		Config:   cfg,
		Store:    store,
		Auth:     authService,
		AuthMW:   authMW,
		Hub:      hub,
		Jobs:     runner,
		Pipeline: pipeline,
		Docker:   localClient,
		Nodes:    nodeRegistry,
		Guard:    resourceGuard,
		SPA:      spa,
		Logger:   logger,
		Notifier: notifier,
	})
	// Scheduled malware scans (daily/weekly) are evaluated every minute;
	// the check is a cheap no-op unless a scan is due.
	runner.RegisterCronFunc("@every 1m", func(ctx context.Context) {
		server.MaybeScheduledMalwareScan(ctx)
	})
	// Automatic panel-database backups: the schedule check and the retention
	// sweep are cheap no-ops until an operator enables them.
	runner.RegisterCronFunc("@every 1m", func(ctx context.Context) {
		server.RunScheduledPanelBackup(ctx)
	})
	httpServer := &http.Server{
		Addr:              cfg.Addr,
		Handler:           server.Router(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		// No WriteTimeout: SSE streams and build logs stay open indefinitely.
	}

	// Reconcile what an unclean exit left behind before the queue starts:
	// running deployments become canceled, orphaned build helpers are removed.
	recoverCtx, recoverDone := context.WithTimeout(context.WithoutCancel(ctx), 60*time.Second)
	deploy.RecoverInterrupted(recoverCtx, store, resolveClient, logger)
	if requeued, err := store.Jobs.RequeueRunning(recoverCtx); err != nil {
		logger.Warn("could not requeue interrupted jobs", "error", err)
	} else if requeued > 0 {
		logger.Warn("requeued jobs interrupted by restart", "jobs", requeued)
	}
	if stale, err := store.DockerCleanup.FailRunningRuns(recoverCtx,
		"panel restarted before this cleanup finished"); err != nil {
		logger.Warn("could not close interrupted docker cleanup runs", "error", err)
	} else if stale > 0 {
		logger.Warn("closed interrupted docker cleanup runs", "runs", stale)
	}
	if stale, err := store.MalwareScans.FailRunningScans(recoverCtx,
		"panel restarted before this scan finished"); err != nil {
		logger.Warn("could not close interrupted malware scans", "error", err)
	} else if stale > 0 {
		logger.Warn("closed interrupted malware scans", "runs", stale)
	}
	if stale, err := store.Patching.FailRunningRuns(recoverCtx,
		"panel restarted before this patch operation finished"); err != nil {
		logger.Warn("could not close interrupted patch runs", "error", err)
	} else if stale > 0 {
		logger.Warn("closed interrupted patch runs", "runs", stale)
	}
	recoverDone()

	// The sandbox is only needed while a build is running. Reconcile left no
	// build in flight, so stop any daemon the previous panel process left
	// behind instead of carrying its memory until the next deployment.
	sandboxCtx, sandboxDone := context.WithTimeout(context.Background(), 30*time.Second)
	if stopped, err := pipeline.StopAllSandboxes(sandboxCtx); err != nil {
		logger.Warn("could not stop idle build sandboxes", "error", err)
	} else if stopped > 0 {
		logger.Info("stopped idle build sandbox", "count", stopped)
	}
	sandboxDone()

	runner.Start(ctx)

	// Direct-mode email delivery worker (queued retries). In provider mode
	// the queue stays empty and this loop is a cheap no-op tick.
	go notifier.Start(ctx)

	// Domain routing lives in the proxy's dynamic configuration files. Rewrite
	// them from the database at boot so a panel upgrade (new proxy generation)
	// or an edit that raced a restart never leaves routing stale.
	go pipeline.ReconcileRoutes(ctx, logger.Info)

	go func() {
		logger.Info("panel listening", "url", cfg.PublicURL, "addr", cfg.Addr)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http server failed", "error", err)
			stop()
		}
	}()

	<-ctx.Done()
	logger.Info("shutting down")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		logger.Error("graceful shutdown failed", "error", err)
	}
	runner.Stop()
	hub.Close()
	nodeRegistry.Close()
	return nil
}

func registerJobs(
	runner *jobs.Runner,
	pipeline *deploy.Pipeline,
	store *db.Store,
	hub *realtime.Hub,
	client *docker.Client,
	nodes *node.Registry,
	resolveClient func(context.Context, string) (*docker.Client, error),
	cfg *config.Config,
	logger *slog.Logger,
) {
	runner.Register(db.JobDeploy, func(ctx context.Context, payload string) error {
		var body deploy.Payload
		if err := jsonUnmarshal(payload, &body); err != nil {
			return err
		}
		return pipeline.Run(ctx, body)
	})

	runner.Register(db.JobBuildImage, func(ctx context.Context, payload string) error {
		var body struct {
			ServiceID string `json:"serviceId"`
		}
		if err := jsonUnmarshal(payload, &body); err != nil {
			return err
		}
		if body.ServiceID == "" {
			return errors.New("service job has no serviceId")
		}
		return pipeline.DeployService(ctx, body.ServiceID)
	})

	// Kept so telemetry rows queued by releases before v0.1.8 still drain. New
	// samples run straight from the scheduler (see below) and never enter the
	// queue, so the Job queue page only ever shows real work.
	runner.Register(db.JobNodeMetrics, func(ctx context.Context, payload string) error {
		if err := collectMetrics(ctx, store, client); err != nil {
			return err
		}
		collectRemoteMetrics(ctx, store, nodes, resolveClient, logger)
		return nil
	})

	runner.Register(db.JobGC, func(ctx context.Context, payload string) error {
		return collectGarbage(ctx, store, client, cfg, logger)
	})

	runner.Register(db.JobDockerCleanup, func(ctx context.Context, payload string) error {
		result, err := deploy.RunDockerCleanup(ctx, client, store, cfg, "schedule", true)
		if (result.Reclaimed > 0 || result.ImagesRemoved > 0) && logger != nil {
			logger.Info("scheduled docker cleanup reclaimed storage",
				"bytes", result.Reclaimed, "images", result.ImagesRemoved,
				"volumes", result.VolumesRemoved, "networks", result.NetworksRemoved)
		}
		return err
	})

	runner.Register(db.JobBackup, func(ctx context.Context, payload string) error {
		var body struct {
			BackupID string `json:"backupId"`
		}
		if err := jsonUnmarshal(payload, &body); err != nil {
			return err
		}
		return runBackup(ctx, store, body.BackupID, logger)
	})

	// Periodic maintenance: sample the host every 15s and prune old rows
	// hourly. The metrics job reads the machine directly, so it runs even when
	// the Docker engine is unavailable. Sampling runs directly from the
	// scheduler: a metric every 15s would otherwise bury deploys and backups in
	// thousands of queue rows.
	runner.StartCronScheduler()
	runner.RegisterCronFunc("@every 15s", func(ctx context.Context) {
		if err := collectMetrics(ctx, store, client); err != nil {
			logger.Warn("metrics collection failed", "error", err)
		}
		// Remote sampling is slower (one SSH round trip per server). Run it
		// off the scheduler goroutine so a dead node cannot delay local
		// samples; the interval guard inside coalesces overlapping runs.
		go func() {
			remoteCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			collectRemoteMetrics(remoteCtx, store, nodes, resolveClient, logger)
		}()
	})
	runner.RegisterCronFunc("@every 1m", func(ctx context.Context) {
		scheduleDockerCleanup(ctx, store, logger)
	})
	// OS patching: due refresh checks and the nightly automatic
	// security-update window are evaluated every minute (cheap no-ops when
	// nothing is due or a run is already active).
	runner.RegisterCronFunc("@every 1m", func(ctx context.Context) {
		patching.MaybeScheduled(ctx, store, logger)
	})
	if cfg.BuildSandboxIdle > 0 {
		runner.RegisterCronFunc("@every 5m", func(ctx context.Context) {
			sweepCtx, cancel := context.WithTimeout(ctx, time.Minute)
			defer cancel()
			stopped, err := pipeline.StopIdleSandboxes(sweepCtx, cfg.BuildSandboxIdle)
			if err != nil {
				logger.Warn("idle build sandbox sweep failed", "error", err)
			} else if stopped > 0 {
				logger.Info("stopped idle build sandbox", "count", stopped)
			}
		})
	}
	runner.RegisterCron("@every 1h", db.JobGC, "")

	// One cleanup pass shortly after boot. Retention windows and the queue prune
	// otherwise only run on the hourly schedule, so a panel that was offline for
	// days — or upgraded from a release that queued telemetry — is tidied
	// immediately instead of an hour later.
	time.AfterFunc(20*time.Second, func() {
		if err := collectGarbage(context.Background(), store, client, cfg, logger); err != nil {
			logger.Warn("startup cleanup failed", "error", err)
		}
	})
}

// dockerSocketPath maps the configured docker host to the socket path helper
// containers should bind-mount. Non-unix hosts fall back to the conventional
// path, which is where a local engine listens either way.
func dockerSocketPath(host string) string {
	if strings.HasPrefix(host, "unix://") {
		return strings.TrimPrefix(host, "unix://")
	}
	return "/var/run/docker.sock"
}

// parseByteSize converts "512m", "2g" or a plain byte count into bytes.
func parseByteSize(value string) int64 {
	value = strings.TrimSpace(strings.ToLower(value))
	if value == "" {
		return 0
	}
	multiplier := int64(1)
	switch value[len(value)-1] {
	case 'k':
		multiplier, value = 1<<10, value[:len(value)-1]
	case 'm':
		multiplier, value = 1<<20, value[:len(value)-1]
	case 'g':
		multiplier, value = 1<<30, value[:len(value)-1]
	}
	number, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	if err != nil || number < 0 {
		return 0
	}
	return number * multiplier
}

// gitHubCredential mints installation tokens for applications linked to a
// GitHub App. The token authenticates the clone; it lives for one hour, so one
// is minted per git operation rather than stored on disk.
func gitHubCredential(store *db.Store, authService *auth.Service, logger *slog.Logger) deploy.GitCredentialResolver {
	return func(app *db.Application) (string, string, error) {
		if app.GitHubAppID == "" || app.GitHubInstallationID == 0 {
			return "", "", nil
		}

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		source, err := store.GitHub.GitHubAppByID(ctx, app.GitHubAppID)
		if err != nil {
			return "", "", fmt.Errorf("load github source: %w", err)
		}
		key, err := authService.Open(source.PrivateKeyEnc)
		if err != nil {
			return "", "", fmt.Errorf("open github private key: %w", err)
		}
		jwt, err := github.SignAppJWT(source.AppID, key, time.Now())
		if err != nil {
			return "", "", err
		}
		token, err := github.NewClient(source.BaseURL).InstallationToken(ctx, jwt, app.GitHubInstallationID)
		if err != nil {
			logger.Warn("github installation token failed", "application", app.Name, "error", err)
			return "", "", fmt.Errorf("could not authenticate to GitHub for %s: %w", app.RepositoryFullName, err)
		}
		return "x-access-token", token, nil
	}
}

func newLogger(cfg *config.Config) *slog.Logger {
	level := slog.LevelInfo
	if cfg.Env == "development" {
		level = slog.LevelDebug
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level}))
}
