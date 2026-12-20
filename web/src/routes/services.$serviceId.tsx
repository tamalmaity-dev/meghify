import { useEffect, useMemo, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  Link,
  createFileRoute,
  useNavigate,
  useParams,
  useSearch,
} from "@tanstack/react-router";
import {
  ChevronLeft,
  ChevronRight,
  Download,
  History,
  Play,
  RefreshCw,
  Square,
  TerminalSquare,
  Trash2,
} from "lucide-react";
import { toast } from "sonner";
import { api } from "@/lib/api";
import { useSession } from "@/lib/session";
import { cn } from "@/lib/utils";
import { PageHeader } from "@/components/app-shell";
import { RuntimeLogs } from "@/components/resources/shared/runtime-logs";
import { XTerminal } from "@/components/terminal";
import {
  applyServiceSettings,
  parseComposeEnv,
  parseComposeVolumes,
} from "@/components/resources/services/compose";
import {
  KIND_LABELS,
  KIND_MONOGRAMS,
  SECTIONS,
  ServiceComposeModal,
  ServiceCredentialsTab,
  ServiceDomainsTab,
  ServiceEnvTab,
  ServiceGeneralTab,
  ServiceMetricsTab,
  ServiceResourcesTab,
  ServiceStorageTab,
  defaultLogRole,
  errorText,
  type Section,
} from "@/components/resources/services";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/input";
import { DestructiveDeleteDialog, resourceCleanupOptions } from "@/components/ui/modal";
import { Dropdown } from "@/components/ui/dropdown";
import { Badge, EmptyState, StatusBadge } from "@/components/ui/badge";
import type { DockerContainerUsage, Service, ServiceCredentials } from "@/lib/types";

export function ServiceDetailPage() {
  const { serviceId } = useParams({ from: "/services/$serviceId" });
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { user } = useSession();
  const isAdmin = user?.role === "admin";
  const { section: initialSection } = useSearch({ from: "/services/$serviceId" });
  const [section, setSection] = useState<Section>(() =>
    SECTIONS.some((s) => s.key === initialSection) ? (initialSection as Section) : "general",
  );
  const [form, setForm] = useState({ name: "", description: "", endpointHost: "" });

  const [composeOpen, setComposeOpen] = useState(false);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [revealCredentials, setRevealCredentials] = useState(false);
  const [logContainer, setLogContainer] = useState("");
  const [terminalContainer, setTerminalContainer] = useState("");

  const serviceQuery = useQuery({
    queryKey: ["service", serviceId],
    queryFn: () => api.get<Service>(`/services/${serviceId}`),
    refetchInterval: (query) => (query.state.data?.status === "deploying" ? 2500 : false),
  });
  const service = serviceQuery.data;

  useEffect(() => {
    if (service) {
      setForm({
        name: service.name,
        description: service.description ?? "",
        endpointHost: service.endpointHost ?? "",
      });
    }
  }, [service?.id, service?.updatedAt]);

  const composeQuery = useQuery({
    queryKey: ["service-compose", serviceId],
    queryFn: () => api.get<{ compose: string }>(`/services/${serviceId}/compose`),
    enabled:
      (composeOpen || section === "general" || section === "storage" || section === "env") &&
      isAdmin,
  });

  const usageQuery = useQuery({
    queryKey: ["docker-container-usage"],
    queryFn: () => api.get<DockerContainerUsage[]>("/docker/containers/usage"),
    enabled: section === "metrics" && isAdmin,
    refetchInterval: section === "metrics" ? 15_000 : false,
  });

  const credentialsQuery = useQuery({
    queryKey: ["service-credentials", serviceId],
    queryFn: () => api.get<ServiceCredentials>(`/services/${serviceId}/credentials`),
    enabled: isAdmin && section === "credentials" && revealCredentials,
    staleTime: 0,
  });

  const deployLogQuery = useQuery({
    queryKey: ["service-deploy-log", serviceId],
    queryFn: () => api.get<{ log: string }>(`/services/${serviceId}/deploy-log`),
    enabled: isAdmin && (section === "deploymentLogs" || service?.status === "deploying"),
    refetchInterval: service?.status === "deploying" ? 2000 : false,
  });

  const invalidate = async () => {
    await queryClient.invalidateQueries({ queryKey: ["service", serviceId] });
    await queryClient.invalidateQueries({ queryKey: ["services"] });
  };

  /** Persists one compose service's image/restart edits into the definition. */
  const saveComposeServiceSettings = async (
    serviceName: string,
    settings: { image: string; restart: string },
  ): Promise<boolean> => {
    const next = applyServiceSettings(composeQuery.data?.compose ?? "", serviceName, settings);
    if (next === (composeQuery.data?.compose ?? "")) return true;
    const ok = await saveComposeText(next);
    if (ok) toast.success(`${serviceName} saved — redeploy to apply`);
    return ok;
  };

  /** Persists an edited compose definition; the stack picks it up on next deploy. */
  const saveComposeText = async (compose: string): Promise<boolean> => {
    try {
      await api.put<Service>(`/services/${serviceId}`, { compose });
      await queryClient.invalidateQueries({ queryKey: ["service-compose", serviceId] });
      await invalidate();
      return true;
    } catch (error) {
      toast.error(errorText(error));
      return false;
    }
  };

  // Configuration fields (admin email, passwords, env) save through the
  // structured Service configuration panel; this mutation owns the plain
  // service details only.
  const save = useMutation({
    mutationFn: () =>
      api.put<Service>(`/services/${serviceId}`, {
        name: form.name.trim(),
        description: form.description,
        endpointHost: form.endpointHost.trim(),
      }),
    onSuccess: async () => {
      toast.success("Service configuration saved");
      await queryClient.invalidateQueries({ queryKey: ["service-compose", serviceId] });
      await invalidate();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const deployAction = useMutation({
    mutationFn: () => api.post<Service>(`/services/${serviceId}/deploy`),
    onSuccess: async () => {
      toast.success("Deployment queued");
      await invalidate();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const stopAction = useMutation({
    mutationFn: () => api.post<Service>(`/services/${serviceId}/stop`),
    onSuccess: async () => {
      toast.success("Service stopped");
      await invalidate();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const remove = useMutation({
    mutationFn: (options: Record<string, boolean>) =>
      api.delete(
        `/services/${serviceId}?volumes=${options.volumes ? 1 : 0}&networks=${
          options.networks ? 1 : 0
        }&config=${options.config ? 1 : 0}&cleanup=${options.cleanup ? 1 : 0}`,
      ),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ["services"] });
      toast.success("Managed service deleted");
      if (service?.projectId) {
        void navigate({ to: "/projects/$projectId", params: { projectId: service.projectId } });
      } else {
        void navigate({ to: "/projects" });
      }
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const containers = service?.containers ?? [];
  const runningServiceContainers = useMemo(
    () => containers.filter((c) => c.state === "running"),
    [containers],
  );
  const terminalOptions = useMemo(
    () =>
      containers.map((c) => ({
        value: c.name,
        label: c.name,
        description: `${c.service} · ${c.image}`,
        dotClass: c.state === "running" ? "bg-ok" : "bg-faint",
        disabled: c.state !== "running",
      })),
    [containers],
  );
  const activeTerminalContainer =
    terminalContainer &&
    containers.some((c) => c.name === terminalContainer && c.state === "running")
      ? terminalContainer
      : (runningServiceContainers[0]?.name ?? "");

  const serviceIdShort = (service?.id ?? serviceId).slice(0, 8);
  const serviceUsage = useMemo(() => {
    const names = new Set(containers.map((c) => c.name.replace(/^\//, "")));
    return (usageQuery.data ?? []).filter(
      (row) => names.has(row.name.replace(/^\//, "")) || row.name.includes(serviceIdShort),
    );
  }, [containers, usageQuery.data, serviceIdShort]);

  const usageTotals = useMemo(() => {
    let cpu = 0;
    let memory = 0;
    for (const row of serviceUsage) {
      cpu += row.cpuPercent;
      memory += row.memoryBytes;
    }
    return { cpu, memory };
  }, [serviceUsage]);

  const composeText = composeQuery.data?.compose ?? "";
  const volumeMounts = useMemo(() => parseComposeVolumes(composeText), [composeText]);
  const envEntries = useMemo(() => parseComposeEnv(composeText), [composeText]);


  if (serviceQuery.isLoading || !service) {
    return (
      <p className="py-10 text-center text-[12px] text-muted">
        {serviceQuery.isError ? errorText(serviceQuery.error) : "Loading service..."}
      </p>
    );
  }

  const deploying = service.status === "deploying";
  const running = service.status === "running";
  const dirty =
    form.name.trim() !== service.name ||
    form.description !== (service.description ?? "") ||
    form.endpointHost.trim() !== (service.endpointHost ?? "");
  const runningContainers = containers.filter((c) => c.state === "running").length;
  const stoppedContainers = containers.length - runningContainers;
  const composeProject = `meghify-svc-${service.id.slice(0, 8)}`;
  const label = KIND_LABELS[service.kind] ?? service.kind;
  const monogram = KIND_MONOGRAMS[service.kind] ?? service.kind.slice(0, 2).toUpperCase();
  const deployLog = deployLogQuery.data?.log ?? "";
  const logDefaultRole = defaultLogRole(service.kind);

  return (
    <>
      {service.projectId ? (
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
            params={{ projectId: service.projectId }}
            className="transition-colors hover:text-ink"
          >
            {service.projectName ?? "Project"}
          </Link>
          <ChevronRight className="h-3 w-3 text-faint" />
          <span>{service.environmentName ?? "Environment"}</span>
          <ChevronRight className="h-3 w-3 text-faint" />
          <span className="text-ink">{service.name}</span>
        </nav>
      ) : (
        <Link
          to="/projects"
          className="mb-2 inline-flex items-center gap-1 text-[11.5px] text-muted transition-colors hover:text-ink"
        >
          <ChevronLeft className="h-3.5 w-3.5" />
          All projects
        </Link>
      )}

      <PageHeader
        title={service.name}
        description={`${label} managed service${service.description ? ` - ${service.description}` : ""}`}
        actions={
          <div className="flex items-center gap-2">
            {service.pendingRedeploy && service.status !== "deploying" && (
              <span title="Saved compose or environment changes are not deployed yet">
                <Badge className="border-warn/25 bg-warn/12 text-warn">Pending redeploy</Badge>
              </span>
            )}
            <StatusBadge status={service.status} />
            {running && (
              <Button
                variant="neutral"
                size="sm"
                loading={stopAction.isPending}
                disabled={!isAdmin || deploying}
                onClick={() => stopAction.mutate()}
              >
                <Square className="h-3.5 w-3.5" /> Stop
              </Button>
            )}
            <Button
              variant="primary"
              size="sm"
              loading={deployAction.isPending}
              disabled={!isAdmin || deploying}
              onClick={() => deployAction.mutate()}
              title={
                running ? "Recreate the stack with the saved configuration" : "Deploy this service"
              }
            >
              {running ? (
                <>
                  <RefreshCw className="h-3.5 w-3.5" /> Restart
                </>
              ) : (
                <>
                  <Play className="h-3.5 w-3.5" /> {deploying ? "Deploying..." : "Deploy"}
                </>
              )}
            </Button>
          </div>
        }
      />

      {!isAdmin && (
        <p className="mb-4 rounded-lg border border-line/70 bg-recessed/45 px-3 py-2 text-[11.5px] text-muted">
          Members can view this managed service. Changing settings, deploying and viewing
          credentials requires an administrator.
        </p>
      )}

      <div className="grid gap-4 lg:grid-cols-[210px_minmax(0,1fr)]">
        <nav className="flex gap-1 overflow-x-auto pb-1 lg:flex-col lg:overflow-visible lg:pb-0">
          {SECTIONS.map((item) => {
            const Icon = item.icon;
            const activeTab = section === item.key;
            return (
              <Button
                key={item.key}
                variant="ghost"
                onClick={() => setSection(item.key)}
                className={cn(
                  "h-8.5 justify-start gap-2 rounded-lg px-2.5 text-left text-[12.5px] font-normal whitespace-nowrap",
                  activeTab
                    ? item.key === "danger"
                      ? "bg-danger/12 font-medium text-danger hover:bg-danger/12 hover:text-danger"
                      : "bg-brand/12 font-medium text-brand hover:bg-brand/12 hover:text-brand"
                    : "text-muted hover:bg-recessed hover:text-ink",
                  item.key === "danger" &&
                    !activeTab &&
                    "text-danger/80 hover:bg-danger/8 hover:text-danger",
                )}
              >
                <Icon className="h-3.5 w-3.5 shrink-0" />
                {item.label}
              </Button>
            );
          })}
        </nav>

        <div className="min-w-0 space-y-4">
          {section === "general" && (
            <ServiceGeneralTab
              service={service}
              form={form}
              onFormChange={setForm}
              isAdmin={isAdmin}
              label={label}
              monogram={monogram}
              deploying={deploying}
              dirty={dirty}
              saving={save.isPending}
              onSave={() => save.mutate()}
              onOpenCompose={() => setComposeOpen(true)}
            />
          )}

          {section === "credentials" && (
            <ServiceCredentialsTab
              isAdmin={isAdmin}
              revealed={revealCredentials}
              onReveal={() => setRevealCredentials(true)}
              creds={credentialsQuery.data}
              isLoading={credentialsQuery.isLoading}
              isError={credentialsQuery.isError}
              error={credentialsQuery.error}
            />
          )}

          {section === "deploymentLogs" && (
            <Card className="overflow-hidden">
              <CardHeader>
                <CardTitle className="inline-flex items-center gap-2">
                  <History className="h-4 w-4 text-muted" />
                  Deployment log
                </CardTitle>
                <span className="text-[11px] text-faint">
                  {service.lastOperationLog || "No operations recorded yet"}
                </span>
                <Button
                  variant="ghost"
                  size="icon"
                  title="Download the deployment log"
                  disabled={!isAdmin || !deployLog}
                  onClick={() => {
                    const blob = new Blob([deployLog], { type: "text/plain;charset=utf-8" });
                    const url = URL.createObjectURL(blob);
                    const anchor = document.createElement("a");
                    anchor.href = url;
                    anchor.download = `service-${serviceId.slice(0, 8)}-deployment.log`;
                    anchor.click();
                    URL.revokeObjectURL(url);
                  }}
                >
                  <Download className="h-3.5 w-3.5" />
                </Button>
              </CardHeader>
              <CardContent className="p-0">
                {!isAdmin ? (
                  <p className="px-4 py-8 text-center text-[12px] text-muted">
                    Deployment logs are available to administrators.
                  </p>
                ) : deployLogQuery.isLoading ? (
                  <p className="px-4 py-8 text-center text-[12px] text-muted">Loading log...</p>
                ) : (
                  <pre className="max-h-[30rem] overflow-auto bg-[#0f1117] p-3.5 font-mono text-[11px] leading-relaxed whitespace-pre-wrap text-zinc-200">
                    {deployLog ||
                      service.lastOperationLog ||
                      "No deployment output captured yet. Deploy or restart the service and the compose output appears here."}
                  </pre>
                )}
              </CardContent>
            </Card>
          )}

          {section === "domains" && (
            <ServiceDomainsTab
              service={service}
              form={form}
              onFormChange={setForm}
              isAdmin={isAdmin}
              dirty={dirty}
              saving={save.isPending}
              onSave={() => save.mutate()}
            />
          )}

          {section === "env" && (
            <ServiceEnvTab
              service={service}
              isAdmin={isAdmin}
              compose={composeText}
              composeLoading={composeQuery.isLoading}
              envEntries={envEntries}
              onOpenCompose={() => setComposeOpen(true)}
              onSaveCompose={saveComposeText}
            />
          )}

          {section === "resources" && (
            <ServiceResourcesTab
              service={service}
              label={label}
              composeProject={composeProject}
              compose={composeText}
              isAdmin={isAdmin}
              runningContainers={runningContainers}
              stoppedContainers={stoppedContainers}
              onOpenMetrics={() => setSection("metrics")}
              onOpenLogs={(name) => {
                setLogContainer(name);
                setSection("runtimeLogs");
              }}
              onOpenTerminal={(name) => {
                setTerminalContainer(name);
                setSection("terminal");
              }}
              onOpenDomains={() => setSection("domains")}
              onSaveComposeService={saveComposeServiceSettings}
              onSaveGzip={async (enabled) => {
                try {
                  await api.put<Service>(`/services/${serviceId}`, { gzipEnabled: enabled });
                  toast.success("Gzip setting saved");
                  await invalidate();
                  return true;
                } catch (error) {
                  toast.error(errorText(error));
                  return false;
                }
              }}
            />
          )}

          {section === "metrics" && (
            <ServiceMetricsTab
              service={service}
              isAdmin={isAdmin}
              running={running}
              runningContainers={runningContainers}
              usageLoading={usageQuery.isLoading}
              serviceUsage={serviceUsage}
              usageTotals={usageTotals}
            />
          )}

          {section === "terminal" && (
            <Card className="overflow-hidden">
              <CardHeader className="flex-wrap gap-y-2">
                <CardTitle>
                  <span className="inline-flex items-center gap-2">
                    <TerminalSquare className="h-4 w-4 text-muted" />
                    Terminal
                  </span>
                </CardTitle>
                <div className="flex flex-wrap items-center gap-2">
                  <span className="text-[11px] text-faint">
                    {runningServiceContainers.length} running container
                    {runningServiceContainers.length === 1 ? "" : "s"}
                  </span>
                  <Dropdown
                    value={activeTerminalContainer}
                    options={terminalOptions}
                    onChange={setTerminalContainer}
                    placeholder="Select a container"
                    ariaLabel="Terminal container"
                    disabled={terminalOptions.length === 0}
                    className="w-80 max-w-full"
                    searchable
                    searchPlaceholder="Search containers…"
                  />
                </div>
              </CardHeader>
              <CardContent className="p-0">
                {!isAdmin ? (
                  <EmptyState
                    compact
                    title="Terminal access is admin-only"
                    icon={<TerminalSquare className="h-4 w-4" />}
                  />
                ) : activeTerminalContainer === "" ? (
                  <EmptyState
                    compact
                    title="No running containers"
                    description="Start or deploy this service to open a shell inside one of its containers."
                    icon={<TerminalSquare className="h-4 w-4" />}
                  />
                ) : (
                  <div className="h-[26rem] overflow-hidden">
                    <XTerminal
                      key={activeTerminalContainer}
                      url={`${
                        window.location.protocol === "https:" ? "wss" : "ws"
                      }://${window.location.host}/api/services/${serviceId}/terminal?container=${encodeURIComponent(activeTerminalContainer)}`}
                      className="h-full"
                      title={activeTerminalContainer}
                      subtitle="service container shell"
                      banner={"\r\nConnected to service container.\r\n"}
                    />
                  </div>
                )}
              </CardContent>
            </Card>
          )}

          {section === "storage" && (
            <ServiceStorageTab
              isAdmin={isAdmin}
              isLoading={composeQuery.isLoading}
              volumeMounts={volumeMounts}
            />
          )}

          {section === "runtimeLogs" && (
            <div className="space-y-3">
              {containers.length > 0 && (
                <div className="space-y-1">
                  <Label className="text-[11.5px] text-muted">Service</Label>
                  <Dropdown
                    value={logContainer}
                    onChange={setLogContainer}
                    ariaLabel="Service container"
                    align="left"
                    searchable
                    searchPlaceholder="Search services…"
                    className="w-full max-w-xs"
                    options={[
                      {
                        value: "",
                        label: `Default (${logDefaultRole})`,
                        searchText: `default ${logDefaultRole}`,
                        dotClass: running ? "bg-ok" : "bg-faint",
                      },
                      ...[...containers]
                        .sort((a, b) => a.service.localeCompare(b.service))
                        .map((container) => ({
                          value: container.name,
                          label: container.service,
                          searchText: `${container.service} ${container.name} ${container.image}`,
                          dotClass: container.state === "running" ? "bg-ok" : "bg-faint",
                        })),
                    ]}
                  />
                </div>
              )}
              <RuntimeLogs
                logsPath={`/api/services/${serviceId}/logs`}
                running={running}
                container={logContainer || undefined}
                downloadName={`service-${serviceId.slice(0, 8)}-runtime.log`}
                notRunningLabel="service is not running - showing its last output"
              />
            </div>
          )}

          {section === "danger" && (
            <Card className="border-danger/25">
              <CardHeader>
                <CardTitle className="text-danger">Danger zone</CardTitle>
              </CardHeader>
              <CardContent className="flex flex-wrap items-center justify-between gap-3">
                <p className="max-w-xl text-[12px] leading-relaxed text-muted">
                  Permanently deletes this managed service, every container in its stack, its
                  public routing and all named data volumes. This cannot be undone.
                </p>
                <Button
                  variant="danger"
                  disabled={!isAdmin || deploying || remove.isPending}
                  onClick={() => setConfirmDelete(true)}
                >
                  <Trash2 className="h-3.5 w-3.5" /> Delete service
                </Button>
              </CardContent>
            </Card>
          )}
        </div>
      </div>

      <ServiceComposeModal
        open={composeOpen}
        onClose={() => setComposeOpen(false)}
        isAdmin={isAdmin}
        compose={composeText}
        isLoading={composeQuery.isLoading}
        isError={composeQuery.isError}
        error={composeQuery.error}
        hasData={Boolean(composeQuery.data)}
        onSave={saveComposeText}
      />

      <DestructiveDeleteDialog
        open={confirmDelete}
        onClose={() => setConfirmDelete(false)}
        onConfirm={(options) => remove.mutate(options)}
        title="Delete service?"
        resourceName={service.name}
        resourceLabel="Resource name"
        baseAction="Permanently delete this managed service and its containers."
        options={resourceCleanupOptions()}
        loading={remove.isPending}
      />
    </>
  );
}

export const Route = createFileRoute("/services/$serviceId")({
  validateSearch: (search: Record<string, unknown>) => ({
    section: typeof search.section === "string" ? search.section : undefined,
  }),
  component: ServiceDetailPage,
});
