import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams, useSearch } from "@tanstack/react-router";
import {
  Activity,
  Ban,
  ChevronLeft,
  ChevronRight,
  Copy,
  Download,
  Eye,
  FileText,
  FolderOpen,
  Gauge,
  HardDrive,
  History,
  KeyRound,
  Layers,
  Link2,
  Play,
  Plus,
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
import { api, formatBytes } from "@/lib/api";
import { PageHeader } from "@/components/app-shell";
import { ContainerMetrics } from "@/components/container-metrics";
import { ContainerFiles } from "@/components/container-files";
import { RuntimeLogs } from "@/components/runtime-logs";
import { XTerminal } from "@/components/terminal";
import { ResourceLimitsEditor } from "@/components/resource-limits";
import { useSession } from "@/lib/session";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import { Input, Label, Select, Textarea } from "@/components/ui/input";
import { Modal } from "@/components/ui/modal";
import { StatusBadge } from "@/components/ui/badge";
import { Table, Td, Th, Tr } from "@/components/ui/table";
import type { Application, S3AccessKey, S3Bucket, S3Storage } from "@/lib/types";
import { createFileRoute } from "@tanstack/react-router";

const errorText = (error: unknown) => (error instanceof Error ? error.message : String(error));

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

const ENGINE_LABELS: Record<string, string> = {
  seaweedfs: "SeaweedFS",
  garage: "Garage",
};

async function copyText(label: string, value: string) {
  try {
    await navigator.clipboard.writeText(value);
    toast.success(`${label} copied`);
  } catch {
    toast.error("Clipboard is unavailable on this origin.");
  }
}

function slug(s: string): string {
  return s
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "");
}

function envSnippet(parts: {
  endpoint: string;
  publicEndpoint: string;
  bucket: string;
  region: string;
  accessKeyId: string;
  secret: string;
  forcePathStyle?: boolean;
}): string {
  return [
    `S3_ENDPOINT_URL=${parts.endpoint}`,
    `S3_PUBLIC_ENDPOINT_URL=${parts.publicEndpoint}`,
    `S3_BUCKET=${parts.bucket}`,
    `S3_REGION=${parts.region}`,
    `AWS_ACCESS_KEY_ID=${parts.accessKeyId}`,
    `AWS_SECRET_ACCESS_KEY=${parts.secret}`,
    `S3_FORCE_PATH_STYLE=${parts.forcePathStyle ?? true}`,
  ].join("\n");
}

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
    mutationFn: () => api.delete(`/s3-storages/${storageId}`),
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
        {storageQuery.isError ? errorText(storageQuery.error) : "Loading storage…"}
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
        description={`${ENGINE_LABELS[storage.engine] ?? storage.engine} · ${storage.image ?? ""}`}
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
                            ? `Not configured yet — enable ${storage.suggestedEndpointHost} in Configure`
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
                            ? "Loopback-only — set a public endpoint host to expose it externally"
                            : undefined,
                      });
                    }
                    rows.push({ label: "Container", value: storage.containerName ?? "" });
                    return rows.map((row) => (
                      <div key={row.label} className="flex items-center gap-2">
                        <span className="w-52 shrink-0 text-[12px] text-muted">{row.label}</span>
                        <span className="min-w-0 flex-1">
                          {row.href ? (
                            <a
                              href={row.href}
                              target="_blank"
                              rel="noreferrer"
                              className="block truncate font-mono text-[12px] text-brand underline decoration-brand/35 underline-offset-2 hover:text-brand/80"
                              title={row.value}
                            >
                              {row.value}
                            </a>
                          ) : (
                            <span className="block truncate font-mono text-[12px] text-ink" title={row.value}>
                              {row.value || "—"}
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
                  {save.isPending ? "Saving…" : "Save changes"}
                </Button>
              </div>

              <Modal
                open={composeOpen}
                onClose={() => setComposeOpen(false)}
                title="Docker Compose (generated)"
                description="Rendered from this storage's live configuration. Secrets are redacted — edit settings on the Configure page."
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
                  <p className="py-6 text-center text-[12px] text-muted">Rendering compose…</p>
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
                    The container is not running — start the storage to open a shell.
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
                    ? `Last operation · ${new Date(storage.lastOperationAt).toLocaleString()}`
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
                    "No operations recorded yet — start, stop or restart the storage and its log appears here."}
                </pre>
              </CardContent>
            </Card>
          )}

          {section === "runtimeLogs" && (
            <RuntimeLogs
              logsPath={`/api/s3-storages/${storageId}/logs`}
              running={running}
              downloadName={`s3-storage-${storageId.slice(0, 8)}-runtime.log`}
              notRunningLabel="container is not running — showing its last output"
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

      <Modal
        open={confirmDelete}
        onClose={() => setConfirmDelete(false)}
        title="Delete S3 storage"
        footer={
          <>
            <Button variant="neutral" onClick={() => setConfirmDelete(false)} disabled={remove.isPending}>
              Cancel
            </Button>
            <Button loading={remove.isPending} variant="danger" disabled={remove.isPending} onClick={() => remove.mutate()}>
              {remove.isPending ? "Deleting…" : "Delete storage"}
            </Button>
          </>
        }
      >
        <p className="text-[12.5px] leading-relaxed text-muted">
          Delete <span className="font-medium text-ink">{storage.name}</span>? The container,
          all buckets and both data volumes are removed permanently.
        </p>
      </Modal>
    </>
  );
}

interface SecretReveal {
  bucketName: string;
  accessKeyId: string;
  secret: string;
}

/**
 * Configure page: everything editable about the engine — public endpoint
 * host, region, loopback port, force-path-style, the auto-set env vars
 * (shown read-only, derived from the fields) and operator-defined extra
 * env vars applied to the container. Port/env changes recreate the
 * container; Garage region/host changes restart it with fresh config;
 * a stopped storage applies everything on its next start.
 */
function ConfigurePanel({
  storage,
  isAdmin,
  onSaved,
}: {
  storage: S3Storage;
  isAdmin: boolean;
  onSaved: () => Promise<void>;
}) {
  const [endpointHost, setEndpointHost] = useState(storage.endpointHost ?? "");
  const [region, setRegion] = useState(storage.region ?? "");
  const [loopbackPort, setLoopbackPort] = useState(String(storage.loopbackPort ?? ""));
  const [forcePathStyle, setForcePathStyle] = useState(storage.forcePathStyle);
  const [extraEnv, setExtraEnv] = useState<{ key: string; value: string }[]>(
    (storage.extraEnv ?? []).map((v) => ({ ...v })),
  );

  const save = useMutation({
    mutationFn: () =>
      api.put(`/s3-storages/${storage.id}`, {
        endpointHost: endpointHost.trim(),
        region: region.trim(),
        loopbackPort: Number(loopbackPort) || 0,
        forcePathStyle,
        extraEnv: extraEnv.filter((v) => v.key.trim() !== ""),
      }),
    onSuccess: async () => {
      toast.success("Configuration saved");
      await onSaved();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const [adminCreds, setAdminCreds] = useState<{ accessKey: string; secret: string } | null>(null);
  const revealAdmin = useMutation({
    mutationFn: () =>
      api.get<{ accessKey: string; secret: string }>(`/s3-storages/${storage.id}/admin-secret`),
    onSuccess: (creds) => setAdminCreds(creds),
    onError: (error) => toast.error(errorText(error)),
  });

  const originalExtra = JSON.stringify(storage.extraEnv ?? []);
  const nextExtra = JSON.stringify(extraEnv.filter((v) => v.key.trim() !== ""));
  const dirty =
    endpointHost.trim() !== (storage.endpointHost ?? "") ||
    region.trim() !== (storage.region ?? "") ||
    (Number(loopbackPort) || 0) !== (storage.loopbackPort ?? 0) ||
    forcePathStyle !== storage.forcePathStyle ||
    nextExtra !== originalExtra;

  const publicPreview = endpointHost.trim()
    ? `https://${endpointHost.trim()}`
    : storage.internalEndpoint ?? "";

  const autoEnv: { key: string; value: string }[] = [
    { key: "S3_ENDPOINT_URL", value: storage.internalEndpoint ?? "" },
    { key: "S3_PUBLIC_ENDPOINT_URL", value: publicPreview },
    { key: "S3_REGION", value: region.trim() },
    { key: "S3_FORCE_PATH_STYLE", value: String(forcePathStyle) },
    ...(storage.engine === "garage"
      ? [{ key: "GARAGE_CONFIG_FILE", value: "/etc/meghify-s3/garage.toml" }]
      : []),
    ...(storage.engine === "seaweedfs"
      ? [
          {
            key: "SERVICE_USER_S3 (admin access key)",
            value: adminCreds ? adminCreds.accessKey : "•••••••• (reveal to view)",
          },
          {
            key: "SERVICE_PASSWORD_S3 (admin secret)",
            value: adminCreds ? adminCreds.secret : "•••••••• (reveal to view)",
          },
        ]
      : []),
  ];

  return (
    <div className="space-y-4">
      <Card>
        <CardHeader>
          <CardTitle>Endpoints &amp; ports</CardTitle>
        </CardHeader>
        <CardContent className="space-y-3">
          <div className="grid gap-3 sm:grid-cols-2">
            <div>
              <Label htmlFor="cfg-host">Public endpoint host</Label>
              <Input
                id="cfg-host"
                value={endpointHost}
                disabled={!isAdmin}
                onChange={(event) => setEndpointHost(event.target.value)}
                placeholder={storage.suggestedEndpointHost || "s3-files.example.com"}
                className="font-mono"
                spellCheck={false}
              />
              <p className="mt-1 text-[11px] text-faint">
                Routed through the proxy with HTTPS. Needs a DNS record pointing at this server.
                Empty = internal-only.
              </p>
              {isAdmin && storage.suggestedEndpointHost && endpointHost.trim() === "" && (
                <Button
                  variant="neutral"
                  size="sm"
                  className="mt-2"
                  onClick={() => setEndpointHost(storage.suggestedEndpointHost ?? "")}
                >
                  Use suggested host
                </Button>
              )}
              {isAdmin && storage.suggestedEndpointHost && endpointHost.trim() === "" && (
                <p className="mt-1 text-[11px] text-faint">
                  Suggested: <span className="font-mono text-muted">{storage.suggestedEndpointHost}</span>
                </p>
              )}
            </div>
            <div>
              <Label htmlFor="cfg-region">Region</Label>
              <Input
                id="cfg-region"
                value={region}
                disabled={!isAdmin}
                onChange={(event) => setRegion(event.target.value)}
                placeholder="us-east-1"
                className="font-mono"
                spellCheck={false}
              />
              <p className="mt-1 text-[11px] text-faint">
                Sent to clients as S3_REGION and used for signing. Garage applies it on restart.
              </p>
            </div>
          </div>
          <div className="grid gap-3 sm:grid-cols-2">
            <div>
              <Label htmlFor="cfg-loopback">Loopback port (panel)</Label>
              <Input
                id="cfg-loopback"
                type="number"
                value={loopbackPort}
                disabled={!isAdmin}
                onChange={(event) => setLoopbackPort(event.target.value)}
                placeholder="18333"
                className="font-mono"
              />
              <p className="mt-1 text-[11px] text-faint">
                Host port (127.0.0.1 only) the panel uses for its own S3 calls. Changing it
                recreates the container.
              </p>
            </div>
            <div>
              <Label>Engine port (container)</Label>
              <p className="pt-2 font-mono text-[12px] text-muted">
                {storage.enginePort} · internal:{" "}
                <span className="text-ink">{storage.internalEndpoint}</span>
              </p>
              {storage.engine === "seaweedfs" && (
                <p className="mt-1 text-[11px] text-faint">
                  Admin UI:{" "}
                  {storage.adminEndpoint ? (
                    <a
                      href={storage.adminEndpoint}
                      target="_blank"
                      rel="noreferrer"
                      className="font-mono text-brand underline decoration-brand/35 underline-offset-2 hover:text-brand/80"
                    >
                      {storage.adminEndpoint}
                    </a>
                  ) : (
                    <span className="font-mono text-muted">
                      {storage.adminLoopbackPort
                        ? `http://127.0.0.1:${storage.adminLoopbackPort}`
                        : "auto-generated when a public host is set"}
                    </span>
                  )}{" "}
                  (panel admin credentials below)
                </p>
              )}
            </div>
          </div>
          <label className="flex items-center gap-2 text-[12px] text-muted">
            <input
              type="checkbox"
              checked={forcePathStyle}
              disabled={!isAdmin}
              onChange={(event) => setForcePathStyle(event.target.checked)}
            />
            S3_FORCE_PATH_STYLE (written into attached applications)
          </label>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>Environment variables</CardTitle>
          <span className="text-[11px] text-faint">auto-set from the fields above</span>
          {isAdmin && storage.engine === "seaweedfs" && !adminCreds && (
            <Button loading={revealAdmin.isPending}
              variant="neutral"
              size="sm"
              disabled={revealAdmin.isPending}
              onClick={() => revealAdmin.mutate()}
            >
              <Eye className="h-3.5 w-3.5" />
              {revealAdmin.isPending ? "Revealing…" : "Reveal admin credentials"}
            </Button>
          )}
        </CardHeader>
        <CardContent className="space-y-3 p-0">
          <Table
            head={
              <>
                <Th>Variable</Th>
                <Th>Value</Th>
              </>
            }
          >
            {autoEnv.map((row) => (
              <Tr key={row.key}>
                <Td className="font-mono text-[12px] text-ink">{row.key}</Td>
                <Td className="font-mono text-[12px] text-muted">
                  <span title={row.value}>{row.value || "—"}</span>
                </Td>
              </Tr>
            ))}
          </Table>

          <div className="space-y-2 px-4 pb-4">
            <div className="flex items-center justify-between">
              <span className="text-[12px] font-medium text-ink">Extra env vars (engine container)</span>
              {isAdmin && (
                <Button
                  variant="neutral"
                  size="sm"
                  onClick={() => setExtraEnv((rows) => [...rows, { key: "", value: "" }])}
                >
                  <Plus className="h-3.5 w-3.5" /> Add variable
                </Button>
              )}
            </div>
            {extraEnv.length === 0 ? (
              <p className="py-2 text-[12px] text-faint">
                None — the engine runs with only the auto-set variables.
              </p>
            ) : (
              extraEnv.map((row, index) => (
                <div key={index} className="flex items-center gap-2">
                  <Input
                    value={row.key}
                    disabled={!isAdmin}
                    onChange={(event) =>
                      setExtraEnv((rows) =>
                        rows.map((r, i) => (i === index ? { ...r, key: event.target.value } : r)),
                      )
                    }
                    placeholder="VAR_NAME"
                    className="w-56 font-mono"
                    spellCheck={false}
                    aria-label={`Env var ${index + 1} name`}
                  />
                  <span className="text-faint">=</span>
                  <Input
                    value={row.value}
                    disabled={!isAdmin}
                    onChange={(event) =>
                      setExtraEnv((rows) =>
                        rows.map((r, i) => (i === index ? { ...r, value: event.target.value } : r)),
                      )
                    }
                    placeholder="value"
                    className="min-w-0 flex-1 font-mono"
                    spellCheck={false}
                    aria-label={`Env var ${index + 1} value`}
                  />
                  {isAdmin && (
                    <Button
                      variant="ghost"
                      size="icon"
                      title="Remove variable"
                      onClick={() => setExtraEnv((rows) => rows.filter((_, i) => i !== index))}
                    >
                      <Trash2 className="h-3.5 w-3.5 text-danger" />
                    </Button>
                  )}
                </div>
              ))
            )}
            <p className="text-[11px] leading-relaxed text-faint">
              Extra variables are written into the engine container on (re)create.
              GARAGE_CONFIG_FILE is managed by Meghify and cannot be overridden. Saving applies
              changes with a brief container restart/recreate when the storage is running.
            </p>
          </div>
        </CardContent>
      </Card>

      {isAdmin && (
        <div className="flex justify-end">
          <Button loading={save.isPending} variant="primary" disabled={!dirty || save.isPending} onClick={() => save.mutate()}>
            {save.isPending ? "Saving…" : "Save configuration"}
          </Button>
        </div>
      )}
    </div>
  );
}

function BucketsPanel({ storage, isAdmin }: { storage: S3Storage; isAdmin: boolean }) {
  const queryClient = useQueryClient();
  const storageId = storage.id;
  const running = storage.status === "running";

  const bucketsQuery = useQuery({
    queryKey: ["s3-buckets", storageId],
    queryFn: () => api.get<S3Bucket[]>(`/s3-storages/${storageId}/buckets`),
  });
  const buckets = bucketsQuery.data ?? [];

  const appsQuery = useQuery({
    queryKey: ["applications"],
    queryFn: () => api.get<Application[]>("/applications"),
  });
  const envApps = (appsQuery.data ?? []).filter(
    (app) => app.environmentId === storage.environmentId,
  );
  const appName = (id?: string) =>
    id ? (envApps.find((app) => app.id === id)?.name ?? id.slice(0, 8)) : "—";

  const [selectedBucketId, setSelectedBucketId] = useState<string | null>(null);
  const selectedBucket =
    buckets.find((b) => b.id === selectedBucketId) ?? buckets[0] ?? null;

  const keysQuery = useQuery({
    queryKey: ["s3-keys", selectedBucket?.id ?? "none"],
    queryFn: () => api.get<S3AccessKey[]>(`/s3-storages/${storageId}/buckets/${selectedBucket?.id}/keys`),
    enabled: selectedBucket !== null,
  });
  const keys = keysQuery.data ?? [];

  const [bucketModalOpen, setBucketModalOpen] = useState(false);
  const [bucketSuffix, setBucketSuffix] = useState("uploads");
  const [keyModalOpen, setKeyModalOpen] = useState(false);
  const [keyForm, setKeyForm] = useState({
    name: "",
    applicationId: "",
    canRead: true,
    canWrite: true,
  });
  const [secretReveal, setSecretReveal] = useState<SecretReveal | null>(null);
  const [attachTarget, setAttachTarget] = useState<S3AccessKey | null>(null);
  const [attachAppId, setAttachAppId] = useState("");
  const [revokeTarget, setRevokeTarget] = useState<S3AccessKey | null>(null);
  const [deleteBucketTarget, setDeleteBucketTarget] = useState<S3Bucket | null>(null);
  const [forceDelete, setForceDelete] = useState(false);

  const invalidateBuckets = async () => {
    await queryClient.invalidateQueries({ queryKey: ["s3-buckets", storageId] });
  };
  const invalidateKeys = async () => {
    await queryClient.invalidateQueries({ queryKey: ["s3-keys"] });
    await invalidateBuckets();
  };

  const createBucket = useMutation({
    mutationFn: () =>
      api.post<S3Bucket>(`/s3-storages/${storageId}/buckets`, { suffix: bucketSuffix }),
    onSuccess: async (bucket) => {
      toast.success(`Bucket ${bucket.name} created`);
      setBucketModalOpen(false);
      setSelectedBucketId(bucket.id);
      await invalidateBuckets();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const deleteBucket = useMutation({
    mutationFn: (force: boolean) =>
      api.delete(
        `/s3-storages/${storageId}/buckets/${deleteBucketTarget?.id}${force ? "?force=1" : ""}`,
      ),
    onSuccess: async () => {
      toast.success("Bucket deleted");
      setDeleteBucketTarget(null);
      setForceDelete(false);
      setSelectedBucketId(null);
      await invalidateBuckets();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const createKey = useMutation({
    mutationFn: () =>
      api.post<S3AccessKey & { secret: string }>(
        `/s3-storages/${storageId}/buckets/${selectedBucket?.id}/keys`,
        {
          name: keyForm.name.trim(),
          applicationId: keyForm.applicationId || undefined,
          canRead: keyForm.canRead,
          canWrite: keyForm.canWrite,
        },
      ),
    onSuccess: async (created) => {
      setKeyModalOpen(false);
      setKeyForm({ name: "", applicationId: "", canRead: true, canWrite: true });
      setSecretReveal({
        bucketName: selectedBucket?.name ?? "",
        accessKeyId: created.accessKeyId,
        secret: created.secret,
      });
      await invalidateKeys();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const revealKey = useMutation({
    mutationFn: (key: S3AccessKey) =>
      api.get<{ accessKeyId: string; secret: string }>(`/s3-storages/${storageId}/keys/${key.id}/secret`),
    onSuccess: (result) =>
      setSecretReveal({
        bucketName: selectedBucket?.name ?? "",
        accessKeyId: result.accessKeyId,
        secret: result.secret,
      }),
    onError: (error) => toast.error(errorText(error)),
  });

  const revokeKey = useMutation({
    mutationFn: (key: S3AccessKey) => api.delete(`/s3-storages/${storageId}/keys/${key.id}`),
    onSuccess: async () => {
      toast.success("Access key revoked");
      setRevokeTarget(null);
      await invalidateKeys();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const attachKey = useMutation({
    mutationFn: (key: S3AccessKey) =>
      api.post(`/s3-storages/${storageId}/keys/${key.id}/attach`, { applicationId: attachAppId }),
    onSuccess: async () => {
      toast.success("S3 environment variables written to the application");
      setAttachTarget(null);
      await invalidateKeys();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const previewName = `${slug(storage.projectName ?? "project")}-${slug(storage.environmentName ?? "environment")}-${slug(bucketSuffix) || "uploads"}`;

  return (
    <div className="space-y-4">
      <Card>
        <CardHeader>
          <CardTitle className="inline-flex items-center gap-2">
            <HardDrive className="h-4 w-4 text-muted" />
            Buckets
          </CardTitle>
          {isAdmin && (
            <Button
              variant="primary"
              size="sm"
              disabled={!running}
              title={running ? undefined : "Start the storage first"}
              onClick={() => {
                setBucketSuffix("uploads");
                setBucketModalOpen(true);
              }}
            >
              <Plus className="h-3.5 w-3.5" /> New bucket
            </Button>
          )}
        </CardHeader>
        <CardContent className="p-0">
          {bucketsQuery.isLoading ? (
            <p className="py-6 text-center text-[12px] text-muted">Loading buckets…</p>
          ) : bucketsQuery.isError ? (
            <p className="m-4 rounded-lg border border-danger/25 bg-danger/10 px-3 py-4 text-center text-[12px] text-danger">
              {errorText(bucketsQuery.error)}
            </p>
          ) : buckets.length === 0 ? (
            <p className="px-4 py-6 text-center text-[12px] text-muted">
              No buckets yet. {isAdmin ? "Create one to start storing files for this environment." : ""}
            </p>
          ) : (
            <Table
              head={
                <>
                  <Th>Name</Th>
                  <Th>Size</Th>
                  <Th>Objects</Th>
                  <Th>Keys</Th>
                  <Th>Created</Th>
                  <Th align="right">Actions</Th>
                </>
              }
            >
              {buckets.map((bucket) => (
                <Tr key={bucket.id} onClick={() => setSelectedBucketId(bucket.id)}>
                  <Td>
                    <span
                      className={cn(
                        "font-mono text-[12.5px]",
                        selectedBucket?.id === bucket.id ? "font-semibold text-brand" : "text-ink",
                      )}
                    >
                      {bucket.name}
                    </span>
                  </Td>
                  <Td className="tabular-nums text-muted">
                    {bucket.bytes != null ? formatBytes(bucket.bytes) : "—"}
                  </Td>
                  <Td className="tabular-nums text-muted">{bucket.objects ?? "—"}</Td>
                  <Td className="tabular-nums text-muted">{bucket.keyCount}</Td>
                  <Td className="tabular-nums whitespace-nowrap text-muted">
                    {new Date(bucket.createdAt).toLocaleDateString()}
                  </Td>
                  <Td align="right">
                    {isAdmin && (
                      <Button
                        variant="ghost"
                        size="icon"
                        title="Delete bucket"
                        onClick={(event) => {
                          event.stopPropagation();
                          setForceDelete(false);
                          setDeleteBucketTarget(bucket);
                        }}
                      >
                        <Trash2 className="h-3.5 w-3.5 text-danger" />
                      </Button>
                    )}
                  </Td>
                </Tr>
              ))}
            </Table>
          )}
        </CardContent>
      </Card>

      {selectedBucket && (
        <Card>
          <CardHeader>
            <CardTitle className="inline-flex items-center gap-2">
              <KeyRound className="h-4 w-4 text-muted" />
              Access keys · <span className="font-mono text-[13px]">{selectedBucket.name}</span>
            </CardTitle>
            {isAdmin && (
              <Button
                variant="primary"
                size="sm"
                disabled={!running}
                title={running ? undefined : "Start the storage first"}
                onClick={() => setKeyModalOpen(true)}
              >
                <Plus className="h-3.5 w-3.5" /> New key
              </Button>
            )}
          </CardHeader>
          <CardContent className="p-0">
            {keysQuery.isLoading ? (
              <p className="py-6 text-center text-[12px] text-muted">Loading keys…</p>
            ) : keys.length === 0 ? (
              <p className="px-4 py-6 text-center text-[12px] text-muted">
                No access keys yet. Create one per application, then attach it to write the S3 env
                vars into that app.
              </p>
            ) : (
              <Table
                head={
                  <>
                    <Th>Name</Th>
                    <Th>Access key ID</Th>
                    <Th>Application</Th>
                    <Th>Permissions</Th>
                    <Th>Created</Th>
                    <Th align="right">Actions</Th>
                  </>
                }
              >
                {keys.map((key) => {
                  const revoked = Boolean(key.revokedAt);
                  return (
                    <Tr key={key.id}>
                      <Td className="text-ink">{key.name}</Td>
                      <Td className="font-mono text-[12px] text-muted">
                        <span title={key.accessKeyId}>{key.accessKeyId.slice(0, 12)}…</span>
                      </Td>
                      <Td className="text-muted">{appName(key.applicationId)}</Td>
                      <Td>
                        <span className="flex gap-1">
                          {key.canRead && (
                            <span className="rounded-full bg-ok/15 px-2 py-0.5 text-[10.5px] font-medium text-ok">
                              Read
                            </span>
                          )}
                          {key.canWrite && (
                            <span className="rounded-full bg-brand/15 px-2 py-0.5 text-[10.5px] font-medium text-brand">
                              Write
                            </span>
                          )}
                          {revoked && (
                            <span className="rounded-full bg-danger/12 px-2 py-0.5 text-[10.5px] font-medium text-danger">
                              Revoked
                            </span>
                          )}
                        </span>
                      </Td>
                      <Td className="tabular-nums whitespace-nowrap text-muted">
                        {new Date(key.createdAt).toLocaleDateString()}
                      </Td>
                      <Td align="right">
                        {isAdmin && !revoked && (
                          <span className="inline-flex" onClick={(e) => e.stopPropagation()}>
                            <Button
                              variant="ghost"
                              size="icon"
                              title="Reveal secret"
                              onClick={() => revealKey.mutate(key)}
                            >
                              <Eye className="h-3.5 w-3.5" />
                            </Button>
                            <Button
                              variant="ghost"
                              size="icon"
                              title="Attach to application (writes S3 env vars)"
                              onClick={() => {
                                setAttachTarget(key);
                                setAttachAppId(key.applicationId ?? envApps[0]?.id ?? "");
                              }}
                            >
                              <Link2 className="h-3.5 w-3.5" />
                            </Button>
                            <Button
                              variant="ghost"
                              size="icon"
                              title="Revoke key"
                              onClick={() => setRevokeTarget(key)}
                            >
                              <Ban className="h-3.5 w-3.5 text-danger" />
                            </Button>
                          </span>
                        )}
                      </Td>
                    </Tr>
                  );
                })}
              </Table>
            )}
          </CardContent>
        </Card>
      )}

      <Modal
        open={bucketModalOpen}
        onClose={() => setBucketModalOpen(false)}
        title="New bucket"
        footer={
          <>
            <Button variant="neutral" onClick={() => setBucketModalOpen(false)} disabled={createBucket.isPending}>
              Cancel
            </Button>
            <Button loading={createBucket.isPending}
              variant="primary"
              disabled={createBucket.isPending || bucketSuffix.trim() === ""}
              onClick={() => createBucket.mutate()}
            >
              {createBucket.isPending ? "Creating…" : "Create bucket"}
            </Button>
          </>
        }
      >
        <div className="space-y-2">
          <Label htmlFor="s3-bucket-suffix">Purpose (suffix)</Label>
          <Input
            id="s3-bucket-suffix"
            value={bucketSuffix}
            onChange={(event) => setBucketSuffix(event.target.value)}
            placeholder="uploads"
            className="font-mono"
            autoFocus
            spellCheck={false}
          />
          <p className="text-[11px] text-faint">
            Bucket name: <span className="font-mono text-muted">{previewName}</span> — on{" "}
            {ENGINE_LABELS[storage.engine] ?? storage.engine} in this storage.
          </p>
        </div>
      </Modal>

      <Modal
        open={keyModalOpen}
        onClose={() => setKeyModalOpen(false)}
        title="New access key"
        description={selectedBucket ? `For bucket ${selectedBucket.name}` : ""}
        footer={
          <>
            <Button variant="neutral" onClick={() => setKeyModalOpen(false)} disabled={createKey.isPending}>
              Cancel
            </Button>
            <Button loading={createKey.isPending}
              variant="primary"
              disabled={createKey.isPending || (!keyForm.canRead && !keyForm.canWrite)}
              onClick={() => createKey.mutate()}
            >
              {createKey.isPending ? "Creating…" : "Create key"}
            </Button>
          </>
        }
      >
        <div className="space-y-3">
          <div>
            <Label htmlFor="s3-key-name">Name</Label>
            <Input
              id="s3-key-name"
              value={keyForm.name}
              onChange={(event) => setKeyForm({ ...keyForm, name: event.target.value })}
              placeholder="orchid-oaks uploads"
              autoFocus
            />
          </div>
          <div>
            <Label htmlFor="s3-key-app">Application (optional link)</Label>
            <Select
              id="s3-key-app"
              value={keyForm.applicationId}
              onChange={(event) => setKeyForm({ ...keyForm, applicationId: event.target.value })}
            >
              <option value="">No application</option>
              {envApps.map((app) => (
                <option key={app.id} value={app.id}>
                  {app.name}
                </option>
              ))}
            </Select>
          </div>
          <div className="flex gap-5">
            <label className="flex items-center gap-2 text-[12px] text-muted">
              <input
                type="checkbox"
                checked={keyForm.canRead}
                onChange={(event) => setKeyForm({ ...keyForm, canRead: event.target.checked })}
              />
              Read (download, list)
            </label>
            <label className="flex items-center gap-2 text-[12px] text-muted">
              <input
                type="checkbox"
                checked={keyForm.canWrite}
                onChange={(event) => setKeyForm({ ...keyForm, canWrite: event.target.checked })}
              />
              Write (upload, delete)
            </label>
          </div>
          <p className="text-[11px] text-faint">
            The secret is shown once after creation. Use “Attach” afterwards to write the S3 env
            vars into the application automatically.
          </p>
        </div>
      </Modal>

      <Modal
        open={secretReveal !== null}
        onClose={() => setSecretReveal(null)}
        title="Access key secret"
        description="Save this now — anyone with these values can access the bucket with this key's permissions."
        footer={
          <Button variant="primary" onClick={() => setSecretReveal(null)}>
            Done
          </Button>
        }
      >
        {secretReveal && (
          <div className="space-y-3">
            <div>
              <Label>Access key ID</Label>
              <div className="flex items-center gap-2">
                <Input value={secretReveal.accessKeyId} readOnly className="font-mono" />
                <Button variant="ghost" size="icon" title="Copy access key ID" onClick={() => void copyText("Access key ID", secretReveal.accessKeyId)}>
                  <Copy className="h-3.5 w-3.5" />
                </Button>
              </div>
            </div>
            <div>
              <Label>Secret access key</Label>
              <div className="flex items-center gap-2">
                <Input value={secretReveal.secret} readOnly className="font-mono" type="text" />
                <Button variant="ghost" size="icon" title="Copy secret" onClick={() => void copyText("Secret", secretReveal.secret)}>
                  <Copy className="h-3.5 w-3.5" />
                </Button>
              </div>
            </div>
            <div>
              <Label>Environment snippet</Label>
              <Textarea
                value={envSnippet({
                  endpoint: storage.internalEndpoint ?? "",
                  publicEndpoint: storage.publicEndpoint || storage.internalEndpoint || "",
                  bucket: secretReveal.bucketName,
                  region: storage.region ?? "",
                  accessKeyId: secretReveal.accessKeyId,
                  secret: secretReveal.secret,
                  forcePathStyle: storage.forcePathStyle,
                })}
                readOnly
                rows={7}
                className="font-mono text-[11px]"
              />
            </div>
          </div>
        )}
      </Modal>

      <Modal
        open={attachTarget !== null}
        onClose={() => setAttachTarget(null)}
        title="Attach key to application"
        description="Writes S3_ENDPOINT_URL, S3_BUCKET, S3_REGION, AWS_ACCESS_KEY_ID, AWS_SECRET_ACCESS_KEY (and public endpoint) into the application's environment."
        footer={
          <>
            <Button variant="neutral" onClick={() => setAttachTarget(null)} disabled={attachKey.isPending}>
              Cancel
            </Button>
            <Button loading={attachKey.isPending}
              variant="primary"
              disabled={attachKey.isPending || attachAppId === ""}
              onClick={() => attachTarget && attachKey.mutate(attachTarget)}
            >
              {attachKey.isPending ? "Attaching…" : "Attach"}
            </Button>
          </>
        }
      >
        <div>
          <Label htmlFor="s3-attach-app">Application</Label>
          <Select
            id="s3-attach-app"
            value={attachAppId}
            onChange={(event) => setAttachAppId(event.target.value)}
          >
            <option value="">Select an application</option>
            {envApps.map((app) => (
              <option key={app.id} value={app.id}>
                {app.name}
              </option>
            ))}
          </Select>
          {envApps.length === 0 && (
            <p className="mt-1 text-[11px] text-faint">
              No applications in this environment yet — create one first, then attach.
            </p>
          )}
        </div>
      </Modal>

      <Modal
        open={revokeTarget !== null}
        onClose={() => setRevokeTarget(null)}
        title="Revoke access key"
        footer={
          <>
            <Button variant="neutral" onClick={() => setRevokeTarget(null)} disabled={revokeKey.isPending}>
              Cancel
            </Button>
            <Button loading={revokeKey.isPending} variant="danger" disabled={revokeKey.isPending} onClick={() => revokeTarget && revokeKey.mutate(revokeTarget)}>
              {revokeKey.isPending ? "Revoking…" : "Revoke key"}
            </Button>
          </>
        }
      >
        <p className="text-[12.5px] leading-relaxed text-muted">
          Revoke <span className="font-medium text-ink">{revokeTarget?.name}</span>? Applications
          using it lose bucket access immediately.
        </p>
      </Modal>

      <Modal
        open={deleteBucketTarget !== null}
        onClose={() => {
          setDeleteBucketTarget(null);
          setForceDelete(false);
        }}
        title="Delete bucket"
        footer={
          <>
            <Button
              variant="neutral"
              onClick={() => {
                setDeleteBucketTarget(null);
                setForceDelete(false);
              }}
              disabled={deleteBucket.isPending}
            >
              Cancel
            </Button>
            <Button loading={deleteBucket.isPending}
              variant="danger"
              disabled={deleteBucket.isPending}
              onClick={() => deleteBucket.mutate(forceDelete)}
            >
              {deleteBucket.isPending ? "Deleting…" : "Delete bucket"}
            </Button>
          </>
        }
      >
        <div className="space-y-3">
          <p className="text-[12.5px] leading-relaxed text-muted">
            Delete bucket <span className="font-mono text-ink">{deleteBucketTarget?.name}</span> and
            revoke its access keys?
          </p>
          <label className="flex items-center gap-2 text-[12px] text-muted">
            <input
              type="checkbox"
              checked={forceDelete}
              onChange={(event) => setForceDelete(event.target.checked)}
            />
            The bucket still contains objects — delete them too (only after checking backups)
          </label>
        </div>
      </Modal>
    </div>
  );
}

export const Route = createFileRoute("/s3-storages/$storageId")({
  validateSearch: (search: Record<string, unknown>) => ({
    section: typeof search.section === "string" ? search.section : undefined,
  }),
  component: S3StorageDetailPage,
});
