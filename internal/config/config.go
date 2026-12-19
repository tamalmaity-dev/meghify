// Package config loads instance configuration from the environment.
//
// Everything is env-driven so the panel can be shipped as a single static
// binary with no config file to parse at runtime.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/caarlos0/env/v11"
	units "github.com/docker/go-units"

	"github.com/tamalmaity-dev/meghify/internal/version"
)

// Dialect is the active database driver.
type Dialect string

const (
	DialectSQLite   Dialect = "sqlite"
	DialectPostgres Dialect = "postgres"
)

// String returns the driver name, which doubles as the database/sql driver name.
func (d Dialect) String() string { return string(d) }

// Config is the resolved instance configuration.
type Config struct {
	Env  string `env:"APP_ENV" envDefault:"production"`
	Addr string `env:"PANEL_ADDR" envDefault:"0.0.0.0:8080"`

	// PublicURL is the externally reachable base URL of the panel. It is used
	// to build absolute links in emails and webhooks.
	PublicURL string `env:"PANEL_PUBLIC_URL" envDefault:"http://localhost:8080"`
	// TrustProxy makes audit logs and rate limits use X-Forwarded-For /
	// X-Real-IP. Only enable it when every request reaches the panel through a
	// trusted reverse proxy; direct clients can forge those headers.
	TrustProxy bool `env:"TRUST_PROXY" envDefault:"false"`

	// Dialect is left empty by default so a fresh install can choose its
	// database in the first-run UI. Setting DB_DRIVER (or DATABASE_URL /
	// DB_DSN) bypasses the chooser and keeps the deployment fully
	// environment-driven, as older installs expect.
	Dialect Dialect `env:"DB_DRIVER" envDefault:""`
	// DSN is either a file path (sqlite) or a postgres connection string.
	//
	// Defaults to a file inside DataDir so setting DATA_DIR alone moves the whole
	// store, which is what operators expect from a self-hosted panel.
	DSN string `env:"DB_DSN"`

	// PostgresURL is only consulted when Dialect is postgres, or used as the
	// automatic hint for postgres when DB_DRIVER is unset.
	PostgresURL string `env:"DATABASE_URL"`

	DataDir string `env:"DATA_DIR" envDefault:"/data"`

	// AuthSecret encrypts secrets at rest (env vars, ssh keys, TOTP seeds).
	// Production refuses to start when it is empty; development generates an
	// ephemeral value (stored secrets do not survive that restart).
	AuthSecret string `env:"AUTH_SECRET"`

	SessionTTL     time.Duration `env:"SESSION_TTL" envDefault:"720h"`
	APITokenTTL    time.Duration `env:"API_TOKEN_TTL" envDefault:"8760h"`
	PasswordMinLen int           `env:"PASSWORD_MIN_LEN" envDefault:"10"`
	// AllowSignup permits self-registration after the first admin exists. The
	// first account always bootstraps as admin.
	AllowSignup bool `env:"ALLOW_SIGNUP" envDefault:"false"`

	DockerHost string `env:"DOCKER_HOST" envDefault:"unix:///var/run/docker.sock"`

	// BuildHelperImage overrides the build helper image. Empty picks the
	// image published for this exact panel release
	// (ghcr.io/tamalmaity-dev/meghify-helper:<version>).
	BuildHelperImage string `env:"BUILD_HELPER_IMAGE"`

	// BuildConcurrency caps how many deployments may build at the same time.
	// Builds are CPU-heavy; one at a time keeps a small server responsive.
	BuildConcurrency int `env:"BUILD_CONCURRENCY" envDefault:"1"`

	// BuildCPULimit caps the build sandbox's CPU (fraction of one core).
	// BuildMemoryLimit accepts bytes or a suffix like 512m / 2g. Zero/empty
	// means "auto": half of the node's CPU and memory, so builds can never
	// starve the panel and the running applications.
	BuildCPULimit    float64 `env:"BUILD_CPU_LIMIT" envDefault:"0"`
	BuildMemoryLimit string  `env:"BUILD_MEMORY_LIMIT"`

	// BuildSandbox runs builds inside an isolated, resource-limited Docker
	// daemon (Docker-in-Docker) so a runaway build cannot take the server down.
	// auto falls back to the host engine when nested Docker is unavailable;
	// on makes that an error; off disables the sandbox.
	BuildSandbox      string `env:"BUILD_SANDBOX" envDefault:"auto"`
	BuildSandboxImage string `env:"BUILD_SANDBOX_IMAGE" envDefault:"docker:29-dind"`
	// BuildSandboxIdle stops the Docker-in-Docker sandbox after this much
	// inactivity. The daemon and its cache metadata are a large part of a
	// small node's idle memory; the next deployment starts it again. Zero
	// keeps it running between builds.
	BuildSandboxIdle time.Duration `env:"BUILD_SANDBOX_IDLE_TIMEOUT" envDefault:"15m"`

	// BuildDefaultNodeVersion is passed to nixpacks when the application does
	// not set NIXPACKS_NODE_VERSION itself. Node 18 is end-of-life, but it is
	// still nixpacks' fallback when no engines field exists.
	BuildDefaultNodeVersion string `env:"BUILD_DEFAULT_NODE_VERSION" envDefault:"22"`

	// IMAGE_KEEP is how many built images per application a cleanup keeps:
	// the newest ones first. The image a running container serves from always
	// survives regardless of the count. Only images built by this panel are
	// swept; operator-pulled images are left alone.
	ImageKeep int `env:"IMAGE_KEEP" envDefault:"1"`

	// BUILD_CACHE_KEEP bounds the Docker build cache (of the build sandbox
	// and the engine), accepting suffix sizes like 512m or 8g. When the cache
	// is larger the next cleanup pass prunes it back, keeping the most
	// recently used entries; the bound only moves the newest builds' hot
	// caches out later. Unset means auto-sized by node RAM (2g on small
	// VPSes up to 8g on large nodes); set to 0 to leave the cache unbounded.
	BuildCacheKeep string `env:"BUILD_CACHE_KEEP"`

	// DeployTimeout bounds a whole deployment (queue wait excluded): build,
	// image transfer, release and health checks. A stuck build is stopped and
	// the deployment fails instead of holding the queue forever.
	DeployTimeout time.Duration `env:"DEPLOY_TIMEOUT" envDefault:"45m"`

	// ProxyImage is the reverse proxy (Traefik) the panel deploys on demand
	// for applications with domains. Empty disables proxy management. Traefik
	// v3.6 or newer is required: older releases default to Docker API 1.24,
	// which Engine 29+ refuses.
	ProxyImage string `env:"PROXY_IMAGE" envDefault:"traefik:v3.7"`
	// ProxyHTTPPort and ProxyHTTPSPort are the host ports the proxy binds.
	ProxyHTTPPort  int `env:"PROXY_HTTP_PORT" envDefault:"80"`
	ProxyHTTPSPort int `env:"PROXY_HTTPS_PORT" envDefault:"443"`
	// ACMEEmail registers the Let's Encrypt account used for TLS certificates.
	ACMEEmail string `env:"ACME_EMAIL"`

	// Registry is where built application images are pushed.
	RegistryURL  string `env:"REGISTRY_URL" envDefault:""`
	RegistryUser string `env:"REGISTRY_USER" envDefault:""`
	RegistryPass string `env:"REGISTRY_PASS" envDefault:""`

	// Workers sizing for the durable job runner.
	WorkerConcurrency int `env:"WORKER_CONCURRENCY" envDefault:"4"`
	JobMaxAttempts    int `env:"JOB_MAX_ATTEMPTS" envDefault:"3"`

	// MetricsRetentionDays controls how long node and container metrics are
	// kept. 30 days is the default so the Resources page can chart a month.
	MetricsRetentionDays int `env:"METRICS_RETENTION_DAYS" envDefault:"30"`

	// Malware removal presets. These seed the panel's malware_settings row
	// on first boot only; afterwards the policy is edited in the UI and
	// these variables no longer apply. MalwareAutoRemove switches on
	// automatic removal of conclusive findings after every scan;
	// MalwareSchedule (manual|daily|weekly) runs unattended scans.
	// Removal is quarantine-first and reversible from the panel.
	MalwareAutoRemove  bool   `env:"MALWARE_AUTO_REMOVE" envDefault:"false"`
	MalwareMinSeverity string `env:"MALWARE_MIN_SEVERITY" envDefault:"critical"`
	MalwareSchedule    string `env:"MALWARE_SCAN_SCHEDULE" envDefault:"manual"`

	S3Endpoint  string `env:"S3_ENDPOINT" envDefault:""`
	S3Bucket    string `env:"S3_BUCKET" envDefault:""`
	S3AccessKey string `env:"S3_ACCESS_KEY" envDefault:""`
	S3SecretKey string `env:"S3_SECRET_KEY" envDefault:""`
	S3Region    string `env:"S3_REGION" envDefault:"us-east-1"`

	// buildCacheKeepBytes caches the parsed BUILD_CACHE_KEEP value; nil until
	// the validator (the only constructor) has run.
	buildCacheKeepBytes *int64
}

// Load reads configuration from the process environment.
func Load() (*Config, error) {
	var c Config
	if err := env.Parse(&c); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	c.applyDefaults()
	if err := c.resolveDatabase(); err != nil {
		return nil, err
	}
	if err := c.validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

// applyDefaults fills in values that depend on other settings, which env parsing
// cannot express.
func (c *Config) applyDefaults() {
	if c.DataDir == "" {
		c.DataDir = "/data"
	}
}

// resolveDatabase decides which database this process should use. An explicit
// environment configuration always wins; otherwise a selection saved by the
// first-run UI is loaded, legacy SQLite installs keep working, and a truly
// fresh install is left unconfigured so the setup UI can ask the operator.
func (c *Config) resolveDatabase() error {
	c.Dialect = Dialect(strings.ToLower(strings.TrimSpace(string(c.Dialect))))
	c.DSN = strings.TrimSpace(c.DSN)
	c.PostgresURL = strings.TrimSpace(c.PostgresURL)

	if c.Dialect != "" {
		switch c.Dialect {
		case DialectSQLite:
			if c.DSN == "" {
				c.DSN = c.sqliteDefaultPath()
			}
		case DialectPostgres:
			if c.DSN == "" {
				c.DSN = c.PostgresURL
			}
		}
		return nil
	}

	// DATABASE_URL alone is an unambiguous Postgres request.
	if c.PostgresURL != "" {
		c.Dialect = DialectPostgres
		if c.DSN == "" {
			c.DSN = c.PostgresURL
		}
		return nil
	}
	// DB_DSN alone selects by shape: postgres URLs use Postgres, everything
	// else keeps the historical SQLite file behaviour.
	if c.DSN != "" {
		if isPostgresDSN(c.DSN) {
			c.Dialect = DialectPostgres
		} else {
			c.Dialect = DialectSQLite
		}
		return nil
	}

	selection, ok, err := LoadDatabaseSelection(c.DataDir)
	if err != nil {
		return err
	}
	if ok {
		c.Dialect = selection.Dialect
		c.DSN = selection.DSN
		return nil
	}

	// Upgrade path: releases before the database chooser always created
	// <DataDir>/meghify.db on first boot. If that file exists the instance is
	// already initialized, so keep using it instead of showing setup again.
	legacy := c.sqliteDefaultPath()
	if info, err := os.Stat(legacy); err == nil && !info.IsDir() {
		c.Dialect = DialectSQLite
		c.DSN = legacy
		return nil
	}
	// Leave Dialect empty: main starts the setup server and asks the operator.
	return nil
}

func (c *Config) sqliteDefaultPath() string {
	return filepath.Join(c.DataDir, "meghify.db")
}

func isPostgresDSN(dsn string) bool {
	lower := strings.ToLower(strings.TrimSpace(dsn))
	return strings.HasPrefix(lower, "postgres://") || strings.HasPrefix(lower, "postgresql://")
}

// NeedsDatabaseSetup reports whether the panel must ask for a database before
// it can open its control-plane store.
func (c *Config) NeedsDatabaseSetup() bool { return c.Dialect == "" }

func (c *Config) validate() error {
	// An empty dialect is the first-run setup state; every other setting is
	// still validated so bad config is reported before the UI is served.
	if c.Dialect != "" {
		switch c.Dialect {
		case DialectSQLite, DialectPostgres:
		default:
			return fmt.Errorf("unsupported DB_DRIVER %q (want %q or %q)", c.Dialect, DialectSQLite, DialectPostgres)
		}
		if c.Dialect == DialectPostgres && c.DSN == "" {
			return errors.New("DATABASE_URL is required when DB_DRIVER=postgres")
		}
		if c.Dialect == DialectSQLite && c.DSN == "" {
			return errors.New("DB_DSN is required when DB_DRIVER=sqlite")
		}
	}
	if c.SessionTTL <= 0 {
		return errors.New("SESSION_TTL must be positive")
	}
	if c.PasswordMinLen < 8 {
		return errors.New("PASSWORD_MIN_LEN must be at least 8")
	}
	if c.WorkerConcurrency <= 0 {
		return errors.New("WORKER_CONCURRENCY must be at least 1")
	}
	if c.JobMaxAttempts <= 0 {
		return errors.New("JOB_MAX_ATTEMPTS must be at least 1")
	}
	if c.BuildConcurrency < 1 {
		return errors.New("BUILD_CONCURRENCY must be at least 1")
	}
	switch strings.ToLower(c.MalwareMinSeverity) {
	case "critical", "high", "medium":
	default:
		return fmt.Errorf("MALWARE_MIN_SEVERITY must be critical, high or medium (got %q)", c.MalwareMinSeverity)
	}
	switch strings.ToLower(c.MalwareSchedule) {
	case "manual", "daily", "weekly":
	default:
		return fmt.Errorf("MALWARE_SCAN_SCHEDULE must be manual, daily or weekly (got %q)", c.MalwareSchedule)
	}
	switch c.BuildSandbox {
	case "", "auto", "on", "off":
	default:
		return fmt.Errorf("BUILD_SANDBOX must be auto, on or off (got %q)", c.BuildSandbox)
	}
	if c.DeployTimeout <= 0 {
		return errors.New("DEPLOY_TIMEOUT must be positive")
	}
	if c.ImageKeep < 1 {
		return errors.New("IMAGE_KEEP must be at least 1")
	}
	keep := int64(0)
	switch raw := strings.TrimSpace(c.BuildCacheKeep); raw {
	case "0":
		// Explicit unbounded, kept distinct from unset (0 = auto-sized by
		// node RAM at cleanup time) via the -1 sentinel.
		keep = -1
	case "":
		// Unset: auto.
	default:
		value, err := units.RAMInBytes(raw)
		if err != nil {
			return fmt.Errorf("BUILD_CACHE_KEEP must be a size like 512m or 8g (got %q)", raw)
		}
		keep = value
	}
	c.buildCacheKeepBytes = &keep
	return nil
}

// BuildCacheKeepBytes returns the parsed BUILD_CACHE_KEEP value in bytes:
// positive = explicit ceiling, 0 = unset (auto-sized by node RAM), -1 =
// explicitly unbounded.
func (c *Config) BuildCacheKeepBytes() int64 {
	if c == nil || c.buildCacheKeepBytes == nil {
		return 0
	}
	return *c.buildCacheKeepBytes
}

// EffectiveHelperImage resolves the build helper image: BUILD_HELPER_IMAGE
// wins, otherwise the image published for this exact panel release.
// Development builds fall back to :latest. The cleanup pass derives the
// helper's repository from it, so superseded release versions can be pruned.
func (c *Config) EffectiveHelperImage() string {
	if image := strings.TrimSpace(c.BuildHelperImage); image != "" {
		return image
	}
	tag := strings.TrimPrefix(version.Version, "v")
	if tag == "" || tag == "dev" {
		return "ghcr.io/tamalmaity-dev/meghify-helper:latest"
	}
	return "ghcr.io/tamalmaity-dev/meghify-helper:v" + tag
}

// IsProduction reports whether the panel runs in production mode.
func (c *Config) IsProduction() bool { return c.Env == "production" }
