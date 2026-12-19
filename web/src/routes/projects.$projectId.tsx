import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ArrowRight,
  Boxes,
  ChevronLeft,
  ChevronRight,
  Database as DatabaseIcon,
  ExternalLink,
  Eye,
  EyeOff,
  FileCode2,
  FileText,
  GitBranch,
  Github,
  HardDrive,
  Layers,
  Package,
  Plus,
  RefreshCw,
  Search,
  Trash2,
} from "lucide-react";
import { useMemo, useState } from "react";
import type { ReactNode } from "react";
import { toast } from "sonner";
import { Link, useNavigate, useParams } from "@tanstack/react-router";
import { api } from "@/lib/api";
import { displayHost } from "@/lib/utils";
import { useSession } from "@/lib/session";
import { PageHeader } from "@/components/app-shell";
import { GitHubAppDialog } from "@/components/github-app-dialog";
import { DatabaseStartupLogsModal } from "@/components/database-startup-logs";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import { Input, Label, Select, Textarea } from "@/components/ui/input";
import { StatusBadge } from "@/components/ui/badge";
import { Modal } from "@/components/ui/modal";
import type {
  Application,
  Database,
  GitHubApp,
  GitHubInstallation,
  GitHubRepository,
  GitHubRepositoryList,
  Node,
  Project,
  S3Storage,
  Service,
} from "@/lib/types";
import { createFileRoute } from "@tanstack/react-router";

type SourceKind = "git" | "github" | "dockerfile" | "compose" | "image";
type Category = "all" | "applications" | "databases" | "storage" | "services";

const S3_ENGINE_CARDS = [
  {
    engine: "seaweedfs",
    title: "SeaweedFS",
    description:
      "S3-compatible object storage for a single server — buckets, scoped access keys and versioning, managed in one click.",
    monogram: "Sw",
    iconClass: "bg-emerald-500/15 text-emerald-600 dark:text-emerald-300",
  },
  {
    engine: "garage",
    title: "Garage",
    description:
      "Lightweight S3 storage that scales to multi-server clusters later — same buckets and keys, one-click deploy.",
    monogram: "Gr",
    iconClass: "bg-sky-500/15 text-sky-600 dark:text-sky-300",
  },
];

const SERVICE_CARDS = [
  {
    kind: "appwrite",
    title: "Appwrite",
    description:
      "Open-source backend platform with a self-hosted console, Auth, Databases, Storage, Functions, Realtime and an Appwrite-compatible API.",
    monogram: "Aw",
    iconClass: "bg-pink-500/15 text-pink-600 dark:text-pink-300",
  },
  {
    kind: "supabase",
    title: "Supabase",
    description:
      "Postgres backend platform with Studio, Auth, REST and GraphQL, Realtime, Storage, Edge Functions and a connection pooler behind one Envoy gateway.",
    monogram: "Sb",
    iconClass: "bg-emerald-500/15 text-emerald-600 dark:text-emerald-300",
  },
];

interface SourceCard {
  kind: SourceKind;
  title: string;
  tag: string;
  description: string;
  icon: ReactNode;
  iconClass: string;
}

/**
 * The catalogue behind the "Choose a resource" screen. Each card maps onto one
 * build pack the deploy pipeline already understands.
 */
const APP_SOURCES: SourceCard[] = [
  {
    kind: "git",
    title: "Git Repository",
    tag: "Git source",
    description:
      "Deploy straight from a public repository over HTTPS. Nixpacks or Railpack detect the stack automatically.",
    icon: <GitBranch className="h-4 w-4" />,
    iconClass: "bg-brand/15 text-brand",
  },
  {
    kind: "github",
    title: "Git Repository (with GitHub App)",
    tag: "GitHub source",
    description:
      "Deploy public or private GitHub repositories through a GitHub App, with automatic deploys on every push.",
    icon: <Github className="h-4 w-4" />,
    iconClass: "bg-violet-500/15 text-violet-600 dark:text-violet-300",
  },
  {
    kind: "dockerfile",
    title: "Dockerfile",
    tag: "Docker source",
    description:
      "Build an image from a Dockerfile kept in a repository, with its own path inside the tree.",
    icon: <FileCode2 className="h-4 w-4" />,
    iconClass: "bg-sky-500/15 text-sky-600 dark:text-sky-300",
  },
  {
    kind: "compose",
    title: "Docker Compose",
    tag: "Docker source",
    description:
      "Run a multi-container stack from a Compose definition, without keeping it in a repository.",
    icon: <Layers className="h-4 w-4" />,
    iconClass: "bg-amber-500/15 text-amber-600 dark:text-amber-300",
  },
  {
    kind: "image",
    title: "Docker Image",
    tag: "Docker source",
    description:
      "Deploy a prebuilt image from any registry â€” no repository, no build step.",
    icon: <Package className="h-4 w-4" />,
    iconClass: "bg-emerald-500/15 text-emerald-600 dark:text-emerald-300",
  },
];

export interface DatabaseImageChoice {
  label: string;
  image: string;
  description: string;
  note?: string;
  default?: boolean;
}

export interface DatabaseCard {
  kind: string;
  title: string;
  description: string;
  monogram: string;
  iconClass: string;
  imageHint: string;
  defaultUser: string;
  defaultDb: string;
  showInitialDb: boolean;
  port: number;
  images: DatabaseImageChoice[];
}

// Mirrors the server catalog (internal/api/handlers_databases.go): only
// these image references can be provisioned.
export const DATABASE_CARDS: DatabaseCard[] = [
  {
    kind: "postgres",
    port: 5432,
    title: "PostgreSQL",
    description: "An extensible relational database with strong SQL support.",
    monogram: "Pg",
    iconClass: "bg-sky-500/15 text-sky-600 dark:text-sky-300",
    imageHint: "Use PostgreSQL 18 unless the workload needs bundled extensions.",
    defaultUser: "postgres",
    defaultDb: "postgres",
    showInitialDb: true,
    images: [
      { label: "PostgreSQL 18", image: "postgres:18-alpine", description: "PostgreSQL 18 (Alpine image)", default: true },
      { label: "PostgreSQL 17", image: "postgres:17-alpine", description: "PostgreSQL 17 (Alpine image)" },
      { label: "PostgreSQL 16", image: "postgres:16-alpine", description: "PostgreSQL 16 (Alpine image)" },
      { label: "PostGIS", image: "postgis/postgis:17-3.5", description: "PostgreSQL with PostGIS geographic extensions", note: "AMD only" },
      { label: "PGVector 17", image: "pgvector/pgvector:pg17", description: "PostgreSQL with vector extensions for embeddings" },
      { label: "PGVector 16", image: "pgvector/pgvector:pg16", description: "PostgreSQL with vector extensions for embeddings" },
    ],
  },
  {
    kind: "mysql",
    port: 3306,
    title: "MySQL",
    description: "A relational database for web and general-purpose applications.",
    monogram: "My",
    iconClass: "bg-amber-500/15 text-amber-600 dark:text-amber-300",
    imageHint: "Use the latest LTS unless your application needs a specific version.",
    defaultUser: "root",
    defaultDb: "app",
    showInitialDb: true,
    images: [
      { label: "MySQL 8.4", image: "mysql:8.4", description: "MySQL 8.4 LTS", default: true },
      { label: "MySQL 8.0", image: "mysql:8.0", description: "MySQL 8.0 (previous LTS)" },
    ],
  },
  {
    kind: "mariadb",
    port: 3306,
    title: "MariaDB",
    description: "A relational database and drop-in replacement for MySQL.",
    monogram: "Ma",
    iconClass: "bg-violet-500/15 text-violet-600 dark:text-violet-300",
    imageHint: "Use the latest release unless your application needs a specific version.",
    defaultUser: "root",
    defaultDb: "app",
    showInitialDb: true,
    images: [
      { label: "MariaDB 11.8", image: "mariadb:11.8", description: "MariaDB 11.8, a drop-in replacement for MySQL", default: true },
      { label: "MariaDB 11.4 LTS", image: "mariadb:11.4", description: "MariaDB 11.4 LTS" },
    ],
  },
  {
    kind: "redis",
    port: 6379,
    title: "Redis / Valkey",
    description: "An in-memory key-value store for caching, queues, and sessions.",
    monogram: "Re",
    iconClass: "bg-danger/15 text-danger",
    imageHint: "Redis and Valkey are wire-compatible; pick either image.",
    defaultUser: "",
    defaultDb: "",
    showInitialDb: false,
    images: [
      { label: "Redis 7", image: "redis:7-alpine", description: "Redis 7 (Alpine image)", default: true },
      { label: "Redis 8", image: "redis:8-alpine", description: "Redis 8 (Alpine image)" },
      { label: "Valkey 8", image: "valkey/valkey:8-alpine", description: "Valkey 8, the open-source fork of Redis" },
    ],
  },
  {
    kind: "keydb",
    port: 6379,
    title: "KeyDB",
    description: "A multithreaded, Redis-compatible in-memory store.",
    monogram: "Kd",
    iconClass: "bg-yellow-500/15 text-yellow-600 dark:text-yellow-300",
    imageHint: "KeyDB ships a single rolling image.",
    defaultUser: "",
    defaultDb: "",
    showInitialDb: false,
    images: [
      { label: "KeyDB", image: "eqalpha/keydb:latest", description: "A multithreaded, Redis-compatible in-memory store", default: true },
    ],
  },
  {
    kind: "dragonfly",
    port: 6379,
    title: "Dragonfly",
    description: "An in-memory datastore compatible with Redis and Memcached.",
    monogram: "Dr",
    iconClass: "bg-slate-500/15 text-slate-600 dark:text-slate-300",
    imageHint: "Dragonfly ships a single rolling image.",
    defaultUser: "",
    defaultDb: "",
    showInitialDb: false,
    images: [
      { label: "DragonflyDB", image: "docker.dragonflydb.io/dragonflydb/dragonfly:latest", description: "An in-memory datastore compatible with Redis and Memcached", default: true },
    ],
  },
  {
    kind: "mongodb",
    port: 27017,
    title: "MongoDB",
    description: "A NoSQL database that stores JSON-like documents.",
    monogram: "Mo",
    iconClass: "bg-emerald-500/15 text-emerald-600 dark:text-emerald-300",
    imageHint: "Use the latest release unless your application needs a specific version.",
    defaultUser: "root",
    defaultDb: "app",
    showInitialDb: true,
    images: [
      { label: "MongoDB 8", image: "mongo:8", description: "MongoDB 8 NoSQL database", default: true },
      { label: "MongoDB 7", image: "mongo:7", description: "MongoDB 7 NoSQL database" },
    ],
  },
  {
    kind: "clickhouse",
    port: 8123,
    title: "ClickHouse",
    description: "A column-oriented database for real-time analytics.",
    monogram: "Ch",
    iconClass: "bg-amber-500/15 text-amber-600 dark:text-amber-300",
    imageHint: "Use the latest release unless your workload needs a specific version.",
    defaultUser: "default",
    defaultDb: "default",
    showInitialDb: true,
    images: [
      { label: "ClickHouse 24.8", image: "clickhouse/clickhouse-server:24.8", description: "A column-oriented database for real-time analytics", default: true },
      { label: "ClickHouse 23.8 LTS", image: "clickhouse/clickhouse-server:23.8", description: "ClickHouse 23.8 LTS" },
    ],
  },
];

// The build packs the deploy pipeline can use to build an application from a repository.
const PACK_CHOICES = [
  { value: "railpack", label: "Railpack (auto detect, recommended)" },
  { value: "nixpacks", label: "Nixpacks (auto detect, deprecated)" },
  { value: "dockerfile", label: "Dockerfile in repository" },
];

const COMPOSE_PLACEHOLDER = `services:
  web:
    image: nginx:alpine
    ports:
      - "8080:80"`;

interface DatabaseResult {
  database: Database;
  password: string;
  port: number;
  user: string;
  initialDatabase?: string;
  image?: string;
  internalUrl?: string;
  externalUrl?: string;
}

/**
 * Strong generated password: 32 characters from letters and digits,
 * guaranteed to contain lowercase, uppercase and a digit. Character picks
 * use crypto.getRandomValues with rejection sampling (no modulo bias);
 * only the shuffle positions use Math.random.
 */
function generateDbPassword() {
  const lower = "abcdefghijklmnopqrstuvwxyz";
  const upper = "ABCDEFGHIJKLMNOPQRSTUVWXYZ";
  const digits = "0123456789";
  const alphabet = lower + upper + digits;
  const pickFrom = (charset: string) => {
    const limit = Math.floor(256 / charset.length) * charset.length;
    const buf = new Uint8Array(1);
    let b = 0;
    do {
      crypto.getRandomValues(buf);
      b = buf[0];
    } while (b >= limit);
    return charset[b % charset.length];
  };

  const chars = [pickFrom(lower), pickFrom(upper), pickFrom(digits)];
  while (chars.length < 32) chars.push(pickFrom(alphabet));
  for (let i = chars.length - 1; i > 0; i--) {
    const j = Math.floor(Math.random() * (i + 1));
    [chars[i], chars[j]] = [chars[j], chars[i]];
  }
  return chars.join("");
}

/** Short random suffix for default database/instance names. */
function randomToken(length: number) {
  const charset = "abcdefghijklmnopqrstuvwxyz0123456789";
  const buf = new Uint8Array(length);
  crypto.getRandomValues(buf);
  return Array.from(buf, (b) => charset[b % charset.length]).join("");
}

const errorText = (error: unknown) => (error instanceof Error ? error.message : String(error));

const initials = (name: string) => name.trim().slice(0, 2).toUpperCase() || "AP";

/** github.com unless the source points at a GitHub Enterprise server. */
const gitHubWebBase = (app: GitHubApp) => app.baseUrl || "https://github.com";

export function ProjectDetailPage() {
  const { projectId } = useParams({ from: "/projects/$projectId" });
  const queryClient = useQueryClient();
  const { user } = useSession();
  const isAdmin = user?.role === "admin";

  const [view, setView] = useState<"resources" | "choose">("resources");
  const [search, setSearch] = useState("");
  const [category, setCategory] = useState<Category>("all");
  const [envId, setEnvId] = useState("");

  const [appSource, setAppSource] = useState<SourceKind | null>(null);
  const [appForm, setAppForm] = useState({
    name: "",
    repository: "",
    branch: "main",
    buildPack: "railpack",
    dockerfilePath: "Dockerfile",
    compose: "",
    port: 3000,
    healthCheck: "",
    baseDirectory: "/",
    nodeId: "",
  });

  const [dbForm, setDbForm] = useState<{
    name: string;
    kind: string;
    image: string;
    description: string;
    username: string;
    password: string;
    initialDatabase: string;
    initArgs: string;
    hostAuthMethod: string;
    nodeId: string;
  } | null>(null);
  const [dbStep, setDbStep] = useState<"gallery" | "images" | "details">("gallery");
  const [dbEngineKind, setDbEngineKind] = useState<string>("postgres");
  const [showDbPassword, setShowDbPassword] = useState(false);
  const [dbLogsOpen, setDbLogsOpen] = useState(false);
  const [credentials, setCredentials] = useState<{
    user: string;
    password: string;
    port: number;
    initialDatabase?: string;
    image?: string;
    internalUrl?: string;
    externalUrl?: string;
  } | null>(null);

  // GitHub App flow: pick a source (GitHub App), then the account it is
  // installed on, then a repository, then its build configuration â€” the same
  // steps Coolify walks through when adding a private repository.
  const [githubStep, setGithubStep] = useState<"apps" | "repos" | "configure" | null>(null);
  const [githubInstallation, setGithubInstallation] = useState<GitHubInstallation | null>(null);
  const [githubRepo, setGithubRepo] = useState<GitHubRepository | null>(null);
  const [repoSearch, setRepoSearch] = useState("");
  const [autoDeploy, setAutoDeploy] = useState(true);
  const [newAppOpen, setNewAppOpen] = useState(false);

  const project = useQuery({
    queryKey: ["projects", projectId],
    queryFn: () => api.get<Project>(`/projects/${projectId}`),
  });
  const apps = useQuery({
    queryKey: ["applications"],
    queryFn: () => api.get<Application[]>("/applications"),
  });
  const databases = useQuery({
    queryKey: ["databases"],
    queryFn: () => api.get<Database[]>("/databases"),
  });
  const s3Storages = useQuery({
    queryKey: ["s3-storages"],
    queryFn: () => api.get<S3Storage[]>("/s3-storages"),
  });
  const [s3Form, setS3Form] = useState<{
    engine: string;
    name: string;
    nodeId: string;
    endpointHost: string;
  } | null>(null);
  const [serviceForm, setServiceForm] = useState<{
    kind: string;
    name: string;
    nodeId: string;
    endpointHost: string;
    description: string;
  } | null>(null);
  const environments = useQuery({
    queryKey: ["environments", projectId],
    queryFn: () => api.get<{ id: string; name: string }[]>(`/projects/${projectId}/environments`),
  });
  const nodes = useQuery({
    queryKey: ["nodes"],
    queryFn: () => api.get<Node[]>("/nodes"),
    enabled: isAdmin,
  });
  const githubApps = useQuery({
    queryKey: ["github-apps"],
    queryFn: () => api.get<GitHubApp[]>("/github/apps"),
    enabled: githubStep !== null,
  });
  const githubInstallations = useQuery({
    queryKey: ["github-installations"],
    queryFn: () => api.get<GitHubInstallation[]>("/github/installations"),
    enabled: githubStep !== null,
  });
  const githubRepos = useQuery({
    queryKey: ["github-repos", githubInstallation?.installationId],
    queryFn: () =>
      api.get<GitHubRepositoryList>(
        `/github/installations/${githubInstallation?.installationId}/repositories`,
      ),
    enabled: githubStep === "repos" && githubInstallation !== null,
  });

  const environmentId = envId || environments.data?.[0]?.id || "";
  const servicesQuery = useQuery({
    queryKey: ["services", environmentId],
    queryFn: () => api.get<Service[]>(`/services?environmentId=${encodeURIComponent(environmentId)}`),
    enabled: environmentId !== "",
  });
  const appList = (apps.data ?? []).filter((app) => app.environmentId === environmentId);
  const dbList = (databases.data ?? []).filter((db) => db.environmentId === environmentId);
  const s3List = (s3Storages.data ?? []).filter((s) => s.environmentId === environmentId);
  const serviceList = servicesQuery.data ?? [];
  const installationsFor = (appId: string) =>
    (githubInstallations.data ?? []).filter((installation) => installation.githubAppId === appId);

  const needsDockerfilePath =
    appSource === "dockerfile" ||
    ((appSource === "git" || appSource === "github") && appForm.buildPack === "dockerfile");
  const appValid =
    appSource !== null &&
    appForm.name.trim() !== "" &&
    (appSource === "compose" ? appForm.compose.trim() !== "" : appForm.repository.trim() !== "") &&
    (appSource !== "github" || (githubInstallation !== null && githubRepo !== null)) &&
    (!needsDockerfilePath || appForm.dockerfilePath.trim() !== "") &&
    environmentId !== "";

  const openApplication = (kind: SourceKind) => {
    setAppForm({
      name: "",
      repository: "",
      branch: "main",
      buildPack: kind === "dockerfile" ? "dockerfile" : "railpack",
      dockerfilePath: "Dockerfile",
      compose: "",
      port: 3000,
      healthCheck: "",
      baseDirectory: "/",
      nodeId: "",
    });
    setAppSource(kind);
  };

  /** Enter the GitHub App half of the resource chooser. */
  const beginGitHubFlow = () => {
    setAppSource(null);
    setGithubInstallation(null);
    setGithubRepo(null);
    setRepoSearch("");
    setGithubStep("apps");
  };

  /** Repository picked: continue to its build configuration, prefilled. */
  const selectGitHubRepository = (repo: GitHubRepository) => {
    setGithubRepo(repo);
    setAutoDeploy(true);
    setAppForm({
      name: repo.fullName.split("/").pop() ?? repo.fullName,
      repository: repo.cloneUrl,
      branch: repo.defaultBranch || "main",
      buildPack: "railpack",
      dockerfilePath: "Dockerfile",
      compose: "",
      port: 3000,
      healthCheck: "",
      baseDirectory: "/",
      nodeId: "",
    });
    setAppSource("github");
    setGithubStep("configure");
  };

  const createApplication = useMutation({
    // The environment rides on the query string: POST /applications?environmentId=â€¦
    mutationFn: (input: { environmentId: string; body: Record<string, unknown> }) =>
      api.post<Application>(
        `/applications?environmentId=${encodeURIComponent(input.environmentId)}`,
        input.body,
      ),
    onSuccess: async (created) => {
      await queryClient.invalidateQueries({ queryKey: ["applications"] });
      setAppSource(null);
      setGithubStep(null);
      setGithubInstallation(null);
      setGithubRepo(null);
      setView("resources");
      toast.success(`${created.name} created â€” open it to deploy`);
    },
  });

  const syncInstallations = useMutation({
    mutationFn: () => api.post<GitHubInstallation[]>("/github/installations/sync"),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ["github-installations"] });
      toast.success("Installations refreshed from GitHub");
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const createDatabase = useMutation({
    mutationFn: (payload: Record<string, unknown>) => api.post<DatabaseResult>("/databases", payload),
    onSuccess: async (result) => {
      setDbLogsOpen(false);
      await queryClient.invalidateQueries({ queryKey: ["databases"] });
      setCredentials({
        user: result.user,
        password: result.password,
        port: result.port,
        initialDatabase: result.initialDatabase,
        image: result.image,
        internalUrl: result.internalUrl,
        externalUrl: result.externalUrl,
      });
    },
    onError: () => setDbLogsOpen(false),
  });

  const navigate = useNavigate();

  const createS3Storage = useMutation({
    mutationFn: (payload: {
      environmentId: string;
      name: string;
      engine: string;
      nodeId: string;
      endpointHost: string;
    }) => api.post<S3Storage>(`/projects/${projectId}/s3-storages`, payload),
    onSuccess: async (created) => {
      await queryClient.invalidateQueries({ queryKey: ["s3-storages"] });
      setS3Form(null);
      toast.success(`${created.name} deployed`);
      void navigate({
        to: "/s3-storages/$storageId",
        params: { storageId: created.id },
        search: { section: "configure" },
      });
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const createManagedService = useMutation({
    mutationFn: (payload: {
      environmentId: string;
      kind: string;
      name: string;
      nodeId: string;
      endpointHost: string;
      description: string;
    }) => api.post<Service>("/services", payload),
    onSuccess: async (created) => {
      await queryClient.invalidateQueries({ queryKey: ["services"] });
      setServiceForm(null);
      toast.success(`${created.name} is deploying`);
      void navigate({ to: "/services/$serviceId", params: { serviceId: created.id } });
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const [deleteOpen, setDeleteOpen] = useState(false);
  const [confirmDeleteName, setConfirmDeleteName] = useState("");

  const deleteProject = useMutation({
    mutationFn: () => api.delete(`/projects/${projectId}`),
    onSuccess: async () => {
      toast.success("Project deleted");
      await queryClient.invalidateQueries({ queryKey: ["projects"] });
      navigate({ to: "/projects" });
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const projectEnvIds = new Set((environments.data ?? []).map((env) => env.id));
  const projectAppCount = (apps.data ?? []).filter((app) =>
    projectEnvIds.has(app.environmentId),
  ).length;
  const projectDbCount = (databases.data ?? []).filter((db) =>
    projectEnvIds.has(db.environmentId),
  ).length;

  const closeCredentials = () => {
    setCredentials(null);
    setDbForm(null);
    setDbStep("gallery");
  };

  const dbEngine = DATABASE_CARDS.find((card) => card.kind === dbEngineKind);

  const submitApplication = () => {
    const body = {
      name: appForm.name.trim(),
      port: appForm.port,
      healthCheck: appForm.healthCheck,
      nodeId: appForm.nodeId,
    };
    const send = (fields: Record<string, unknown>) =>
      createApplication.mutate({ environmentId, body: { ...body, ...fields } });

    switch (appSource) {
      case "git":
        send({
          gitRepository: appForm.repository.trim(),
          gitBranch: appForm.branch,
          buildPack: appForm.buildPack,
          dockerfile: appForm.buildPack === "dockerfile" ? appForm.dockerfilePath : "Dockerfile",
        });
        break;
      case "github":
        // The installation id ties the application to the GitHub App, enabling
        // private clones and the push webhook that redeploys it.
        send({
          gitRepository: appForm.repository.trim(),
          gitBranch: appForm.branch,
          buildPack: appForm.buildPack,
          dockerfile: appForm.buildPack === "dockerfile" ? appForm.dockerfilePath : "Dockerfile",
          baseDirectory: appForm.baseDirectory.trim() || "/",
          githubInstallationId: githubInstallation?.installationId,
          repositoryFullName: githubRepo?.fullName ?? "",
          autoDeploy,
        });
        break;
      case "dockerfile":
        send({
          gitRepository: appForm.repository.trim(),
          gitBranch: appForm.branch,
          buildPack: "dockerfile",
          dockerfile: appForm.dockerfilePath,
        });
        break;
      case "compose":
        // The pipeline stores a standalone compose definition in the dockerfile field.
        send({ buildPack: "compose", dockerfile: appForm.compose });
        break;
      case "image":
        // For image deployments the repository field carries the image reference.
        send({ buildPack: "image", gitRepository: appForm.repository.trim() });
        break;
      default:
        break;
    }
  };

  const query = search.trim().toLowerCase();
  const matches = (title: string, description: string) =>
    query === "" ||
    title.toLowerCase().includes(query) ||
    description.toLowerCase().includes(query);
  const filteredSources = useMemo(
    () => APP_SOURCES.filter((source) => matches(source.title, source.description)),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [query],
  );
  const filteredDatabases = useMemo(
    () => DATABASE_CARDS.filter((card) => matches(card.title, card.description)),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [query],
  );
  const filteredS3Engines = useMemo(
    () =>
      S3_ENGINE_CARDS.filter((card) =>
        matches(card.title, `${card.description} S3 object storage buckets files`),
      ),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [query],
  );

  const filteredServiceCards = useMemo(
    () =>
      SERVICE_CARDS.filter((card) =>
        matches(card.title, `${card.description} appwrite supabase backend baas managed service`),
      ),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [query],
  );

  const repoQuery = repoSearch.trim().toLowerCase();
  const filteredRepos = (githubRepos.data?.repositories ?? []).filter(
    (repo) => repoQuery === "" || repo.fullName.toLowerCase().includes(repoQuery),
  );

  const sourceMeta = APP_SOURCES.find((source) => source.kind === appSource);

  return (
    <>
      {view === "resources" ? (
        <>
          <Link
            to="/projects"
            className="mb-2 inline-flex items-center gap-1 text-[11.5px] text-muted transition-colors hover:text-ink"
          >
            <ChevronLeft className="h-3.5 w-3.5" />
            All projects
          </Link>

          <PageHeader
            title={project.data?.name ?? "Project"}
            description={project.data?.description || "No description"}
            actions={
              isAdmin ? (
                <div className="flex items-center gap-2">
                  <Button
                    variant="danger"
                    size="sm"
                    onClick={() => {
                      setConfirmDeleteName("");
                      setDeleteOpen(true);
                    }}
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                    Delete project
                  </Button>
                  <Button variant="primary" onClick={() => setView("choose")}>
                    <Plus className="h-4 w-4" />
                    New resource
                  </Button>
                </div>
              ) : undefined
            }
          />

          {(environments.data?.length ?? 0) > 1 && (
            <div className="mb-3">
              <Select
                value={environmentId}
                onChange={(event) => setEnvId(event.target.value)}
                className="w-44"
              >
                {(environments.data ?? []).map((env) => (
                  <option key={env.id} value={env.id}>
                    {env.name}
                  </option>
                ))}
              </Select>
            </div>
          )}

          <Card className="mb-4">
            <CardHeader>
              <CardTitle>Applications</CardTitle>
              <span className="text-[11px] text-faint">
                {appList.length === 1 ? "1 application" : `${appList.length} applications`}
              </span>
            </CardHeader>
            <CardContent className={appList.length === 0 ? "p-0" : "p-3 pt-3"}>
              {appList.length === 0 ? (
                <p className="px-4 py-6 text-center text-[12px] text-muted">
                  {isAdmin ? (
                    <>
                      No applications yet -{" "}
                      <button className="font-medium text-brand hover:underline" onClick={() => setView("choose")}>
                        add a resource
                      </button>
                      .
                    </>
                  ) : (
                    "No applications yet. An administrator can add one."
                  )}
                </p>
              ) : (
                <div className="grid gap-2.5 sm:grid-cols-2">
                  {appList.map((app) => (
                    <Link
                      key={app.id}
                      to="/applications/$applicationId"
                      params={{ applicationId: app.id }}
                      className="group flex items-center gap-3 rounded-lg border border-line/70 bg-recessed/40 px-3.5 py-3 transition-colors hover:border-brand/50 hover:bg-recessed/80"
                    >
                      <span className="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg bg-brand/12 text-[10px] font-semibold text-brand uppercase">
                        {initials(app.name)}
                      </span>
                      <span className="min-w-0 flex-1">
                        <span className="flex items-center gap-2">
                          <span className="truncate text-[13px] font-semibold text-ink">{app.name}</span>
                          <StatusBadge status={app.status} />
                        </span>
                        <span className="mt-0.5 block truncate font-mono text-[11px] text-muted">
                          {app.gitRepository || "no repository"}
                          {app.gitBranch && app.buildPack !== "image" ? ` @ ${app.gitBranch}` : ""}
                        </span>
                      </span>
                      <ChevronRight className="h-4 w-4 shrink-0 text-faint transition-transform group-hover:translate-x-0.5 group-hover:text-ink" />
                    </Link>
                  ))}
                </div>
              )}
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <CardTitle>Databases</CardTitle>
              <span className="text-[11px] text-faint">
                {dbList.length === 1 ? "1 database" : `${dbList.length} databases`}
              </span>
            </CardHeader>
            <CardContent className={dbList.length === 0 ? "p-0" : "p-3 pt-3"}>
              {dbList.length === 0 ? (
                <p className="px-4 py-6 text-center text-[12px] text-muted">
                  {isAdmin ? (
                    <>
                      No databases yet -{" "}
                      <button className="font-medium text-brand hover:underline" onClick={() => setView("choose")}>
                        add a resource
                      </button>
                      .
                    </>
                  ) : (
                    "No databases yet. An administrator can add one."
                  )}
                </p>
              ) : (
                <div className="grid gap-2.5 sm:grid-cols-2">
                  {dbList.map((db) => (
                    <Link
                      key={db.id}
                      to="/databases/$databaseId"
                      params={{ databaseId: db.id }}
                      className="group flex items-center gap-3 rounded-lg border border-line/70 bg-recessed/40 px-3.5 py-3 transition-colors hover:border-brand/45"
                    >
                      <span className="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg bg-ok/12 text-ok">
                        <DatabaseIcon className="h-4 w-4" />
                      </span>
                      <span className="min-w-0 flex-1">
                        <span className="flex items-center gap-2">
                          <span className="truncate text-[13px] font-semibold text-ink group-hover:text-brand">
                            {db.name}
                          </span>
                          <StatusBadge status={db.status} />
                        </span>
                        <span className="mt-0.5 block truncate font-mono text-[11px] text-muted">
                          {db.image || `${db.kind} ${db.version}`}
                          {db.publicPort ? ` Â· port ${db.publicPort}` : ""}
                        </span>
                      </span>
                      <ChevronRight className="h-4 w-4 shrink-0 text-faint transition-transform group-hover:translate-x-0.5 group-hover:text-ink" />
                    </Link>
                  ))}
                </div>
              )}
            </CardContent>
          </Card>

          <Card className="mt-4">
            <CardHeader>
              <CardTitle>Object storage</CardTitle>
              <span className="text-[11px] text-faint">
                {s3List.length === 1 ? "1 storage" : `${s3List.length} storages`}
              </span>
            </CardHeader>
            <CardContent className={s3List.length === 0 ? "p-0" : "p-3 pt-3"}>
              {s3List.length === 0 ? (
                <p className="px-4 py-6 text-center text-[12px] text-muted">
                  {isAdmin ? (
                    <>
                      No S3 storage yet -{" "}
                      <button className="font-medium text-brand hover:underline" onClick={() => setView("choose")}>
                        add a resource
                      </button>
                      .
                    </>
                  ) : (
                    "No S3 storage yet. An administrator can add one."
                  )}
                </p>
              ) : (
                <div className="grid gap-2.5 sm:grid-cols-2">
                  {s3List.map((storage) => (
                    <Link
                      key={storage.id}
                      to="/s3-storages/$storageId"
                      params={{ storageId: storage.id }}
                      className="group flex items-center gap-3 rounded-lg border border-line/70 bg-recessed/40 px-3.5 py-3 transition-colors hover:border-brand/45"
                    >
                      <span className="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg bg-emerald-500/15 text-emerald-600 dark:text-emerald-300">
                        <HardDrive className="h-4 w-4" />
                      </span>
                      <span className="min-w-0 flex-1">
                        <span className="flex items-center gap-2">
                          <span className="truncate text-[13px] font-semibold text-ink group-hover:text-brand">
                            {storage.name}
                          </span>
                          <StatusBadge status={storage.status} />
                        </span>
                        <span className="mt-0.5 block truncate font-mono text-[11px] text-muted">
                          {storage.engine === "garage" ? "Garage" : "SeaweedFS"} · S3 object storage
                        </span>
                      </span>
                      <ChevronRight className="h-4 w-4 shrink-0 text-faint transition-transform group-hover:translate-x-0.5 group-hover:text-ink" />
                    </Link>
                  ))}
                </div>
              )}
            </CardContent>
          </Card>

          <Card className="mt-4">
            <CardHeader>
              <CardTitle>Managed services</CardTitle>
              <span className="text-[11px] text-faint">
                {serviceList.length === 1 ? "1 service" : `${serviceList.length} services`}
              </span>
            </CardHeader>
            <CardContent className={serviceList.length === 0 ? "p-0" : "p-3 pt-3"}>
              {serviceList.length === 0 ? (
                <p className="px-4 py-6 text-center text-[12px] text-muted">
                  {isAdmin ? (
                    <>
                      No managed services yet -{" "}
                      <button className="font-medium text-brand hover:underline" onClick={() => setView("choose")}>
                        add a resource
                      </button>
                      .
                    </>
                  ) : (
                    "No managed services yet. An administrator can add one."
                  )}
                </p>
              ) : (
                <div className="grid gap-2.5 sm:grid-cols-2">
                  {serviceList.map((service) => {
                    const card = SERVICE_CARDS.find((item) => item.kind === service.kind);
                    return (
                      <Link
                        key={service.id}
                        to="/services/$serviceId"
                        params={{ serviceId: service.id }}
                        className="group flex items-center gap-3 rounded-lg border border-line/70 bg-recessed/40 px-3.5 py-3 transition-colors hover:border-brand/45"
                      >
                        <span
                          className={`flex h-8 w-8 shrink-0 items-center justify-center rounded-lg text-[11px] font-bold ${card?.iconClass ?? "bg-brand/15 text-brand"}`}
                        >
                          {card?.monogram ?? <Boxes className="h-4 w-4" />}
                        </span>
                        <span className="min-w-0 flex-1">
                          <span className="flex items-center gap-2">
                            <span className="truncate text-[13px] font-semibold text-ink group-hover:text-brand">
                              {service.name}
                            </span>
                            <StatusBadge status={service.status} />
                          </span>
                          <span className="mt-0.5 block truncate font-mono text-[11px] text-muted">
                            {card?.title ?? service.kind}
                            {service.endpointHost ? ` - ${service.endpointHost}` : ""}
                          </span>
                        </span>
                        <ChevronRight className="h-4 w-4 shrink-0 text-faint transition-transform group-hover:translate-x-0.5 group-hover:text-ink" />
                      </Link>
                    );
                  })}
                </div>
              )}
            </CardContent>
          </Card>
        </>
      ) : githubStep === "apps" ? (
        <>
          <button
            className="mb-2 inline-flex items-center gap-1 text-[11.5px] text-muted transition-colors hover:text-ink"
            onClick={() => setGithubStep(null)}
          >
            <ChevronLeft className="h-3.5 w-3.5" />
            Add resource
          </button>

          <PageHeader
            title="Choose GitHub App"
            description="Pick the GitHub App and account Meghify should use to reach your repositories."
            actions={
              <>
                <Button
                  variant="neutral"
                  onClick={() => syncInstallations.mutate()}
                  disabled={syncInstallations.isPending}
                  title="Refresh installations from GitHub"
                >
                  <RefreshCw
                    className={syncInstallations.isPending ? "h-4 w-4 animate-spin" : "h-4 w-4"}
                  />
                  Refresh
                </Button>
                <Button variant="primary" onClick={() => setNewAppOpen(true)}>
                  <Plus className="h-4 w-4" />
                  New GitHub App
                </Button>
              </>
            }
          />

          {githubApps.isLoading ? (
            <Card>
              <CardContent className="py-8 text-center text-[12px] text-muted">
                Loading GitHub Appsâ€¦
              </CardContent>
            </Card>
          ) : githubApps.isError ? (
            <Card>
              <CardContent className="py-8 text-center text-[12px] text-danger">
                {errorText(githubApps.error)}
              </CardContent>
            </Card>
          ) : (githubApps.data ?? []).length === 0 ? (
            <Card>
              <CardContent className="flex flex-col items-center gap-3 py-12 text-center">
                <span className="flex h-10 w-10 items-center justify-center rounded-xl border border-line/60 bg-recessed text-muted">
                  <Github className="h-5 w-5" />
                </span>
                <div>
                  <div className="text-[13.5px] font-semibold text-ink">No GitHub sources yet</div>
                  <p className="mx-auto mt-1 max-w-md text-[12px] leading-relaxed text-muted">
                    Create a GitHub App to deploy private repositories and redeploy automatically
                    when code is pushed. Meghify walks you through creating it on GitHub.
                  </p>
                </div>
                <Button variant="primary" onClick={() => setNewAppOpen(true)}>
                  <Plus className="h-4 w-4" />
                  New GitHub App
                </Button>
              </CardContent>
            </Card>
          ) : (
            <div className="space-y-3">
              {(githubApps.data ?? []).map((app) => {
                const attached = installationsFor(app.id);
                const installUrl =
                  app.configured && app.slug
                    ? `${gitHubWebBase(app)}/apps/${app.slug}/installations/new?state=${app.id}`
                    : "";
                return (
                  <Card key={app.id}>
                    <CardContent className="px-4 py-3">
                      <div className="flex flex-wrap items-center gap-3">
                        <span className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg border border-line/60 bg-recessed text-ink">
                          <Github className="h-4 w-4" />
                        </span>
                        <div className="min-w-0 flex-1">
                          <div className="flex flex-wrap items-center gap-2">
                            <span className="truncate text-[13px] font-semibold text-ink">{app.name}</span>
                            {app.configured ? (
                              <span className="rounded-full border border-ok/25 bg-ok/12 px-1.5 py-0.5 text-[10px] font-medium text-ok">
                                App ID {app.appId}
                              </span>
                            ) : (
                              <span className="rounded-full border border-warn/25 bg-warn/12 px-1.5 py-0.5 text-[10px] font-medium text-warn">
                                Setup incomplete
                              </span>
                            )}
                          </div>
                          <div className="mt-0.5 truncate font-mono text-[11px] text-muted">
                            {app.configured && app.slug
                              ? `${displayHost(gitHubWebBase(app))}/apps/${app.slug}`
                              : "Register the app with GitHub to finish"}
                          </div>
                        </div>
                        <div className="flex shrink-0 items-center gap-2">
                          {!app.configured ? (
                            <Link to="/sources/$appId" params={{ appId: app.id }}>
                              <Button variant="neutral" size="sm">
                                Finish setup
                                <ChevronRight className="h-3.5 w-3.5" />
                              </Button>
                            </Link>
                          ) : installUrl !== "" && attached.length === 0 ? (
                            <a href={installUrl} target="_blank" rel="noreferrer">
                              <Button variant="neutral" size="sm">
                                <ExternalLink className="h-3.5 w-3.5" />
                                Install on GitHub
                              </Button>
                            </a>
                          ) : null}
                        </div>
                      </div>

                      <div className="mt-2.5 border-t border-line/50 pt-2.5">
                        {githubInstallations.isLoading ? (
                          <p className="text-[11px] text-muted">Loading installationsâ€¦</p>
                        ) : githubInstallations.isError ? (
                          <p className="text-[11px] text-danger">
                            {errorText(githubInstallations.error)}
                          </p>
                        ) : attached.length === 0 ? (
                          <p className="text-[11px] text-muted">
                            {app.configured
                              ? installUrl !== ""
                                ? "Not installed on any account yet â€” press Install, grant access on GitHub, then Refresh."
                                : "Not installed on any account yet â€” open this source in Sources to install it."
                              : "Finish the setup to install it on your GitHub account."}
                          </p>
                        ) : (
                          <div className="space-y-1">
                            {attached.map((installation) => (
                              <button
                                key={installation.id}
                                className="flex w-full items-center gap-3 rounded-lg px-2 py-1.5 text-left transition-colors hover:bg-recessed"
                                onClick={() => {
                                  setGithubInstallation(installation);
                                  setRepoSearch("");
                                  setGithubStep("repos");
                                }}
                              >
                                <span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-full border border-line/70 bg-recessed text-[10px] font-semibold uppercase text-ink">
                                  {installation.accountLogin.slice(0, 1)}
                                </span>
                                <span className="min-w-0 flex-1">
                                  <span className="block truncate text-[12.5px] font-medium text-ink">
                                    {installation.accountLogin}
                                  </span>
                                  <span className="block truncate text-[11px] text-muted">
                                    {installation.accountType === "Organization"
                                      ? "Organization"
                                      : "User"}{" "}
                                    Â·{" "}
                                    {installation.repositorySelection === "all"
                                      ? "all repositories"
                                      : "selected repositories"}
                                  </span>
                                </span>
                                <span className="hidden shrink-0 text-[11px] text-faint sm:block">
                                  Choose a repository
                                </span>
                                <ChevronRight className="h-4 w-4 shrink-0 text-faint" />
                              </button>
                            ))}
                          </div>
                        )}
                      </div>
                    </CardContent>
                  </Card>
                );
              })}
            </div>
          )}
        </>
      ) : githubStep === "repos" ? (
        <>
          <button
            className="mb-2 inline-flex items-center gap-1 text-[11.5px] text-muted transition-colors hover:text-ink"
            onClick={() => setGithubStep("apps")}
          >
            <ChevronLeft className="h-3.5 w-3.5" />
            GitHub Apps
          </button>

          <PageHeader
            title="Choose repository"
            description={`Search repositories available through ${
              githubInstallation?.appName || githubInstallation?.accountLogin || "your GitHub App"
            }.`}
          />

          <div className="mb-3 flex flex-wrap items-center gap-2">
            <div className="relative min-w-56 flex-1">
              <Search className="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2 text-faint" />
              <Input
                value={repoSearch}
                onChange={(event) => setRepoSearch(event.target.value)}
                placeholder="Search repositories"
                className="pl-8"
                autoFocus
              />
            </div>
            <Button
              variant="ghost"
              size="sm"
              onClick={() => githubRepos.refetch()}
              disabled={githubRepos.isFetching}
              title="Reload the repository list from GitHub"
            >
              <RefreshCw
                className={githubRepos.isFetching ? "h-3.5 w-3.5 animate-spin" : "h-3.5 w-3.5"}
              />
            </Button>
          </div>

          <Card>
            <CardContent className="p-0">
              {githubRepos.isLoading ? (
                <p className="px-4 py-8 text-center text-[12px] text-muted">
                  Loading repositories from GitHubâ€¦
                </p>
              ) : githubRepos.isError ? (
                <p className="px-4 py-8 text-center text-[12px] text-danger">
                  {errorText(githubRepos.error)}
                </p>
              ) : filteredRepos.length === 0 ? (
                <p className="px-4 py-8 text-center text-[12px] text-muted">
                  {repoSearch.trim()
                    ? "No repository matches that search."
                    : "This installation cannot see any repositories."}
                </p>
              ) : (
                <div className="divide-y divide-line/45">
                  {filteredRepos.map((repo) => (
                    <button
                      key={repo.id}
                      className="flex w-full items-center gap-3 px-4 py-2.5 text-left transition-colors hover:bg-recessed/70"
                      onClick={() => selectGitHubRepository(repo)}
                    >
                      <Github className="h-4 w-4 shrink-0 text-muted" />
                      <span className="min-w-0 flex-1">
                        <span className="flex items-center gap-2">
                          <span className="truncate text-[13px] font-medium text-ink">
                            {repo.fullName}
                          </span>
                          {repo.private && (
                            <span className="rounded-full border border-warn/25 bg-warn/12 px-1.5 py-0.5 text-[10px] font-medium text-warn">
                              Private
                            </span>
                          )}
                          {repo.archived && (
                            <span className="rounded-full border border-line/60 bg-subtle px-1.5 py-0.5 text-[10px] text-muted">
                              Archived
                            </span>
                          )}
                        </span>
                        <span className="block truncate text-[11px] text-muted">
                          default branch {repo.defaultBranch || "main"}
                        </span>
                      </span>
                      <ChevronRight className="h-4 w-4 shrink-0 text-faint" />
                    </button>
                  ))}
                </div>
              )}
              {githubRepos.data &&
                githubRepos.data.totalCount > githubRepos.data.repositories.length && (
                  <p className="border-t border-line/50 px-4 py-2 text-[10.5px] text-faint">
                    Showing the first {githubRepos.data.repositories.length} of{" "}
                    {githubRepos.data.totalCount} repositories.
                  </p>
                )}
            </CardContent>
          </Card>
        </>
      ) : githubStep === "configure" ? (
        <>
          <button
            className="mb-2 inline-flex items-center gap-1 text-[11.5px] text-muted transition-colors hover:text-ink"
            onClick={() => {
              setAppSource(null);
              setGithubStep("repos");
            }}
          >
            <ChevronLeft className="h-3.5 w-3.5" />
            Choose repository
          </button>

          <PageHeader
            title="Build configuration"
            description="Choose the branch and build strategy for this application."
          />

          <div className="space-y-3">
            <Card>
              <CardHeader>
                <CardTitle>Repository</CardTitle>
              </CardHeader>
              <CardContent>
                <div className="flex flex-wrap items-center gap-3">
                  <span className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg border border-line/60 bg-recessed text-ink">
                    <Github className="h-4 w-4" />
                  </span>
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="truncate text-[13px] font-semibold text-ink">
                        {githubRepo?.fullName}
                      </span>
                      {githubRepo?.private && (
                        <span className="rounded-full border border-warn/25 bg-warn/12 px-1.5 py-0.5 text-[10px] font-medium text-warn">
                          Private
                        </span>
                      )}
                    </div>
                    <div className="mt-0.5 truncate font-mono text-[11px] text-muted">
                      {githubRepo?.cloneUrl}
                    </div>
                  </div>
                  <Button
                    variant="neutral"
                    size="sm"
                    onClick={() => {
                      setAppSource(null);
                      setGithubStep("repos");
                    }}
                  >
                    Change repository
                  </Button>
                </div>
              </CardContent>
            </Card>

            <Card>
              <CardHeader>
                <CardTitle>Build configuration</CardTitle>
                <Button
                  variant="primary"
                  size="sm"
                  disabled={!appValid || createApplication.isPending}
                  onClick={submitApplication}
                >
                  Create
                  <ChevronRight className="h-3.5 w-3.5" />
                </Button>
              </CardHeader>
              <CardContent className="space-y-3">
                <div className="grid gap-3 sm:grid-cols-2">
                  <div>
                    <Label htmlFor="gh-name">Name</Label>
                    <Input
                      id="gh-name"
                      value={appForm.name}
                      onChange={(event) => setAppForm({ ...appForm, name: event.target.value })}
                    />
                  </div>
                  <div>
                    <Label htmlFor="gh-branch">Branch</Label>
                    <Input
                      id="gh-branch"
                      value={appForm.branch}
                      onChange={(event) => setAppForm({ ...appForm, branch: event.target.value })}
                    />
                  </div>
                </div>

                <div className="grid gap-3 sm:grid-cols-2">
                  <div>
                    <Label htmlFor="gh-pack">Build pack</Label>
                    <Select
                      id="gh-pack"
                      value={appForm.buildPack}
                      onChange={(event) => setAppForm({ ...appForm, buildPack: event.target.value })}
                    >
                      {PACK_CHOICES.map((pack) => (
                        <option key={pack.value} value={pack.value}>
                          {pack.label}
                        </option>
                      ))}
                    </Select>
                  </div>
                  <div>
                    <Label htmlFor="gh-base">Base directory</Label>
                    <Input
                      id="gh-base"
                      value={appForm.baseDirectory}
                      onChange={(event) =>
                        setAppForm({ ...appForm, baseDirectory: event.target.value })
                      }
                      placeholder="/"
                    />
                  </div>
                </div>

                {appForm.buildPack === "dockerfile" && (
                  <div>
                    <Label htmlFor="gh-dockerfile">Dockerfile path</Label>
                    <Input
                      id="gh-dockerfile"
                      value={appForm.dockerfilePath}
                      onChange={(event) =>
                        setAppForm({ ...appForm, dockerfilePath: event.target.value })
                      }
                      placeholder="Dockerfile"
                    />
                  </div>
                )}

                <div className="grid gap-3 sm:grid-cols-2">
                  <div>
                    <Label htmlFor="gh-port">Container port</Label>
                    <Input
                      id="gh-port"
                      type="number"
                      value={appForm.port}
                      onChange={(event) =>
                        setAppForm({ ...appForm, port: Number(event.target.value) })
                      }
                    />
                  </div>
                  <div>
                    <Label htmlFor="gh-health">Health check path (optional)</Label>
                    <Input
                      id="gh-health"
                      value={appForm.healthCheck}
                      onChange={(event) =>
                        setAppForm({ ...appForm, healthCheck: event.target.value })
                      }
                      placeholder="/health"
                    />
                  </div>
                </div>

                <div>
                  <Label htmlFor="gh-node">Server</Label>
                  <Select
                    id="gh-node"
                    value={appForm.nodeId}
                    onChange={(event) => setAppForm({ ...appForm, nodeId: event.target.value })}
                  >
                    <option value="">This server</option>
                    {(nodes.data ?? [])
                      .filter((node) => node.id !== "local")
                      .map((node) => (
                        <option key={node.id} value={node.id}>
                          {node.name}
                          {node.address ? ` (${node.address})` : ""}
                        </option>
                      ))}
                  </Select>
                  <p className="mt-1 text-[10.5px] text-faint">
                    The server cannot be changed after the application is created.
                  </p>
                </div>

                <label className="flex items-center gap-2 border-t border-line/50 pt-3 text-[12px] text-muted">
                  <input
                    type="checkbox"
                    checked={autoDeploy}
                    onChange={(event) => setAutoDeploy(event.target.checked)}
                  />
                  Deploy automatically on every push to{" "}
                  <span className="font-mono text-ink">{appForm.branch || "main"}</span>
                </label>

                {createApplication.isError && (
                  <p className="text-[11px] text-danger">{errorText(createApplication.error)}</p>
                )}
              </CardContent>
            </Card>
          </div>
        </>
      ) : dbStep === "images" && dbEngine ? (
        <>
          <button
            className="mb-2 inline-flex items-center gap-1 text-[11.5px] text-muted transition-colors hover:text-ink"
            onClick={() => setDbStep("gallery")}
          >
            <ChevronLeft className="h-3.5 w-3.5" />
            Databases
          </button>

          <PageHeader
            title={`Select a ${dbEngine.title} image`}
            description={dbEngine.imageHint}
          />

          <div className="grid gap-3 sm:grid-cols-2">
            {dbEngine.images.map((variant) => (
              <button
                key={variant.image}
                type="button"
                onClick={() => {
                  setDbForm({
                    name: `${dbEngine.kind}-${randomToken(6)}`,
                    kind: dbEngine.kind,
                    image: variant.image,
                    description: "",
                    username: dbEngine.defaultUser,
                    password: generateDbPassword(),
                    initialDatabase: dbEngine.showInitialDb
                      ? `app_${randomToken(8)}`
                      : "",
                    initArgs: "",
                    hostAuthMethod: "",
                    nodeId: "",
                  });
                  setShowDbPassword(false);
                  setDbStep("details");
                }}
                className="rounded-xl border border-line/70 bg-recessed/35 p-4 text-left transition-colors hover:border-brand/45"
              >
                <span className="flex items-start justify-between gap-3">
                  <span className="flex flex-wrap items-center gap-2">
                    <span className="text-[13px] font-semibold text-ink">{variant.label}</span>
                    {variant.default && (
                      <span className="rounded-full border border-brand/25 bg-brand/12 px-2 py-0.5 text-[10px] font-medium text-brand">
                        Default
                      </span>
                    )}
                    {variant.note && (
                      <span className="text-[10px] font-medium text-amber-600 dark:text-amber-400">
                        {variant.note}
                      </span>
                    )}
                  </span>
                  <FileText className="h-4 w-4 shrink-0 text-faint" />
                </span>
                <span className="mt-1.5 block text-[11.5px] leading-relaxed text-muted">
                  {variant.description}
                </span>
              </button>
            ))}
          </div>
        </>
      ) : dbStep === "details" && dbEngine && dbForm ? (
        <>
          <button
            className="mb-2 inline-flex items-center gap-1 text-[11.5px] text-muted transition-colors hover:text-ink"
            onClick={() => setDbStep("images")}
          >
            <ChevronLeft className="h-3.5 w-3.5" />
            {dbEngine.title} images
          </button>

          <PageHeader
            title="Database details"
            description="A strong password and database name are generated for you — edit them, or regenerate the password, before creating."
          />

          <div className="space-y-4">
            <Card>
              <CardHeader>
                <CardTitle>General</CardTitle>
              </CardHeader>
              <CardContent className="space-y-3">
                <div className="grid gap-3 sm:grid-cols-2">
                  <div>
                    <Label htmlFor="db-name">Name *</Label>
                    <Input
                      id="db-name"
                      value={dbForm.name}
                      onChange={(event) => setDbForm({ ...dbForm, name: event.target.value })}
                      placeholder={`${dbForm.kind}-db`}
                      autoFocus
                    />
                  </div>
                  <div>
                    <Label htmlFor="db-description">Description</Label>
                    <Input
                      id="db-description"
                      value={dbForm.description}
                      onChange={(event) =>
                        setDbForm({ ...dbForm, description: event.target.value })
                      }
                      placeholder="Optional"
                    />
                  </div>
                </div>
                <div>
                  <div className="flex items-baseline justify-between gap-3">
                    <Label htmlFor="db-image">Image *</Label>
                    <button
                      type="button"
                      className="text-[11px] font-medium text-brand hover:underline"
                      onClick={() => setDbStep("images")}
                    >
                      Change image
                    </button>
                  </div>
                  <Input id="db-image" value={dbForm.image} readOnly className="font-mono text-[12px]" />
                </div>
                <div>
                  <Label htmlFor="db-node">Server</Label>
                  <Select
                    id="db-node"
                    value={dbForm.nodeId}
                    onChange={(event) => setDbForm({ ...dbForm, nodeId: event.target.value })}
                  >
                    <option value="">This server</option>
                    {(nodes.data ?? [])
                      .filter((node) => node.id !== "local")
                      .map((node) => (
                        <option key={node.id} value={node.id}>
                          {node.name}
                        </option>
                      ))}
                  </Select>
                </div>
              </CardContent>
            </Card>

            <Card>
              <CardHeader>
                <CardTitle>Credentials</CardTitle>
              </CardHeader>
              <CardContent className="space-y-3">
                <div className="grid gap-3 sm:grid-cols-2">
                  <div>
                    <Label htmlFor="db-username">Username</Label>
                    <Input
                      id="db-username"
                      value={dbForm.username}
                      onChange={(event) =>
                        setDbForm({ ...dbForm, username: event.target.value })
                      }
                      placeholder={dbEngine.defaultUser || "default user"}
                      autoComplete="off"
                      spellCheck={false}
                    />
                    <p className="mt-1 text-[10.5px] text-faint">
                      {dbEngine.kind === "mysql" || dbEngine.kind === "mariadb"
                        ? "A non-root user is created with this password; root keeps the same password."
                        : "Blank uses the image default user."}
                    </p>
                  </div>
                  <div>
                    <Label htmlFor="db-password">Password *</Label>
                    <div className="relative">
                      <Input
                        id="db-password"
                        type={showDbPassword ? "text" : "password"}
                        value={dbForm.password}
                        onChange={(event) =>
                          setDbForm({ ...dbForm, password: event.target.value })
                        }
                        placeholder="At least 8 characters"
                        autoComplete="new-password"
                        spellCheck={false}
                        className="pr-16 font-mono text-[12px]"
                      />
                      <div className="absolute top-1/2 right-1 flex -translate-y-1/2 items-center gap-0.5">
                        <button
                          type="button"
                          title="Generate password"
                          aria-label="Generate password"
                          className="rounded p-1 text-muted transition-colors hover:text-ink"
                          onClick={() => {
                            setDbForm({ ...dbForm, password: generateDbPassword() });
                            setShowDbPassword(true);
                          }}
                        >
                          <RefreshCw className="h-3.5 w-3.5" />
                        </button>
                        <button
                          type="button"
                          title={showDbPassword ? "Hide password" : "Show password"}
                          aria-label={showDbPassword ? "Hide password" : "Show password"}
                          className="rounded p-1 text-muted transition-colors hover:text-ink"
                          onClick={() => setShowDbPassword((show) => !show)}
                        >
                          {showDbPassword ? (
                            <EyeOff className="h-3.5 w-3.5" />
                          ) : (
                            <Eye className="h-3.5 w-3.5" />
                          )}
                        </button>
                      </div>
                    </div>
                    {dbForm.password !== "" && dbForm.password.length < 8 && (
                      <p className="mt-1 text-[10.5px] text-danger">
                        Use at least 8 characters.
                      </p>
                    )}
                  </div>
                </div>
                {dbEngine.showInitialDb && (
                  <div className="sm:w-1/2 sm:pr-1.5">
                    <Label htmlFor="db-initial-db">Initial database</Label>
                    <Input
                      id="db-initial-db"
                      value={dbForm.initialDatabase}
                      onChange={(event) =>
                        setDbForm({ ...dbForm, initialDatabase: event.target.value })
                      }
                      placeholder={dbEngine.defaultDb || "app"}
                      spellCheck={false}
                    />
                  </div>
                )}
              </CardContent>
            </Card>

            {dbEngine.kind === "postgres" && (
              <Card>
                <CardHeader>
                  <CardTitle>Initialization</CardTitle>
                </CardHeader>
                <CardContent className="space-y-3">
                  <div className="grid gap-3 sm:grid-cols-2">
                    <div>
                      <Label htmlFor="db-init-args">Initdb arguments</Label>
                      <Input
                        id="db-init-args"
                        value={dbForm.initArgs}
                        onChange={(event) =>
                          setDbForm({ ...dbForm, initArgs: event.target.value })
                        }
                        placeholder="Leave empty to use the image default."
                        spellCheck={false}
                        className="font-mono text-[12px]"
                      />
                    </div>
                    <div>
                      <Label htmlFor="db-host-auth">Host authentication method</Label>
                      <Select
                        id="db-host-auth"
                        value={dbForm.hostAuthMethod}
                        onChange={(event) =>
                          setDbForm({ ...dbForm, hostAuthMethod: event.target.value })
                        }
                      >
                        <option value="">Leave empty to use the image default.</option>
                        <option value="scram-sha-256">scram-sha-256</option>
                        <option value="md5">md5</option>
                        <option value="password">password</option>
                        <option value="trust">trust</option>
                      </Select>
                    </div>
                  </div>
                </CardContent>
              </Card>
            )}

            {environmentId === "" && (
              <p className="text-[11px] text-warn">
                This project has no environment yet â€” reload once one exists.
              </p>
            )}
            {createDatabase.isError && (
              <p className="text-[11px] text-danger">{errorText(createDatabase.error)}</p>
            )}

            <div className="flex justify-end gap-2">
              <Button variant="ghost" onClick={() => setDbStep("gallery")}>
                Cancel
              </Button>
              <Button
                variant="primary"
                disabled={
                  dbForm.name.trim() === "" ||
                  environmentId === "" ||
                  createDatabase.isPending ||
                  (dbForm.password !== "" && dbForm.password.length < 8)
                }
                onClick={() => {
                  setDbLogsOpen(true);
                  createDatabase.mutate({
                    name: dbForm.name.trim(),
                    kind: dbForm.kind,
                    image: dbForm.image,
                    description: dbForm.description.trim() || undefined,
                    username: dbForm.username.trim() || undefined,
                    password: dbForm.password || undefined,
                    initialDatabase: dbForm.initialDatabase.trim() || undefined,
                    initArgs: dbForm.initArgs.trim() || undefined,
                    hostAuthMethod: dbForm.hostAuthMethod || undefined,
                    environmentId,
                    nodeId: dbForm.nodeId,
                  });
                }}
              >
                {createDatabase.isPending ? "Creatingâ€¦" : "Create database"}
              </Button>
            </div>
          </div>
        </>
      ) : (
        <>
          <button
            className="mb-2 inline-flex items-center gap-1 text-[11.5px] text-muted transition-colors hover:text-ink"
            onClick={() => setView("resources")}
          >
            <ChevronLeft className="h-3.5 w-3.5" />
            {project.data?.name ?? "Project"}
          </button>

          <PageHeader
            title="Choose a resource"
            description="Deploy an application or provision a database, object storage or managed service in this environment."
          />

          <div className="mb-3 flex flex-wrap items-center gap-2">
            <div className="relative min-w-56 flex-1">
              <Search className="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2 text-faint" />
              <Input
                value={search}
                onChange={(event) => setSearch(event.target.value)}
                placeholder="Search resources"
                className="pl-8"
              />
            </div>
            <Select
              value={category}
              onChange={(event) => setCategory(event.target.value as Category)}
              className="w-44"
            >
              <option value="all">All categories</option>
              <option value="applications">Applications</option>
              <option value="databases">Databases</option>
              <option value="storage">Object storage (S3)</option>
              <option value="services">Managed services</option>
            </Select>
          </div>

          {(category === "all" || category === "applications") && filteredSources.length > 0 && (
            <Card className="mb-4">
              <CardHeader>
                <CardTitle>Applications</CardTitle>
                <span className="text-[11px] text-faint">
                  Deploy from a repository or an image
                </span>
              </CardHeader>
              <CardContent>
                <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
                  {filteredSources.map((source) => (
                    <div
                      key={source.kind}
                      className="flex flex-col rounded-xl border border-line/70 bg-recessed/35 p-3.5 transition-colors hover:border-brand/45"
                    >
                      <div className="flex items-center gap-2.5">
                        <span
                          className={`flex h-8 w-8 shrink-0 items-center justify-center rounded-lg ${source.iconClass}`}
                        >
                          {source.icon}
                        </span>
                        <div className="min-w-0">
                          <div className="truncate text-[13px] font-semibold text-ink">
                            {source.title}
                          </div>
                          <div className="text-[10px] font-medium tracking-wider text-faint uppercase">
                            {source.tag}
                          </div>
                        </div>
                      </div>
                      <p className="mt-3 flex-1 text-[11.5px] leading-relaxed text-muted">
                        {source.description}
                      </p>
                      <div className="mt-3 flex justify-end border-t border-line/45 pt-3">
                        <Button
                          variant="primary"
                          size="sm"
                          onClick={() => {
                            if (source.kind === "github") {
                              beginGitHubFlow();
                            } else {
                              openApplication(source.kind);
                            }
                          }}
                          title={environmentId === "" ? "No environment available yet" : undefined}
                        >
                          Deploy
                          <ChevronRight className="h-3.5 w-3.5" />
                        </Button>
                      </div>
                    </div>
                  ))}
                </div>
              </CardContent>
            </Card>
          )}

          {(category === "all" || category === "databases") && filteredDatabases.length > 0 && (
            <Card>
              <CardHeader>
                <CardTitle>Databases</CardTitle>
                <span className="text-[11px] text-faint">
                  One-click managed services with generated credentials
                </span>
              </CardHeader>
              <CardContent>
                <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
                  {filteredDatabases.map((card) => (
                    <div
                      key={card.kind}
                      className="flex flex-col rounded-xl border border-line/70 bg-recessed/35 p-3.5 transition-colors hover:border-brand/45"
                    >
                      <div className="flex items-center gap-2.5">
                        <span
                          className={`flex h-8 w-8 shrink-0 items-center justify-center rounded-lg text-[12px] font-bold ${card.iconClass}`}
                        >
                          {card.monogram}
                        </span>
                        <div className="truncate text-[13px] font-semibold text-ink">
                          {card.title}
                        </div>
                      </div>
                      <p className="mt-3 flex-1 text-[11.5px] leading-relaxed text-muted">
                        {card.description}
                      </p>
                      <div className="mt-3 flex items-center justify-between border-t border-line/45 pt-3">
                        <span className="flex items-center gap-2 text-faint">
                          <FileText className="h-3.5 w-3.5" />
                          <DatabaseIcon className="h-3.5 w-3.5" />
                        </span>
                        <Button
                          variant="primary"
                          size="sm"
                          onClick={() => {
                            setCredentials(null);
                            setDbEngineKind(card.kind);
                            setDbStep("images");
                          }}
                        >
                          Configure
                          <ArrowRight className="h-3.5 w-3.5" />
                        </Button>
                      </div>
                    </div>
                  ))}
                </div>
              </CardContent>
            </Card>
          )}

          {(category === "all" || category === "storage") && filteredS3Engines.length > 0 && (
            <Card className="mt-4">
              <CardHeader>
                <CardTitle>Object storage (S3)</CardTitle>
                <span className="text-[11px] text-faint">
                  One-click S3 buckets for uploads and files in this environment
                </span>
              </CardHeader>
              <CardContent>
                <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
                  {filteredS3Engines.map((card) => (
                    <div
                      key={card.engine}
                      className="flex flex-col rounded-xl border border-line/70 bg-recessed/35 p-3.5 transition-colors hover:border-brand/45"
                    >
                      <div className="flex items-center gap-2.5">
                        <span
                          className={`flex h-8 w-8 shrink-0 items-center justify-center rounded-lg text-[12px] font-bold ${card.iconClass}`}
                        >
                          {card.monogram}
                        </span>
                        <div className="truncate text-[13px] font-semibold text-ink">
                          {card.title}
                        </div>
                      </div>
                      <p className="mt-3 flex-1 text-[11.5px] leading-relaxed text-muted">
                        {card.description}
                      </p>
                      <div className="mt-3 flex items-center justify-between border-t border-line/45 pt-3">
                        <span className="flex items-center gap-2 text-faint">
                          <HardDrive className="h-3.5 w-3.5" />
                          <FileText className="h-3.5 w-3.5" />
                        </span>
                        <Button
                          variant="primary"
                          size="sm"
                          onClick={() =>
                            setS3Form({
                              engine: card.engine,
                              name: `${card.engine}-storage`,
                              nodeId: "",
                              endpointHost: "",
                            })
                          }
                          title={environmentId === "" ? "No environment available yet" : undefined}
                        >
                          Configure
                          <ArrowRight className="h-3.5 w-3.5" />
                        </Button>
                      </div>
                    </div>
                  ))}
                </div>
              </CardContent>
            </Card>
          )}

          {(category === "all" || category === "services") && filteredServiceCards.length > 0 && (
            <Card className="mt-4">
              <CardHeader>
                <CardTitle>Managed services</CardTitle>
                <span className="text-[11px] text-faint">
                  One-click Appwrite and Supabase stacks with generated credentials and public URLs
                </span>
              </CardHeader>
              <CardContent>
                <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
                  {filteredServiceCards.map((card) => (
                    <div
                      key={card.kind}
                      className="flex flex-col rounded-xl border border-line/70 bg-recessed/35 p-3.5 transition-colors hover:border-brand/45"
                    >
                      <div className="flex items-center gap-2.5">
                        <span
                          className={`flex h-8 w-8 shrink-0 items-center justify-center rounded-lg text-[12px] font-bold ${card.iconClass}`}
                        >
                          {card.monogram}
                        </span>
                        <div className="truncate text-[13px] font-semibold text-ink">{card.title}</div>
                      </div>
                      <p className="mt-3 flex-1 text-[11.5px] leading-relaxed text-muted">
                        {card.description}
                      </p>
                      <div className="mt-3 flex items-center justify-between border-t border-line/45 pt-3">
                        <span className="flex items-center gap-2 text-faint">
                          <Boxes className="h-3.5 w-3.5" />
                          <FileText className="h-3.5 w-3.5" />
                        </span>
                        <Button
                          variant="primary"
                          size="sm"
                          onClick={() =>
                            setServiceForm({
                              kind: card.kind,
                              name: card.kind,
                              nodeId: "",
                              endpointHost: "",
                              description: "",
                            })
                          }
                          title={environmentId === "" ? "No environment available yet" : undefined}
                        >
                          Configure
                          <ArrowRight className="h-3.5 w-3.5" />
                        </Button>
                      </div>
                    </div>
                  ))}
                </div>
              </CardContent>
            </Card>
          )}
        </>
      )}

      <Modal
        open={serviceForm !== null}
        onClose={() => setServiceForm(null)}
        title={`Configure ${serviceForm?.kind === "supabase" ? "Supabase" : "Appwrite"}`}
        description="Meghify generates the stack definition, config files and credentials, then deploys it in the background. The public URL and credentials appear on the service page."
        footer={
          <>
            <Button variant="ghost" onClick={() => setServiceForm(null)} disabled={createManagedService.isPending}>
              Cancel
            </Button>
            <Button
              variant="primary"
              disabled={
                !serviceForm ||
                serviceForm.name.trim() === "" ||
                environmentId === "" ||
                createManagedService.isPending
              }
              onClick={() =>
                serviceForm &&
                createManagedService.mutate({
                  environmentId,
                  kind: serviceForm.kind,
                  name: serviceForm.name.trim(),
                  nodeId: serviceForm.nodeId,
                  endpointHost: serviceForm.endpointHost.trim(),
                  description: serviceForm.description.trim(),
                })
              }
            >
              {createManagedService.isPending ? "Deploying?" : "Deploy service"}
            </Button>
          </>
        }
      >
        {serviceForm && (
          <div className="space-y-3">
            <div>
              <Label htmlFor="service-name">Name</Label>
              <Input
                id="service-name"
                value={serviceForm.name}
                onChange={(event) => setServiceForm({ ...serviceForm, name: event.target.value })}
                placeholder={serviceForm.kind}
                autoFocus
              />
            </div>
            <div>
              <Label htmlFor="service-description">Description</Label>
              <Input
                id="service-description"
                value={serviceForm.description}
                onChange={(event) =>
                  setServiceForm({ ...serviceForm, description: event.target.value })
                }
                placeholder="Optional"
              />
            </div>
            <div>
              <Label htmlFor="service-endpoint-host">Public hostname (optional)</Label>
              <Input
                id="service-endpoint-host"
                value={serviceForm.endpointHost}
                onChange={(event) =>
                  setServiceForm({ ...serviceForm, endpointHost: event.target.value })
                }
                placeholder="auto-generated (panel domain or sslip.io)"
                className="font-mono"
                spellCheck={false}
              />
              <p className="mt-1 text-[11px] text-faint">
                Leave empty to auto-generate a hostname from the panel domain or the server&apos;s
                public IP via sslip.io. You can edit it later on the service page.
              </p>
            </div>
            <div>
              <Label htmlFor="service-node">Server</Label>
              <Select
                id="service-node"
                value={serviceForm.nodeId}
                onChange={(event) => setServiceForm({ ...serviceForm, nodeId: event.target.value })}
              >
                <option value="">This server</option>
                {(nodes.data ?? [])
                  .filter((node) => node.id !== "local")
                  .map((node) => (
                    <option key={node.id} value={node.id}>
                      {node.name}
                      {node.address ? ` (${node.address})` : ""}
                    </option>
                  ))}
              </Select>
              <p className="mt-1 text-[10.5px] text-faint">
                The server cannot be changed after deployment. Appwrite and Supabase run several
                containers and require Docker socket access for their bundled components.
              </p>
            </div>
            {createManagedService.isError && (
              <p className="text-[11px] text-danger">{errorText(createManagedService.error)}</p>
            )}
          </div>
        )}
      </Modal>

      <Modal
        open={s3Form !== null}
        onClose={() => setS3Form(null)}
        title={s3Form?.engine === "garage" ? "Configure Garage S3 storage" : "Configure SeaweedFS S3 storage"}
        description="Configure this S3-compatible storage, then deploy. Buckets and access keys come next on its detail page."
        footer={
          <>
            <Button variant="ghost" onClick={() => setS3Form(null)} disabled={createS3Storage.isPending}>
              Cancel
            </Button>
            <Button
              variant="primary"
              disabled={
                !s3Form || s3Form.name.trim() === "" || environmentId === "" || createS3Storage.isPending
              }
              onClick={() =>
                s3Form &&
                createS3Storage.mutate({
                  environmentId,
                  name: s3Form.name.trim(),
                  engine: s3Form.engine,
                  nodeId: s3Form.nodeId,
                  endpointHost: s3Form.endpointHost.trim(),
                })
              }
            >
              {createS3Storage.isPending ? "Deploying…" : "Deploy storage"}
            </Button>
          </>
        }
      >
        {s3Form && (
          <div className="space-y-3">
            <div>
              <Label htmlFor="s3-name">Name</Label>
              <Input
                id="s3-name"
                value={s3Form.name}
                onChange={(event) => setS3Form({ ...s3Form, name: event.target.value })}
                placeholder="uploads-storage"
              />
            </div>
            <div>
              <Label htmlFor="s3-endpoint-host">Public endpoint host (optional)</Label>
              <Input
                id="s3-endpoint-host"
                value={s3Form.endpointHost}
                onChange={(event) => setS3Form({ ...s3Form, endpointHost: event.target.value })}
                placeholder="auto-generated (panel domain or sslip.io)"
                className="font-mono"
                spellCheck={false}
              />
              <p className="mt-1 text-[11px] text-faint">
                Leave empty to auto-generate a public hostname from the panel domain or the
                server&apos;s public IP via sslip.io. You can edit it later on the Configure page.
              </p>
            </div>
            <div>
              <Label htmlFor="s3-node">Server</Label>
              <Select
                id="s3-node"
                value={s3Form.nodeId}
                onChange={(event) => setS3Form({ ...s3Form, nodeId: event.target.value })}
              >
                <option value="">This server</option>
                {(nodes.data ?? [])
                  .filter((node) => node.id !== "local")
                  .map((node) => (
                    <option key={node.id} value={node.id}>
                      {node.name}
                      {node.address ? ` (${node.address})` : ""}
                    </option>
                  ))}
              </Select>
              <p className="mt-1 text-[10.5px] text-faint">
                The server cannot be changed after deployment. Applications on the same server use
                the fast internal endpoint automatically.
              </p>
            </div>
            {createS3Storage.isError && (
              <p className="text-[11px] text-danger">{errorText(createS3Storage.error)}</p>
            )}
          </div>
        )}
      </Modal>

      <Modal
        open={appSource !== null && !(appSource === "github" && githubStep !== null)}
        onClose={() => setAppSource(null)}
        title={sourceMeta ? `Deploy ${sourceMeta.title}` : "Deploy an application"}
        description={sourceMeta?.description}
        footer={
          <>
            <Button variant="ghost" onClick={() => setAppSource(null)}>
              Cancel
            </Button>
            <Button variant="primary" disabled={!appValid || createApplication.isPending} onClick={submitApplication}>
              Create
            </Button>
          </>
        }
      >
        <div className="space-y-3">
          <div>
            <Label htmlFor="app-name">Name</Label>
            <Input
              id="app-name"
              value={appForm.name}
              onChange={(event) => setAppForm({ ...appForm, name: event.target.value })}
              placeholder="api"
              autoFocus
            />
          </div>

          {(appSource === "git" || appSource === "dockerfile") && (
            <>
              <div>
                <Label htmlFor="app-repo">
                  {appSource === "git" ? "Repository URL" : "Repository URL (holding the Dockerfile)"}
                </Label>
                <Input
                  id="app-repo"
                  value={appForm.repository}
                  onChange={(event) => setAppForm({ ...appForm, repository: event.target.value })}
                  placeholder="https://github.com/acme/api.git"
                />
              </div>
              <div className="grid grid-cols-2 gap-3">
                <div>
                  <Label htmlFor="app-branch">Branch</Label>
                  <Input
                    id="app-branch"
                    value={appForm.branch}
                    onChange={(event) => setAppForm({ ...appForm, branch: event.target.value })}
                  />
                </div>
                {appSource === "git" ? (
                  <div>
                    <Label htmlFor="app-pack">Build pack</Label>
                    <Select
                      id="app-pack"
                      value={appForm.buildPack}
                      onChange={(event) => setAppForm({ ...appForm, buildPack: event.target.value })}
                    >
                      {PACK_CHOICES.map((pack) => (
                        <option key={pack.value} value={pack.value}>
                          {pack.label}
                        </option>
                      ))}
                    </Select>
                  </div>
                ) : (
                  <div>
                    <Label htmlFor="app-dockerfile">Dockerfile path</Label>
                    <Input
                      id="app-dockerfile"
                      value={appForm.dockerfilePath}
                      onChange={(event) =>
                        setAppForm({ ...appForm, dockerfilePath: event.target.value })
                      }
                      placeholder="Dockerfile"
                    />
                  </div>
                )}
              </div>
              {appSource === "git" && appForm.buildPack === "dockerfile" && (
                <div>
                  <Label htmlFor="app-dockerfile-git">Dockerfile path</Label>
                  <Input
                    id="app-dockerfile-git"
                    value={appForm.dockerfilePath}
                    onChange={(event) =>
                      setAppForm({ ...appForm, dockerfilePath: event.target.value })
                    }
                    placeholder="Dockerfile"
                  />
                </div>
              )}
            </>
          )}

          {appSource === "compose" && (
            <div>
              <Label htmlFor="app-compose">Compose definition</Label>
              <Textarea
                id="app-compose"
                rows={9}
                value={appForm.compose}
                onChange={(event) => setAppForm({ ...appForm, compose: event.target.value })}
                placeholder={COMPOSE_PLACEHOLDER}
              />
            </div>
          )}

          {appSource === "image" && (
            <div>
              <Label htmlFor="app-image">Image reference</Label>
              <Input
                id="app-image"
                value={appForm.repository}
                onChange={(event) => setAppForm({ ...appForm, repository: event.target.value })}
                placeholder="nginx:alpine"
              />
            </div>
          )}

          <div className="grid grid-cols-2 gap-3">
            <div>
              <Label htmlFor="app-port">Container port</Label>
              <Input
                id="app-port"
                type="number"
                value={appForm.port}
                onChange={(event) => setAppForm({ ...appForm, port: Number(event.target.value) })}
              />
            </div>
            <div>
              <Label htmlFor="app-health">Health check path (optional)</Label>
              <Input
                id="app-health"
                value={appForm.healthCheck}
                onChange={(event) => setAppForm({ ...appForm, healthCheck: event.target.value })}
                placeholder="/health"
              />
            </div>
          </div>

          <div>
            <Label htmlFor="app-node">Server</Label>
            <Select
              id="app-node"
              value={appForm.nodeId}
              onChange={(event) => setAppForm({ ...appForm, nodeId: event.target.value })}
            >
              <option value="">This server</option>
              {(nodes.data ?? [])
                .filter((node) => node.id !== "local")
                .map((node) => (
                  <option key={node.id} value={node.id}>
                    {node.name}
                    {node.address ? ` (${node.address})` : ""}
                  </option>
                ))}
            </Select>
          </div>

          {environmentId === "" && (
            <p className="text-[11px] text-warn">
              This project has no environment yet â€” reload once one exists.
            </p>
          )}
          {createApplication.isError && (
            <p className="text-[11px] text-danger">{errorText(createApplication.error)}</p>
          )}
        </div>
      </Modal>

      <DatabaseStartupLogsModal
        databaseId={null}
        open={dbLogsOpen}
        onClose={() => setDbLogsOpen(false)}
      />

      <Modal
        open={credentials !== null}
        onClose={closeCredentials}
        title="Database created"
        footer={
          <Button variant="primary" onClick={closeCredentials}>
            Done
          </Button>
        }
      >
        {credentials && (
          <div className="space-y-3">
            <p className="text-[12px] text-muted">
              Store these credentials now â€” the password is not shown again. They are already
              attached to this database&apos;s environment variables for linked apps.
            </p>
            <div className="space-y-2 rounded-lg border border-line/70 bg-recessed p-3 font-mono text-[12px] text-ink">
              <div className="flex justify-between gap-4">
                <span className="shrink-0 text-muted">user</span>
                <span className="select-all">{credentials.user || "default"}</span>
              </div>
              <div className="flex justify-between gap-4">
                <span className="shrink-0 text-muted">password</span>
                <span className="break-all select-all">{credentials.password}</span>
              </div>
              <div className="flex justify-between gap-4">
                <span className="shrink-0 text-muted">port</span>
                <span>{credentials.port}</span>
              </div>
              {credentials.initialDatabase && (
                <div className="flex justify-between gap-4">
                  <span className="shrink-0 text-muted">database</span>
                  <span className="select-all">{credentials.initialDatabase}</span>
                </div>
              )}
              {credentials.image && (
                <div className="flex justify-between gap-4">
                  <span className="shrink-0 text-muted">image</span>
                  <span className="break-all select-all">{credentials.image}</span>
                </div>
              )}
              {credentials.internalUrl && (
                <div className="flex justify-between gap-4">
                  <span className="shrink-0 text-muted">internal URL</span>
                  <span className="break-all select-all">{credentials.internalUrl}</span>
                </div>
              )}
              {credentials.externalUrl && (
                <div className="flex justify-between gap-4">
                  <span className="shrink-0 text-muted">external URL</span>
                  <span className="break-all select-all">{credentials.externalUrl}</span>
                </div>
              )}
            </div>
          </div>
        )}
      </Modal>

      <Modal
        open={deleteOpen}
        onClose={() => setDeleteOpen(false)}
        title="Delete project"
        description="This permanently deletes the project and everything inside it — all applications, databases, containers, volumes and data. This cannot be undone."
        footer={
          <>
            <Button variant="ghost" onClick={() => setDeleteOpen(false)} disabled={deleteProject.isPending}>
              Cancel
            </Button>
            <Button
              variant="danger"
              disabled={
                confirmDeleteName.trim() !== (project.data?.name ?? "") ||
                deleteProject.isPending
              }
              onClick={() => deleteProject.mutate()}
            >
              {deleteProject.isPending ? "Deleting…" : "Delete project"}
            </Button>
          </>
        }
      >
        <div className="space-y-2">
          <p className="text-[12px] text-muted">
            This project contains {projectAppCount} application
            {projectAppCount === 1 ? "" : "s"} and {projectDbCount} database
            {projectDbCount === 1 ? "" : "s"}. Type{" "}
            <span className="font-medium text-ink">{project.data?.name}</span> to confirm.
          </p>
          <Input
            value={confirmDeleteName}
            onChange={(event) => setConfirmDeleteName(event.target.value)}
            placeholder={project.data?.name ?? ""}
            autoComplete="off"
            spellCheck={false}
          />
        </div>
      </Modal>

      <GitHubAppDialog open={newAppOpen} onClose={() => setNewAppOpen(false)} />
    </>
  );
}

export const Route = createFileRoute("/projects/$projectId")({
  component: ProjectDetailPage,
});
