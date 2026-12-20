// Types mirroring the Go API responses. The panel returns camelCase JSON, so
// every field is spelled the way the UI consumes it.

export type Role = "admin" | "member";

export interface User {
  id: string;
  email: string;
  name: string;
  role: Role;
  totpEnabled: boolean;
  createdAt: string;
  updatedAt: string;
}

export interface Session {
  authenticated: boolean;
  user?: User;
  version?: string;
  /** Effective Let's Encrypt registration address. */
  acmeEmail?: string;
  /** True while the instance has no accounts, so the UI can offer sign-up. */
  needsBootstrap?: boolean;
  /** True on a fresh install before the control-plane database is chosen. */
  needsSetup?: boolean;
}

/** First-run database chooser status from GET /api/setup/status. */
export interface SetupStatus {
  needsSetup: boolean;
  version?: string;
  dataDir: string;
  sqlitePath: string;
  localPostgresAvailable: boolean;
  localPostgresReason?: string;
  localPostgresImage: string;
  localPostgresVolume: string;
  recommended: "postgres" | "sqlite";
}

export interface SetupTestResult {
  ok: boolean;
  version: string;
}

export interface SetupCompleteResult {
  ok: boolean;
  driver: "postgres" | "sqlite";
  managed?: boolean;
}

/** One stored backup of the panel's own control-plane database. */
export interface PanelBackup {
  name: string;
  kind: "postgres" | "sqlite";
  sizeBytes: number;
  createdAt: string;
}

export interface PanelBackupList {
  driver: string;
  backups: PanelBackup[];
}

/** Automatic-backup policy stored in the panel database. */
export interface PanelBackupSettings {
  enabled: boolean;
  /** Five-field cron in the server's timezone. */
  schedule: string;
  /** Delete backups older than this many days; 0 keeps everything. */
  retentionDays: number;
}

export interface UpdateStatus {
  /** Version this panel is running. */
  current: string;
  /** Newest published release tag, when GitHub answered. */
  latest?: string;
  /** True when `latest` is newer than `current`. */
  available: boolean;
  releaseUrl?: string;
  publishedAt?: string;
  checkedAt: string;
  /** Set when the GitHub check failed; the page still renders. */
  error?: string;
  /** True when this install can update itself from the panel. */
  canApply?: boolean;
  /** Why self-update is unavailable (e.g. a Docker install). */
  applyBlockedReason?: string;
}

/** Instance (General) settings from Settings → General. */
export interface InstanceSettings {
  /** Effective public URL (override when set, else PANEL_PUBLIC_URL). */
  publicUrl: string;
  publicUrlOverride: boolean;
  envPublicUrl?: string;
  instanceName: string;
  publicIpv4?: string;
  publicIpv6?: string;
}

/** Email notification settings (Settings → Email). Password never returned. */
export interface EmailSettings {
  enabled: boolean;
  /** provider (SMTP account) | direct (built-in sender to recipient MX) */
  mode: string;
  host: string;
  port: number;
  encryption: string;
  username: string;
  passwordSet: boolean;
  fromAddress: string;
  fromName: string;
  recipients: string[];
  directDomain: string;
  dkimSelector: string;
  hasDkimKey: boolean;
  dkimDnsName?: string;
  dkimDnsValue?: string;
  notifyDeploymentSuccess: boolean;
  notifyDeploymentFailure: boolean;
  notifyResourceGuard: boolean;
  notifyMalwareFindings: boolean;
}

/** Progress snapshot written by the `meghify update` CLI (see /update/status). */
export interface UpdateProgress {
  status:
    | "idle"
    | "downloading"
    | "extracting"
    | "installing"
    | "restarting"
    | "healthcheck"
    | "building"
    | "done"
    | "failed"
    | string;
  /** 0-100, or -1 when the download size is unknown. */
  percent: number;
  message?: string;
  fromVersion?: string;
  toVersion?: string;
  updatedAt?: string;
  stale?: boolean;
  stalled?: boolean;
}

export interface Project {
  id: string;
  name: string;
  description: string;
  createdAt: string;
  updatedAt: string;
}

export interface Environment {
  id: string;
  projectId: string;
  name: string;
  createdAt: string;
}

export interface Node {
  id: string;
  name: string;
  description: string;
  address: string;
  sshPort: number;
  sshUser: string;
  sshKeyId?: string;
  /** SHA256 SSH host key pinned on first use; empty means trust-on-first-use. */
  hostKeyFingerprint?: string;
  status: "pending" | "online" | "offline" | "error" | "installing";
  os: string;
  kernel: string;
  arch: string;
  cpus: number;
  memoryBytes: number;
  dockerVersion: string;
  bootTime?: string;
  lastSeenAt?: string;
  errorMessage?: string;
  createdAt: string;
  updatedAt: string;
}

export interface Application {
  id: string;
  environmentId: string;
  nodeId?: string;
  name: string;
  description: string;
  gitRepository: string;
  gitBranch: string;
  buildPack: string;
  dockerfile: string;
  baseDirectory: string;
  port: number;
  healthCheck: string;
  status: string;
  fqdn: string;
  imageTag: string;
  /** "hostPort:containerPort" pairs, comma separated. */
  portMappings: string;
  /** Default for TLS domains: plain HTTP redirects to https. */
  redirectHttps: boolean;
  /** Fraction of one core; zero keeps the engine default. */
  cpuLimit: number;
  /** Bytes; zero keeps the engine default. */
  memoryLimit: number;
  /** Advanced Docker constraints; zero/empty (swappiness -1) = engine default. */
  cpuShares: number;
  cpusetCpus: string;
  memoryReservationBytes: number;
  memorySwapBytes: number;
  swappiness: number;
  /** Panel-wide protection is inherited unless this is switched off. */
  resourceGuardEnabled: boolean;
  /** Empty string inherits the panel policy. */
  resourceGuardCpuAction: "" | "notify" | "throttle" | "stop";
  resourceGuardMemoryAction: "" | "notify" | "stop";
  /** 0 inherits the panel threshold; otherwise a percentage. */
  resourceGuardCpuPercent: number;
  resourceGuardMemoryPercent: number;
  preDeployCommand: string;
  postDeployCommand: string;
  /** Railpack command overrides; empty keeps Railpack's auto-detection. */
  installCommand: string;
  buildCommand: string;
  startCommand: string;
  /** Set when the repository is deployed through a GitHub App installation. */
  githubAppId?: string;
  githubInstallationId?: number;
  repositoryFullName?: string;
  autoDeploy: boolean;
  createdAt: string;
  updatedAt: string;
}

export interface GitHubApp {
  id: string;
  name: string;
  slug: string;
  appId: number;
  clientId: string;
  htmlUrl: string;
  baseUrl: string;
  organization: string;
  configured: boolean;
  createdAt: string;
  updatedAt: string;
}

export interface GitHubInstallation {
  id: string;
  githubAppId: string;
  appName: string;
  installationId: number;
  accountLogin: string;
  accountType: string;
  repositorySelection: string;
  createdAt: string;
  updatedAt: string;
}

export interface GitHubRepository {
  id: number;
  fullName: string;
  private: boolean;
  archived: boolean;
  defaultBranch: string;
  cloneUrl: string;
  htmlUrl: string;
  updatedAt: string;
}

export interface GitHubRepositoryList {
  totalCount: number;
  repositories: GitHubRepository[];
}

export interface GitHubManifest {
  postUrl: string;
  manifest: Record<string, unknown>;
  webhookUrl: string;
  panelUrl: string;
}

export interface Deployment {
  id: string;
  applicationId: string;
  status: "queued" | "building" | "pushing" | "deploying" | "success" | "failed" | "canceled";
  trigger: string;
  commitSha: string;
  commitMessage: string;
  imageTag: string;
  logPath: string;
  error: string;
  queuedAt: string;
  startedAt?: string;
  finishedAt?: string;
}

export interface Database {
  id: string;
  environmentId: string;
  nodeId?: string;
  name: string;
  kind: string;
  version: string;
  image?: string;
  description?: string;
  status: string;
  publicPort: number;
  cpuLimit: number;
  memoryLimitBytes: number;
  cpuShares: number;
  cpusetCpus: string;
  memoryReservationBytes: number;
  memorySwapBytes: number;
  swappiness: number;
  /** Breadcrumb context (Project -> Environment), enriched server-side. */
  projectId?: string;
  projectName?: string;
  environmentName?: string;
  createdAt: string;
  updatedAt: string;
}

export interface S3Storage {
  id: string;
  environmentId: string;
  nodeId?: string;
  name: string;
  engine: string;
  image?: string;
  status: string;
  description?: string;
  endpointHost?: string;
  region?: string;
  loopbackPort?: number;
  forcePathStyle: boolean;
  extraEnv?: S3EnvVar[];
  lastOperationLog?: string;
  lastOperationAt?: string;
  cpuLimit: number;
  memoryLimitBytes: number;
  cpuShares: number;
  cpusetCpus: string;
  memoryReservationBytes: number;
  memorySwapBytes: number;
  swappiness: number;
  /** Breadcrumb + computed endpoint context, enriched server-side. */
  projectId?: string;
  projectName?: string;
  environmentName?: string;
  containerName?: string;
  dataVolume?: string;
  configVolume?: string;
  internalEndpoint?: string;
  publicEndpoint?: string;
  enginePort?: number;
  adminVolume?: string;
  adminEndpoint?: string;
  adminLoopbackPort?: number;
  suggestedEndpointHost?: string;
  containers?: S3ContainerRow[];
  createdAt: string;
  updatedAt: string;
}

export interface S3ContainerRow {
  role: string;
  name: string;
  image: string;
  state: string;
}

export interface S3EnvVar {
  key: string;
  value: string;
}

export interface S3Bucket {
  id: string;
  storageId: string;
  projectId: string;
  environmentId: string;
  name: string;
  engineBucketId?: string;
  bytes?: number;
  objects?: number;
  keyCount: number;
  createdAt: string;
  updatedAt: string;
}

export interface S3AccessKey {
  id: string;
  bucketId: string;
  applicationId?: string;
  name: string;
  accessKeyId: string;
  canRead: boolean;
  canWrite: boolean;
  createdAt: string;
  revokedAt?: string;
}

export interface ExposedRoute {
  service: string;
  path: string;
  port: number;
}

export interface ServiceContainerRow {
  name: string;
  service: string;
  image: string;
  state: string;
}

export interface ServiceConfigField {
  key: string;
  label: string;
  type: "text" | "email" | "password";
  placeholder?: string;
  hint?: string;
  default?: string;
  required?: boolean;
}

export interface Service {
  id: string;
  environmentId: string;
  nodeId?: string;
  name: string;
  kind: string;
  status: string;
  description?: string;
  endpointHost?: string;
  lastOperationLog?: string;
  /** Saved compose/environment edits exist that the running stack does not have yet. */
  pendingRedeploy?: boolean;
  projectId?: string;
  projectName?: string;
  environmentName?: string;
  publicUrl?: string;
  consoleUrl?: string;
  apiUrl?: string;
  suggestedEndpointHost?: string;
  containers?: ServiceContainerRow[];
  /** Compose services published through the proxy, with route path/port. */
  exposedServices?: ExposedRoute[];
  gzipEnabled?: boolean;
  searchIndexing?: boolean;
  wwwRedirect?: string;
  tlsEnabled?: boolean;
  redirectHttps?: boolean;
  /** "matches", "mismatch" or "" when never checked. */
  dnsStatus?: string;
  dnsCheckedAt?: string;
  configFields?: ServiceConfigField[];
  configValues?: Record<string, string>;
  createdAt: string;
  updatedAt: string;
}

export interface ServiceCredentials {
  kind: string;
  endpoint: string;
  consoleUrl?: string;
  apiUrl?: string;
  dashboardUrl?: string;
  username?: string;
  password?: string;
  anonKey?: string;
  serviceRoleKey?: string;
  jwtSecret?: string;
  postgresPassword?: string;
  envSnippet?: string;
  note?: string;
}

export interface EnvVar {
  id: string;
  target: string;
  targetId: string;
  key: string;
  isSecret: boolean;
  isBuild: boolean;
  createdAt: string;
}

export type MalwareSeverity = "critical" | "high" | "medium" | "low" | "info";

export interface MalwareFinding {
  category: string;
  severity: MalwareSeverity;
  title: string;
  detail: string;
  path?: string;
  evidence?: string;
  recommendation?: string;
  pid?: number;
  line?: number;
}

export interface MalwareSettings {
  autoRemove: boolean;
  minSeverity: string;
  schedule: string;
  killProcesses: boolean;
  removePersistence: boolean;
  quarantineFiles: boolean;
  removeContainers: boolean;
  lastScanAt?: string;
  updatedAt: string;
}

export interface MalwareRemovalResult {
  findingIndex: number;
  category: string;
  severity: MalwareSeverity;
  title: string;
  action: string;
  target?: string;
  status: string;
  detail?: string;
  error?: string;
  originalPath?: string;
  quarantinedPath?: string;
  quarantineKind?: string;
}

export interface MalwareRemoval {
  id: string;
  scanId: string;
  trigger: string;
  action: string;
  target?: string;
  category?: string;
  severity?: string;
  title?: string;
  status: string;
  detail?: string;
  error?: string;
  quarantineId?: string;
  createdAt: string;
}

export interface MalwareQuarantineItem {
  id: string;
  scanId?: string;
  removalId?: string;
  originalPath: string;
  kind: string;
  sha256?: string;
  size: number;
  mode: number;
  title?: string;
  status: string;
  createdAt: string;
  updatedAt: string;
}

export interface MalwareScan {
  id: string;
  status: string;
  trigger: string;
  scope: string;
  startedAt: string;
  finishedAt?: string;
  durationMs: number;
  filesScanned: number;
  findingsCount: number;
  criticalCount: number;
  highCount: number;
  mediumCount: number;
  lowCount: number;
  infoCount: number;
  error?: string;
}

export interface MalwareScanDetail {
  scan: MalwareScan;
  findings: MalwareFinding[];
  warnings: string[];
}

export interface PackageUpdate {
  name: string;
  currentVersion: string;
  newVersion: string;
  security: boolean;
}

export interface PatchSettings {
  manager: string;
  checkFrequency: string;
  autoSecurity: boolean;
  maintenanceWindow: string;
  packages: PackageUpdate[];
  heldBack: PackageUpdate[];
  lastCheckedAt?: string;
  updatedAt: string;
}

export interface PatchRun {
  id: string;
  kind: string;
  status: string;
  trigger: string;
  packages: string[];
  startedAt: string;
  finishedAt?: string;
  durationMs: number;
  updatesFound: number;
  appliedCount: number;
  outputTail?: string;
  error?: string;
}

/** Stored login material for a database (admin-only credentials endpoint). */
export interface DatabaseCredentials {
  user: string;
  password: string;
  initialDatabase: string;
  initArgs: string;
  hostAuthMethod: string;
  sslEnabled: boolean;
  sslMode: string;
  internalUrl: string;
  externalUrl: string;
}

/** One recorded database lifecycle operation with its streamed output. */
export interface DatabaseOperation {
  id: string;
  databaseId: string;
  action: string;
  status: string;
  startedAt: string;
  finishedAt?: string;
  durationMs: number;
  outputTail?: string;
  error?: string;
}

export interface PatchStatus {
  settings: PatchSettings;
  manager: string;
  autoSecuritySupported: boolean;
  removeUnusedSupported: boolean;
  running: PatchRun | null;
  lastRun: PatchRun | null;
}

export interface Domain {
  id: string;
  applicationId: string;
  host: string;
  tlsEnabled: boolean;
  certStatus: string;
  /** Router path prefix, e.g. /api/v3. */
  path: string;
  /** Internal port override; zero uses the application's port. */
  port: number;
  redirectHttps: boolean;
  /** "", "www" or "non-www": canonical host redirect. */
  wwwRedirect: string;
  searchIndexing: boolean;
  /** "matches", "mismatch" or "" when never checked. */
  dnsStatus: string;
  dnsCheckedAt?: string;
  createdAt: string;
}

/** Result of the read-only live TLS inspection endpoint. */
export interface DomainCertificate {
  host: string;
  valid?: boolean;
  trusted?: boolean;
  subject?: string;
  issuer?: string;
  issuerCommonName?: string;
  notBefore?: string;
  notAfter?: string;
  dnsNames?: string[];
  error?: string;
  verifyError?: string;
}

export interface Volume {
  id: string;
  target: string;
  targetId: string;
  name: string;
  /** volume (named) | file (panel-stored) | host_file | host_dir; absent = volume. */
  kind?: string;
  sourcePath?: string;
  mountPath: string;
  readOnly: boolean;
  createdAt: string;
}

export interface ContainerInfo {
  id: string;
  name: string;
  image: string;
  state: "created" | "running" | "paused" | "restarting" | "removing" | "exited" | "dead" | string;
  status: string;
  labels: Record<string, string>;
  ports: string[];
  created: number;
}

export interface NodeMetrics {
  id: string;
  nodeId: string;
  cpuPercent: number;
  memUsed: number;
  memTotal: number;
  diskUsed: number;
  diskTotal: number;
  netRx: number;
  netTx: number;
  load1?: number;
  load5?: number;
  load15?: number;
  recordedAt: string;
}

/** One of the four Docker disk-usage categories, in bytes. */
export interface DockerUsageReport {
  total: number;
  images: number;
  containers: number;
  volumes: number;
  buildCache: number;
}

/** A large object behind the categories (an image, a volume, a container). */
export interface DockerUsageItem {
  name: string;
  kind: "image" | "container" | "volume";
  bytes: number;
}

/** What the build sandbox's own Docker daemon stores, when it is reachable. */
export interface DockerSandboxUsage {
  total: number;
  images: number;
  containers: number;
  volumes: number;
  buildCache: number;
}

export interface DockerDiskUsage {
  engine: DockerUsageReport;
  top: DockerUsageItem[];
  sandbox?: DockerSandboxUsage;
  sampledAt: string;
}

/** What the built-in cleanup pass reclaimed, in bytes. */
export interface DockerCleanupResult {
  reclaimed: number;
  imagesRemoved: number;
  orphanedContainers?: number;
  volumesRemoved?: number;
  networksRemoved?: number;
  sandbox: boolean;
}

export type DockerCleanupTrigger = "schedule" | "threshold";
export type DockerCleanupImages = "keep" | "remove";

/** One live per-container sample on the Resources page (memory-sorted). */
export interface DockerContainerUsage {
  id: string;
  name: string;
  image: string;
  state: string;
  cpuPercent: number;
  memoryBytes: number;
  memoryLimitBytes: number;
}

/** Effective build limits and panel knobs on the Resources page. */
export interface DockerResourceLimits {
  sandboxRunning: boolean;
  sandboxCpu: number;
  sandboxMemoryBytes: number;
  sandboxExplicit: boolean;
  buildCacheKeepBytes: number;
  buildConcurrency: number;
  sandboxIdleSeconds: number;
  imageKeep: number;
}

/** One image on the Cleanup page: active = a running container uses it. */
export interface DockerImageInventoryRow {
  id: string;
  tags: string[];
  sizeBytes: number;
  createdAt: number;
  managed: boolean;
  active: boolean;
  stoppedRef: boolean;
  /** Panel infrastructure image (sandbox/proxy/helper/terminal): protected. */
  system: boolean;
}

/** Outcome of a selective image removal. */
export interface DockerImageRemoveResult {
  removed: number;
  reclaimedBytes: number;
  skipped: string[];
  failed: string[];
}

/** Operator overrides for sandbox CPU/memory and cache ceiling (0 = auto). */
export interface BuildResourceSettings {
  sandboxCpu: number;
  sandboxMemoryBytes: number;
  /** 0 = auto/unset, -1 = explicitly unbounded, >0 = ceiling in bytes. */
  cacheKeepBytes: number;
  updatedAt: string;
}

/** Server-scoped Docker cleanup schedule shown on the local server page. */
export interface DockerCleanupSettings {
  enabled: boolean;
  schedule: string;
  trigger: DockerCleanupTrigger;
  thresholdPercent: number;
  unusedVolumes: boolean;
  unusedNetworks: boolean;
  applicationImages: DockerCleanupImages;
  updatedAt: string;
}

export interface DockerCleanupRun {
  id: string;
  trigger: "manual" | "schedule";
  status: "running" | "success" | "failed";
  startedAt: string;
  finishedAt?: string;
  durationMs: number;
  reclaimedBytes: number;
  imagesRemoved: number;
  orphanedContainers: number;
  volumesRemoved: number;
  networksRemoved: number;
  error?: string;
}

export type ResourceGuardAction = "notify" | "throttle" | "stop" | "restore";
export type ResourceGuardMetric = "cpu" | "memory" | "memory_growth" | "host_memory" | "host_cpu" | "host_disk";

/** Panel-wide protection policy; per-app overrides live on Application. */
export interface ResourceGuardSettings {
  enabled: boolean;
  cpuEnabled: boolean;
  cpuPercent: number;
  cpuDurationSeconds: number;
  cpuAction: "notify" | "throttle" | "stop";
  cpuThrottlePercent: number;
  memoryEnabled: boolean;
  memoryPercent: number;
  memoryDurationSeconds: number;
  memoryAction: "notify" | "stop";
  hostMemoryEnabled: boolean;
  hostMemoryPercent: number;
  hostMemoryDurationSeconds: number;
  hostCpuEnabled: boolean;
  hostCpuPercent: number;
  hostCpuDurationSeconds: number;
  hostDiskEnabled: boolean;
  hostDiskPercent: number;
  hostDiskDurationSeconds: number;
  graceSeconds: number;
  cooldownSeconds: number;
  updatedAt: string;
}

export interface ResourceGuardEvent {
  id: string;
  applicationId: string;
  applicationName: string;
  workloadKind?: string;
  nodeId: string;
  containerId: string;
  containerName: string;
  metric: ResourceGuardMetric;
  action: ResourceGuardAction;
  status: "success" | "failed";
  observedPercent: number;
  thresholdPercent: number;
  durationSeconds: number;
  usageBytes?: number;
  limitBytes?: number;
  message: string;
  error?: string;
  createdAt: string;
}

export interface APIToken {
  id: string;
  name: string;
  prefix: string;
  scopes: string[];
  createdAt: string;
}

export interface Stats {
  projects: number;
  applications: number;
  databases: number;
  services: number;
  nodes: number;
  onlineNodes: number;
  deployments: number;
  pendingJobs: number;
  users: number;
}

export interface Job {
  id: string;
  kind: string;
  status: string;
  attempts: number;
  maxAttempts: number;
  runAt: string;
  lastError?: string;
  createdAt: string;
  finishedAt?: string;
}

export const STATUS_TONE: Record<string, "ok" | "warn" | "danger" | "neutral"> = {
  running: "ok",
  online: "ok",
  success: "ok",
  healthy: "ok",
  active: "ok",
  deploying: "warn",
  building: "warn",
  pushing: "warn",
  queued: "warn",
  installing: "warn",
  pending: "warn",
  retrying: "warn",
  idle: "neutral",
  stopped: "neutral",
  canceled: "neutral",
  done: "ok",
  error: "danger",
  failed: "danger",
  unhealthy: "danger",
  offline: "danger",
};

export const toneFor = (status: string): "ok" | "warn" | "danger" | "neutral" =>
  STATUS_TONE[status] ?? "neutral";

export const BUILD_PACKS = [
  { value: "dockerfile", label: "Dockerfile" },
  { value: "compose", label: "Docker Compose" },
  { value: "railpack", label: "Railpack (auto detect, recommended)" },
  { value: "nixpacks", label: "Nixpacks (auto detect, deprecated)" },
  { value: "image", label: "Prebuilt image" },
];

export const DATABASE_KINDS = [
  { value: "postgres", label: "PostgreSQL" },
  { value: "mysql", label: "MySQL" },
  { value: "mariadb", label: "MariaDB" },
  { value: "redis", label: "Redis" },
  { value: "mongodb", label: "MongoDB" },
];
