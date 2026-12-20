import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams, useSearch } from "@tanstack/react-router";
import {
  Activity,
  ChevronLeft,
  ChevronRight,
  Copy,
  Download,
  FileText,
  FolderOpen,
  Gauge,
  HardDrive,
  History,
  KeyRound,
  Layers,
  Play,
  RefreshCw,
  Settings,
  ShieldAlert,
  SlidersHorizontal,
  Square,
  TerminalSquare,
  Trash2,
} from "lucide-react";
import { toast } from "sonner";
import { cn } from "@/lib/utils";
import { api } from "@/lib/api";
import { PageHeader } from "@/components/app-shell";
import { ContainerMetrics } from "@/components/resources/shared/container-metrics";
import { ContainerFiles } from "@/components/resources/shared/container-files";
import { RuntimeLogs } from "@/components/resources/shared/runtime-logs";
import { XTerminal } from "@/components/terminal";
import { ResourceLimitsEditor } from "@/components/resources/shared/resource-limits";
import { useSession } from "@/lib/session";
import { ConfigurePanel } from "@/components/resources/s3/configure-panel";
import { BucketsPanel } from "@/components/resources/s3/buckets-panel";
import { ENGINE_LABELS, copyText, errorText } from "@/components/resources/s3/helpers";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Link as UiLink } from "@/components/ui/link";
import { Button } from "@/components/ui/button";
import { Input, Label } from "@/components/ui/input";
import { DestructiveDeleteDialog, Modal, resourceCleanupOptions } from "@/components/ui/modal";
import { StatusBadge } from "@/components/ui/badge";
import { Table, Td, Th, Tr } from "@/components/ui/table";
import type { S3Storage } from "@/lib/types";
import { createFileRoute } from "@tanstack/react-router";

const SECTIONS = [
  { key: "general", label: "General", icon: Settings },
  { key: "configure", label: "Configure", icon: SlidersHorizontal },
  { key: "terminal", label: "Terminal", icon: TerminalSquare },
  { key: "files", label: "Files", icon: FolderOpen },
  { key: "buckets", label: "Buckets & keys", icon: KeyRound },
  { key: "storage", label: "Persistent storage", icon: Layers },
  { key: "deploymentLogs", label: "Deployment logs", icon: History },
  { key: "runtimeLogs", label: "Runtime logs", icon: FileText },
  { key: "metrics", label: "Metrics", icon: Activity },
  { key: "limits", label: "Resource limits", icon: Gauge },
  { key: "danger", label: "Danger zone", icon: ShieldAlert },
] as const;

type Section = (typeof SECTIONS)[number]["key"];

export function S3StorageDetailPage() {
  const { storageId } = useParams({ from: "/s3-storages/$storageId" });
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { user } = useSession();
  const isAdmin = user?.role === "admin";
  const { section: initialSection } = useSearch({ from: "/s3-storages/$storageId" });
  const [section, setSection] = useState<Section>(() =>
    SECTIONS.some((s) => s.key === initialSection) ? (initialSection as Section) : "general",
  );
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [composeOpen, setComposeOpen] = useState(false);

  const composeQuery = useQuery({
    queryKey: ["s3-compose", storageId],
    queryFn: () => api.get<{ compose: string }>(`/s3-storages/${storageId}/compose`),
    enabled: composeOpen,
  });
  const [form, setForm] = useState({ name: "", description: "", endpointHost: "" });

  const storageQuery = useQuery({
    queryKey: ["s3-storage", storageId],
    queryFn: () => api.get<S3Storage>(`/s3-storages/${storageId}`),
  });
  const storage = storageQuery.data;

  useEffect(() => {
    if (storage) {
      setForm({
        name: storage.name,
        description: storage.description ?? "",
        endpointHost: storage.endpointHost ?? "",
      });
    }
  }, [storage?.id]);

  const invalidate = async () => {
    await queryClient.invalidateQueries({ queryKey: ["s3-storage", storageId] });
    await queryClient.invalidateQueries({ queryKey: ["s3-storages"] });
  };

  const save = useMutation({
    mutationFn: () =>
      api.put<S3Storage>(`/s3-storages/${storageId}`, {
        name: form.name.trim(),
        description: form.description,
        endpointHost: form.endpointHost.trim(),
      }),
    onSuccess: async () => {
      toast.success("Storage details saved");
      await invalidate();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const action = useMutation({
    mutationFn: (name: "start" | "stop" | "restart") =>
      api.post(`/s3-storages/${storageId}/${name}`),
    onSuccess: async (_result, name) => {
      toast.success(name === "stop" ? "Storage stopped" : "Storage running");
      await invalidate();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const remove = useMutation({
    mutationFn: (options: Record<string, boolean>) =>
      api.delete(
        `/s3-storages/${storageId}?volumes=${options.volumes ? 1 : 0}&cleanup=${
          options.cleanup ? 1 : 0
        }`,
      ),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ["s3-storages"] });
      toast.success("S3 storage deleted");
      if (storage?.projectId) {
        void navigate({ to: "/projects/$projectId", params: { projectId: storage.projectId } });
      } else {
        void navigate({ to: "/projects" });
      }
    },
    onError: (error) => toast.error(errorText(error)),
  });

  if (storageQuery.isLoading || !storage) {
    return (
      <p className="py-10 text-center text-[12px] text-muted">
        {storageQuery.isError ? errorText(storageQuery.error) : "Loading storageâ€¦"}
      </p>
    );
  }

  const running = storage.status === "running";
  const dirty =
    form.name.trim() !== storage.name ||
    form.description !== (storage.description ?? "") ||
    form.endpointHost.trim() !== (storage.endpointHost ?? "");

  return (
    <>
      {storage.projectId ? (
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
            params={{ projectId: storage.projectId }}
            className="transition-colors hover:text-ink"
          >
            {storage.projectName ?? "Project"}
          </Link>
          <ChevronRight className="h-3 w-3 text-faint" />
          <span>{storage.environmentName ?? "Environment"}</span>
          <ChevronRight className="h-3 w-3 text-faint" />
          <span className="text-ink">{storage.name}</span>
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
        title={storage.name}
        description={`${ENGINE_LABELS[storage.engine] ?? storage.engine} Â· ${storage.image ?? ""}`}
        actions={
          <div className="flex items-center gap-2">
            <StatusBadge status={storage.status} />
            {running ? (
              <>
                <Button
                  variant="primary"
                  size="sm"
                  disabled={!isAdmin || action.isPending}
                  onClick={() => action.mutate("restart")}
                >
                  <RefreshCw className="h-3.5 w-3.5" /> Restart
                </Button>
                <Button
                  variant="neutral"
                  size="sm"
                  disabled={!isAdmin || action.isPending}
                  onClick={() => action.mutate("stop")}
                >
                  <Square className="h-3.5 w-3.5" /> Stop
                </Button>
              </>
            ) : (
              <Button
                variant="primary"
                size="sm"
                disabled={
                  !isAdmin || action.isPending || storage.status === "deploying"
                }
                onClick={() => action.mutate("start")}
              >
                <Play className="h-3.5 w-3.5" /> Start
              </Button>
            )}
          </div>
        }
      />

      {!isAdmin && (
        <p className="mb-4 rounded-lg border border-line/70 bg-recessed/45 px-3 py-2 text-[11.5px] text-muted">
          Members can view this storage. Managing buckets, keys and settings requires an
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
                  item.key === "danger" &&
                    !activeTab &&
                    "text-danger/80 hover:bg-danger/8 hover:text-danger",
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
                  <CardTitle>Storage details</CardTitle>
                </CardHeader>
                <CardContent className="space-y-3">
                  <div className="grid gap-3 sm:grid-cols-2">
                    <div>
                      <Label htmlFor="s3-name">Name *</Label>
                      <Input
                        id="s3-name"
                        value={form.name}
                        disabled={!isAdmin}
                        onChange={(event) => setForm({ ...form, name: event.target.value })}
                      />
                    </div>
                    <div>
                      <Label htmlFor="s3-desc">Description</Label>
                      <Input
                        id="s3-desc"
                        value={form.description}
                        disabled={!isAdmin}
                        onChange={(event) => setForm({ ...form, description: event.target.value })}
                        placeholder="Optional"
                      />
                    </div>
                  </div>
                  <div className="grid gap-3 sm:grid-cols-2">
                    <div>
                      <Label>Engine</Label>
                      <Input value={ENGINE_LABELS[storage.engine] ?? storage.engine} disabled readOnly />
                    </div>
                    <div>
                      <Label>Server</Label>
                      <Input
                        value={storage.nodeId && storage.nodeId !== "local" ? storage.nodeId : "This server"}
                        disabled
                        readOnly
                      />
                    </div>
                  </div>
                  <div>
                    <Label htmlFor="s3-endpoint-host">Public endpoint host</Label>
                    <Input
                      id="s3-endpoint-host"
                      value={form.endpointHost}
                      disabled={!isAdmin}
                      onChange={(event) => setForm({ ...form, endpointHost: event.target.value })}
                      placeholder="s3-files.example.com"
                      className="font-mono"
                      spellCheck={false}
                    />
                    <p className="mt-1 text-[11px] text-faint">
                      Hostname routed through the proxy with HTTPS for external apps and tools.
                      Leave empty for internal-only access. Needs a DNS record pointing at this
                      server.
                    </p>
                  </div>
                  <div className="grid gap-3 sm:grid-cols-2">
                    <div>
                      <Label>Image</Label>
                      <p className="truncate pt-2 font-mono text-[12px] text-muted" title={storage.image}>
                        {storage.image}
                      </p>
                    </div>
                    <div>
                      <Label>Region</Label>
                      <p className="pt-2 font-mono text-[12px] text-muted">{storage.region}</p>
                    </div>
                  </div>
                </CardContent>
              </Card>

              <Card>
                <CardHeader>
                  <CardTitle>Endpoints</CardTitle>
                </CardHeader>
                <CardContent className="space-y-2">
                  {(() => {
                    const rows: { label: string; value: string; href?: string; note?: string }[] = [
                      { label: "Internal endpoint (same server)", value: storage.internalEndpoint ?? "" },
                      {
                        label: "Public endpoint",
                        value: storage.publicEndpoint ?? "",
                        href: storage.publicEndpoint,
                        note:
                          !storage.publicEndpoint && storage.suggestedEndpointHost
                            ? `Not configured yet â€” enable ${storage.suggestedEndpointHost} in Configure`
                            : undefined,
                      },
                    ];
                    if (storage.engine === "seaweedfs") {
                      const adminValue =
                        storage.adminEndpoint ||
                        (storage.adminLoopbackPort
                          ? `http://127.0.0.1:${storage.adminLoopbackPort}`
                          : "");
                      rows.push({
                        label: "Admin UI (SeaweedFS)",
                        value: adminValue,
                        href: storage.adminEndpoint,
                        note:
                          !storage.adminEndpoint && storage.adminLoopbackPort
                            ? "Loopback-only â€” set a public endpoint host to expose it externally"
                            : undefined,
                      });
                    }
                    rows.push({ label: "Container", value: storage.containerName ?? "" });
                    return rows.map((row) => (
                      <div key={row.label} className="flex items-center gap-2">
                        <span className="w-52 shrink-0 text-[12px] text-muted">{row.label}</span>
                        <span className="min-w-0 flex-1">
                          {row.href ? (
                            <UiLink
                              href={row.href}
                              target="_blank"
                              rel="noreferrer"
                              className="block truncate font-mono text-[12px] text-brand underline decoration-brand/35 underline-offset-2 hover:text-brand/80"
                              title={row.value}
                            >
                              {row.value}
                            </UiLink>
                          ) : (
                            <span className="block truncate font-mono text-[12px] text-ink" title={row.value}>
                              {row.value || "â€”"}
                            </span>
                          )}
                          {row.note && (
                            <span className="mt-0.5 block text-[11px] text-faint">{row.note}</span>
                          )}
                        </span>
                        {row.value && (
                          <Button variant="ghost" size="icon" title={`Copy ${row.label}`} onClick={() => void copyText(row.label, row.value)}>
                            <Copy className="h-3.5 w-3.5" />
                          </Button>
                        )}
                      </div>
                    ));
                  })()}
                  <p className="pt-1 text-[11px] leading-relaxed text-faint">
                    Applications on this server should use the internal endpoint. Everything else
                    (external apps, aws CLI, backups) uses the public endpoint over HTTPS.
                  </p>
                </CardContent>
              </Card>

              <Card>
                <CardHeader>
                  <CardTitle>Compose resources</CardTitle>
                  <Button variant="neutral" size="sm" onClick={() => setComposeOpen(true)}>
                    View compose file
                  </Button>
                </CardHeader>
                <CardContent className="p-0">
                  <Table
                    head={
                      <>
                        <Th>Resource</Th>
                        <Th>Image</Th>
                        <Th>Status</Th>
                      </>
                    }
                  >
                    {(storage.containers ?? []).map((container) => (
                      <Tr key={container.role}>
                        <Td className="text-ink">
                          {container.role === "admin"
                            ? storage.engine === "garage"
                              ? "Garage"
                              : "Seaweedfs Admin"
                            : storage.engine === "garage"
                              ? "Garage"
                              : "Seaweedfs Master"}
                        </Td>
                        <Td className="font-mono text-[12px] text-muted">{container.image}</Td>
                        <Td>
                          <span className="inline-flex items-center gap-1.5 text-[12px] text-muted">
                            <span
                              className={cn(
                                "h-2 w-2 rounded-full",
                                container.state === "running" && "bg-ok",
                                container.state === "missing" && "bg-faint",
                                container.state !== "running" &&
                                  container.state !== "missing" &&
                                  "bg-danger",
                              )}
                            />
                            {container.state}
                          </span>
                        </Td>
                      </Tr>
                    ))}
                  </Table>
                </CardContent>
              </Card>

              <div className="flex justify-end">
                <Button loading={save.isPending}
                  variant="primary"
                  disabled={!isAdmin || !dirty || save.isPending || form.name.trim() === ""}
                  onClick={() => save.mutate()}
                >
                  {save.isPending ? "Savingâ€¦" : "Save changes"}
                </Button>
              </div>

              <Modal
                open={composeOpen}
                onClose={() => setComposeOpen(false)}
                title="Docker Compose (generated)"
                description="Rendered from this storage's live configuration. Secrets are redacted â€” edit settings on the Configure page."
                footer={
                  <>
                    <Button
                      variant="neutral"
                      onClick={() => composeQuery.data && void copyText("Compose file", composeQuery.data.compose)}
                      disabled={!composeQuery.data}
                    >
                      <Copy className="h-3.5 w-3.5" /> Copy
                    </Button>
                    <Button variant="primary" onClick={() => setComposeOpen(false)}>
                      Close
                    </Button>
                  </>
                }
              >
                {composeQuery.isLoading ? (
                  <p className="py-6 text-center text-[12px] text-muted">Rendering composeâ€¦</p>
                ) : composeQuery.isError ? (
                  <p className="text-[12px] text-danger">{errorText(composeQuery.error)}</p>
                ) : (
                  <pre className="max-h-[55vh] overflow-auto rounded-lg bg-[#0f1117] p-3.5 font-mono text-[11px] leading-relaxed whitespace-pre text-zinc-200">
                    {composeQuery.data?.compose}
                  </pre>
                )}
              </Modal>
            </>
          )}

          {section === "configure" && (
            <ConfigurePanel
              key={storage.updatedAt}
              storage={storage}
              isAdmin={isAdmin}
              onSaved={invalidate}
            />
          )}

          {section === "terminal" && (
            <Card>
              <CardHeader>
                <CardTitle>Terminal</CardTitle>
                <span className="text-[11px] text-faint">
                  {running ? "shell inside the running container" : "container is not running"}
                </span>
              </CardHeader>
              <CardContent className="p-0">
                {running ? (
                  <div className="h-[26rem] overflow-hidden">
                    <XTerminal
                      url={`${
                        window.location.protocol === "https:" ? "wss" : "ws"
                      }://${window.location.host}/api/s3-storages/${storageId}/terminal`}
                      className="h-full"
                      title={storage.name}
                      subtitle="s3 engine shell"
                      banner="\r\nConnected to S3 storage container.\r\n"
                    />
                  </div>
                ) : (
                  <p className="px-4 py-10 text-center text-[12px] text-muted">
                    The container is not running â€” start the storage to open a shell.
                  </p>
                )}
              </CardContent>
            </Card>
          )}

          {section === "files" && (
            <ContainerFiles basePath={`/s3-storages/${storageId}`} readOnly={!isAdmin} />
          )}

          {section === "buckets" && (
            <BucketsPanel storage={storage} isAdmin={isAdmin} />
          )}

          {section === "storage" && (
            <Card>
              <CardHeader>
                <CardTitle className="inline-flex items-center gap-2">
                  <HardDrive className="h-4 w-4 text-muted" />
                  Persistent storage
                </CardTitle>
              </CardHeader>
              <CardContent className="space-y-3">
                <Table
                  head={
                    <>
                      <Th>Storage name</Th>
                      <Th>Destination path</Th>
                    </>
                  }
                >
                  <Tr>
                    <Td className="font-mono text-[12px]">{storage.dataVolume}</Td>
                    <Td className="font-mono text-[12px]">/data</Td>
                  </Tr>
                  <Tr>
                    <Td className="font-mono text-[12px]">{storage.configVolume}</Td>
                    <Td className="font-mono text-[12px]">/etc/meghify-s3</Td>
                  </Tr>
                  {storage.adminVolume && (
                    <Tr>
                      <Td className="font-mono text-[12px]">{storage.adminVolume}</Td>
                      <Td className="font-mono text-[12px]">/admin-data</Td>
                    </Tr>
                  )}
                </Table>
                <p className="text-[11px] leading-relaxed text-faint">
                  The data volume holds every bucket's objects; the config volume holds the
                  generated engine configuration. Both survive restarts and recreates, and are
                  removed only when this storage is deleted from the Danger zone.
                </p>
              </CardContent>
            </Card>
          )}

          {section === "deploymentLogs" && (
            <Card className="overflow-hidden">
              <CardHeader>
                <CardTitle className="inline-flex items-center gap-2">
                  <History className="h-4 w-4 text-muted" />
                  Deployment logs
                </CardTitle>
                <span className="text-[11px] text-faint">
                  {storage.lastOperationAt
                    ? `Last operation Â· ${new Date(storage.lastOperationAt).toLocaleString()}`
                    : "No operations yet"}
                </span>
                <Button
                  variant="ghost"
                  size="icon"
                  title="Download the log"
                  disabled={!storage.lastOperationLog}
                  onClick={() => {
                    const blob = new Blob([storage.lastOperationLog ?? ""], {
                      type: "text/plain;charset=utf-8",
                    });
                    const url = URL.createObjectURL(blob);
                    const anchor = document.createElement("a");
                    anchor.href = url;
                    anchor.download = `s3-storage-${storageId.slice(0, 8)}-deployment.log`;
                    anchor.click();
                    URL.revokeObjectURL(url);
                  }}
                >
                  <Download className="h-3.5 w-3.5" />
                </Button>
              </CardHeader>
              <CardContent className="p-0">
                <pre className="max-h-[26rem] overflow-auto bg-[#0f1117] p-3.5 font-mono text-[11px] leading-relaxed whitespace-pre-wrap text-zinc-200">
                  {storage.lastOperationLog ||
                    "No operations recorded yet â€” start, stop or restart the storage and its log appears here."}
                </pre>
              </CardContent>
            </Card>
          )}

          {section === "runtimeLogs" && (
            <RuntimeLogs
              logsPath={`/api/s3-storages/${storageId}/logs`}
              running={running}
              downloadName={`s3-storage-${storageId.slice(0, 8)}-runtime.log`}
              notRunningLabel="container is not running â€” showing its last output"
            />
          )}

          {section === "metrics" && (
            <ContainerMetrics endpoint={`/s3-storages/${storageId}/metrics`} />
          )}

          {section === "limits" && (
            <ResourceLimitsEditor
              includePrimaryLimits
              initial={{
                cpuLimit: storage.cpuLimit,
                memoryLimitBytes: storage.memoryLimitBytes,
                cpuShares: storage.cpuShares,
                cpusetCpus: storage.cpusetCpus,
                memoryReservationBytes: storage.memoryReservationBytes,
                memorySwapBytes: storage.memorySwapBytes,
                swappiness: storage.swappiness,
              }}
              note="Saved values are pushed to the running container live (best effort) and apply on every recreate."
              onSave={async (values) => {
                await api.put(`/s3-storages/${storageId}`, values);
                toast.success("Resource limits saved");
                await invalidate();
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
                  Permanently deletes this storage, its container, buckets, keys and data
                  volumes. This cannot be undone.
                </p>
                <Button
                  variant="danger"
                  disabled={!isAdmin || remove.isPending}
                  onClick={() => setConfirmDelete(true)}
                >
                  <Trash2 className="h-3.5 w-3.5" /> Delete storage
                </Button>
              </CardContent>
            </Card>
          )}
        </div>
      </div>

      <DestructiveDeleteDialog
        open={confirmDelete}
        onClose={() => setConfirmDelete(false)}
        onConfirm={(options) => remove.mutate(options)}
        title="Delete S3 storage?"
        resourceName={storage.name}
        resourceLabel="Storage name"
        baseAction="Permanently delete this storage's containers, buckets, access keys, routing and configuration."
        loading={remove.isPending}
        options={resourceCleanupOptions()}
      />
    </>
  );
}

/**
 * Configure page: everything editable about the engine â€” public endpoint
 * host, region, loopback port, force-path-style, the auto-set env vars
 * (shown read-only, derived from the fields) and operator-defined extra
 * env vars applied to the container. Port/env changes recreate the
 * container; Garage region/host changes restart it with fresh config;
 * a stopped storage applies everything on its next start.
 */
export const Route = createFileRoute("/s3-storages/$storageId")({
  validateSearch: (search: Record<string, unknown>) => ({
    section: typeof search.section === "string" ? search.section : undefined,
  }),
  component: S3StorageDetailPage,
});
