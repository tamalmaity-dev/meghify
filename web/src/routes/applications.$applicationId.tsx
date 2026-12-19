import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams } from "@tanstack/react-router";
import {
  Activity,
  Box,
  ChevronDown,
  Copy,
  Cpu,
  Download,
  File,
  FileSymlink,
  FileText,
  Folder,
  FolderOpen,
  Github,
  Globe,
  HardDrive,
  History,
  KeyRound,
  Network,
  Pencil,
  Play,
  Plus,
  RefreshCw,
  RotateCcw,
  Scissors,
  ScrollText,
  Search,
  Settings,
  ShieldAlert,
  ShieldCheck,
  Square,
  Terminal,
  Trash2,
  TriangleAlert,
} from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { toast } from "sonner";
import { api, formatDate, streamEvents } from "@/lib/api";
import { useSession } from "@/lib/session";
import { PageHeader } from "@/components/app-shell";
import { XTerminal } from "@/components/terminal";
import { ApplicationResourceGuardCard } from "@/components/resource-guard";
import { EnvPanel } from "@/components/env-panel";
import { ContainerMetrics } from "@/components/container-metrics";
import { ResourceLimitsEditor, type ResourceLimitValues } from "@/components/resource-limits";
import { ContainerFiles } from "@/components/container-files";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import { Input, Label, Select, Textarea } from "@/components/ui/input";
import { Modal } from "@/components/ui/modal";
import { StatusBadge } from "@/components/ui/badge";
import { Table, TableToolbar, Td, Th, Tr } from "@/components/ui/table";
import { cn } from "@/lib/utils";
import { BUILD_PACKS } from "@/lib/types";
import type {
  Application,
  Deployment,
  Domain,
  DomainCertificate,
  EnvVar,
  Node as ServerNode,
  ResourceGuardEvent,
  Volume,
} from "@/lib/types";
import { createFileRoute } from "@tanstack/react-router";

const SECTIONS = [
  { key: "general", label: "General", icon: Settings },
  { key: "terminal", label: "Terminal", icon: Terminal },
  { key: "files", label: "Files", icon: FolderOpen },
  { key: "domains", label: "Domains", icon: Globe },
  { key: "environment", label: "Environment", icon: KeyRound },
  { key: "volumes", label: "Persistent storage", icon: HardDrive },
  { key: "networking", label: "Networking", icon: Network },
  { key: "runtime", label: "Runtime", icon: Cpu },
  { key: "logs", label: "Deployment logs", icon: ScrollText },
  { key: "runtimeLogs", label: "Runtime logs", icon: FileText },
  { key: "deployments", label: "Deployments", icon: History },
  { key: "metrics", label: "Metrics", icon: Activity },
  { key: "danger", label: "Danger zone", icon: ShieldAlert },
] as const;

type Section = (typeof SECTIONS)[number]["key"];

const errorText = (error: unknown) => (error instanceof Error ? error.message : String(error));

/** Mirrors the deploy pipeline's container and network slugifier. */
function sanitizeName(name: string): string {
  let out = "";
  for (const char of name.trim().toLowerCase()) {
    out += /[a-z0-9_-]/.test(char) ? char : "-";
  }
  out = out.replace(/^-+|-+$/g, "");
  return out || "app";
}

// Engine names are built from the immutable application id on the backend, so
// renames never orphan a container and equal display names cannot collide.
const containerName = (app: Application) => `meghify-app-${sanitizeName(app.id)}`;
const networkName = (app: Application) => `meghify-net-${sanitizeName(app.id)}`;

export function ApplicationDetailPage() {
  const { applicationId } = useParams({ from: "/applications/$applicationId" });
  const queryClient = useQueryClient();
  const { user } = useSession();
  const isAdmin = user?.role === "admin";
  // Members can inspect the runtime and operate deployments, but editing the
  // build, domains, environment, volumes or networking is an admin action.
  const memberSections: Section[] = [
    "general",
    "volumes",
    "logs",
    "runtimeLogs",
    "deployments",
    "metrics",
  ];
  const sections = SECTIONS.filter(
    (item) => isAdmin || memberSections.includes(item.key),
  );
  const [section, setSection] = useState<Section>("general");
  // Set when a history row is picked; cleared when the section changes to Logs
  // through the nav, which then falls back to the latest deployment.
  const [pickedDeployment, setPickedDeployment] = useState<string>();

  const app = useQuery({
    queryKey: ["applications", applicationId],
    queryFn: () => api.get<Application>(`/applications/${applicationId}`),
  });
  const deployments = useQuery({
    queryKey: ["deployments", applicationId],
    queryFn: () => api.get<Deployment[]>(`/applications/${applicationId}/deployments`),
    refetchInterval: (query) =>
      query.state.data?.some((d) => ["queued", "building", "pushing", "deploying"].includes(d.status))
        ? 2000
        : false,
  });
  const nodes = useQuery({
    queryKey: ["nodes"],
    queryFn: () => api.get<ServerNode[]>("/nodes"),
  });
  const domains = useQuery({
    queryKey: ["domains", applicationId],
    queryFn: () => api.get<Domain[]>(`/applications/${applicationId}/domains`),
  });
  const envVars = useQuery({
    queryKey: ["env", applicationId],
    queryFn: () => api.get<EnvVar[]>(`/applications/${applicationId}/env`),
  });
  const volumes = useQuery({
    queryKey: ["volumes", applicationId],
    queryFn: () => api.get<Volume[]>(`/applications/${applicationId}/volumes`),
  });
  const guardEvents = useQuery({
    queryKey: ["resource-guard", "events", applicationId, "latest"],
    queryFn: () => api.get<ResourceGuardEvent[]>(
      `/resource-guard/events?applicationId=${encodeURIComponent(applicationId)}&limit=1`,
    ),
    enabled: isAdmin,
    refetchInterval: 20_000,
  });

  // The guard writes an application event when it notifies, throttles or
  // stops a container. Keep the page in sync even when it was already open.
  useEffect(() => {
    if (!isAdmin) return;
    const controller = new AbortController();
    (async () => {
      try {
        for await (const event of streamEvents(
          `/api/stream?channel=application:${applicationId}&replay=0`,
          controller.signal,
        )) {
          if (event.event !== "resource_guard") continue;
          const action = String(event.action ?? "notify");
          const message = String(event.message ?? "Resource protection acted on this application");
          toast.warning(`Resource guard: ${message}`);
          if (action === "stop") {
            queryClient.invalidateQueries({ queryKey: ["applications", applicationId] });
          }
          queryClient.invalidateQueries({
            queryKey: ["resource-guard", "events", applicationId, "latest"],
          });
        }
      } catch {
        // Abort on unmount is expected; the stream helper reconnects on
        // transient network failures by itself.
      }
    })();
    return () => controller.abort();
  }, [applicationId, isAdmin, queryClient]);

  const deploy = useMutation({
    mutationFn: (options: { noCache: boolean }) =>
      api.post<Deployment>(`/applications/${applicationId}/deploy`, options),
    onSuccess: (_created, options) => {
      toast.success(options.noCache ? "Redeploy without cache queued" : "Deployment queued");
      queryClient.invalidateQueries({ queryKey: ["deployments", applicationId] });
      queryClient.invalidateQueries({ queryKey: ["applications", applicationId] });
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const runAction = (path: string) => async () => {
    await api.post(path);
    queryClient.invalidateQueries({ queryKey: ["applications", applicationId] });
  };

  const active = deployments.data?.find((d) =>
    ["queued", "building", "pushing", "deploying"].includes(d.status),
  );
  const latest = deployments.data?.[0];
  const application = app.data;

  // Only the deployment list is polled while a build runs. Its terminal
  // transition also updates the application row (status and image tag), so
  // refresh that separately. Without this the header keeps showing the idle
  // status and empty image it cached when the deployment was queued.
  useEffect(() => {
    if (!latest || isDeploymentInFlight(latest.status)) return;
    void queryClient.invalidateQueries({ queryKey: ["applications", applicationId] });
  }, [latest?.id, latest?.status, applicationId, queryClient]);

  const watched =
    (pickedDeployment && deployments.data?.find((d) => d.id === pickedDeployment)) || latest;
  const serverName = application?.nodeId
    ? (nodes.data?.find((node) => node.id === application.nodeId)?.name ?? "remote")
    : "localhost";
  // The automatic sslip.io domain is plain HTTP, so the header link follows
  // the domain's TLS setting rather than assuming HTTPS.
  const primaryDomain = domains.data?.find((domain) => domain.host === application?.fqdn);
  const fqdnScheme = primaryDomain && !primaryDomain.tlsEnabled ? "http" : "https";
  const guardStop = guardEvents.data?.[0];
  const guardStopRecent = Boolean(
    guardStop &&
      guardStop.action === "stop" &&
      application?.status === "stopped" &&
      Date.now() - new Date(guardStop.createdAt).getTime() < 24 * 60 * 60 * 1000,
  );

  const openLogs = (deploymentID: string) => {
    setPickedDeployment(deploymentID);
    setSection("logs");
  };

  return (
    <>
      <PageHeader
        title={application?.name ?? "Application"}
        description={application?.gitRepository || "Image deployment"}
        actions={
          <>
            {isAdmin && (
              <Button
                variant="ghost"
                size="icon"
                onClick={() => setSection("terminal")}
                disabled={application?.status !== "running"}
                title="Open terminal"
              >
                <Terminal className="h-4 w-4" />
              </Button>
            )}
            <ActionsMenu
              deployPending={deploy.isPending}
              busy={Boolean(active)}
              onRedeploy={() => deploy.mutate({ noCache: false })}
              onRedeployNoCache={() => deploy.mutate({ noCache: true })}
              onRestart={runAction(`/applications/${applicationId}/restart`)}
              onStop={runAction(`/applications/${applicationId}/stop`)}
            />
            <Button
              variant="primary"
              onClick={() => deploy.mutate({ noCache: false })}
              disabled={deploy.isPending || Boolean(active)}
            >
              <Play className="h-4 w-4" />
              {latest ? "Redeploy" : "Deploy"}
            </Button>
          </>
        }
      />

      <div className="mb-4 flex flex-wrap items-center gap-3">
        {application && <StatusBadge status={application.status} />}
        <span className="font-mono text-[12px] text-muted">
          {application?.imageTag || "no image yet"}
        </span>
        {application && (
          <DomainLinks
            app={application}
            domains={domains.data ?? []}
            fallbackScheme={fqdnScheme}
            onManage={isAdmin ? () => setSection("domains") : undefined}
          />
        )}
        {active && <span className="text-[11px] font-medium text-warn">{active.status}…</span>}
      </div>

      {guardStopRecent && guardStop && (
        <div className="mb-4 flex items-start gap-2 rounded-lg border border-warn/25 bg-warn/10 px-3 py-2 text-[11.5px] leading-relaxed text-warn">
          <TriangleAlert className="mt-0.5 h-3.5 w-3.5 shrink-0" />
          <span>
            <strong className="font-semibold">Stopped by Resource Guard.</strong> {guardStop.message}{" "}
            Start the application again only after fixing the resource usage, or turn protection
            off from Runtime.
          </span>
        </div>
      )}

      <div className="grid gap-4 lg:grid-cols-[210px_minmax(0,1fr)]">
        <nav className="flex gap-1 overflow-x-auto pb-1 lg:flex-col lg:overflow-visible lg:pb-0">
          {sections.map((item) => {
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

        <div className="min-w-0">
          {section === "general" &&
            (application ? (
              <div className="space-y-3">
                <ApplicationDetailsCard
                  app={application}
                  applicationId={applicationId}
                  readOnly={!isAdmin}
                />
                {isAdmin && application.repositoryFullName && (
                  <GitHubCard app={application} applicationId={applicationId} />
                )}
                <AccessCard
                  app={application}
                  domains={domains.data ?? []}
                  canEdit={isAdmin}
                  onManageDomains={() => setSection("domains")}
                  onEditNetworking={() => setSection("networking")}
                />
                <BuildDeployCard app={application} applicationId={applicationId} canEdit={isAdmin} />
                <div className="grid gap-3 lg:grid-cols-2">
                  <BuildCard app={application} />
                  <LatestDeploymentCard latest={latest} />
                </div>
              </div>
            ) : (
              <Card>
                <CardContent className="py-8 text-center text-[12px] text-muted">
                  Loading application…
                </CardContent>
              </Card>
            ))}

          {section === "terminal" && (
            <Card className="overflow-hidden">
              <CardHeader>
                <CardTitle>Terminal</CardTitle>
                <span className="text-[11px] text-faint">
                  {application?.status === "running"
                    ? "shell inside the running container"
                    : "container is not running"}
                </span>
              </CardHeader>
              <CardContent className="p-0">
                {application?.status === "running" ? (
                  <div className="h-[26rem] overflow-hidden">
                    <XTerminal
                      url={`${
                        window.location.protocol === "https:" ? "wss" : "ws"
                      }://${window.location.host}/api/applications/${applicationId}/terminal`}
                      className="h-full"
                      title={application?.name ?? "Application"}
                      subtitle="container shell"
                      banner="\r\nConnected to container.\r\n"
                    />
                  </div>
                ) : (
                  <p className="px-4 py-10 text-center text-[12px] text-muted">
                    The container is not running — deploy the application to open a shell.
                  </p>
                )}
              </CardContent>
            </Card>
          )}

          {section === "files" && application && (
            <ContainerFiles
              basePath={`/applications/${applicationId}`}
              readOnly={!isAdmin}
            />
          )}

          {section === "networking" && application && (
            <NetworkingCard app={application} applicationId={applicationId} />
          )}

          {section === "runtime" && application && (
            <div className="space-y-3">
              <RuntimeCard app={application} applicationId={applicationId} />
              <ResourceLimitsEditor
                initial={{
                  cpuLimit: application.cpuLimit,
                  memoryLimitBytes: application.memoryLimit,
                  cpuShares: application.cpuShares,
                  cpusetCpus: application.cpusetCpus,
                  memoryReservationBytes: application.memoryReservationBytes,
                  memorySwapBytes: application.memorySwapBytes,
                  swappiness: application.swappiness,
                }}
                note="Advanced Docker constraints. Applies from the next deploy; use Apply limits on the Runtime card to push CPU/memory to the running container now."
                onSave={async (values: ResourceLimitValues) => {
                  await api.put<Application>(
                    `/applications/${applicationId}`,
                    applicationPayload(application, {
                      cpuShares: values.cpuShares,
                      cpusetCpus: values.cpusetCpus,
                      memoryReservationBytes: values.memoryReservationBytes,
                      memorySwapBytes: values.memorySwapBytes,
                      swappiness: values.swappiness,
                    }),
                  );
                  toast.success("Resource limits saved — applied from the next deploy");
                  await queryClient.invalidateQueries({
                    queryKey: ["applications", applicationId],
                  });
                }}
              />
              <ApplicationResourceGuardCard app={application} applicationId={applicationId} />
            </div>
          )}

          {section === "danger" && application && (
            <DangerCard app={application} applicationId={applicationId} />
          )}

          {section === "domains" && application && (
            <DomainsCard applicationId={applicationId} app={application} domains={domains.data ?? []} />
          )}

          {section === "environment" && (
            <EnvPanel applicationId={applicationId} vars={envVars.data ?? []} />
          )}

          {section === "volumes" && (
            <PersistentStorageSection
              applicationId={applicationId}
              volumes={volumes.data ?? []}
              buildPack={app.data?.buildPack}
              canEdit={isAdmin}
            />
          )}

          {section === "logs" && (
            <DeploymentLogs deployment={watched} serverName={serverName} />
          )}

          {section === "runtimeLogs" && (
            <RuntimeLogs
              applicationId={applicationId}
              running={application?.status === "running"}
            />
          )}

          {section === "deployments" && (
            <DeploymentHistory
              deployments={deployments.data ?? []}
              serverName={serverName}
              onOpen={openLogs}
            />
          )}

          {section === "metrics" && (
            <ContainerMetrics endpoint={`/applications/${applicationId}/metrics`} />
          )}
        </div>
      </div>
    </>
  );
}

/** Name and description are editable in place, mirroring every other settings card. */
function ApplicationDetailsCard({
  app,
  applicationId,
  readOnly = false,
}: {
  app: Application;
  applicationId: string;
  readOnly?: boolean;
}) {
  const queryClient = useQueryClient();
  const [name, setName] = useState(app.name);
  const [description, setDescription] = useState(app.description);

  useEffect(() => {
    setName(app.name);
    setDescription(app.description);
  }, [app.id, app.name, app.description]);

  const save = useMutation({
    mutationFn: () =>
      api.put<Application>(
        `/applications/${applicationId}`,
        applicationPayload(app, { name: name.trim(), description }),
      ),
    onSuccess: async () => {
      toast.success("Application updated");
      await queryClient.invalidateQueries({ queryKey: ["applications", applicationId] });
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const dirty = name.trim() !== app.name || description !== app.description;

  return (
    <Card>
      <CardHeader>
        <CardTitle>Application details</CardTitle>
      </CardHeader>
      <CardContent className="space-y-3">
        <div className="grid gap-3 sm:grid-cols-2">
          <div>
            <Label htmlFor="application-name">Name</Label>
            <Input
              id="application-name"
              value={name}
              disabled={readOnly}
              onChange={(event) => setName(event.target.value)}
            />
          </div>
          <div>
            <Label htmlFor="application-description">Description</Label>
            <Input
              id="application-description"
              value={description}
              disabled={readOnly}
              onChange={(event) => setDescription(event.target.value)}
              placeholder="What does this application do?"
            />
          </div>
        </div>
        {!readOnly && save.isError && (
          <p className="text-[11px] text-danger">{errorText(save.error)}</p>
        )}
        {!readOnly && (
          <div className="flex justify-end">
            <Button
              variant="primary"
              size="sm"
              disabled={!dirty || name.trim() === "" || save.isPending}
              onClick={() => save.mutate()}
            >
              Save
            </Button>
          </div>
        )}
      </CardContent>
    </Card>
  );
}

/**
 * The GitHub App link: which repository this application deploys from and
 * whether a push to the tracked branch redeploys it automatically.
 */
function GitHubCard({ app, applicationId }: { app: Application; applicationId: string }) {
  const queryClient = useQueryClient();
  const [autoDeploy, setAutoDeploy] = useState(app.autoDeploy);

  useEffect(() => {
    setAutoDeploy(app.autoDeploy);
  }, [app.id, app.autoDeploy]);

  const toggle = useMutation({
    mutationFn: (enabled: boolean) =>
      api.put<Application>(
        `/applications/${applicationId}`,
        applicationPayload(app, { autoDeploy: enabled }),
      ),
    onSuccess: async (_updated, enabled) => {
      toast.success(
        enabled ? "Automatic deploys enabled for this branch" : "Automatic deploys disabled",
      );
      await queryClient.invalidateQueries({ queryKey: ["applications", applicationId] });
    },
    onError: () => setAutoDeploy(app.autoDeploy),
  });

  const webUrl = app.gitRepository.replace(/\.git$/, "");

  return (
    <Card>
      <CardHeader>
        <CardTitle>Source</CardTitle>
        <span className="flex items-center gap-1.5 text-[11px] text-faint">
          <Github className="h-3.5 w-3.5" />
          GitHub App
        </span>
      </CardHeader>
      <CardContent className="space-y-3 text-[12px]">
        <div className="space-y-1.5">
          <div className="flex items-center justify-between gap-3">
            <span className="text-muted">Repository</span>
            {webUrl ? (
              <a
                href={webUrl}
                target="_blank"
                rel="noreferrer"
                className="truncate font-mono text-[11.5px] text-brand hover:underline"
              >
                {app.repositoryFullName || webUrl}
              </a>
            ) : (
              <span className="truncate font-mono text-[11.5px] text-ink">
                {app.repositoryFullName || "-"}
              </span>
            )}
          </div>
          <Row label="Branch" value={app.gitBranch || "main"} />
        </div>

        <div className="flex items-center justify-between gap-3 rounded-lg border border-line/60 bg-recessed px-3 py-2.5">
          <div className="min-w-0">
            <div className="text-[12px] font-medium text-ink">Deploy on every push</div>
            <div className="text-[10.5px] text-muted">
              {autoDeploy
                ? `Pushes to ${app.gitBranch || "main"} redeploy this application through the GitHub webhook.`
                : "Pushes are ignored; deploys only run when you press Deploy."}
            </div>
          </div>
          <Button
            variant={autoDeploy ? "neutral" : "primary"}
            size="sm"
            disabled={toggle.isPending}
            onClick={() => {
              setAutoDeploy(!autoDeploy);
              toggle.mutate(!autoDeploy);
            }}
          >
            {autoDeploy ? "Disable" : "Enable"}
          </Button>
        </div>
        {toggle.isError && <p className="text-[11px] text-danger">{errorText(toggle.error)}</p>}
      </CardContent>
    </Card>
  );
}

/**
 * The public URL, its TLS state, and the in-network coordinates other containers
 * use to reach this application.
 */
function AccessCard({
  app,
  domains,
  canEdit,
  onManageDomains,
  onEditNetworking,
}: {
  app: Application;
  domains: Domain[];
  canEdit: boolean;
  onManageDomains: () => void;
  onEditNetworking: () => void;
}) {
  const primary = domains[0];
  const publicHost = primary?.host ?? app.fqdn;
  const scheme = primary?.tlsEnabled ? "https" : "http";

  return (
    <Card>
      <CardHeader>
        <CardTitle>Access</CardTitle>
      </CardHeader>
      <CardContent className="space-y-4 text-[12px]">
        <div>
          <div className="text-[10.5px] font-semibold tracking-wider text-faint uppercase">
            Public access
          </div>
          {publicHost ? (
            <div className="mt-1.5 flex items-center justify-between gap-3 rounded-lg border border-line/60 bg-recessed px-3 py-2.5">
              <div className="min-w-0">
                <a
                  href={`${scheme}://${publicHost}`}
                  target="_blank"
                  rel="noreferrer"
                  className="block truncate font-mono text-[12px] text-brand hover:underline"
                >
                  {publicHost}
                </a>
                <div className="text-[10.5px] text-muted">
                  {domains.length > 1
                    ? `${domains.length} domains attached`
                    : primary
                      ? primary.tlsEnabled
                        ? `TLS · ${primary.certStatus || "pending"}`
                        : "TLS disabled"
                      : "domain managed elsewhere"}
                </div>
              </div>
              {canEdit && (
                <Button variant="neutral" size="sm" onClick={onManageDomains}>
                  Manage
                </Button>
              )}
            </div>
          ) : (
            <p className="mt-1 text-muted">
              {canEdit ? (
                <>
                  No public URL yet.{" "}
                  <button className="font-medium text-brand hover:underline" onClick={onManageDomains}>
                    Add a domain
                  </button>{" "}
                  to expose this application over HTTP.
                </>
              ) : (
                "No public URL yet."
              )}
            </p>
          )}
        </div>

        <div>
          <div className="flex items-center justify-between">
            <div className="text-[10.5px] font-semibold tracking-wider text-faint uppercase">
              Internal access
            </div>
            {canEdit && (
              <Button variant="neutral" size="sm" onClick={onEditNetworking}>
                Edit networking
              </Button>
            )}
          </div>
          <div className="mt-2 space-y-1.5">
            <Row label="Container name" value={containerName(app)} />
            <Row label="Docker network" value={networkName(app)} />
            <Row label="Exposed port" value={String(app.port)} />
            <Row label="Port mappings" value={app.portMappings || "none"} />
          </div>
          <p className="mt-2 text-[10.5px] text-faint">
            Reachable from other containers on the same network as{" "}
            <span className="font-mono text-ink">
              {containerName(app)}:{app.port}
            </span>
            .
          </p>
        </div>
      </CardContent>
    </Card>
  );
}

/**
 * Coolify-style Build & deploy card: choose the build strategy for an
 * existing application (Railpack by default for new ones), with the
 * fields each strategy needs. Changes apply on the next deployment.
 */
function BuildDeployCard({
  app,
  applicationId,
  canEdit,
}: {
  app: Application;
  applicationId: string;
  canEdit: boolean;
}) {
  const queryClient = useQueryClient();
  const [pack, setPack] = useState(app.buildPack || "dockerfile");
  const [baseDir, setBaseDir] = useState(app.baseDirectory || "/");
  const [dockerfilePath, setDockerfilePath] = useState(
    app.buildPack === "dockerfile" ? app.dockerfile || "Dockerfile" : "Dockerfile",
  );
  const [composeText, setComposeText] = useState(app.buildPack === "compose" ? app.dockerfile : "");
  const [imageRef, setImageRef] = useState(app.buildPack === "image" ? app.gitRepository : "");
  const [installCmd, setInstallCmd] = useState(app.installCommand || "");
  const [buildCmd, setBuildCmd] = useState(app.buildCommand || "");
  const [startCmd, setStartCmd] = useState(app.startCommand || "");

  useEffect(() => {
    setPack(app.buildPack || "dockerfile");
    setBaseDir(app.baseDirectory || "/");
    setDockerfilePath(app.buildPack === "dockerfile" ? app.dockerfile || "Dockerfile" : "Dockerfile");
    setComposeText(app.buildPack === "compose" ? app.dockerfile : "");
    setImageRef(app.buildPack === "image" ? app.gitRepository : "");
    setInstallCmd(app.installCommand || "");
    setBuildCmd(app.buildCommand || "");
    setStartCmd(app.startCommand || "");
  }, [app.id, app.buildPack, app.baseDirectory, app.dockerfile, app.gitRepository, app.installCommand, app.buildCommand, app.startCommand]);

  const resolvedDockerfile = `${baseDir.replace(/\/+$/, "")}/${dockerfilePath.trim().replace(/^\/+/, "")}`;
  const dirty =
    pack !== (app.buildPack || "dockerfile") ||
    baseDir !== (app.baseDirectory || "/") ||
    (pack === "dockerfile" && dockerfilePath !== (app.dockerfile || "Dockerfile")) ||
    (pack === "compose" && composeText !== app.dockerfile) ||
    (pack === "image" && imageRef.trim() !== app.gitRepository) ||
    (pack === "railpack" &&
      (installCmd.trim() !== (app.installCommand || "") ||
        buildCmd.trim() !== (app.buildCommand || "") ||
        startCmd.trim() !== (app.startCommand || "")));

  const save = useMutation({
    mutationFn: () => {
      const overrides: Record<string, unknown> = {
        buildPack: pack,
        baseDirectory: baseDir.trim() || "/",
      };
      if (pack === "dockerfile") {
        overrides.dockerfile = dockerfilePath.trim() || "Dockerfile";
      } else if (pack === "compose") {
        overrides.dockerfile = composeText;
      } else if (pack === "image") {
        overrides.gitRepository = imageRef.trim();
      }
      if (pack === "railpack") {
        overrides.installCommand = installCmd.trim();
        overrides.buildCommand = buildCmd.trim();
        overrides.startCommand = startCmd.trim();
      }
      return api.put<Application>(
        `/applications/${applicationId}`,
        applicationPayload(app, overrides),
      );
    },
    onSuccess: async () => {
      toast.success("Build strategy saved — redeploy to apply");
      await queryClient.invalidateQueries({ queryKey: ["applications", applicationId] });
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const canSave =
    canEdit &&
    dirty &&
    !save.isPending &&
    (pack !== "dockerfile" || dockerfilePath.trim() !== "") &&
    (pack !== "compose" || composeText.trim() !== "") &&
    (pack !== "image" || imageRef.trim() !== "");

  return (
    <Card>
      <CardHeader>
        <CardTitle>Build &amp; deploy</CardTitle>
      </CardHeader>
      <CardContent className="space-y-3">
        <div className="max-w-sm">
          <Label htmlFor="build-strategy">Build strategy</Label>
          <Select
            id="build-strategy"
            value={pack}
            disabled={!canEdit}
            onChange={(event) => setPack(event.target.value)}
          >
            {BUILD_PACKS.map((option) => (
              <option key={option.value} value={option.value}>
                {option.label}
              </option>
            ))}
          </Select>
        </div>

        {pack === "railpack" && (
          <p className="text-[11.5px] leading-relaxed text-faint">
            Railpack detects the stack and builds a smaller image with native builders (no Nix
            layer). Build env vars, cache key and secrets are passed automatically. Leave the
            commands empty for auto-detection; a custom start command also keeps Railpack from
            treating the app as a static site.
          </p>
        )}
        {pack === "railpack" && (
          <div className="grid gap-3 sm:grid-cols-3">
            <div>
              <Label htmlFor="build-install-cmd">Install command</Label>
              <Input
                id="build-install-cmd"
                value={installCmd}
                disabled={!canEdit}
                placeholder="npm install"
                autoComplete="off"
                spellCheck={false}
                className="font-mono"
                onChange={(event) => setInstallCmd(event.target.value)}
              />
            </div>
            <div>
              <Label htmlFor="build-build-cmd">Build command</Label>
              <Input
                id="build-build-cmd"
                value={buildCmd}
                disabled={!canEdit}
                placeholder="npm run build"
                autoComplete="off"
                spellCheck={false}
                className="font-mono"
                onChange={(event) => setBuildCmd(event.target.value)}
              />
            </div>
            <div>
              <Label htmlFor="build-start-cmd">Start command</Label>
              <Input
                id="build-start-cmd"
                value={startCmd}
                disabled={!canEdit}
                placeholder="npm run start"
                autoComplete="off"
                spellCheck={false}
                className="font-mono"
                onChange={(event) => setStartCmd(event.target.value)}
              />
            </div>
          </div>
        )}
        {pack === "nixpacks" && (
          <p className="text-[11.5px] leading-relaxed text-faint">
            Nixpacks detects the stack via Nix. Prefer Railpack for new apps — Nixpacks remains
            available for projects that need build-time <span className="font-mono">--add-host</span> entries.
          </p>
        )}

        <div className="grid gap-3 sm:grid-cols-2">
          <div>
            <Label htmlFor="build-base-dir">Base directory</Label>
            <Input
              id="build-base-dir"
              value={baseDir}
              disabled={!canEdit}
              placeholder="/"
              autoComplete="off"
              spellCheck={false}
              className="font-mono"
              onChange={(event) => setBaseDir(event.target.value)}
            />
          </div>
          {pack === "dockerfile" && (
            <div>
              <Label htmlFor="build-dockerfile">Dockerfile location</Label>
              <Input
                id="build-dockerfile"
                value={dockerfilePath}
                disabled={!canEdit}
                placeholder="Dockerfile"
                autoComplete="off"
                spellCheck={false}
                className="font-mono"
                onChange={(event) => setDockerfilePath(event.target.value)}
              />
            </div>
          )}
          {pack === "image" && (
            <div>
              <Label htmlFor="build-image">Image</Label>
              <Input
                id="build-image"
                value={imageRef}
                disabled={!canEdit}
                placeholder="ghcr.io/your-org/your-app:latest"
                autoComplete="off"
                spellCheck={false}
                className="font-mono"
                onChange={(event) => setImageRef(event.target.value)}
              />
            </div>
          )}
        </div>

        {pack === "dockerfile" && (
          <p className="font-mono text-[11px] text-brand">
            Resolved file: {resolvedDockerfile}
          </p>
        )}

        {pack === "compose" && (
          <div>
            <Label htmlFor="build-compose">Compose definition</Label>
            <Textarea
              id="build-compose"
              value={composeText}
              disabled={!canEdit}
              rows={10}
              spellCheck={false}
              className="font-mono text-[12px]"
              placeholder={"services:\n  web:\n    image: nginx:alpine\n    ports:\n      - \"8080:80\""}
              onChange={(event) => setComposeText(event.target.value)}
            />
          </div>
        )}

        {canEdit && (
          <div className="flex items-center justify-end gap-2 border-t border-line/60 pt-3">
            {dirty && <span className="text-[11px] font-medium text-warn">Unsaved changes</span>}
            <Button loading={save.isPending} variant="primary" size="sm" disabled={!canSave} onClick={() => save.mutate()}>
              {save.isPending ? "Saving…" : "Save build settings"}
            </Button>
          </div>
        )}
      </CardContent>
    </Card>
  );
}

function BuildCard({ app }: { app: Application }) {
  return (
    <Card>
      <CardHeader>
        <CardTitle>Build &amp; runtime</CardTitle>
      </CardHeader>
      <CardContent className="space-y-2 text-[12px]">
        <Row label="Build pack" value={app.buildPack || "dockerfile"} />
        {app.buildPack === "image" ? (
          <Row label="Image" value={app.gitRepository || "-"} />
        ) : (
          <>
            <Row label="Repository" value={app.gitRepository || "-"} />
            <Row label="Branch" value={app.gitBranch || "-"} />
          </>
        )}
        {app.buildPack === "dockerfile" && (
          <Row label="Dockerfile path" value={app.dockerfile || "Dockerfile"} />
        )}
        {app.buildPack === "compose" && <Row label="Compose file" value="stored inline" />}
        <Row label="Container port" value={String(app.port)} />
        <Row label="Health check" value={app.healthCheck || "-"} />
        <Row label="Base directory" value={app.baseDirectory || "/"} />
      </CardContent>
    </Card>
  );
}

function LatestDeploymentCard({ latest }: { latest?: Deployment }) {
  return (
    <Card>
      <CardHeader>
        <CardTitle>Latest deployment</CardTitle>
      </CardHeader>
      <CardContent className="space-y-2 text-[12px]">
        <Row label="Status" value={latest?.status ?? "never deployed"} />
        <Row label="Trigger" value={latest?.trigger ?? "-"} />
        <Row label="Commit" value={latest?.commitSha?.slice(0, 8) || "-"} />
        <Row label="Queued" value={latest ? new Date(latest.queuedAt).toLocaleString() : "-"} />
        {latest?.error && <p className="text-[11px] text-danger">{latest.error}</p>}
      </CardContent>
    </Card>
  );
}

/** Coolify-style Domains card: per-domain protocol, port, path, DNS checks. */
function DomainsCard({
  applicationId,
  app,
  domains,
}: {
  applicationId: string;
  app: Application;
  domains: Domain[];
}) {
  const queryClient = useQueryClient();
  const { acmeEmail } = useSession();
  const [query, setQuery] = useState("");
  const [dialogOpen, setDialogOpen] = useState(false);
  const [editing, setEditing] = useState<Domain | null>(null);
  const [form, setForm] = useState({
    protocol: "https",
    host: "",
    port: "",
    path: "",
    redirectHttps: true,
    wwwRedirect: "",
    searchIndexing: true,
  });
  const [certificate, setCertificate] = useState<DomainCertificate | null>(null);
  const [certificateOpen, setCertificateOpen] = useState(false);

  const invalidate = async () => {
    await queryClient.invalidateQueries({ queryKey: ["domains", applicationId] });
    await queryClient.invalidateQueries({ queryKey: ["applications", applicationId] });
  };

  const openAdd = () => {
    setEditing(null);
    setForm({
      protocol: "https",
      host: "",
      port: "",
      path: "",
      redirectHttps: true,
      wwwRedirect: "",
      searchIndexing: true,
    });
    setDialogOpen(true);
  };
  const openEdit = (domain: Domain) => {
    setEditing(domain);
    setForm({
      protocol: domain.tlsEnabled ? "https" : "http",
      host: domain.host,
      port: domain.port ? String(domain.port) : "",
      path: domain.path ?? "",
      redirectHttps: domain.redirectHttps,
      wwwRedirect: domain.wwwRedirect ?? "",
      searchIndexing: domain.searchIndexing,
    });
    setDialogOpen(true);
  };

  const save = useMutation({
    mutationFn: () => {
      const body = {
        host: form.host.trim(),
        tlsEnabled: form.protocol === "https",
        port: Number(form.port) || 0,
        path: form.path.trim(),
        redirectHttps: form.redirectHttps,
        wwwRedirect: form.wwwRedirect,
        searchIndexing: form.searchIndexing,
      };
      return editing
        ? api.patch(`/applications/domains/${editing.id}`, body)
        : api.post(`/applications/${applicationId}/domains`, body);
    },
    onSuccess: async () => {
      setDialogOpen(false);
      toast.success(
        editing ? "Domain updated — applied to the proxy immediately" : "Domain added — already routed",
      );
      await invalidate();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const generate = useMutation({
    mutationFn: (regenerate: boolean) =>
      api.get<{ host: string }>(
        `/applications/${applicationId}/suggest-domain${regenerate ? "?regenerate=1" : ""}`,
      ),
    onSuccess: (suggestion) => setForm((current) => ({ ...current, host: suggestion.host })),
    onError: (error) => toast.error(errorText(error)),
  });

  const checkCertificate = useMutation({
    mutationFn: (id: string) =>
      api.post<DomainCertificate>(`/applications/domains/${id}/certificate`),
    onSuccess: (result) => {
      setCertificate(result);
      setCertificateOpen(true);
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const toggleRedirect = useMutation({
    mutationFn: (enabled: boolean) =>
      api.put<Application>(`/applications/${applicationId}`, applicationPayload(app, { redirectHttps: enabled })),
    onSuccess: async () => {
      toast.success("Redirect setting saved — applied to the proxy immediately");
      await invalidate();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const toggleIndexing = useMutation({
    mutationFn: (domain: Domain) =>
      api.patch(`/applications/domains/${domain.id}`, {
        host: domain.host,
        tlsEnabled: domain.tlsEnabled,
        port: domain.port,
        path: domain.path,
        redirectHttps: domain.redirectHttps,
        wwwRedirect: domain.wwwRedirect,
        searchIndexing: !domain.searchIndexing,
      }),
    onSuccess: invalidate,
    onError: (error) => toast.error(errorText(error)),
  });

  const checkOne = useMutation({
    mutationFn: (domainId: string) => api.post(`/applications/domains/${domainId}/check`),
    onSuccess: invalidate,
    onError: (error) => toast.error(errorText(error)),
  });

  const checkAll = useMutation({
    mutationFn: () => api.post(`/applications/${applicationId}/domains/check`),
    onSuccess: async () => {
      toast.success("DNS checked");
      await invalidate();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const remove = useMutation({
    mutationFn: (domainId: string) => api.delete(`/applications/domains/${domainId}`),
    onSuccess: async () => {
      toast.success("Domain removed — redeploy to detach it");
      await invalidate();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const needle = query.trim().toLowerCase();
  const list = needle ? domains.filter((d) => d.host.toLowerCase().includes(needle)) : domains;

  return (
    <>
      <Card>
        <CardHeader>
          <CardTitle>Domains</CardTitle>
          <span className="text-[11px] text-faint">
            {domains.length === 1 ? "1 domain" : `${domains.length} domains`}
          </span>
        </CardHeader>
        <CardContent className="p-0">
          <TableToolbar
            left={
              <div className="relative max-w-sm">
                <Search className="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2 text-faint" />
                <Input
                  value={query}
                  onChange={(event) => setQuery(event.target.value)}
                  placeholder="Search domains"
                  className="pl-8"
                />
              </div>
            }
            right={
              <>
                <Button loading={checkAll.isPending}
                  variant="neutral"
                  size="sm"
                  onClick={() => checkAll.mutate()}
                  disabled={checkAll.isPending || domains.length === 0}
                >
                  <RefreshCw className={checkAll.isPending ? "h-3.5 w-3.5 animate-spin" : "h-3.5 w-3.5"} />
                  Check All DNS
                </Button>
                <Button variant="primary" size="sm" onClick={openAdd}>
                  <Plus className="h-3.5 w-3.5" />
                  Add Domain
                </Button>
              </>
            }
          />
          <div className="flex items-center justify-end gap-2 border-b border-line/50 px-3.5 py-2">
            <span className="text-[11px] text-muted">
              Redirect HTTP to HTTPS
            </span>
            <Select
              value={app.redirectHttps ? "enabled" : "disabled"}
              onChange={(event) => toggleRedirect.mutate(event.target.value === "enabled")}
              className="w-36"
            >
              <option value="enabled">Enabled</option>
              <option value="disabled">Disabled</option>
            </Select>
          </div>
          <div className="flex items-start gap-2 border-b border-line/50 bg-recessed/35 px-3.5 py-2 text-[10.5px] leading-5 text-muted">
            <ShieldCheck className="mt-0.5 h-3.5 w-3.5 shrink-0 text-ok" />
            <span>
              HTTPS certificates are requested automatically once DNS matches. Let's Encrypt
              account:{" "}
              <span className="font-mono text-[10px] text-ink">
                {acmeEmail || "not configured"}
              </span>
              . The panel uses <code className="font-mono text-[10px] text-ink">ACME_EMAIL</code> when set,
              otherwise the first admin's signup email. Ports 80/443 must be open.
            </span>
          </div>

          {domains.length === 0 ? (
            <p className="px-4 py-6 text-center text-[12px] text-muted">
              No domains yet — add one, or redeploy to get an automatic sslip.io address.
            </p>
          ) : list.length === 0 ? (
            <p className="px-4 py-6 text-center text-[12px] text-muted">
              No domain matches that search.
            </p>
          ) : (
            <Table
              head={
                <>
                  <Th>Domain</Th>
                  <Th>Protocol redirect</Th>
                  <Th>WWW redirect</Th>
                  <Th>Internal port</Th>
                  <Th>Search indexing</Th>
                  <Th>DNS status</Th>
                  <Th align="right">Actions</Th>
                </>
              }
            >
              {list.map((domain) => (
                <Tr key={domain.id}>
                  <Td>
                    <span className="flex min-w-0 items-center gap-2">
                      <Globe className="h-3.5 w-3.5 shrink-0 text-faint" />
                      <a
                        href={`${domain.tlsEnabled ? "https" : "http"}://${domain.host}${domain.path ?? ""}`}
                        target="_blank"
                        rel="noreferrer"
                        className="truncate font-mono text-[12px] text-brand hover:underline"
                      >
                        {domain.tlsEnabled ? "https" : "http"}://{domain.host}
                        {domain.path ?? ""}
                      </a>
                    </span>
                  </Td>
                  <Td>
                    {domain.tlsEnabled ? (
                      domain.redirectHttps ? (
                        <span className="text-[11.5px] font-medium text-ok">HTTP → HTTPS</span>
                      ) : (
                        <span className="text-[11.5px] text-muted">Disabled</span>
                      )
                    ) : (
                      <span className="text-[11.5px] text-muted">Disabled</span>
                    )}
                  </Td>
                  <Td className="text-[11.5px] text-muted">
                    {domain.wwwRedirect === "www"
                      ? "→ www"
                      : domain.wwwRedirect === "non-www"
                        ? "→ non-www"
                        : "Disabled"}
                  </Td>
                  <Td className="font-mono text-[12px] text-ink">{domain.port || app.port}</Td>
                  <Td>
                    <input
                      type="checkbox"
                      checked={domain.searchIndexing}
                      onChange={() => toggleIndexing.mutate(domain)}
                      title="Allow crawlers to index this domain"
                    />
                  </Td>
                  <Td>
                    {domain.dnsStatus === "matches" ? (
                      <span className="inline-flex items-center gap-1.5 rounded-full border border-ok/25 bg-ok/12 px-2 py-0.5 text-[10.5px] font-medium text-ok">
                        <span className="h-1.5 w-1.5 rounded-full bg-ok" />
                        DNS matches
                      </span>
                    ) : domain.dnsStatus === "mismatch" ? (
                      <span className="inline-flex items-center gap-1.5 rounded-full border border-danger/25 bg-danger/12 px-2 py-0.5 text-[10.5px] font-medium text-danger">
                        <span className="h-1.5 w-1.5 rounded-full bg-danger" />
                        DNS mismatch
                      </span>
                    ) : (
                      <span className="inline-flex items-center gap-1.5 rounded-full border border-line/70 bg-subtle/75 px-2 py-0.5 text-[10.5px] font-medium text-muted">
                        <span className="h-1.5 w-1.5 rounded-full bg-faint" />
                        Not checked
                      </span>
                    )}
                  </Td>
                  <Td align="right">
                    <div className="flex items-center justify-end gap-1">
                      <Button
                        variant="ghost"
                        size="icon"
                        title="Check DNS"
                        onClick={() => checkOne.mutate(domain.id)}
                        disabled={checkOne.isPending}
                      >
                        <RefreshCw className="h-3.5 w-3.5" />
                      </Button>
                      <Button
                        variant="ghost"
                        size="icon"
                        title="Inspect TLS certificate"
                        onClick={() => checkCertificate.mutate(domain.id)}
                        disabled={checkCertificate.isPending}
                      >
                        <ShieldCheck className="h-3.5 w-3.5" />
                      </Button>
                      <Button variant="ghost" size="icon" title="Edit domain" onClick={() => openEdit(domain)}>
                        <Settings className="h-3.5 w-3.5" />
                      </Button>
                      <Button
                        variant="ghost"
                        size="icon"
                        title="Remove domain"
                        disabled={remove.isPending}
                        onClick={() => {
                          if (window.confirm(`Remove ${domain.host}? The route is removed immediately.`)) {
                            remove.mutate(domain.id);
                          }
                        }}
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                      </Button>
                    </div>
                  </Td>
                </Tr>
              ))}
            </Table>
          )}
        </CardContent>
      </Card>

      <Modal
        open={dialogOpen}
        onClose={() => setDialogOpen(false)}
        title={editing ? "Edit domain" : "Add domain"}
        description="Traffic starts routing when you save; no redeploy is needed."
        footer={
          <>
            {(!editing || form.host.endsWith(".sslip.io")) && (
              <Button
                variant="neutral"
                onClick={() => generate.mutate(Boolean(editing))}
                disabled={generate.isPending}
                className="mr-auto"
              >
                {editing ? "Regenerate hostname" : "Generate hostname"}
              </Button>
            )}
            <Button variant="ghost" onClick={() => setDialogOpen(false)}>
              Cancel
            </Button>
            <Button
              variant="primary"
              disabled={form.host.trim() === "" || save.isPending}
              onClick={() => save.mutate()}
            >
              Save
            </Button>
          </>
        }
      >
        <div className="space-y-3">
          <div className="grid grid-cols-[110px_minmax(0,1fr)_96px] gap-3">
            <div>
              <Label htmlFor="domain-protocol">Protocol</Label>
              <Select
                id="domain-protocol"
                value={form.protocol}
                onChange={(event) => setForm({ ...form, protocol: event.target.value })}
              >
                <option value="https">https</option>
                <option value="http">http</option>
              </Select>
            </div>
            <div>
              <Label htmlFor="domain-host">Domain</Label>
              <Input
                id="domain-host"
                value={form.host}
                onChange={(event) => setForm({ ...form, host: event.target.value })}
                placeholder="app.example.com"
                autoFocus
              />
            </div>
            <div>
              <Label htmlFor="domain-port">Port</Label>
              <Input
                id="domain-port"
                value={form.port}
                onChange={(event) => setForm({ ...form, port: event.target.value })}
                placeholder={String(app.port)}
              />
              <p className="mt-1 text-[10.5px] text-faint">
                Leave blank to follow the application's container port.
              </p>
            </div>
          </div>
          <div>
            <Label htmlFor="domain-path">Path</Label>
            <Input
              id="domain-path"
              value={form.path}
              onChange={(event) => setForm({ ...form, path: event.target.value })}
              placeholder="/api/v3"
            />
            <p className="mt-1 text-[10.5px] text-faint">
              Optional path prefix routed to this application; leave empty for every path.
            </p>
          </div>
          <div className="grid gap-3 sm:grid-cols-3">
            <div>
              <Label htmlFor="domain-indexing">Search engine indexing</Label>
              <Select
                id="domain-indexing"
                value={form.searchIndexing ? "enabled" : "disabled"}
                onChange={(event) =>
                  setForm({ ...form, searchIndexing: event.target.value === "enabled" })
                }
              >
                <option value="enabled">Indexable</option>
                <option value="disabled">No index</option>
              </Select>
            </div>
            <div>
              <Label htmlFor="domain-www">WWW redirect</Label>
              <Select
                id="domain-www"
                value={form.wwwRedirect}
                onChange={(event) => setForm({ ...form, wwwRedirect: event.target.value })}
              >
                <option value="">No redirect</option>
                <option value="www">Redirect to www</option>
                <option value="non-www">Redirect to non-www</option>
              </Select>
              <p className="mt-1 text-[10.5px] text-faint">
                Both names must resolve to this server.
              </p>
            </div>
            <div>
              <Label htmlFor="domain-https">HTTP → HTTPS</Label>
              <Select
                id="domain-https"
                value={form.redirectHttps ? "enabled" : "disabled"}
                onChange={(event) =>
                  setForm({ ...form, redirectHttps: event.target.value === "enabled" })
                }
              >
                <option value="enabled">Enabled</option>
                <option value="disabled">Disabled</option>
              </Select>
            </div>
          </div>
          {save.isError && <p className="text-[11px] text-danger">{errorText(save.error)}</p>}
        </div>
      </Modal>

      <Modal
        open={certificateOpen}
        onClose={() => setCertificateOpen(false)}
        title="TLS certificate"
        description={
          certificate
            ? `Live certificate presented by ${certificate.host}:443`
            : "Live TLS inspection"
        }
        footer={
          <Button variant="primary" onClick={() => setCertificateOpen(false)}>
            Close
          </Button>
        }
      >
        {certificate && (
          <div className="space-y-3 text-[11.5px]">
            {certificate.error ? (
              <div className="flex items-start gap-2 rounded-md border border-danger/30 bg-danger/10 px-3 py-2 text-danger">
                <TriangleAlert className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                <span>{certificate.error}</span>
              </div>
            ) : (
              <>
                <div className="flex items-center gap-2">
                  <span
                    className={cn(
                      "inline-flex items-center gap-1.5 rounded-full px-2 py-0.5 text-[10.5px] font-medium",
                      certificate.trusted && certificate.valid
                        ? "bg-ok/10 text-ok"
                        : "bg-warn/10 text-warn",
                    )}
                  >
                    <span className="h-1.5 w-1.5 rounded-full bg-current" />
                    {certificate.trusted && certificate.valid
                      ? "Trusted certificate"
                      : certificate.valid
                        ? "Untrusted certificate"
                        : "Invalid certificate"}
                  </span>
                  <span className="text-faint">
                    {certificate.valid ? "Hostname and dates are valid" : "Check DNS and proxy logs"}
                  </span>
                </div>
                <div className="divide-y divide-line/50 rounded-lg border border-line/70 bg-recessed/40 px-3 py-2">
                  <Row label="Host" value={certificate.host} />
                  <Row label="Issuer" value={certificate.issuerCommonName || certificate.issuer || "-"} />
                  <Row label="Subject" value={certificate.subject || "-"} />
                  <Row label="Valid from" value={formatDate(certificate.notBefore)} />
                  <Row label="Valid until" value={formatDate(certificate.notAfter)} />
                  <Row label="DNS names" value={(certificate.dnsNames ?? []).join(", ") || "-"} />
                </div>
                {!certificate.trusted && (
                  <div className="flex items-start gap-2 rounded-lg border border-warn/30 bg-warn/10 px-3 py-2 text-warn">
                    <TriangleAlert className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                    <span>
                      Browsers will not trust this certificate. The proxy may still be serving its
                      fallback certificate, or Let&apos;s Encrypt has not finished issuing one yet.
                      {certificate.verifyError ? ` ${certificate.verifyError}` : ""}
                    </span>
                  </div>
                )}
              </>
            )}
          </div>
        )}
      </Modal>
    </>
  );
}

function Row({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex items-baseline justify-between gap-4 py-1">
      <span className="text-muted">{label}</span>
      <span className="truncate font-mono text-[12px] text-ink">{value}</span>
    </div>
  );
}

/**
 * Deployment history, Coolify-style: status, source, commit, timing and the
 * server each build ran on. Picking a row opens its log.
 */
function DeploymentHistory({
  deployments,
  serverName,
  onOpen,
}: {
  deployments: Deployment[];
  serverName: string;
  onOpen: (deploymentID: string) => void;
}) {
  const [query, setQuery] = useState("");
  const needle = query.trim().toLowerCase();
  const list =
    needle === ""
      ? deployments
      : deployments.filter((deployment) =>
          [deployment.status, deployment.trigger, deployment.commitSha, deployment.commitMessage]
            .filter(Boolean)
            .some((value) => String(value).toLowerCase().includes(needle)),
        );

  return (
    <Card>
      <CardHeader>
        <CardTitle>Deployment history</CardTitle>
        <span className="text-[11px] text-faint">
          {deployments.length === 1 ? "1 deployment" : `${deployments.length} deployments`}
        </span>
      </CardHeader>
      <CardContent className="p-0">
        <TableToolbar
          left={
            <div className="relative max-w-sm">
              <Search className="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2 text-faint" />
              <Input
                value={query}
                onChange={(event) => setQuery(event.target.value)}
                placeholder="Search deployments"
                className="pl-8"
              />
            </div>
          }
        />
        {deployments.length === 0 ? (
          <p className="px-4 py-6 text-center text-[12px] text-muted">No deployments yet.</p>
        ) : list.length === 0 ? (
          <p className="px-4 py-6 text-center text-[12px] text-muted">
            No deployment matches that search.
          </p>
        ) : (
          <Table
            head={
              <>
                <Th>Status</Th>
                <Th>Source</Th>
                <Th>Commit</Th>
                <Th>Started</Th>
                <Th>Duration</Th>
                <Th>Server</Th>
              </>
            }
          >
            {list.map((deployment) => (
              <Tr key={deployment.id} onClick={() => onOpen(deployment.id)}>
                <Td>
                  <DeploymentStatus status={deployment.status} />
                </Td>
                <Td className="text-muted">
                  {deployment.trigger === "webhook"
                    ? "Webhook"
                    : deployment.trigger.charAt(0).toUpperCase() + deployment.trigger.slice(1)}
                </Td>
                <Td>
                  <span className="flex min-w-0 items-center gap-2">
                    <span className="shrink-0 font-mono text-[11.5px] text-ink">
                      {deployment.commitSha ? deployment.commitSha.slice(0, 7) : "—"}
                    </span>
                    <span className="truncate text-[11.5px] text-muted">
                      {deployment.commitMessage || ""}
                    </span>
                  </span>
                </Td>
                <Td className="text-muted">
                  {relativeTime(deployment.startedAt ?? deployment.queuedAt)}
                </Td>
                <Td className="font-mono text-[11.5px] text-muted">
                  {deploymentDuration(deployment)}
                </Td>
                <Td className="text-muted">{serverName}</Td>
              </Tr>
            ))}
          </Table>
        )}
      </CardContent>
    </Card>
  );
}

/** A coloured status dot with its label, mirroring Coolify's history rows. */
const DEPLOYMENT_TONES: Record<string, { label: string; dot: string; text: string; pulse?: boolean }> = {
  success: { label: "Success", dot: "bg-ok", text: "text-ok" },
  failed: { label: "Failed", dot: "bg-danger", text: "text-danger" },
  canceled: { label: "Canceled", dot: "bg-faint", text: "text-muted" },
  queued: { label: "Queued", dot: "bg-warn", text: "text-warn", pulse: true },
  building: { label: "Building", dot: "bg-brand", text: "text-brand", pulse: true },
  pushing: { label: "Pushing", dot: "bg-brand", text: "text-brand", pulse: true },
  deploying: { label: "Deploying", dot: "bg-brand", text: "text-brand", pulse: true },
};

function DeploymentStatus({ status }: { status: string }) {
  const tone = DEPLOYMENT_TONES[status] ?? {
    label: status,
    dot: "bg-faint",
    text: "text-muted",
  };
  return (
    <span className={cn("inline-flex items-center gap-1.5 text-[12px] font-medium", tone.text)}>
      <span className={cn("h-1.5 w-1.5 rounded-full", tone.dot, tone.pulse && "animate-pulse")} />
      {tone.label}
    </span>
  );
}

/** In-flight deployments can be killed; terminal ones cannot. */
function isDeploymentInFlight(status: string): boolean {
  return status === "queued" || status === "building" || status === "pushing" || status === "deploying";
}

/** "1 week ago"-style timestamps for the history table. */
function relativeTime(value?: string): string {
  if (!value) return "—";
  const seconds = Math.max(0, (Date.now() - Date.parse(value)) / 1000);
  if (seconds < 60) return "just now";
  const minutes = seconds / 60;
  if (minutes < 60) return `${Math.round(minutes)}m ago`;
  const hours = minutes / 60;
  if (hours < 24) return `${Math.round(hours)}h ago`;
  const days = hours / 24;
  if (days < 7) return `${Math.round(days)}d ago`;
  return new Date(value).toLocaleDateString();
}

/** Build duration, live while the deployment is still running. */
function deploymentDuration(deployment: Deployment): string {
  const start = deployment.startedAt ?? deployment.queuedAt;
  if (!start) return "—";
  const end = deployment.finishedAt ? Date.parse(deployment.finishedAt) : Date.now();
  const seconds = Math.max(0, Math.round((end - Date.parse(start)) / 1000));
  const minutes = Math.floor(seconds / 60);
  const rest = seconds % 60;
  if (minutes === 0) return `${rest}s`;
  const hours = Math.floor(minutes / 60);
  if (hours === 0) return `${minutes}m ${String(rest).padStart(2, "0")}s`;
  return `${hours}h ${String(minutes % 60).padStart(2, "0")}m`;
}

type MountKind = "volume" | "file" | "host_file" | "host_dir";

const MOUNT_KINDS: { kind: MountKind; label: string; icon: typeof Box; hint: string }[] = [
  { kind: "volume", label: "Volume mount", icon: Box, hint: "A named Docker volume that survives redeploys and container recreation." },
  { kind: "file", label: "File mount", icon: File, hint: "Content stored in Meghify and copied into the container on each deployment." },
  { kind: "host_file", label: "Host file mount", icon: FileSymlink, hint: "Bind-mount a single file that already exists on the server." },
  { kind: "host_dir", label: "Directory mount", icon: Folder, hint: "Bind-mount a directory that already exists on the server." },
];

function mountKindOf(volume: Volume): MountKind {
  const kind = (volume.kind ?? "volume") as MountKind;
  return MOUNT_KINDS.some((k) => k.kind === kind) ? kind : "volume";
}

function mountKindMeta(kind: MountKind) {
  return MOUNT_KINDS.find((k) => k.kind === kind) ?? MOUNT_KINDS[0];
}

/**
 * Persistent storage: named volumes, panel-stored file mounts, and host
 * bind mounts (admin-only writes). Changes apply on the next deployment.
 * Compose applications declare storage in their compose file instead, so
 * panel mounts apply to single-container deployments.
 */
function PersistentStorageSection({
  applicationId,
  volumes,
  buildPack,
  canEdit,
}: {
  applicationId: string;
  volumes: Volume[];
  buildPack?: string;
  canEdit: boolean;
}) {
  const queryClient = useQueryClient();
  const [menuOpen, setMenuOpen] = useState(false);
  const menuRef = useRef<HTMLDivElement>(null);

  const [formOpen, setFormOpen] = useState(false);
  const [editing, setEditing] = useState<Volume | null>(null);
  const [kind, setKind] = useState<MountKind>("volume");
  const [name, setName] = useState("");
  const [mountPath, setMountPath] = useState("");
  const [sourcePath, setSourcePath] = useState("");
  const [content, setContent] = useState("");
  const [contentLoading, setContentLoading] = useState(false);
  const [readOnly, setReadOnly] = useState(false);

  useEffect(() => {
    if (!menuOpen) return;
    const onDocumentClick = (event: MouseEvent) => {
      if (menuRef.current && !menuRef.current.contains(event.target as Node)) setMenuOpen(false);
    };
    document.addEventListener("mousedown", onDocumentClick);
    return () => document.removeEventListener("mousedown", onDocumentClick);
  }, [menuOpen]);

  const invalidate = () =>
    queryClient.invalidateQueries({ queryKey: ["volumes", applicationId] });

  const save = useMutation({
    mutationFn: () => {
      const body = {
        kind,
        name: name.trim(),
        mountPath: mountPath.trim(),
        sourcePath: kind === "host_file" || kind === "host_dir" ? sourcePath.trim() : "",
        content: kind === "file" ? content : "",
        readOnly,
      };
      return editing
        ? api.put<Volume>(`/applications/${applicationId}/volumes/${editing.id}`, body)
        : api.post<Volume>(`/applications/${applicationId}/volumes`, body);
    },
    onSuccess: async () => {
      setFormOpen(false);
      await invalidate();
      toast.success("Mount saved — redeploy to apply it");
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const remove = useMutation({
    mutationFn: (volume: Volume) => api.delete(`/applications/volumes/${volume.id}`),
    onSuccess: async () => {
      await invalidate();
      toast.success("Mount removed");
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const openCreate = (next: MountKind) => {
    setMenuOpen(false);
    setEditing(null);
    setKind(next);
    setName("");
    setMountPath("");
    setSourcePath("");
    setContent("");
    setReadOnly(false);
    setFormOpen(true);
  };

  const openEdit = async (volume: Volume) => {
    const k = mountKindOf(volume);
    setEditing(volume);
    setKind(k);
    setName(volume.name);
    setMountPath(volume.mountPath);
    setSourcePath(volume.sourcePath ?? "");
    setContent("");
    setReadOnly(volume.readOnly);
    setFormOpen(true);
    if (k === "file") {
      setContentLoading(true);
      try {
        const data = await api.get<{ content: string }>(
          `/applications/${applicationId}/volumes/${volume.id}/content`,
        );
        setContent(data.content);
      } catch (error) {
        toast.error(errorText(error));
      } finally {
        setContentLoading(false);
      }
    }
  };

  const confirmDelete = (volume: Volume) => {
    const k = mountKindOf(volume);
    const consequences =
      k === "volume"
        ? "The named volume and ALL data in it will be permanently deleted."
        : k === "file"
          ? "The stored file content will be permanently deleted."
          : "Only the mount record is removed — the host path itself is untouched.";
    if (window.confirm(`Remove mount "${volume.name}"?\n\n${consequences}`)) {
      remove.mutate(volume);
    }
  };

  const meta = mountKindMeta(kind);
  const isHostKind = kind === "host_file" || kind === "host_dir";
  const canSave =
    !save.isPending &&
    !contentLoading &&
    mountPath.trim() !== "" &&
    (kind !== "volume" || name.trim() !== "") &&
    (!isHostKind || sourcePath.trim() !== "");

  return (
    <Card>
      <CardHeader>
        <CardTitle>Persistent storage</CardTitle>
        {canEdit && (
          <div className="relative" ref={menuRef}>
            <Button variant="primary" size="sm" onClick={() => setMenuOpen((v) => !v)}>
              <Plus className="h-3.5 w-3.5" />
              Add Mount
              <ChevronDown className={cn("h-3.5 w-3.5 transition-transform", menuOpen && "rotate-180")} />
            </Button>
            {menuOpen && (
              <div className="absolute right-0 z-40 mt-1.5 w-56 overflow-hidden rounded-xl border border-line/80 bg-base py-1 shadow-[var(--shadow-dropdown)]">
                {MOUNT_KINDS.map((item) => {
                  const ItemIcon = item.icon;
                  return (
                    <button
                      key={item.kind}
                      type="button"
                      className="flex w-full items-center gap-2 px-3 py-2 text-left text-[12px] text-ink transition-colors hover:bg-recessed"
                      onClick={() => openCreate(item.kind)}
                    >
                      <ItemIcon className="h-4 w-4 shrink-0 text-muted" />
                      {item.label}
                    </button>
                  );
                })}
              </div>
            )}
          </div>
        )}
      </CardHeader>
      <CardContent className="p-0">
        {buildPack === "compose" && (
          <p className="border-b border-line/60 px-4 py-2.5 text-[11.5px] leading-relaxed text-muted">
            This is a Compose application: panel mounts apply to single-container deployments.
            Declare storage in the compose definition for stacks.
          </p>
        )}
        {volumes.length === 0 ? (
          <div className="px-4 py-10 text-center">
            <div className="mx-auto flex h-11 w-11 items-center justify-center rounded-xl border border-line/70 bg-recessed text-muted">
              <Box className="h-5 w-5" />
            </div>
            <p className="mt-3 text-[13px] font-medium text-ink">No persistent storage</p>
            <p className="mt-1 text-[12px] text-muted">
              Add a volume, file, or directory mount to preserve data between deployments.
            </p>
          </div>
        ) : (
          <Table
            head={
              <>
                <Th>Mount</Th>
                <Th>Container path</Th>
                <Th>Source</Th>
                <Th>Read only</Th>
                {canEdit && <Th align="right">Actions</Th>}
              </>
            }
          >
            {volumes.map((volume) => {
              const k = mountKindOf(volume);
              const KindIcon = mountKindMeta(k).icon;
              return (
                <Tr key={volume.id}>
                  <Td>
                    <span className="flex items-center gap-2">
                      <KindIcon className="h-4 w-4 shrink-0 text-muted" />
                      <span className="font-medium text-ink">{volume.name}</span>
                      <span className="rounded-full border border-line/60 bg-subtle/70 px-1.5 py-0.5 text-[10px] uppercase tracking-wide text-muted">
                        {mountKindMeta(k).label.replace(" mount", "")}
                      </span>
                    </span>
                  </Td>
                  <Td className="font-mono text-[12px] text-muted">{volume.mountPath}</Td>
                  <Td className="font-mono text-[12px] text-muted">
                    {k === "volume"
                      ? "Named volume"
                      : k === "file"
                        ? "Stored in Meghify"
                        : (volume.sourcePath ?? "")}
                  </Td>
                  <Td className="text-muted">{volume.readOnly ? "yes" : "no"}</Td>
                  {canEdit && (
                    <Td align="right">
                      <span className="inline-flex gap-1">
                        <Button
                          variant="ghost"
                          size="icon"
                          title="Edit mount"
                          aria-label={`Edit mount ${volume.name}`}
                          onClick={() => void openEdit(volume)}
                        >
                          <Pencil className="h-3.5 w-3.5" />
                        </Button>
                        <Button
                          variant="ghost"
                          size="icon"
                          title="Remove mount"
                          aria-label={`Remove mount ${volume.name}`}
                          className="hover:text-danger"
                          disabled={remove.isPending}
                          onClick={() => confirmDelete(volume)}
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                        </Button>
                      </span>
                    </Td>
                  )}
                </Tr>
              );
            })}
          </Table>
        )}
        {volumes.length > 0 && (
          <p className="border-t border-line/60 px-4 py-2.5 text-[11px] text-faint">
            Mount changes apply on the next deployment.
          </p>
        )}
      </CardContent>

      <Modal
        open={formOpen}
        onClose={() => setFormOpen(false)}
        title={editing ? `Edit ${meta.label.toLowerCase()}` : `Add ${meta.label.toLowerCase()}`}
        description={meta.hint}
        footer={
          <>
            <Button variant="neutral" onClick={() => setFormOpen(false)} disabled={save.isPending}>
              Cancel
            </Button>
            <Button loading={save.isPending} variant="primary" disabled={!canSave} onClick={() => save.mutate()}>
              {save.isPending ? "Saving…" : editing ? "Save changes" : "Add mount"}
            </Button>
          </>
        }
      >
        <div className="space-y-3">
          <div>
            <Label htmlFor="mount-name">
              Name{kind !== "volume" ? " (optional)" : ""}
            </Label>
            <Input
              id="mount-name"
              value={name}
              placeholder={kind === "volume" ? "data" : "Defaults to the file or folder name"}
              autoComplete="off"
              onChange={(event) => setName(event.target.value)}
            />
          </div>
          <div>
            <Label htmlFor="mount-path">Mount path in container</Label>
            <Input
              id="mount-path"
              value={mountPath}
              placeholder={
                kind === "file" || kind === "host_file"
                  ? "/app/config.json"
                  : "/data"
              }
              autoComplete="off"
              spellCheck={false}
              className="font-mono"
              onChange={(event) => setMountPath(event.target.value)}
            />
          </div>
          {isHostKind && (
            <div>
              <Label htmlFor="mount-source">Path on the server</Label>
              <Input
                id="mount-source"
                value={sourcePath}
                placeholder={kind === "host_file" ? "/srv/app/config.json" : "/srv/app/data"}
                autoComplete="off"
                spellCheck={false}
                className="font-mono"
                onChange={(event) => setSourcePath(event.target.value)}
              />
              <p className="mt-1 text-[11px] text-faint">
                Absolute path on the target server (on the local server for this install). It must
                already exist there.
              </p>
            </div>
          )}
          {kind === "file" && (
            <div>
              <Label htmlFor="mount-content">File content</Label>
              <Textarea
                id="mount-content"
                value={contentLoading ? "Loading…" : content}
                disabled={contentLoading}
                placeholder={"{\n  \"key\": \"value\"\n}"}
                className="min-h-40 font-mono text-[12px]"
                onChange={(event) => setContent(event.target.value)}
              />
              <p className="mt-1 text-[11px] text-faint">
                Stored in Meghify and copied into the container at the mount path on each
                deployment, replacing any file the image ships there.
              </p>
            </div>
          )}
          <label className="flex items-center gap-2 text-[12px] text-ink">
            <input
              type="checkbox"
              checked={readOnly}
              onChange={(event) => setReadOnly(event.target.checked)}
            />
            Read-only inside the container
            {kind === "file" && <span className="text-faint">(copied as mode 0444)</span>}
          </label>
          <p className="text-[11px] leading-relaxed text-faint">
            Changes take effect on the next deployment.
            {isHostKind ? " Deleting this mount never deletes the host path itself." : ""}
          </p>
        </div>
      </Modal>
    </Card>
  );
}

/**
 * Build and deployment output. Live lines arrive over SSE and are appended to
 * the stored log so a refresh never loses the tail of a build. The header
 * carries refresh, download and find-in-logs controls like Coolify's viewer.
 */
function DeploymentLogs({
  deployment,
  serverName,
}: {
  deployment?: Deployment;
  serverName: string;
}) {
  const queryClient = useQueryClient();
  const [lines, setLines] = useState<string[]>([]);
  const [query, setQuery] = useState("");
  const [reload, setReload] = useState(0);
  const [showTimestamps, setShowTimestampsState] = useState(initialShowTimestamps);
  const bottom = useRef<HTMLDivElement>(null);
  const deploymentId = deployment?.id;

  const setShowTimestamps = (value: boolean) => {
    setShowTimestampsState(value);
    try {
      window.localStorage.setItem("meghify.log-timestamps", value ? "1" : "0");
    } catch {
      // ignore
    }
  };

  const cancel = useMutation({
    mutationFn: () => api.delete(`/deployments/${deploymentId}`),
    onSuccess: async () => {
      toast.success("Deployment canceled — the build was stopped");
      await queryClient.invalidateQueries({ queryKey: ["deployments"] });
    },
    onError: (error) => toast.error(errorText(error)),
  });

  useEffect(() => {
    setLines([]);
    if (!deploymentId) return;

    const controller = new AbortController();
    (async () => {
      try {
        const response = await fetch(`/api/deployments/${deploymentId}/logs?timestamps=1`, {
          credentials: "same-origin",
          signal: controller.signal,
        });
        if (response.ok) setLines((await response.text()).split("\n"));

        for await (const event of streamEvents(`/api/stream?channel=deployment:${deploymentId}&replay=0`, controller.signal)) {
          if (event.event === "log" && typeof event.line === "string") {
            // Stored lines carry a timestamp prefix; synthesize the same
            // shape for live lines from the event's `at` so the toggle
            // renders both uniformly.
            const at = typeof event.at === "string" ? event.at : "";
            const line = at ? `${at} ${event.line}` : event.line;
            setLines((current) => [...current, line]);
          }
        }
      } catch {
        // Streams are abandoned silently; a reconnect attempt follows.
      }
    })();

    return () => controller.abort();
  }, [deploymentId, reload]);

  const needle = query.trim().toLowerCase();
  const matches = needle
    ? lines.filter((line) => splitLogTimestamp(line).rest.toLowerCase().includes(needle)).length
    : 0;

  useEffect(() => {
    if (!needle) bottom.current?.scrollIntoView({ block: "end" });
  }, [lines, needle]);

  if (!deployment) {
    return (
      <Card>
        <CardContent className="py-8 text-center text-[12px] text-muted">
          This application has never been deployed, so there are no build logs.
        </CardContent>
      </Card>
    );
  }

  const download = () => {
    const visible = lines.map((line) => visibleLogLine(line, showTimestamps));
    const blob = new Blob([visible.join("\n")], { type: "text/plain;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    const anchor = document.createElement("a");
    anchor.href = url;
    anchor.download = `deployment-${deployment.id.slice(0, 8)}.log`;
    anchor.click();
    URL.revokeObjectURL(url);
  };

  return (
    <Card className="overflow-hidden">
      <CardHeader>
        <CardTitle>Build output</CardTitle>
        <div className="flex flex-wrap items-center gap-3">
          <span className="hidden font-mono text-[11px] text-faint sm:block">
            {deployment.commitSha ? deployment.commitSha.slice(0, 7) : deployment.id.slice(0, 8)} ·{" "}
            {serverName}
          </span>
          <DeploymentStatus status={deployment.status} />
          {isDeploymentInFlight(deployment.status) && (
            <Button
              variant="danger"
              size="sm"
              disabled={cancel.isPending}
              onClick={() => {
                if (
                  window.confirm(
                    "Kill this build? The build process is stopped, its helper container removed, and the deployment is canceled. The previous release keeps running.",
                  )
                ) {
                  cancel.mutate();
                }
              }}
            >
              <Scissors className="h-3.5 w-3.5" />
              Kill build
            </Button>
          )}
        </div>
      </CardHeader>
      <CardContent className="p-0">
        <TableToolbar
          left={
            <div className="relative max-w-sm">
              <Search className="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2 text-faint" />
              <Input
                value={query}
                onChange={(event) => setQuery(event.target.value)}
                placeholder="Find in logs"
                className="pl-8"
              />
            </div>
          }
          right={
            <>
              {needle && (
                <span className="text-[11px] text-muted">
                  {matches === 1 ? "1 match" : `${matches} matches`}
                </span>
              )}
              <TimestampsToggle checked={showTimestamps} onChange={setShowTimestamps} />
              <Button
                variant="ghost"
                size="icon"
                title="Reload the log"
                onClick={() => setReload((value) => value + 1)}
              >
                <RefreshCw className="h-3.5 w-3.5" />
              </Button>
              <Button
                variant="ghost"
                size="icon"
                title="Download the log"
                onClick={download}
                disabled={lines.length === 0}
              >
                <Download className="h-3.5 w-3.5" />
              </Button>
            </>
          }
        />
        <pre className="max-h-[26rem] overflow-auto rounded-b-xl bg-[#0f1117] p-3.5 font-mono text-[11px] leading-relaxed text-zinc-200">
          {lines.map((line, index) => (
            <LogLine key={index} line={line} needle={needle} showTimestamps={showTimestamps} />
          ))}
          <div ref={bottom} />
        </pre>
      </CardContent>
    </Card>
  );
}

const LOG_TIMESTAMP_PREFIX =
  /^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:?\d{2})?)\s+/;

/** Splits a leading RFC3339 timestamp (Docker log timestamps / stored build-log prefix) from the message. */
function splitLogTimestamp(line: string): { ts: string | null; rest: string } {
  const match = LOG_TIMESTAMP_PREFIX.exec(line);
  return match ? { ts: match[1], rest: line.slice(match[0].length) } : { ts: null, rest: line };
}

const LOG_MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

/** Human-readable log timestamp: 2026-Dec-08 18:46:57 (browser-local time). */
function formatLogTimestamp(ts: string): string {
  const date = new Date(ts);
  if (Number.isNaN(date.getTime())) return ts;
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${date.getFullYear()}-${LOG_MONTHS[date.getMonth()]}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}`;
}

/** The line as shown in the viewer/download for the current toggle state. */
function visibleLogLine(line: string, showTimestamps: boolean): string {
  const { ts, rest } = splitLogTimestamp(line);
  if (!ts) return line;
  return showTimestamps ? `${formatLogTimestamp(ts)} ${rest}` : rest;
}

function initialShowTimestamps(): boolean {
  try {
    return window.localStorage.getItem("meghify.log-timestamps") === "1";
  } catch {
    return false;
  }
}

function TimestampsToggle({
  checked,
  onChange,
}: {
  checked: boolean;
  onChange: (value: boolean) => void;
}) {
  return (
    <label className="flex items-center gap-1.5 text-[11px] text-muted" title="Show or hide the timestamp at the start of each line">
      <input
        type="checkbox"
        checked={checked}
        onChange={(event) => onChange(event.target.checked)}
      />
      Timestamps
    </label>
  );
}

/** One log line with Coolify-style tones and search highlighting. */
function LogLine({
  line,
  needle,
  showTimestamps,
}: {
  line: string;
  needle: string;
  showTimestamps: boolean;
}) {
  const { ts, rest } = splitLogTimestamp(line);
  const match = needle !== "" && rest.toLowerCase().includes(needle);
  const parts = match ? highlight(rest, needle) : [rest];
  return (
    <div className={cn(logTone(rest), needle !== "" && !match && "opacity-40")}>
      {showTimestamps && ts && <span className="text-zinc-500">{formatLogTimestamp(ts)} </span>}
      {parts.map((part, index) =>
        index % 2 === 1 ? (
          <mark key={index} className="rounded-sm bg-amber-400/35 px-0.5 text-white">
            {part}
          </mark>
        ) : (
          <span key={index}>{part}</span>
        ),
      )}
    </div>
  );
}

const logTone = (line: string): string => {
  if (line.startsWith("[x]")) return "text-rose-400";
  if (line.startsWith("[ok]")) return "text-emerald-400";
  if (line.startsWith("[!]")) return "text-amber-300";
  if (line.startsWith("[*]")) return "text-violet-400";
  return "text-zinc-200";
};

/** Splits a line so every occurrence of the needle can be highlighted. */
function highlight(line: string, needle: string): string[] {
  const lower = line.toLowerCase();
  const parts: string[] = [];
  let index = 0;
  for (;;) {
    const found = lower.indexOf(needle, index);
    if (found < 0) {
      parts.push(line.slice(index));
      return parts;
    }
    parts.push(line.slice(index, found), line.slice(found, found + needle.length));
    index = found + needle.length;
  }
}

/**
 * The application header keeps one primary domain visible. When a second
 * domain is attached, the primary becomes a dropdown so every domain stays one
 * click away without adding another card to the page.
 */
function DomainLinks({
  app,
  domains,
  fallbackScheme,
  onManage,
}: {
  app: Application;
  domains: Domain[];
  fallbackScheme: string;
  onManage?: () => void;
}) {
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!open) return;
    const onDocumentClick = (event: MouseEvent) => {
      if (ref.current && !ref.current.contains(event.target as Node)) setOpen(false);
    };
    document.addEventListener("mousedown", onDocumentClick);
    return () => document.removeEventListener("mousedown", onDocumentClick);
  }, [open]);

  const seen = new Set<string>();
  const links = domains
    .filter((domain) => {
      if (seen.has(domain.host)) return false;
      seen.add(domain.host);
      return true;
    })
    .map((domain) => ({
      host: domain.host,
      path: domain.path || "",
      scheme: domain.tlsEnabled ? "https" : "http",
    }));
  if (app.fqdn && !seen.has(app.fqdn)) {
    links.unshift({
      host: app.fqdn,
      path: "",
      scheme: fallbackScheme,
    });
  }
  if (links.length === 0) return null;

  const primary = links.find((link) => link.host === app.fqdn) ?? links[0];
  const ordered = [primary, ...links.filter((link) => link !== primary)];
  const label = `${primary.scheme}://${primary.host}${primary.path}`;
  const external = (link: (typeof links)[number]) => `${link.scheme}://${link.host}${link.path}`;

  if (links.length === 1) {
    return (
      <a
        href={external(primary)}
        target="_blank"
        rel="noreferrer"
        className="text-[12px] text-brand hover:underline"
      >
        {label}
      </a>
    );
  }

  return (
    <div className="relative" ref={ref}>
      <button
        type="button"
        aria-haspopup="true"
        aria-expanded={open}
        onClick={() => setOpen((value) => !value)}
        className="flex items-center gap-1 text-[12px] text-brand hover:underline"
      >
        {label}
        <ChevronDown className={cn("h-3.5 w-3.5 transition-transform", open && "rotate-180")} />
      </button>
      {open && (
        <div className="absolute left-0 z-40 mt-1.5 w-80 max-w-[calc(100vw-2rem)] overflow-hidden rounded-xl border border-line/80 bg-base py-1 shadow-[var(--shadow-dropdown)]">
          {ordered.map((link) => (
            <a
              key={`${link.host}${link.path}`}
              href={external(link)}
              target="_blank"
              rel="noreferrer"
              className="flex items-center gap-2 px-3 py-2 font-mono text-[11.5px] text-brand transition-colors hover:bg-recessed"
            >
              <Globe className="h-3.5 w-3.5 shrink-0 text-faint" />
              <span className="truncate">{external(link)}</span>
            </a>
          ))}
          {onManage && (
            <>
              <div className="my-1 border-t border-line/50" />
              <button
                type="button"
                onClick={() => {
                  setOpen(false);
                  onManage();
                }}
                className="flex w-full items-center gap-2 px-3 py-1.5 text-left text-[12px] text-ink transition-colors hover:bg-recessed"
              >
                <Settings className="h-3.5 w-3.5 text-muted" />
                Manage domains
              </button>
            </>
          )}
        </div>
      )}
    </div>
  );
}

/** The header's Actions dropdown, mirroring Coolify's redeploy menu. */
function ActionsMenu({
  deployPending,
  busy,
  onRedeploy,
  onRedeployNoCache,
  onRestart,
  onStop,
}: {
  deployPending: boolean;
  busy: boolean;
  onRedeploy: () => void;
  onRedeployNoCache: () => void;
  onRestart: () => void;
  onStop: () => void;
}) {
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!open) return;
    const onDocumentClick = (event: MouseEvent) => {
      if (ref.current && !ref.current.contains(event.target as Node)) setOpen(false);
    };
    document.addEventListener("mousedown", onDocumentClick);
    return () => document.removeEventListener("mousedown", onDocumentClick);
  }, [open]);

  const item =
    "flex w-full items-center gap-2 px-3 py-1.5 text-left text-[12px] text-ink transition-colors hover:bg-recessed disabled:opacity-50";
  const run = (action: () => void) => () => {
    setOpen(false);
    action();
  };

  return (
    <div className="relative" ref={ref}>
      <Button variant="neutral" onClick={() => setOpen((value) => !value)}>
        Actions
        <ChevronDown className={cn("h-3.5 w-3.5 transition-transform", open && "rotate-180")} />
      </Button>
      {open && (
        <div className="absolute right-0 z-40 mt-1.5 w-56 overflow-hidden rounded-xl border border-line/80 bg-base py-1 shadow-[var(--shadow-dropdown)]">
          <button className={item} onClick={run(onRedeploy)} disabled={deployPending || busy}>
            <Play className="h-3.5 w-3.5" />
            Redeploy
          </button>
          <button className={item} onClick={run(onRedeployNoCache)} disabled={deployPending || busy}>
            <Play className="h-3.5 w-3.5" />
            Redeploy (without cache)
          </button>
          <div className="my-1 border-t border-line/50" />
          <button className={item} onClick={run(onRestart)}>
            <RotateCcw className="h-3.5 w-3.5" />
            Restart
          </button>
          <button className={item} onClick={run(onStop)}>
            <Square className="h-3.5 w-3.5" />
            Stop
          </button>
        </div>
      )}
    </div>
  );
}

/**
 * Container stdout/stderr. The endpoint streams plain text as the process
 * writes, so "Stream live" follows the application in real time — the
 * counterpart to Coolify's Runtime Logs view.
 */
function RuntimeLogs({ applicationId, running }: { applicationId: string; running: boolean }) {
  const [lines, setLines] = useState<string[]>([]);
  const [tail, setTail] = useState("500");
  const [follow, setFollow] = useState(true);
  const [showTimestamps, setShowTimestampsState] = useState(initialShowTimestamps);
  const setShowTimestamps = (value: boolean) => {
    setShowTimestampsState(value);
    try {
      window.localStorage.setItem("meghify.log-timestamps", value ? "1" : "0");
    } catch {
      // ignore
    }
  };
  const [query, setQuery] = useState("");
  const [reload, setReload] = useState(0);
  const [error, setError] = useState("");
  const bottom = useRef<HTMLDivElement>(null);

  useEffect(() => {
    setLines([]);
    setError("");
    const controller = new AbortController();
    (async () => {
      try {
        const response = await fetch(
          `/api/applications/${applicationId}/logs?timestamps=1&tail=${encodeURIComponent(tail)}${
            follow ? "&follow=1" : ""
          }`,
          { credentials: "same-origin", signal: controller.signal },
        );
        if (!response.ok) {
          setError(`request failed with ${response.status}`);
          return;
        }
        if (!response.body) return;
        const reader = response.body.getReader();
        const decoder = new TextDecoder();
        let buffer = "";
        for (;;) {
          const { value, done } = await reader.read();
          if (done) break;
          buffer += decoder.decode(value, { stream: true });
          const parts = buffer.split("\n");
          buffer = parts.pop() ?? "";
          if (parts.length > 0) setLines((current) => [...current, ...parts]);
        }
        if (buffer !== "") setLines((current) => [...current, buffer]);
      } catch {
        // Aborted on unmount or by a control change; the next effect retries.
      }
    })();
    return () => controller.abort();
  }, [applicationId, tail, follow, reload]);

  const needle = query.trim().toLowerCase();
  const matches = needle
    ? lines.filter((line) => splitLogTimestamp(line).rest.toLowerCase().includes(needle)).length
    : 0;

  useEffect(() => {
    if (!needle) bottom.current?.scrollIntoView({ block: "end" });
  }, [lines, needle]);

  const download = () => {
    const visible = lines.map((line) => visibleLogLine(line, showTimestamps));
    const blob = new Blob([visible.join("\n")], { type: "text/plain;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    const anchor = document.createElement("a");
    anchor.href = url;
    anchor.download = "runtime.log";
    anchor.click();
    URL.revokeObjectURL(url);
  };

  return (
    <Card className="overflow-hidden">
      <CardHeader>
        <CardTitle>Runtime logs</CardTitle>
        {!running && <span className="text-[11px] font-medium text-warn">container is not running</span>}
      </CardHeader>
      <CardContent className="p-0">
        <TableToolbar
          left={
            <div className="relative max-w-sm">
              <Search className="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2 text-faint" />
              <Input
                value={query}
                onChange={(event) => setQuery(event.target.value)}
                placeholder="Find in logs"
                className="pl-8"
              />
            </div>
          }
          right={
            <>
              {needle && (
                <span className="text-[11px] text-muted">
                  {matches === 1 ? "1 match" : `${matches} matches`}
                </span>
              )}
              <label className="flex items-center gap-1.5 text-[11px] text-muted">
                <input
                  type="checkbox"
                  checked={follow}
                  onChange={(event) => setFollow(event.target.checked)}
                />
                Stream live
              </label>
              <TimestampsToggle checked={showTimestamps} onChange={setShowTimestamps} />
              <Select
                value={tail}
                onChange={(event) => setTail(event.target.value)}
                className="w-28"
              >
                <option value="100">100 lines</option>
                <option value="500">500 lines</option>
                <option value="2000">2000 lines</option>
                <option value="all">All</option>
              </Select>
              <Button
                variant="ghost"
                size="icon"
                title="Reload the log"
                onClick={() => setReload((value) => value + 1)}
              >
                <RefreshCw className="h-3.5 w-3.5" />
              </Button>
              <Button
                variant="ghost"
                size="icon"
                title="Download the log"
                onClick={download}
                disabled={lines.length === 0}
              >
                <Download className="h-3.5 w-3.5" />
              </Button>
            </>
          }
        />
        <pre className="max-h-[26rem] overflow-auto rounded-b-xl bg-[#0f1117] p-3.5 font-mono text-[11px] leading-relaxed text-zinc-200">
          {error !== "" && <div className="text-rose-400">{error}</div>}
          {lines.length === 0 && error === "" && (
            <div className="text-zinc-400">
              {running
                ? follow
                  ? "Streaming — output appears as the application writes it."
                  : "No output in the selected window."
                : "Start the application to see runtime logs."}
            </div>
          )}
          {lines.map((line, index) => (
            <LogLine key={index} line={line} needle={needle} showTimestamps={showTimestamps} />
          ))}
          <div ref={bottom} />
        </pre>
      </CardContent>
    </Card>
  );
}

/**
 * The full update payload for an application. PUT replaces every field, so the
 * stored record supplies the defaults and the card supplies its overrides.
 */
function applicationPayload(app: Application, overrides: Record<string, unknown>) {
  return {
    name: app.name,
    description: app.description,
    gitRepository: app.gitRepository,
    gitBranch: app.gitBranch,
    buildPack: app.buildPack,
    dockerfile: app.dockerfile,
    baseDirectory: app.baseDirectory,
    port: app.port,
    healthCheck: app.healthCheck,
    nodeId: app.nodeId,
    autoDeploy: app.autoDeploy,
    portMappings: app.portMappings,
    redirectHttps: app.redirectHttps,
    cpuLimit: app.cpuLimit,
    memoryLimit: app.memoryLimit,
    cpuShares: app.cpuShares,
    cpusetCpus: app.cpusetCpus,
    memoryReservationBytes: app.memoryReservationBytes,
    memorySwapBytes: app.memorySwapBytes,
    swappiness: app.swappiness,
    resourceGuardEnabled: app.resourceGuardEnabled,
    resourceGuardCpuAction: app.resourceGuardCpuAction,
    resourceGuardMemoryAction: app.resourceGuardMemoryAction,
    resourceGuardCpuPercent: app.resourceGuardCpuPercent,
    resourceGuardMemoryPercent: app.resourceGuardMemoryPercent,
    preDeployCommand: app.preDeployCommand,
    postDeployCommand: app.postDeployCommand,
    installCommand: app.installCommand,
    buildCommand: app.buildCommand,
    startCommand: app.startCommand,
    ...overrides,
  };
}

/** "512m" / "2g" / plain bytes → bytes; junk means "leave the engine default". */
function parseMemoryLimit(value: string): number {
  const raw = value.trim().toLowerCase();
  if (raw === "") return 0;
  let multiplier = 1;
  let number = raw;
  const suffix = raw.slice(-1);
  if (suffix === "k") {
    multiplier = 1024;
    number = raw.slice(0, -1);
  } else if (suffix === "m") {
    multiplier = 1024 * 1024;
    number = raw.slice(0, -1);
  } else if (suffix === "g") {
    multiplier = 1024 * 1024 * 1024;
    number = raw.slice(0, -1);
  }
  const parsed = Number(number.trim());
  if (!Number.isFinite(parsed) || parsed < 0) return 0;
  return Math.round(parsed * multiplier);
}

/** Coolify-style Networking card: the port the app listens on and what is published. */
function NetworkingCard({ app, applicationId }: { app: Application; applicationId: string }) {
  const queryClient = useQueryClient();
  const [port, setPort] = useState(String(app.port));
  const [mappings, setMappings] = useState(app.portMappings);

  useEffect(() => {
    setPort(String(app.port));
    setMappings(app.portMappings);
  }, [app.id, app.port, app.portMappings]);

  const labels = useQuery({
    queryKey: ["application-labels", applicationId],
    queryFn: () => api.get<string[]>(`/applications/${applicationId}/labels`),
  });

  const save = useMutation({
    mutationFn: () =>
      api.put<Application>(
        `/applications/${applicationId}`,
        applicationPayload(app, { port: Number(port) || 0, portMappings: mappings.trim() }),
      ),
    onSuccess: async () => {
      toast.success("Networking saved — redeploy to apply");
      await queryClient.invalidateQueries({ queryKey: ["applications", applicationId] });
      await queryClient.invalidateQueries({ queryKey: ["application-labels", applicationId] });
    },
    onError: (error) => toast.error(errorText(error)),
  });

  return (
    <div className="space-y-3">
      <Card>
        <CardHeader>
          <CardTitle>Networking</CardTitle>
          <Link
            to="/help"
            className="text-[11px] font-medium text-brand hover:underline"
          >
            Port binding help
          </Link>
        </CardHeader>
        <CardContent className="space-y-3">
          <div className="grid gap-3 sm:grid-cols-2">
            <div>
              <Label htmlFor="net-port">Container port</Label>
              <Input
                id="net-port"
                type="number"
                value={port}
                onChange={(event) => setPort(event.target.value)}
              />
              <p className="mt-1 text-[10.5px] text-faint">
                The port the application listens on inside the container; the proxy routes to it.
                Meghify passes this as <code className="font-mono text-ink">PORT</code> unless the app already defines it.
                Containers have isolated networks, so different apps can both use 3000.
              </p>
            </div>
            <div>
              <Label htmlFor="net-mappings">Port mappings</Label>
              <Input
                id="net-mappings"
                value={mappings}
                onChange={(event) => setMappings(event.target.value)}
                placeholder="8085:3000"
              />
              <p className="mt-1 text-[10.5px] text-faint">
                Publish container ports on the host: hostPort:containerPort, comma separated.
              </p>
            </div>
          </div>
          <div className="space-y-1.5">
            <Row label="Container name" value={containerName(app)} />
            <Row label="Docker network" value={networkName(app)} />
            <Row label="Network alias" value={containerName(app)} />
          </div>
          <div className="flex justify-end border-t border-line/50 pt-3">
            <Button variant="primary" size="sm" disabled={save.isPending} onClick={() => save.mutate()}>
              Save changes
            </Button>
          </div>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>Proxy routing</CardTitle>
          <span className="text-[11px] text-faint">
            the config Traefik serves now — domain edits apply instantly
          </span>
        </CardHeader>
        <CardContent>
          {labels.isLoading ? (
            <p className="text-[12px] text-muted">Loading routing…</p>
          ) : (
            <pre className="max-h-72 overflow-auto rounded-lg border border-line/70 bg-[#0f1117] p-3.5 font-mono text-[11px] leading-relaxed text-zinc-200">
              {(labels.data ?? []).join("\n") || "no routing"}
            </pre>
          )}
        </CardContent>
      </Card>
    </div>
  );
}

/** Coolify-style Runtime card: container limits and deployment lifecycle hooks. */
function RuntimeCard({ app, applicationId }: { app: Application; applicationId: string }) {
  const queryClient = useQueryClient();
  const [cpu, setCpu] = useState(app.cpuLimit ? String(app.cpuLimit) : "");
  const [memory, setMemory] = useState(app.memoryLimit ? String(app.memoryLimit) : "");
  const [pre, setPre] = useState(app.preDeployCommand);
  const [post, setPost] = useState(app.postDeployCommand);

  useEffect(() => {
    setCpu(app.cpuLimit ? String(app.cpuLimit) : "");
    setMemory(app.memoryLimit ? String(app.memoryLimit) : "");
    setPre(app.preDeployCommand);
    setPost(app.postDeployCommand);
  }, [app.id, app.cpuLimit, app.memoryLimit, app.preDeployCommand, app.postDeployCommand]);

  const save = useMutation({
    mutationFn: () =>
      api.put<Application>(
        `/applications/${applicationId}`,
        applicationPayload(app, {
          cpuLimit: Number(cpu) || 0,
          memoryLimit: parseMemoryLimit(memory),
          preDeployCommand: pre.trim(),
          postDeployCommand: post.trim(),
        }),
      ),
    onSuccess: async () => {
      toast.success("Runtime saved — live limits updated where the container is running");
      await queryClient.invalidateQueries({ queryKey: ["applications", applicationId] });
    },
    onError: (error) => toast.error(error.message),
  });

  const apply = useMutation({
    mutationFn: () => api.post<Application>(`/applications/${applicationId}/apply-limits`),
    onSuccess: () => toast.success("Saved CPU and memory limits applied to the running container"),
    onError: (error) => toast.error(error.message),
  });

  return (
    <div className="space-y-3">
      <Card>
        <CardHeader>
          <CardTitle>Runtime</CardTitle>
        </CardHeader>
        <CardContent className="space-y-3">
          <div className="grid gap-3 sm:grid-cols-2">
            <div>
              <Label htmlFor="rt-cpu">CPU limit</Label>
              <Input
                id="rt-cpu"
                value={cpu}
                onChange={(event) => setCpu(event.target.value)}
                placeholder="unlimited"
              />
              <p className="mt-1 text-[10.5px] text-faint">
                Fraction of one core, e.g. 1.5. Empty keeps the engine default.
              </p>
              <div className="mt-2 flex flex-wrap gap-1.5">
                {["0.5", "1", "2"].map((preset) => (
                  <button
                    key={preset}
                    type="button"
                    onClick={() => setCpu(preset)}
                    className="rounded-full border border-line/70 bg-recessed/70 px-2.5 py-0.5 text-[10.5px] font-medium text-muted transition-colors hover:bg-subtle hover:text-ink"
                  >
                    {preset} core{preset === "1" ? "" : "s"}
                  </button>
                ))}
              </div>
            </div>
            <div>
              <Label htmlFor="rt-memory">Memory limit</Label>
              <Input
                id="rt-memory"
                value={memory}
                onChange={(event) => setMemory(event.target.value)}
                placeholder="512m · 2g · bytes"
              />
              <p className="mt-1 text-[10.5px] text-faint">
                Accepts 512m, 2g or a plain byte count. Empty keeps the engine default.
              </p>
              <div className="mt-2 flex flex-wrap gap-1.5">
                {["256m", "512m", "1g", "2g"].map((preset) => (
                  <button
                    key={preset}
                    type="button"
                    onClick={() => setMemory(preset)}
                    className="rounded-full border border-line/70 bg-recessed/70 px-2.5 py-0.5 text-[10.5px] font-medium text-muted transition-colors hover:bg-subtle hover:text-ink"
                  >
                    {preset}
                  </button>
                ))}
              </div>
            </div>
          </div>

          <p className="rounded-lg border border-line/60 bg-recessed/55 px-3 py-2 text-[11px] leading-relaxed text-muted">
            Saved limits are pushed to the running container immediately when the engine is reachable. They also apply to every future deployment.
          </p>

          <div className="grid gap-3 sm:grid-cols-2">
            <div>
              <Label htmlFor="rt-pre">Pre-deployment command</Label>
              <Textarea
                id="rt-pre"
                rows={2}
                value={pre}
                onChange={(event) => setPre(event.target.value)}
                placeholder="php artisan down"
              />
              <p className="mt-1 text-[10.5px] text-faint">
                Runs in the previous container before the swap; a failure aborts the deployment.
              </p>
            </div>
            <div>
              <Label htmlFor="rt-post">Post-deployment command</Label>
              <Textarea
                id="rt-post"
                rows={2}
                value={post}
                onChange={(event) => setPost(event.target.value)}
                placeholder="php artisan migrate --force"
              />
              <p className="mt-1 text-[10.5px] text-faint">
                Runs in the new container once it is live; a failure marks the deployment failed.
              </p>
            </div>
          </div>

          <div className="flex flex-wrap items-center justify-between gap-2 border-t border-line/50 pt-3">
            <p className="text-[10.5px] text-faint">
              Applying limits also clears a temporary resource-guard CPU throttle.
            </p>
            <div className="flex items-center gap-2">
              <Button loading={apply.isPending}
                variant="neutral"
                size="sm"
                disabled={apply.isPending}
                onClick={() => apply.mutate()}
              >
                {apply.isPending ? "Applying…" : "Apply limits now"}
              </Button>
              <Button variant="primary" size="sm" disabled={save.isPending} onClick={() => save.mutate()}>
                Save changes
              </Button>
            </div>
          </div>
        </CardContent>
      </Card>
    </div>
  );
}

/** Coolify-style Danger zone: a two-step delete with cleanup options. */
function DangerCard({ app, applicationId }: { app: Application; applicationId: string }) {
  const [deleteOpen, setDeleteOpen] = useState(false);

  return (
    <Card className="border-danger/25">
      <CardHeader>
        <CardTitle>Danger zone</CardTitle>
      </CardHeader>
      <CardContent>
        <div className="flex flex-wrap items-center justify-between gap-3 rounded-md border border-danger/25 bg-danger/5 p-3">
          <div className="min-w-0">
            <div className="flex items-center gap-2 text-[12.5px] font-medium">
              Delete application
              <span className="rounded-full bg-danger/15 px-1.5 py-0.5 text-[10px] font-medium text-danger">
                Permanent
              </span>
            </div>
            <p className="mt-1 max-w-xl text-[11px] leading-relaxed text-muted">
              Permanently delete {app.name}, stop its containers, and remove the selected Docker
              resources and configuration. Active deployments stop, and the application cannot be
              restored.
            </p>
          </div>
          <Button variant="danger" onClick={() => setDeleteOpen(true)}>
            <Trash2 className="h-4 w-4" />
            Delete application
          </Button>
        </div>
      </CardContent>

      <DeleteApplicationDialog
        app={app}
        applicationId={applicationId}
        open={deleteOpen}
        onClose={() => setDeleteOpen(false)}
      />
    </Card>
  );
}

/**
 * The two-step delete: pick the cleanup options first, then type the resource
 * name to confirm — the same guard rails Coolify uses.
 */
function DeleteApplicationDialog({
  app,
  applicationId,
  open,
  onClose,
}: {
  app: Application;
  applicationId: string;
  open: boolean;
  onClose: () => void;
}) {
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const [step, setStep] = useState<1 | 2>(1);
  const [options, setOptions] = useState({ volumes: true, networks: true, config: true, cleanup: true });
  const [confirmName, setConfirmName] = useState("");

  useEffect(() => {
    if (!open) return;
    setStep(1);
    setConfirmName("");
    setOptions({ volumes: true, networks: true, config: true, cleanup: true });
  }, [open]);

  const remove = useMutation({
    mutationFn: () =>
      api.delete<{
        volumesRemoved: number;
        networkRemoved: boolean;
        configRemoved: boolean;
        spaceReclaimed: number;
      }>(
        `/applications/${applicationId}?volumes=${options.volumes ? 1 : 0}&networks=${
          options.networks ? 1 : 0
        }&config=${options.config ? 1 : 0}&cleanup=${options.cleanup ? 1 : 0}`,
      ),
    onSuccess: async () => {
      toast.success(`${app.name} deleted`);
      await queryClient.invalidateQueries({ queryKey: ["applications"] });
      navigate({ to: "/projects" });
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const toggle = (key: keyof typeof options, label: string) => (
    <label className="flex items-center justify-between gap-3 rounded-md bg-recessed px-3 py-2 text-[12px]">
      {label}
      <input
        type="checkbox"
        checked={options[key]}
        onChange={(event) => setOptions({ ...options, [key]: event.target.checked })}
      />
    </label>
  );

  return (
    <Modal
      open={open}
      onClose={onClose}
      title="Delete application?"
      footer={
        step === 1 ? (
          <>
            <Button variant="ghost" onClick={onClose}>
              Cancel
            </Button>
            <Button variant="danger" onClick={() => setStep(2)}>
              Continue
            </Button>
          </>
        ) : (
          <>
            <Button variant="neutral" onClick={() => setStep(1)}>
              Back
            </Button>
            <Button
              variant="danger"
              disabled={confirmName !== app.name || remove.isPending}
              onClick={() => remove.mutate()}
            >
              Continue
            </Button>
          </>
        )
      }
    >
      {step === 1 ? (
        <div className="space-y-2">
          {toggle("volumes", "Permanently delete all volumes associated with this resource.")}
          {toggle("networks", "Permanently delete all non-predefined networks associated with this resource.")}
          {toggle("config", "Permanently delete all configuration files from the server.")}
          {toggle("cleanup", "Run Docker Cleanup (remove unused images and builder cache).")}
        </div>
      ) : (
        <div className="space-y-3">
          <div className="rounded-md border border-danger/40 bg-danger/10 px-3 py-2.5">
            <div className="flex items-center gap-2 text-[12px] font-semibold text-danger">
              <TriangleAlert className="h-3.5 w-3.5" />
              Warning
            </div>
            <p className="mt-1 text-[11.5px] leading-relaxed text-danger/90">
              This operation is permanent and cannot be undone. Please think again before
              proceeding!
            </p>
          </div>

          <div>
            <div className="text-[12px] font-semibold">The following actions will be performed:</div>
            <ul className="mt-1.5 space-y-1 text-[11.5px] text-danger/90">
              <li>- Permanently delete this resource and its selected Docker resources.</li>
              {options.volumes && (
                <li>- Permanently delete all volumes associated with this resource.</li>
              )}
              {options.networks && (
                <li>- Permanently delete all non-predefined networks associated with this resource.</li>
              )}
              {options.config && <li>- Permanently delete all configuration files from the server.</li>}
              {options.cleanup && (
                <li>- Run Docker Cleanup (remove unused images and builder cache).</li>
              )}
            </ul>
          </div>

          <div>
            <div className="text-[12px] font-semibold text-ink">Confirm actions</div>
            <p className="mt-0.5 text-[11px] text-muted">
              Enter the resource name to confirm permanent deletion
            </p>
            <div className="mt-1.5 flex items-center justify-between gap-3 rounded-lg border border-line/70 bg-recessed px-3 py-2 font-mono text-[12px] text-ink">
              <span className="truncate">{app.name}</span>
              <button
                type="button"
                title="Copy the name"
                className="shrink-0 text-muted transition-colors hover:text-ink"
                onClick={() => navigator.clipboard?.writeText(app.name)}
              >
                <Copy className="h-3.5 w-3.5" />
              </button>
            </div>
          </div>

          <div>
            <Label htmlFor="confirm-delete-name">Resource name</Label>
            <Input
              id="confirm-delete-name"
              value={confirmName}
              onChange={(event) => setConfirmName(event.target.value)}
              autoFocus
            />
          </div>
        </div>
      )}
    </Modal>
  );
}

export const Route = createFileRoute("/applications/$applicationId")({
  component: ApplicationDetailPage,
});
