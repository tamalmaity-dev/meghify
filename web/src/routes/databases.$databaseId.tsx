import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams } from "@tanstack/react-router";
import {
  Activity,
  ChevronLeft,
  ChevronRight,
  Copy,
  Eye,
  EyeOff,
  FileText,
  FolderOpen,
  Gauge,
  HardDrive,
  History,
  Minus,
  Play,
  Plus,
  RefreshCw,
  ScrollText,
  Settings,
  ShieldAlert,
  Square,
  TerminalSquare,
  Trash2,
  TriangleAlert,
} from "lucide-react";
import { toast } from "sonner";
import { cn } from "@/lib/utils";
import { api, ApiError } from "@/lib/api";
import { PageHeader } from "@/components/app-shell";
import { DatabaseStartupLogsModal } from "@/components/database-startup-logs";
import { ContainerMetrics } from "@/components/container-metrics";
import { ContainerFiles } from "@/components/container-files";
import {
  DatabaseDeploymentLogs,
  DatabasePersistentStorage,
} from "@/components/database-panels";
import { RuntimeLogs } from "@/components/runtime-logs";
import { XTerminal } from "@/components/terminal";
import { ResourceLimitsEditor } from "@/components/resource-limits";
import { DATABASE_CARDS } from "@/routes/projects.$projectId";
import { useSession } from "@/lib/session";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import { Input, Label, Select } from "@/components/ui/input";
import { DestructiveDeleteDialog } from "@/components/ui/modal";
import { StatusBadge } from "@/components/ui/badge";
import type { Database, DatabaseCredentials } from "@/lib/types";
import { createFileRoute } from "@tanstack/react-router";

const errorText = (error: unknown) => (error instanceof Error ? error.message : String(error));

const SECTIONS = [
  { key: "general", label: "General", icon: Settings },
  { key: "terminal", label: "Terminal", icon: TerminalSquare },
  { key: "files", label: "Files", icon: FolderOpen },
  { key: "storage", label: "Persistent storage", icon: HardDrive },
  { key: "deploymentLogs", label: "Deployment logs", icon: History },
  { key: "runtimeLogs", label: "Runtime logs", icon: FileText },
  { key: "metrics", label: "Metrics", icon: Activity },
  { key: "limits", label: "Resource limits", icon: Gauge },
  { key: "danger", label: "Danger zone", icon: ShieldAlert },
] as const;

type Section = (typeof SECTIONS)[number]["key"];

interface DbForm {
  name: string;
  description: string;
  image: string;
  username: string;
  password: string;
  initialDatabase: string;
  initArgs: string;
  hostAuthMethod: string;
  sslEnabled: boolean;
  sslMode: string;
  publicPort: string;
}

async function copyText(label: string, value: string) {
  try {
    await navigator.clipboard.writeText(value);
    toast.success(`${label} copied`);
  } catch {
    toast.error("Clipboard is unavailable on this origin.");
  }
}

/**
 * Database detail page: editable details, credentials (admin-only, with the
 * keep-in-sync warning), connection access and lifecycle actions. Image and
 * public-port changes follow the server rules: image only while stopped,
 * port changes recreate the container with its data volume kept.
 */
export function DatabaseDetailPage() {
  const { databaseId } = useParams({ from: "/databases/$databaseId" });
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { user } = useSession();
  const isAdmin = user?.role === "admin";

  const [form, setForm] = useState<DbForm | null>(null);
  const [showPassword, setShowPassword] = useState(false);
  const [showInternal, setShowInternal] = useState(false);
  const [showExternal, setShowExternal] = useState(false);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [logsOpen, setLogsOpen] = useState(false);
  const [section, setSection] = useState<Section>("general");
  const [filesStartDir, setFilesStartDir] = useState("/");

  const db = useQuery({
    queryKey: ["databases", databaseId],
    queryFn: () => api.get<Database>(`/databases/${databaseId}`),
  });
  const creds = useQuery({
    queryKey: ["database-credentials", databaseId],
    queryFn: () => api.get<DatabaseCredentials>(`/databases/${databaseId}/credentials`),
    enabled: isAdmin && db.data !== undefined,
  });

  const database = db.data;
  const engine = DATABASE_CARDS.find((card) => card.kind === database?.kind);
  const running = database?.status === "running";

  useEffect(() => {
    if (database && form === null) {
      const fallbackImage =
        engine?.images.find((image) => image.default)?.image ??
        `${database.kind}:${database.version}`;
      setForm({
        name: database.name,
        description: database.description ?? "",
        image: database.image || fallbackImage,
        username: "",
        password: "",
        initialDatabase: "",
        initArgs: "",
        hostAuthMethod: "",
        sslEnabled: false,
        sslMode: "require",
        publicPort: database.publicPort ? String(database.publicPort) : "",
      });
    }
  }, [database, engine, form]);

  useEffect(() => {
    if (creds.data && form !== null && form.username === "" && form.password === "") {
      setForm({
        ...form,
        username: creds.data.user,
        password: creds.data.password,
        initialDatabase: creds.data.initialDatabase,
        initArgs: creds.data.initArgs,
        hostAuthMethod: creds.data.hostAuthMethod,
        sslEnabled: creds.data.sslEnabled,
        sslMode: creds.data.sslMode || "require",
      });
    }
    // Load credentials exactly once, when they first arrive.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [creds.data]);

  const invalidateDb = async () => {
    await queryClient.invalidateQueries({ queryKey: ["databases", databaseId] });
    await queryClient.invalidateQueries({ queryKey: ["databases"] });
    await queryClient.invalidateQueries({ queryKey: ["database-credentials", databaseId] });
  };

  const save = useMutation({
    mutationFn: (body: Record<string, unknown>) => api.put<Database>(`/databases/${databaseId}`, body),
    onSuccess: async () => {
      toast.success("Database updated");
      await invalidateDb();
    },
    onError: (error) =>
      toast.error(error instanceof ApiError ? error.message : "Could not save the database"),
  });

  const action = useMutation({
    mutationFn: (name: "start" | "stop" | "restart") =>
      api.post<{ status: string }>(`/databases/${databaseId}/${name}`),
    onSuccess: async () => {
      await invalidateDb();
    },
    onError: (error) =>
      toast.error(error instanceof ApiError ? error.message : "Action failed"),
  });

  const remove = useMutation({
    mutationFn: () => api.delete(`/databases/${databaseId}`),
    onSuccess: async () => {
      toast.success("Database deleted");
      await queryClient.invalidateQueries({ queryKey: ["databases"] });
      navigate({ to: "/databases" });
    },
    onError: (error) =>
      toast.error(error instanceof ApiError ? error.message : "Could not delete the database"),
  });

  if (db.isLoading || db.isError || !database || !form) {
    return (
      <Card>
        <CardContent className="py-8 text-center text-[12px] text-muted">
          {db.isError ? errorText(db.error) : "Loading database…"}
        </CardContent>
      </Card>
    );
  }

  const engineTitle = engine?.title ?? database.kind;
  const loadedPassword = creds.data?.password ?? "";
  const dirty =
    form.name !== database.name ||
    form.description !== (database.description ?? "") ||
    form.image !== (database.image || form.image) ||
    (form.publicPort === "" ? 0 : Number(form.publicPort)) !== database.publicPort ||
    (creds.data !== undefined &&
      (form.username !== creds.data.user ||
        form.initialDatabase !== creds.data.initialDatabase ||
        form.initArgs !== creds.data.initArgs ||
        form.hostAuthMethod !== creds.data.hostAuthMethod ||
        form.sslEnabled !== creds.data.sslEnabled ||
        form.sslMode !== (creds.data.sslMode || "require") ||
        (form.password.trim() !== "" && form.password !== loadedPassword)));

  const publicPortNum = Number(form.publicPort) || 0;
  const isPrivate = publicPortNum === 0;
  const stepPort = (delta: number) => {
    const next = Math.max(0, publicPortNum + delta);
    setForm({ ...form, publicPort: next === 0 ? "" : String(next) });
  };

  const runAction = (name: "start" | "stop" | "restart") => {
    setLogsOpen(true);
    action.mutate(name);
  };

  const submitSave = () => {
    const port = form.publicPort.trim() === "" ? 0 : Number(form.publicPort);
    save.mutate({
      name: form.name.trim(),
      description: form.description,
      image: form.image,
      username: form.username,
      password: form.password && form.password !== loadedPassword ? form.password : undefined,
      initialDatabase: form.initialDatabase,
      initArgs: form.initArgs,
      hostAuthMethod: form.hostAuthMethod,
      sslEnabled: form.sslEnabled,
      sslMode: form.sslMode,
      publicPort: Number.isFinite(port) ? port : 0,
    });
  };

  const internalUrl = creds.data?.internalUrl ?? "";

  return (
    <>
      {database.projectId ? (
        <nav
          aria-label="Breadcrumb"
          className="mb-2 flex flex-wrap items-center gap-1 text-[11.5px] text-muted"
        >
          <Link to="/projects" className="transition-colors hover:text-ink">
            Projects
          </Link>
          <ChevronRight className="h-3 w-3 text-faint" />
          <Link
            to="/projects/$projectId"
            params={{ projectId: database.projectId }}
            className="transition-colors hover:text-ink"
          >
            {database.projectName ?? "Project"}
          </Link>
          <ChevronRight className="h-3 w-3 text-faint" />
          <span>{database.environmentName ?? "Environment"}</span>
          <ChevronRight className="h-3 w-3 text-faint" />
          <span className="text-ink">{database.name}</span>
        </nav>
      ) : (
        <Link
          to="/databases"
          className="mb-2 inline-flex items-center gap-1 text-[11.5px] text-muted transition-colors hover:text-ink"
        >
          <ChevronLeft className="h-3.5 w-3.5" />
          All databases
        </Link>
      )}

      <PageHeader
        title={database.name}
        description={database.image || `${database.kind} ${database.version}`}
        actions={
          <div className="flex items-center gap-2">
            <StatusBadge status={database.status} />
            <Button variant="neutral" size="sm" onClick={() => setLogsOpen(true)}>
              <ScrollText className="h-3.5 w-3.5" /> Startup logs
            </Button>
            {running ? (
              <>
                <Button
                  variant="primary"
                  size="sm"
                  disabled={!isAdmin || action.isPending}
                  onClick={() => runAction("restart")}
                >
                  <RefreshCw className="h-3.5 w-3.5" /> Restart
                </Button>
                <Button
                  variant="neutral"
                  size="sm"
                  disabled={!isAdmin || action.isPending}
                  onClick={() => runAction("stop")}
                >
                  <Square className="h-3.5 w-3.5" /> Stop
                </Button>
              </>
            ) : (
              <Button
                variant="primary"
                size="sm"
                disabled={
                  !isAdmin || action.isPending || database.status === "deploying"
                }
                onClick={() => runAction("start")}
              >
                <Play className="h-3.5 w-3.5" /> Start
              </Button>
            )}
          </div>
        }
      />

      {!isAdmin && (
        <p className="mb-4 rounded-lg border border-line/70 bg-recessed/45 px-3 py-2 text-[11.5px] text-muted">
          Members can view this database. Editing details and viewing credentials requires an
          administrator.
        </p>
      )}

      <div className="grid gap-4 lg:grid-cols-[210px_minmax(0,1fr)]">
        <nav className="flex gap-1 overflow-x-auto pb-1 lg:flex-col lg:overflow-visible lg:pb-0">
          {SECTIONS.map((item) => {
            const Icon = item.icon;
            const activeTab = section === item.key;
            return (
              <button
                key={item.key}
                onClick={() => setSection(item.key)}
                className={cn(
                  "flex h-8.5 items-center gap-2 rounded-lg px-2.5 text-left text-[12.5px] whitespace-nowrap transition-colors cursor-pointer",
                  activeTab
                    ? item.key === "danger"
                      ? "bg-danger/12 font-medium text-danger"
                      : "bg-brand/12 font-medium text-brand"
                    : "text-muted hover:bg-recessed hover:text-ink",
                  item.key === "danger" && !activeTab && "text-danger/80 hover:bg-danger/8 hover:text-danger",
                )}
              >
                <Icon className="h-3.5 w-3.5 shrink-0" />
                {item.label}
              </button>
            );
          })}
        </nav>

        <div className="min-w-0 space-y-4">
          {section === "general" && (
            <>
        <Card>
          <CardHeader>
            <CardTitle>Database details</CardTitle>
          </CardHeader>
          <CardContent className="space-y-3">
            <div className="grid gap-3 sm:grid-cols-2">
              <div>
                <Label htmlFor="db-name">Name *</Label>
                <Input
                  id="db-name"
                  value={form.name}
                  disabled={!isAdmin}
                  onChange={(event) => setForm({ ...form, name: event.target.value })}
                />
              </div>
              <div>
                <Label htmlFor="db-description">Description</Label>
                <Input
                  id="db-description"
                  value={form.description}
                  disabled={!isAdmin}
                  onChange={(event) => setForm({ ...form, description: event.target.value })}
                  placeholder="Optional"
                />
              </div>
            </div>
            <div>
              <Label htmlFor="db-image">Image *</Label>
              <Select
                id="db-image"
                value={form.image}
                disabled={!isAdmin || running}
                onChange={(event) => setForm({ ...form, image: event.target.value })}
              >
                {(engine?.images ?? [{ label: form.image, image: form.image, description: "" }]).map(
                  (variant) => (
                    <option key={variant.image} value={variant.image}>
                      {variant.image}
                    </option>
                  ),
                )}
              </Select>
              {running && (
                <p className="mt-1 text-[10.5px] text-faint">
                  Stop the database to change its image. The data volume is kept.
                </p>
              )}
            </div>
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle>Credentials</CardTitle>
          </CardHeader>
          <CardContent className="space-y-3">
            <p className="flex items-start gap-1.5 rounded-lg border border-amber-500/25 bg-amber-500/10 px-3 py-2 text-[11.5px] leading-relaxed text-amber-700 dark:text-amber-300">
              <TriangleAlert className="mt-0.5 h-3.5 w-3.5 shrink-0" />
              <span>
                <span className="font-semibold">Keep credentials synchronized.</span> Changing
                values here does not update {engineTitle} itself. Update the password inside the
                database first, then synchronize it here so recreates and backups keep working.
              </span>
            </p>
            <div className="grid gap-3 sm:grid-cols-2">
              <div>
                <Label htmlFor="db-username">Username</Label>
                <Input
                  id="db-username"
                  value={form.username}
                  disabled={!isAdmin}
                  placeholder={isAdmin ? "Loading…" : "Administrators only"}
                  autoComplete="off"
                  spellCheck={false}
                  onChange={(event) => setForm({ ...form, username: event.target.value })}
                />
              </div>
              <div>
                <Label htmlFor="db-password">Password *</Label>
                <div className="relative">
                  <Input
                    id="db-password"
                    type={showPassword ? "text" : "password"}
                    value={form.password}
                    disabled={!isAdmin}
                    placeholder={isAdmin ? "••••••••" : "Administrators only"}
                    autoComplete="new-password"
                    spellCheck={false}
                    className="pr-9 font-mono text-[12px]"
                    onChange={(event) => setForm({ ...form, password: event.target.value })}
                  />
                  <button
                    type="button"
                    title={showPassword ? "Hide password" : "Show password"}
                    aria-label={showPassword ? "Hide password" : "Show password"}
                    className="absolute top-1/2 right-1.5 -translate-y-1/2 rounded p-1 text-muted transition-colors hover:text-ink"
                    onClick={() => setShowPassword((show) => !show)}
                  >
                    {showPassword ? <EyeOff className="h-3.5 w-3.5" /> : <Eye className="h-3.5 w-3.5" />}
                  </button>
                </div>
                <p className="mt-1 text-[10.5px] text-faint">
                  Blank keeps the current password.
                </p>
              </div>
            </div>
            {engine?.showInitialDb && (
              <div className="sm:w-1/2 sm:pr-1.5">
                <Label htmlFor="db-initial-db">Initial database</Label>
                <Input
                  id="db-initial-db"
                  value={form.initialDatabase}
                  disabled={!isAdmin}
                  autoComplete="off"
                  spellCheck={false}
                  onChange={(event) =>
                    setForm({ ...form, initialDatabase: event.target.value })
                  }
                />
              </div>
            )}
          </CardContent>
        </Card>

        {database.kind === "postgres" && (
          <Card>
            <CardHeader>
              <CardTitle>Initialization</CardTitle>
            </CardHeader>
            <CardContent className="grid gap-3 sm:grid-cols-2">
              <div>
                <Label htmlFor="db-init-args">Initdb arguments</Label>
                <Input
                  id="db-init-args"
                  value={form.initArgs}
                  disabled={!isAdmin}
                  placeholder="Leave empty to use the image default."
                  spellCheck={false}
                  className="font-mono text-[12px]"
                  onChange={(event) => setForm({ ...form, initArgs: event.target.value })}
                />
              </div>
              <div>
                <Label htmlFor="db-host-auth">Host authentication method</Label>
                <Select
                  id="db-host-auth"
                  value={form.hostAuthMethod}
                  disabled={!isAdmin}
                  onChange={(event) => setForm({ ...form, hostAuthMethod: event.target.value })}
                >
                  <option value="">Leave empty to use the image default.</option>
                  <option value="scram-sha-256">scram-sha-256</option>
                  <option value="md5">md5</option>
                  <option value="password">password</option>
                  <option value="trust">trust</option>
                </Select>
              </div>
            </CardContent>
          </Card>
        )}

        <Card>
          <CardHeader>
            <CardTitle>Access</CardTitle>
          </CardHeader>
          <CardContent className="space-y-4">
            <div>
              <p className="text-[12px] font-medium text-ink">Connection</p>
              <Label htmlFor="db-internal-url">{engineTitle} URL (internal)</Label>
              {isAdmin ? (
                <div className="relative">
                  <Input
                    id="db-internal-url"
                    type={showInternal ? "text" : "password"}
                    value={internalUrl}
                    readOnly
                    spellCheck={false}
                    className="pr-16 font-mono text-[12px]"
                  />
                  <div className="absolute top-1/2 right-1 flex -translate-y-1/2 items-center gap-0.5">
                    <button
                      type="button"
                      title="Copy URL"
                      aria-label="Copy URL"
                      className="rounded p-1 text-muted transition-colors hover:text-ink"
                      onClick={() => copyText("Internal URL", internalUrl)}
                    >
                      <Copy className="h-3.5 w-3.5" />
                    </button>
                    <button
                      type="button"
                      title={showInternal ? "Hide URL" : "Show URL"}
                      aria-label={showInternal ? "Hide URL" : "Show URL"}
                      className="rounded p-1 text-muted transition-colors hover:text-ink"
                      onClick={() => setShowInternal((show) => !show)}
                    >
                      {showInternal ? <EyeOff className="h-3.5 w-3.5" /> : <Eye className="h-3.5 w-3.5" />}
                    </button>
                  </div>
                </div>
              ) : (
                <p className="text-[11.5px] text-muted">
                  Only administrators can view connection credentials.
                </p>
              )}
              {creds.data?.externalUrl ? (
                <div className="mt-3">
                  <Label htmlFor="db-external-url">{engineTitle} URL (external)</Label>
                  <div className="relative">
                    <Input
                      id="db-external-url"
                      type={showExternal ? "text" : "password"}
                      value={creds.data.externalUrl}
                      readOnly
                      spellCheck={false}
                      className="pr-16 font-mono text-[12px]"
                    />
                    <div className="absolute top-1/2 right-1 flex -translate-y-1/2 items-center gap-0.5">
                      <button
                        type="button"
                        title="Copy URL"
                        aria-label="Copy external URL"
                        className="rounded p-1 text-muted transition-colors hover:text-ink"
                        onClick={() => copyText("External URL", creds.data?.externalUrl ?? "")}
                      >
                        <Copy className="h-3.5 w-3.5" />
                      </button>
                      <button
                        type="button"
                        title={showExternal ? "Hide URL" : "Show URL"}
                        aria-label={showExternal ? "Hide external URL" : "Show external URL"}
                        className="rounded p-1 text-muted transition-colors hover:text-ink"
                        onClick={() => setShowExternal((show) => !show)}
                      >
                        {showExternal ? <EyeOff className="h-3.5 w-3.5" /> : <Eye className="h-3.5 w-3.5" />}
                      </button>
                    </div>
                  </div>
                </div>
              ) : null}
            </div>

            <div>
              <p className="text-[12px] font-medium text-ink">SSL configuration</p>
              <p className="mt-0.5 text-[10.5px] text-faint">
                Encryption settings can only be changed while the database is stopped.
              </p>
              <div className="mt-2 grid gap-3 sm:grid-cols-2">
                <div>
                  <Label htmlFor="db-ssl">SSL</Label>
                  <Select
                    id="db-ssl"
                    value={form.sslEnabled ? "enabled" : "disabled"}
                    disabled={!isAdmin || running}
                    onChange={(event) =>
                      setForm({ ...form, sslEnabled: event.target.value === "enabled" })
                    }
                  >
                    <option value="disabled">Disabled</option>
                    <option value="enabled">Enabled</option>
                  </Select>
                </div>
                <div>
                  <Label htmlFor="db-ssl-mode">SSL mode</Label>
                  <Select
                    id="db-ssl-mode"
                    value={form.sslMode}
                    disabled={!isAdmin || running || !form.sslEnabled}
                    onChange={(event) => setForm({ ...form, sslMode: event.target.value })}
                  >
                    <option value="require">require (secure)</option>
                    <option value="prefer">prefer</option>
                    <option value="verify-ca">verify-ca</option>
                    <option value="verify-full">verify-full</option>
                  </Select>
                </div>
              </div>
            </div>

            <div>
              <p className="text-[12px] font-medium text-ink">Public access</p>
              <div className="mt-2 grid gap-3 sm:grid-cols-2">
                <div>
                  <Label htmlFor="db-access">Access</Label>
                  <Select
                    id="db-access"
                    value={isPrivate ? "private" : "public"}
                    disabled={!isAdmin}
                    onChange={(event) => {
                      if (event.target.value === "private") {
                        setForm({ ...form, publicPort: "" });
                      } else if (isPrivate) {
                        setForm({ ...form, publicPort: String(engine?.port ?? 5432) });
                      }
                    }}
                  >
                    <option value="private">Private</option>
                    <option value="public">Public</option>
                  </Select>
                </div>
                <div>
                  <Label htmlFor="db-public-port">Public port</Label>
                  <div className="relative">
                    <Input
                      id="db-public-port"
                      type="number"
                      min={0}
                      max={65535}
                      value={form.publicPort}
                      disabled={!isAdmin || isPrivate}
                      placeholder={String(engine?.port ?? "")}
                      className="pr-14"
                      onChange={(event) =>
                        setForm({ ...form, publicPort: event.target.value })
                      }
                    />
                    <div className="absolute top-1/2 right-1 flex -translate-y-1/2 items-center gap-0.5">
                      <button
                        type="button"
                        aria-label="Decrease public port"
                        disabled={!isAdmin || isPrivate}
                        className="rounded p-1 text-muted transition-colors hover:text-ink disabled:opacity-40"
                        onClick={() => stepPort(-1)}
                      >
                        <Minus className="h-3.5 w-3.5" />
                      </button>
                      <button
                        type="button"
                        aria-label="Increase public port"
                        disabled={!isAdmin || isPrivate}
                        className="rounded p-1 text-muted transition-colors hover:text-ink disabled:opacity-40"
                        onClick={() => stepPort(1)}
                      >
                        <Plus className="h-3.5 w-3.5" />
                      </button>
                    </div>
                  </div>
                </div>
              </div>
              <div className="mt-3 sm:w-1/2 sm:pr-1.5">
                <Label htmlFor="db-port-mappings">Port mappings</Label>
                <Input
                  id="db-port-mappings"
                  value={isPrivate ? "" : `${publicPortNum}:${engine?.port ?? ""}`}
                  readOnly
                  placeholder="Private — internal only"
                  className="font-mono text-[12px]"
                />
                <p className="mt-1 text-[10.5px] text-faint">
                  Databases connect directly to the published port — there is no proxy hop.
                  Changing the port recreates the container; its data volume is kept.
                </p>
              </div>
            </div>
          </CardContent>
        </Card>

        <div className="flex justify-end">
          <Button loading={save.isPending}
            variant="primary"
            disabled={!isAdmin || !dirty || save.isPending || form.name.trim() === ""}
            onClick={submitSave}
          >
            {save.isPending ? "Saving…" : "Save changes"}
          </Button>
        </div>

            </>
          )}

          {section === "terminal" && (
            <Card>
              <CardHeader>
                <CardTitle>Terminal</CardTitle>
                <span className="text-[11px] text-faint">
                  {database.status === "running"
                    ? "shell inside the running container"
                    : "container is not running"}
                </span>
              </CardHeader>
              <CardContent className="p-0">
                {database.status === "running" ? (
                  <div className="h-[26rem] overflow-hidden">
                    <XTerminal
                      url={`${
                        window.location.protocol === "https:" ? "wss" : "ws"
                      }://${window.location.host}/api/databases/${databaseId}/terminal`}
                      className="h-full"
                      title={database.name}
                      subtitle="database container shell"
                      banner="\r\nConnected to database container.\r\n"
                    />
                  </div>
                ) : (
                  <p className="px-4 py-10 text-center text-[12px] text-muted">
                    The container is not running — start the database to open a shell.
                  </p>
                )}
              </CardContent>
            </Card>
          )}

          {section === "files" && (
            <ContainerFiles
              key={`${databaseId}-${filesStartDir}`}
              basePath={`/databases/${databaseId}`}
              readOnly={!isAdmin}
              initialDir={filesStartDir}
            />
          )}

          {section === "storage" && (
            <DatabasePersistentStorage
              databaseId={databaseId}
              readOnly={!isAdmin}
              onBrowseFiles={(destination) => {
                setFilesStartDir(destination);
                setSection("files");
              }}
            />
          )}

          {section === "deploymentLogs" && (
            <DatabaseDeploymentLogs databaseId={databaseId} />
          )}

          {section === "runtimeLogs" && (
            <RuntimeLogs
              logsPath={`/api/databases/${databaseId}/logs`}
              running={database.status === "running"}
              downloadName={`database-${databaseId.slice(0, 8)}-runtime.log`}
              notRunningLabel="container is not running — showing its last output"
            />
          )}

          {section === "metrics" && (
            <ContainerMetrics endpoint={`/databases/${databaseId}/metrics`} />
          )}

          {section === "limits" && (
            <ResourceLimitsEditor
              includePrimaryLimits
              initial={{
                cpuLimit: database.cpuLimit,
                memoryLimitBytes: database.memoryLimitBytes,
                cpuShares: database.cpuShares,
                cpusetCpus: database.cpusetCpus,
                memoryReservationBytes: database.memoryReservationBytes,
                memorySwapBytes: database.memorySwapBytes,
                swappiness: database.swappiness,
              }}
              note="Saved values are pushed to the running container live (best effort) and apply on every recreate."
              onSave={async (values) => {
                await api.put(`/databases/${databaseId}`, values);
                toast.success("Resource limits saved");
                await queryClient.invalidateQueries({ queryKey: ["databases", databaseId] });
              }}
            />
          )}

          {section === "danger" && (
        <Card className="border-danger/25">
          <CardHeader>
            <CardTitle className="text-danger">Danger zone</CardTitle>
          </CardHeader>
          <CardContent className="flex flex-wrap items-center justify-between gap-3">
            <p className="text-[12px] text-muted">
              Permanently deletes this database, its container and its data volume. This cannot be
              undone.
            </p>
            <Button
              variant="danger"
              disabled={!isAdmin || remove.isPending}
              onClick={() => setConfirmDelete(true)}
            >
              <Trash2 className="h-3.5 w-3.5" /> Delete database
            </Button>
          </CardContent>
        </Card>
          )}
        </div>
      </div>

      <DatabaseStartupLogsModal
        databaseId={databaseId}
        open={logsOpen}
        onClose={() => setLogsOpen(false)}
      />

      <DestructiveDeleteDialog
        open={confirmDelete}
        onClose={() => setConfirmDelete(false)}
        onConfirm={() => remove.mutate()}
        title="Delete database?"
        resourceName={database.name}
        resourceLabel="Database name"
        baseAction="Permanently delete this database container and its configuration."
        options={[
          {
            key: "volumes",
            label: "Permanently delete all data volumes associated with this database.",
            defaultChecked: true,
            whenChecked: "Permanently delete all data volumes associated with this database.",
          },
          {
            key: "cleanup",
            label: "Run Docker Cleanup (remove unused images and builder cache).",
            defaultChecked: true,
            whenChecked: "Run Docker Cleanup (remove unused images and builder cache).",
          },
        ]}
        loading={remove.isPending}
      />
    </>
  );
}

export const Route = createFileRoute("/databases/$databaseId")({
  component: DatabaseDetailPage,
});
