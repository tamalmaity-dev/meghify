package db

import "time"

// Roles control what a member may do in the panel.
const (
	RoleAdmin  = "admin"
	RoleMember = "member"
)

// Node lifecycle states.
const (
	NodePending = "pending"
	NodeOnline  = "online"
	NodeOffline = "offline"
	NodeError   = "error"
	NodeInstall = "installing"
)

// Resource lifecycle states shared by applications, services and databases.
const (
	StatusIdle      = "idle"
	StatusDeploying = "deploying"
	StatusRunning   = "running"
	StatusStopped   = "stopped"
	StatusError     = "error"
	StatusUnhealthy = "unhealthy"
)

// Build packs supported by the deploy pipeline.
const (
	BuildDockerfile = "dockerfile"
	BuildCompose    = "compose"
	BuildNixpacks   = "nixpacks"
	BuildRailpack   = "railpack"
	BuildStatic     = "static"
	BuildImage      = "image"
)

// Database kinds available for one-click provisioning.
const (
	DBPostgres   = "postgres"
	DBMySQL      = "mysql"
	DBMariaDB    = "mariadb"
	DBRedis      = "redis"
	DBMongo      = "mongodb"
	DBKeyDB      = "keydb"
	DBDragonfly  = "dragonfly"
	DBClickHouse = "clickhouse"
)

// Deployment lifecycle states.
const (
	DeployQueued    = "queued"
	DeployBuilding  = "building"
	DeployPushing   = "pushing"
	DeployDeploying = "deploying"
	DeploySuccess   = "success"
	DeployFailed    = "failed"
	DeployCanceled  = "canceled"
)

// Deployment triggers recorded for the history view.
const (
	TriggerManual   = "manual"
	TriggerWebhook  = "webhook"
	TriggerAPI      = "api"
	TriggerRollback = "rollback"
)

// Job kinds handled by the durable worker.
const (
	JobDeploy        = "deploy"
	JobBuildImage    = "build_image"
	JobProvisionDB   = "provision_db"
	JobBackup        = "backup"
	JobNodeMetrics   = "node_metrics"
	JobGC            = "gc"
	JobDockerCleanup = "docker_cleanup"
)

// Job states.
const (
	JobPending  = "pending"
	JobRunning  = "running"
	JobDone     = "done"
	JobFailed   = "failed"
	JobRetrying = "retrying"
)

// Env var targeting.
const (
	TargetApplication = "application"
	TargetService     = "service"
	TargetDatabase    = "database"
)

// User is an authenticated panel member.
type User struct {
	ID           string    `json:"id"`
	Email        string    `json:"email"`
	PasswordHash string    `json:"-"`
	Name         string    `json:"name"`
	Role         string    `json:"role"`
	TOTPSecret   string    `json:"-"`
	TOTPEnabled  bool      `json:"totpEnabled"`
	CreatedAt    time.Time `json:"createdAt"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

// Session is a browser session backed by an opaque token.
type Session struct {
	ID        string    `json:"id"`
	UserID    string    `json:"userId"`
	TokenHash string    `json:"-"`
	IP        string    `json:"ip"`
	UserAgent string    `json:"userAgent"`
	ExpiresAt time.Time `json:"expiresAt"`
	CreatedAt time.Time `json:"createdAt"`
}

// APIToken is a long-lived credential for automation.
type APIToken struct {
	ID         string     `json:"id"`
	UserID     string     `json:"userId"`
	Name       string     `json:"name"`
	TokenHash  string     `json:"-"`
	Prefix     string     `json:"prefix"`
	Scopes     []string   `json:"scopes"`
	ExpiresAt  *time.Time `json:"expiresAt"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
	CreatedAt  time.Time  `json:"createdAt"`
}

// SSHKey is a credential pair used to reach remote nodes.
type SSHKey struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	PublicKey     string    `json:"publicKey"`
	PrivateKeyEnc string    `json:"-"`
	Fingerprint   string    `json:"fingerprint"`
	CreatedAt     time.Time `json:"createdAt"`
}

// Node is a server the panel controls through the Docker Engine API. The
// singleton "local" row describes the machine the panel itself runs on.
type Node struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Address     string `json:"address"`
	SSHPort     int    `json:"sshPort"`
	SSHUser     string `json:"sshUser"`
	SSHKeyID    string `json:"sshKeyId,omitempty"`
	// HostKeyFingerprint is the pinned SHA256 SSH host key. Empty means TOFU:
	// the next connection records it. Changing the address clears it.
	HostKeyFingerprint string     `json:"hostKeyFingerprint,omitempty"`
	Status             string     `json:"status"`
	OS                 string     `json:"os"`
	Kernel             string     `json:"kernel"`
	Arch               string     `json:"arch"`
	CPUs               int        `json:"cpus"`
	MemoryBytes        int64      `json:"memoryBytes"`
	DockerVersion      string     `json:"dockerVersion"`
	BootTime           *time.Time `json:"bootTime,omitempty"`
	LastSeenAt         *time.Time `json:"lastSeenAt"`
	ErrorMessage       string     `json:"errorMessage,omitempty"`
	CreatedAt          time.Time  `json:"createdAt"`
	UpdatedAt          time.Time  `json:"updatedAt"`
}

// NodeMetrics is a resource sample.
type NodeMetrics struct {
	ID         string    `json:"id"`
	NodeID     string    `json:"nodeId"`
	CPUPercent float64   `json:"cpuPercent"`
	MemUsed    int64     `json:"memUsed"`
	MemTotal   int64     `json:"memTotal"`
	DiskUsed   int64     `json:"diskUsed"`
	DiskTotal  int64     `json:"diskTotal"`
	NetRx      int64     `json:"netRx"`
	NetTx      int64     `json:"netTx"`
	Load1      float64   `json:"load1"`
	Load5      float64   `json:"load5"`
	Load15     float64   `json:"load15"`
	RecordedAt time.Time `json:"recordedAt"`
}

// Project groups environments.
type Project struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// Environment is a deployment target inside a project (production, staging...).
type Environment struct {
	ID        string    `json:"id"`
	ProjectID string    `json:"projectId"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"createdAt"`
}

// Application is a deployable unit built from a Git repository.
type Application struct {
	ID            string `json:"id"`
	EnvironmentID string `json:"environmentId"`
	NodeID        string `json:"nodeId,omitempty"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	GitRepository string `json:"gitRepository"`
	GitBranch     string `json:"gitBranch"`
	BuildPack     string `json:"buildPack"`
	Dockerfile    string `json:"dockerfile"`
	BaseDirectory string `json:"baseDirectory"`
	Port          int    `json:"port"`
	HealthCheck   string `json:"healthCheck"`
	Status        string `json:"status"`
	FQDN          string `json:"fqdn"`
	ImageTag      string `json:"imageTag"`
	// PortMappings publishes container ports on the host, e.g. "8080:3000".
	// A single mapping or a comma-separated list.
	PortMappings string `json:"portMappings"`
	// RedirectHTTPS is the default for the application's TLS domains: plain
	// HTTP requests are redirected to https.
	RedirectHTTPS bool `json:"redirectHttps"`
	// CPULimit (fraction of one core) and MemoryLimit (bytes) cap the running
	// container. Zero keeps the engine default.
	CPULimit    float64 `json:"cpuLimit"`
	MemoryLimit int64   `json:"memoryLimit"`
	// Advanced Docker resource constraints (Resource limits section).
	// Zero/empty means the engine default; Swappiness -1 means unset.
	CPUShares              int64  `json:"cpuShares"`
	CpusetCpus             string `json:"cpusetCpus"`
	MemoryReservationBytes int64  `json:"memoryReservationBytes"`
	MemorySwapBytes        int64  `json:"memorySwapBytes"`
	Swappiness             int64  `json:"swappiness"`
	// Resource guard overrides. The panel-wide defaults apply when an action
	// or percentage is empty/zero; Enabled=false opts this application out.
	ResourceGuardEnabled       bool   `json:"resourceGuardEnabled"`
	ResourceGuardCPUAction     string `json:"resourceGuardCpuAction"`
	ResourceGuardMemoryAction  string `json:"resourceGuardMemoryAction"`
	ResourceGuardCPUPercent    int    `json:"resourceGuardCpuPercent"`
	ResourceGuardMemoryPercent int    `json:"resourceGuardMemoryPercent"`
	// PreDeployCommand runs inside the previous container before the new one
	// replaces it; PostDeployCommand runs inside the new container after it is
	// live. Empty disables each hook.
	PreDeployCommand  string `json:"preDeployCommand"`
	PostDeployCommand string `json:"postDeployCommand"`
	// Railpack command overrides (Build & deploy card). Empty keeps
	// Railpack's auto-detected command; non-empty is passed to prepare as
	// RAILPACK_INSTALL_CMD / RAILPACK_BUILD_CMD / RAILPACK_START_CMD.
	InstallCommand string `json:"installCommand"`
	BuildCommand   string `json:"buildCommand"`
	StartCommand   string `json:"startCommand"`
	// GitHub linkage. GitHubAppID is empty for repositories cloned over plain
	// HTTPS; when it is set the repository can be private and pushes trigger
	// automatic deployments.
	GitHubAppID          string    `json:"githubAppId,omitempty"`
	GitHubInstallationID int64     `json:"githubInstallationId,omitempty"`
	RepositoryFullName   string    `json:"repositoryFullName,omitempty"`
	AutoDeploy           bool      `json:"autoDeploy"`
	CreatedAt            time.Time `json:"createdAt"`
	UpdatedAt            time.Time `json:"updatedAt"`
}

// Service is a Docker Compose stack managed by the panel.
type Service struct {
	ID               string `json:"id"`
	EnvironmentID    string `json:"environmentId"`
	NodeID           string `json:"nodeId,omitempty"`
	Name             string `json:"name"`
	Kind             string `json:"kind"`
	Compose          string `json:"compose"`
	Status           string `json:"status"`
	Description      string `json:"description,omitempty"`
	EndpointHost     string `json:"endpointHost,omitempty"`
	CredentialsEnc   string `json:"-"`
	Assets           string `json:"-"`
	LastOperationLog string `json:"lastOperationLog,omitempty"`
	// DeployedComposeHash is the hash of Compose at the last successful
	// deploy; empty for services deployed before it was tracked. Saved
	// edits whose hash differs are pending a redeploy.
	DeployedComposeHash string `json:"-"`
	// Proxy options for the service's public routes (Domains tab):
	// gzip compression, search-engine indexing, www/apex redirect
	// ("" | "www" | "non-www"). Defaults on/on/none.
	GzipEnabled    bool   `json:"gzipEnabled"`
	SearchIndexing bool   `json:"searchIndexing"`
	WWWRedirect    string `json:"wwwRedirect"`
	// TlsEnabled serves the public routes over HTTPS (Let's Encrypt);
	// false serves plain HTTP only (domain dialog protocol choice).
	TlsEnabled bool `json:"tlsEnabled"`
	// RedirectHTTPS sends plain-HTTP requests for the service host to
	// HTTPS (routing-only option, same as application domains).
	RedirectHTTPS bool `json:"redirectHttps"`
	// DNSStatus is the cached outcome of the last DNS check for the
	// public hostname: "matches", "mismatch" or "" (never checked).
	DNSStatus    string     `json:"dnsStatus"`
	DNSCheckedAt *time.Time `json:"dnsCheckedAt,omitempty"`
	CreatedAt    time.Time  `json:"createdAt"`
	UpdatedAt    time.Time  `json:"updatedAt"`
}

// Database is a provisioned database instance.
type Database struct {
	ID            string `json:"id"`
	EnvironmentID string `json:"environmentId"`
	NodeID        string `json:"nodeId,omitempty"`
	Name          string `json:"name"`
	Kind          string `json:"kind"`
	Version       string `json:"version"`
	// Image is the full container image reference (repo:tag) chosen at
	// creation. Empty on rows provisioned before image selection existed;
	// those reconstruct from Kind+Version.
	Image       string `json:"image,omitempty"`
	Description string `json:"description,omitempty"`
	Status      string `json:"status"`
	PublicPort  int    `json:"publicPort"`
	// Resource constraints (Resource limits section); zero/empty (and
	// Swappiness -1) means the engine default.
	CPULimit               float64   `json:"cpuLimit"`
	MemoryLimitBytes       int64     `json:"memoryLimitBytes"`
	CPUShares              int64     `json:"cpuShares"`
	CpusetCpus             string    `json:"cpusetCpus"`
	MemoryReservationBytes int64     `json:"memoryReservationBytes"`
	MemorySwapBytes        int64     `json:"memorySwapBytes"`
	Swappiness             int64     `json:"swappiness"`
	CreatedAt              time.Time `json:"createdAt"`
	UpdatedAt              time.Time `json:"updatedAt"`
}

// S3 storage engines selectable at creation (one-click resources like
// databases, living in a project environment).
const (
	S3EngineSeaweedFS = "seaweedfs"
	S3EngineGarage    = "garage"
)

// S3EnvVar is one operator-defined environment variable applied to the
// engine container (Configure page). Stored as a JSON array.
type S3EnvVar struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// S3Storage is a provisioned S3-compatible engine container (SeaweedFS or
// Garage) inside an environment. AdminSecretEnc holds the sealed panel
// admin credential for engine operations and is never serialized.
type S3Storage struct {
	ID            string `json:"id"`
	EnvironmentID string `json:"environmentId"`
	NodeID        string `json:"nodeId,omitempty"`
	Name          string `json:"name"`
	Engine        string `json:"engine"`
	Image         string `json:"image,omitempty"`
	Status        string `json:"status"`
	Description   string `json:"description,omitempty"`
	// EndpointHost is the public hostname routed through the proxy
	// (e.g. s3-files.panelfield.example.com); empty means no public route.
	EndpointHost string `json:"endpointHost,omitempty"`
	Region       string `json:"region,omitempty"`
	// LoopbackPort is the host loopback port the S3 API publishes to for
	// panel-side calls on the local server (0 = not published).
	LoopbackPort int `json:"loopbackPort,omitempty"`
	// ForcePathStyle is the S3_FORCE_PATH_STYLE value written by Attach.
	ForcePathStyle bool `json:"forcePathStyle"`
	// ExtraEnv holds operator-defined env vars applied to the container.
	ExtraEnv       []S3EnvVar `json:"extraEnv,omitempty"`
	AdminAccessKey string     `json:"-"`
	AdminSecretEnc string     `json:"-"`
	// LastOperationLog is the captured provisioning/lifecycle log shown
	// by the Deployment logs section.
	LastOperationLog string     `json:"lastOperationLog,omitempty"`
	LastOperationAt  *time.Time `json:"lastOperationAt,omitempty"`
	// Resource constraints (Resource limits section); zero/empty (and
	// Swappiness -1) means the engine default.
	CPULimit               float64   `json:"cpuLimit"`
	MemoryLimitBytes       int64     `json:"memoryLimitBytes"`
	CPUShares              int64     `json:"cpuShares"`
	CpusetCpus             string    `json:"cpusetCpus"`
	MemoryReservationBytes int64     `json:"memoryReservationBytes"`
	MemorySwapBytes        int64     `json:"memorySwapBytes"`
	Swappiness             int64     `json:"swappiness"`
	CreatedAt              time.Time `json:"createdAt"`
	UpdatedAt              time.Time `json:"updatedAt"`
}

// S3Bucket is one bucket on an S3Storage, scoped to a project+environment.
type S3Bucket struct {
	ID             string    `json:"id"`
	StorageID      string    `json:"storageId"`
	ProjectID      string    `json:"projectId"`
	EnvironmentID  string    `json:"environmentId"`
	Name           string    `json:"name"`
	EngineBucketID string    `json:"engineBucketId,omitempty"`
	CreatedAt      time.Time `json:"createdAt"`
	UpdatedAt      time.Time `json:"updatedAt"`
}

// S3AccessKey is a scoped credential for one bucket. SecretEnc is sealed
// and never serialized; the secret is returned only by the create and
// admin-reveal endpoints.
type S3AccessKey struct {
	ID            string     `json:"id"`
	BucketID      string     `json:"bucketId"`
	ApplicationID string     `json:"applicationId,omitempty"`
	Name          string     `json:"name"`
	AccessKeyID   string     `json:"accessKeyId"`
	SecretEnc     string     `json:"-"`
	CanRead       bool       `json:"canRead"`
	CanWrite      bool       `json:"canWrite"`
	CreatedAt     time.Time  `json:"createdAt"`
	RevokedAt     *time.Time `json:"revokedAt,omitempty"`
}

// Database operation actions and states.
const (
	DBOpCreate   = "create"
	DBOpStart    = "start"
	DBOpStop     = "stop"
	DBOpRestart  = "restart"
	DBOpRecreate = "recreate"

	DBOpRunning   = "running"
	DBOpCompleted = "completed"
	DBOpFailed    = "failed"
)

// DatabaseOperation is one recorded container lifecycle run with its output
// tail (image pull progress and lifecycle lines).
type DatabaseOperation struct {
	ID         string     `json:"id"`
	DatabaseID string     `json:"databaseId"`
	Action     string     `json:"action"`
	Status     string     `json:"status"`
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	DurationMS int64      `json:"durationMs"`
	OutputTail string     `json:"outputTail,omitempty"`
	Error      string     `json:"error,omitempty"`
}

// Deployment is one execution of the pipeline against an application.
type Deployment struct {
	ID            string     `json:"id"`
	ApplicationID string     `json:"applicationId"`
	Status        string     `json:"status"`
	Trigger       string     `json:"trigger"`
	CommitSHA     string     `json:"commitSha"`
	CommitMessage string     `json:"commitMessage"`
	ImageTag      string     `json:"imageTag"`
	LogPath       string     `json:"logPath"`
	Error         string     `json:"error"`
	QueuedAt      time.Time  `json:"queuedAt"`
	StartedAt     *time.Time `json:"startedAt"`
	FinishedAt    *time.Time `json:"finishedAt"`
}

// EnvVar is a build or runtime variable attached to a resource.
type EnvVar struct {
	ID        string    `json:"id"`
	Target    string    `json:"target"`
	TargetID  string    `json:"targetId"`
	Key       string    `json:"key"`
	ValueEnc  string    `json:"-"`
	IsSecret  bool      `json:"isSecret"`
	IsBuild   bool      `json:"isBuild"`
	CreatedAt time.Time `json:"createdAt"`
}

// Domain routes traffic to an application.
type Domain struct {
	ID            string `json:"id"`
	ApplicationID string `json:"applicationId"`
	Host          string `json:"host"`
	TLSEnabled    bool   `json:"tlsEnabled"`
	CertStatus    string `json:"certStatus"`
	// Path scopes the router rule, e.g. /api/v3; empty means every path.
	Path string `json:"path"`
	// Port overrides the internal port this domain routes to; zero uses the
	// application's port.
	Port int `json:"port"`
	// RedirectHTTPS sends plain-HTTP requests for this host to https.
	RedirectHTTPS bool `json:"redirectHttps"`
	// WWWRedirect controls the www/apex canonical host. Empty disables it;
	// "www" redirects the apex to www, "non-www" redirects www to the apex.
	WWWRedirect string `json:"wwwRedirect"`
	// SearchIndexing controls whether crawlers may index the domain.
	SearchIndexing bool `json:"searchIndexing"`
	// DNSStatus is the cached outcome of the last DNS check:
	// "matches", "mismatch" or "" (never checked).
	DNSStatus    string     `json:"dnsStatus"`
	DNSCheckedAt *time.Time `json:"dnsCheckedAt,omitempty"`
	CreatedAt    time.Time  `json:"createdAt"`
}

// Volume mount kinds.
const (
	VolumeKindVolume   = "volume"    // named Docker volume (legacy default)
	VolumeKindFile     = "file"      // panel-stored content copied in at deploy
	VolumeKindHostFile = "host_file" // bind mount of a host file
	VolumeKindHostDir  = "host_dir"  // bind mount of a host directory
)

// Volume binds persistent storage to a resource.
type Volume struct {
	ID       string `json:"id"`
	Target   string `json:"target"`
	TargetID string `json:"targetId"`
	Name     string `json:"name"`
	// Kind is volume|file|host_file|host_dir (empty on legacy rows = volume).
	Kind string `json:"kind"`
	// HostPath is the engine-side named volume (meghify-vol-<id>) for volume
	// mounts. It is an implementation detail and never exposed or accepted
	// over the API.
	HostPath string `json:"-"`
	// SourcePath is the absolute engine-host path for bind mounts
	// (host_file/host_dir); empty for volume and file mounts.
	SourcePath string `json:"sourcePath,omitempty"`
	// FileContent is the panel-stored payload of a file mount. It is only
	// returned by the dedicated content endpoint, never in list responses.
	FileContent string    `json:"-"`
	MountPath   string    `json:"mountPath"`
	ReadOnly    bool      `json:"readOnly"`
	CreatedAt   time.Time `json:"createdAt"`
}

// Job is a unit of durable background work.
type Job struct {
	ID          string     `json:"id"`
	Kind        string     `json:"kind"`
	Payload     string     `json:"payload"`
	Status      string     `json:"status"`
	Attempts    int        `json:"attempts"`
	MaxAttempts int        `json:"maxAttempts"`
	RunAt       time.Time  `json:"runAt"`
	LockedAt    *time.Time `json:"lockedAt"`
	LastError   string     `json:"lastError,omitempty"`
	CreatedAt   time.Time  `json:"createdAt"`
	StartedAt   *time.Time `json:"startedAt"`
	FinishedAt  *time.Time `json:"finishedAt"`
}

// Backup is a scheduled or ad-hoc snapshot of a resource.
type Backup struct {
	ID          string     `json:"id"`
	Target      string     `json:"target"`
	TargetID    string     `json:"targetId"`
	Destination string     `json:"destination"`
	Status      string     `json:"status"`
	SizeBytes   int64      `json:"sizeBytes"`
	Error       string     `json:"error,omitempty"`
	Schedule    string     `json:"schedule"`
	LastRunAt   *time.Time `json:"lastRunAt"`
	CreatedAt   time.Time  `json:"createdAt"`
}

// Setting is an instance level key/value pair.
type Setting struct {
	Key       string    `json:"key"`
	Value     string    `json:"value"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// AuditLog records a privileged action.
type AuditLog struct {
	ID         string    `json:"id"`
	UserID     string    `json:"userId"`
	Action     string    `json:"action"`
	EntityType string    `json:"entityType"`
	EntityID   string    `json:"entityId"`
	Metadata   string    `json:"metadata"`
	IP         string    `json:"ip"`
	CreatedAt  time.Time `json:"createdAt"`
}

// Webhook is an inbound deploy trigger for a Git provider.
type Webhook struct {
	ID            string    `json:"id"`
	ApplicationID string    `json:"applicationId"`
	Provider      string    `json:"provider"`
	Secret        string    `json:"-"`
	CreatedAt     time.Time `json:"createdAt"`
}

// GitHubApp is a GitHub App registration owned by the panel. It is created
// through GitHub's manifest flow: the row is written first (so the redirect can
// find it again) and filled with credentials when GitHub hands them back.
type GitHubApp struct {
	ID               string    `json:"id"`
	Name             string    `json:"name"`
	Slug             string    `json:"slug"`
	AppID            int64     `json:"appId"`
	ClientID         string    `json:"clientId"`
	ClientSecretEnc  string    `json:"-"`
	PrivateKeyEnc    string    `json:"-"`
	WebhookSecretEnc string    `json:"-"`
	HTMLURL          string    `json:"htmlUrl"`
	BaseURL          string    `json:"baseUrl"`
	Organization     string    `json:"organization"`
	State            string    `json:"-"`
	CreatedAt        time.Time `json:"createdAt"`
	UpdatedAt        time.Time `json:"updatedAt"`
}

// Configured reports whether GitHub has issued the app its credentials. An app
// is briefly unconfigured between "Register With GitHub" and the callback that
// exchanges the manifest code.
func (a *GitHubApp) Configured() bool { return a.AppID > 0 && a.PrivateKeyEnc != "" }

// GitHubInstallation is one account (a user or an organization) that installed
// a GitHub App. AppName is joined in for list responses.
type GitHubInstallation struct {
	ID                  string    `json:"id"`
	GitHubAppID         string    `json:"githubAppId"`
	AppName             string    `json:"appName"`
	InstallationID      int64     `json:"installationId"`
	AccountLogin        string    `json:"accountLogin"`
	AccountType         string    `json:"accountType"`
	RepositorySelection string    `json:"repositorySelection"`
	CreatedAt           time.Time `json:"createdAt"`
	UpdatedAt           time.Time `json:"updatedAt"`
}
