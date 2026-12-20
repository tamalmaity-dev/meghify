import { useEffect, useMemo, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams, useSearch } from "@tanstack/react-router";
import {
  Activity,
  ChevronLeft,
  ChevronRight,
  Copy,
  Cpu,
  Download,
  ExternalLink,
  Eye,
  EyeOff,
  FileCode2,
  FileText,
  Globe,
  HardDrive,
  History,
  KeyRound,
  MemoryStick,
  Play,
  RefreshCw,
  Search,
  Settings,
  ShieldAlert,
  Square,
  TerminalSquare,
  Trash2,
  Variable,
} from "lucide-react";
import { toast } from "sonner";
import { cn, copyToClipboard } from "@/lib/utils";
import { api, formatBytes } from "@/lib/api";
import { PageHeader } from "@/components/app-shell";
import { RuntimeLogs } from "@/components/runtime-logs";
import { XTerminal } from "@/components/terminal";
import { useSession } from "@/lib/session";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import { Input, Label } from "@/components/ui/input";
import { DestructiveDeleteDialog, Modal, resourceCleanupOptions } from "@/components/ui/modal";
import { Dropdown } from "@/components/ui/dropdown";
import { Badge, EmptyState, LiveIndicator, StatusBadge } from "@/components/ui/badge";
import { MetricTile, ProgressBar, usageTone } from "@/components/ui/stat";
import { ContainerMetrics } from "@/components/container-metrics";
import { Table, Td, Th, Tr } from "@/components/ui/table";
import type { DockerContainerUsage, Service, ServiceCredentials } from "@/lib/types";
import { createFileRoute } from "@tanstack/react-router";

const errorText = (error: unknown) => (error instanceof Error ? error.message : String(error));

const SECTIONS = [
  { key: "general", label: "General", icon: Settings },
  { key: "domains", label: "Domains", icon: Globe },
  { key: "env", label: "Environment variables", icon: Variable },
  { key: "resources", label: "Resources", icon: Cpu },
  { key: "metrics", label: "Metrics", icon: Activity },
  { key: "terminal", label: "Terminal", icon: TerminalSquare },
  { key: "storage", label: "Persistent storage", icon: HardDrive },
  { key: "credentials", label: "Credentials", icon: KeyRound },
  { key: "deploymentLogs", label: "Deployment log", icon: History },
  { key: "runtimeLogs", label: "Runtime logs", icon: FileText },
  { key: "danger", label: "Danger zone", icon: ShieldAlert },
] as const;

interface ParsedEnvEntry {
  service: string;
  key: string;
  value: string;
  sensitive: boolean;
}

const SENSITIVE_KEY_RE = /PASS|SECRET|KEY|TOKEN|CERT|CREDENTIAL|AUTH|PRIVATE/i;

/** Extracts environment variables from a rendered Docker Compose YAML string. */
function parseComposeEnv(compose: string): ParsedEnvEntry[] {
  const entries: ParsedEnvEntry[] = [];
  const lines = compose.split(/\r?\n/);
  let inServices = false;
  let currentService = "";
  let serviceIndent = -1;
  let inEnv = false;
  let envIndent = -1;

  for (const raw of lines) {
    if (!raw.trim() || raw.trim().startsWith("#")) continue;
    const indent = raw.search(/\S/);
    const trimmed = raw.trim();

    if (indent === 0) {
      inServices = trimmed === "services:";
      inEnv = false;
      currentService = "";
      serviceIndent = -1;
      continue;
    }
    if (!inServices) continue;

    if (serviceIndent === -1 && trimmed.endsWith(":")) {
      serviceIndent = indent;
      currentService = trimmed.slice(0, -1);
      inEnv = false;
      continue;
    }
    if (indent === serviceIndent && trimmed.endsWith(":")) {
      currentService = trimmed.slice(0, -1);
      inEnv = false;
      continue;
    }
    if (trimmed === "environment:") {
      inEnv = true;
      envIndent = indent;
      continue;
    }
    if (inEnv && indent <= envIndent) {
      inEnv = false;
    }
    if (!inEnv) continue;

    let k = "";
    let v = "";
    if (trimmed.startsWith("- ")) {
      const pair = trimmed.slice(2).replace(/^["']|["']$/g, "");
      const eq = pair.indexOf("=");
      if (eq > 0) {
        k = pair.slice(0, eq).trim();
        v = pair.slice(eq + 1).trim();
      }
    } else {
      const colon = trimmed.indexOf(":");
      if (colon > 0) {
        k = trimmed.slice(0, colon).trim();
        v = trimmed.slice(colon + 1).trim().replace(/^["']|["']$/g, "");
      }
    }
    if (k) {
      entries.push({
        service: currentService || "service",
        key: k,
        value: v,
        sensitive: SENSITIVE_KEY_RE.test(k) || v === "REDACTED" || v === "••••••••",
      });
    }
  }
  return entries;
}

/**
 * Parses the editable Developer View text (`# service` group headers with
 * KEY=value lines) into per-service desired env entries. Later duplicates
 * of a key win; lines outside any group are ignored.
 */
function parseDeveloperEnv(text: string): Map<string, { key: string; value: string }[]> {
  const groups = new Map<string, Map<string, string>>();
  let current = "";
  for (const raw of text.split(/\r?\n/)) {
    const line = raw.trim();
    if (!line) continue;
    if (line.startsWith("#")) {
      current = line.replace(/^#+\s*/, "").trim();
      continue;
    }
    const eq = line.indexOf("=");
    if (!current || eq <= 0) continue;
    const key = line.slice(0, eq).trim();
    if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(key)) continue;
    const value = line.slice(eq + 1).trim();
    let group = groups.get(current);
    if (!group) {
      group = new Map();
      groups.set(current, group);
    }
    group.set(key, value);
  }
  const out = new Map<string, { key: string; value: string }[]>();
  for (const [service, entries] of groups) {
    out.set(
      service,
      Array.from(entries, ([key, value]) => ({ key, value })),
    );
  }
  return out;
}

/** Renders one env value as a YAML-safe plain or single-quoted scalar. */
function yamlEnvScalar(value: string): string {
  if (value === "") return "";
  if (/:\s|\s#|^[\s\-?:,\[\]{}#&*!|>'"%@`]/.test(value)) {
    return `'${value.replace(/'/g, "''")}'`;
  }
  return value;
}

function indentOf(line: string): number {
  const match = line.match(/^\s*/);
  return match ? match[0].length : 0;
}

/**
 * Rewrites each listed service's `environment:` block in a compose text to
 * match the desired entries (added keys appended, removed lines dropped),
 * preserving the block's existing list (`- K=V`) or map (`K: V`) style and
 * indentation. Services absent from `desired` are left untouched.
 */
function applyEnvEntriesToCompose(
  compose: string,
  desired: Map<string, { key: string; value: string }[]>,
): string {
  const lines = compose.split("\n");
  const indentOfLine = (idx: number) => indentOf(lines[idx] ?? "");
  const isBlankOrComment = (idx: number) => {
    const t = (lines[idx] ?? "").trim();
    return t === "" || t.startsWith("#");
  };

  const servicesIdx = lines.findIndex(
    (line) => indentOf(line) === 0 && line.trim() === "services:",
  );
  if (servicesIdx === -1) return compose;

  let servicesEnd = lines.length;
  for (let i = servicesIdx + 1; i < lines.length; i++) {
    if (!isBlankOrComment(i) && indentOfLine(i) === 0) {
      servicesEnd = i;
      break;
    }
  }

  // Service headers sit at the first indented level below `services:`.
  let serviceIndent = -1;
  for (let i = servicesIdx + 1; i < servicesEnd; i++) {
    if (!isBlankOrComment(i)) {
      serviceIndent = indentOfLine(i);
      break;
    }
  }
  if (serviceIndent === -1) return compose;

  interface Block {
    name: string;
    start: number;
    end: number;
  }
  const blocks: Block[] = [];
  for (let i = servicesIdx + 1; i < servicesEnd; i++) {
    if (isBlankOrComment(i) || indentOfLine(i) !== serviceIndent) continue;
    const header = lines[i].trim().replace(/:\s*$/, "").replace(/^["']|["']$/g, "");
    if (!header || header.includes(" ")) continue;
    if (blocks.length > 0) blocks[blocks.length - 1].end = i;
    blocks.push({ name: header, start: i, end: servicesEnd });
  }
  if (blocks.length === 0) return compose;

  const formatEntries = (
    entries: { key: string; value: string }[],
    style: "list" | "map",
    indent: number,
  ) =>
    entries.map((entry) =>
      style === "list"
        ? `${" ".repeat(indent)}- ${entry.key}=${yamlEnvScalar(entry.value)}`
        : `${" ".repeat(indent)}${entry.key}: ${yamlEnvScalar(entry.value)}`.trimEnd(),
    );

  // Rewrite from the last block backwards so indices stay valid.
  for (let b = blocks.length - 1; b >= 0; b--) {
    const block = blocks[b];
    const wanted = desired.get(block.name);
    if (!wanted) continue;

    let envIdx = -1;
    for (let i = block.start + 1; i < block.end; i++) {
      if (!isBlankOrComment(i) && lines[i].trim() === "environment:") {
        envIdx = i;
        break;
      }
    }

    if (envIdx === -1) {
      const envIndent = serviceIndent + 2;
      lines.splice(
        block.end,
        0,
        `${" ".repeat(envIndent)}environment:`,
        ...formatEntries(wanted, "list", envIndent + 2),
      );
      continue;
    }

    const envIndent = indentOfLine(envIdx);
    let entryIndent = envIndent + 2;
    let style: "list" | "map" = "list";
    let blockEnd = envIdx + 1;
    for (let i = envIdx + 1; i < block.end; i++) {
      if (isBlankOrComment(i)) {
        blockEnd = i + 1;
        continue;
      }
      if (indentOfLine(i) <= envIndent) break;
      if (i === envIdx + 1 || entryIndent === envIndent + 2) {
        entryIndent = indentOfLine(i);
        style = lines[i].trim().startsWith("-") ? "list" : "map";
      }
      blockEnd = i + 1;
    }
    lines.splice(
      envIdx + 1,
      blockEnd - envIdx - 1,
      ...formatEntries(wanted, style, entryIndent),
    );
  }
  return lines.join("\n");
}

interface DatabaseCredItem {
  id: string;
  label: string;
  value: string;
  secret: boolean;
}

const DB_CRED_MATCHERS: {
  key: RegExp;
  label: (service: string) => string;
  secret: boolean;
}[] = [
  { key: /^POSTGRES_USER$/i, label: () => "PostgreSQL - User", secret: false },
  { key: /^POSTGRES_PASSWORD$/i, label: () => "PostgreSQL - Password", secret: true },
  { key: /^(MARIADB_USER|MYSQL_USER)$/i, label: () => "MariaDB / MySQL - User", secret: false },
  { key: /^(MARIADB_PASSWORD|MYSQL_PASSWORD)$/i, label: () => "MariaDB / MySQL - Password", secret: true },
  { key: /^(MARIADB_ROOT_PASSWORD|MYSQL_ROOT_PASSWORD)$/i, label: () => "MariaDB / MySQL - Root Password", secret: true },
  { key: /^_APP_DB_USER$/i, label: () => "Database - User", secret: false },
  { key: /^_APP_DB_PASS$/i, label: () => "Database - Password", secret: true },
  { key: /^_APP_DB_ROOT_PASS$/i, label: () => "Database - Root Password", secret: true },
  { key: /^CLICKHOUSE_USER$/i, label: () => "ClickHouse - User", secret: false },
  { key: /^CLICKHOUSE_PASSWORD$/i, label: () => "ClickHouse - Password", secret: true },
  { key: /^(REDIS_PASSWORD|_APP_REDIS_PASS)$/i, label: () => "Redis - Password", secret: true },
];

/** Extracts database username/password entries from parsed compose env vars. */
function extractDatabaseCredentials(entries: ParsedEnvEntry[]): DatabaseCredItem[] {
  const seen = new Set<string>();
  const out: DatabaseCredItem[] = [];
  for (const matcher of DB_CRED_MATCHERS) {
    for (const entry of entries) {
      if (!matcher.key.test(entry.key)) continue;
      const val = entry.value.trim();
      if (!val || /^\$\{.*\}$/.test(val)) continue;
      const label = matcher.label(entry.service);
      if (seen.has(label)) continue;
      seen.add(label);
      out.push({
        id: `${entry.service}:${entry.key}`,
        label,
        value: val,
        secret: matcher.secret,
      });
    }
  }
  return out;
}

interface ParsedVolumeMount {
  service: string;
  source: string;
  target: string;
  kind: "named volume" | "bind mount";
}

/** Extracts volume mounts from a rendered Docker Compose YAML string. */
function parseComposeVolumes(compose: string): ParsedVolumeMount[] {
  const mounts: ParsedVolumeMount[] = [];
  const lines = compose.split(/\r?\n/);
  let inServices = false;
  let currentService = "";
  let serviceIndent = -1;
  let inVolumes = false;
  let volumesIndent = -1;

  for (const raw of lines) {
    if (!raw.trim() || raw.trim().startsWith("#")) continue;
    const indent = raw.search(/\S/);
    const trimmed = raw.trim();

    if (indent === 0) {
      inServices = trimmed === "services:";
      inVolumes = false;
      currentService = "";
      serviceIndent = -1;
      continue;
    }
    if (!inServices) continue;

    if (serviceIndent === -1 && trimmed.endsWith(":")) {
      serviceIndent = indent;
      currentService = trimmed.slice(0, -1);
      inVolumes = false;
      continue;
    }
    if (indent === serviceIndent && trimmed.endsWith(":")) {
      currentService = trimmed.slice(0, -1);
      inVolumes = false;
      continue;
    }
    if (trimmed === "volumes:") {
      inVolumes = true;
      volumesIndent = indent;
      continue;
    }
    if (inVolumes && indent <= volumesIndent) {
      inVolumes = false;
    }
    if (inVolumes && trimmed.startsWith("- ")) {
      const spec = trimmed.slice(2).replace(/^["']|["']$/g, "").trim();
      const parts = spec.split(":");
      if (parts.length >= 2) {
        const source = parts[0].trim();
        const target = parts[1].trim();
        const isBind =
          source.startsWith("/") || source.startsWith(".") || source.startsWith("~");
        mounts.push({
          service: currentService || "service",
          source,
          target,
          kind: isBind ? "bind mount" : "named volume",
        });
      }
    }
  }
  return mounts;
}

type Section = (typeof SECTIONS)[number]["key"];

const KIND_LABELS: Record<string, string> = {
  appwrite: "Appwrite",
  supabase: "Supabase",
  directus: "Directus",
  pocketbase: "PocketBase",
  compose: "Docker Compose",
};

const KIND_MONOGRAMS: Record<string, string> = {
  appwrite: "Aw",
  supabase: "Sb",
  directus: "Di",
  pocketbase: "Pb",
  compose: "Dc",
};

async function copyText(label: string, value: string) {
  if (await copyToClipboard(value)) {
    toast.success(`${label} copied`);
  } else {
    toast.error("Could not access clipboard.");
  }
}

function EndpointRow({
  label,
  value,
  href,
  note,
}: {
  label: string;
  value: string;
  href?: string;
  note?: string;
}) {
  return (
    <div className="flex items-center gap-2">
      <span className="w-48 shrink-0 text-[12px] text-muted">{label}</span>
      <span className="min-w-0 flex-1">
        {href ? (
          <a
            href={href}
            target="_blank"
            rel="noreferrer"
            className="inline-flex max-w-full items-center gap-1 font-mono text-[12px] text-brand underline decoration-brand/35 underline-offset-2 hover:text-brand/80"
            title={value}
          >
            <span className="truncate">{value}</span>
            <ExternalLink className="h-3 w-3 shrink-0" />
          </a>
        ) : (
          <span className="block truncate font-mono text-[12px] text-ink" title={value}>
            {value || "-"}
          </span>
        )}
        {note && <span className="mt-0.5 block text-[11px] text-faint">{note}</span>}
      </span>
      {value && (
        <Button
          variant="ghost"
          size="icon"
          title={`Copy ${label}`}
          onClick={() => void copyText(label, value)}
        >
          <Copy className="h-3.5 w-3.5" />
        </Button>
      )}
    </div>
  );
}

function CredentialRow({
  label,
  value,
  multiline,
}: {
  label: string;
  value?: string;
  multiline?: boolean;
}) {
  if (!value) return null;
  return (
    <div className="flex items-start gap-2 rounded-lg border border-line/60 bg-recessed/35 px-3 py-2">
      <div className="min-w-0 flex-1">
        <div className="text-[10.5px] font-medium tracking-wide text-faint uppercase">{label}</div>
        <div
          className={cn(
            "mt-0.5 font-mono text-[12px] break-all text-ink",
            multiline && "whitespace-pre-wrap",
          )}
        >
          {value}
        </div>
      </div>
      <Button
        variant="ghost"
        size="icon"
        title={`Copy ${label}`}
        onClick={() => void copyText(label, value)}
      >
        <Copy className="h-3.5 w-3.5" />
      </Button>
    </div>
  );
}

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
  const [envSearch, setEnvSearch] = useState("");
  const [envView, setEnvView] = useState<"normal" | "developer">("normal");
  const [envDraft, setEnvDraft] = useState<string | null>(null);
  const [composeDraft, setComposeDraft] = useState("");
  const [composeSaving, setComposeSaving] = useState(false);
  const composeGutterRef = useRef<HTMLDivElement>(null);
  const [revealedEnvKeys, setRevealedEnvKeys] = useState<Record<string, boolean>>({});
  const [revealedDbCreds, setRevealedDbCreds] = useState<Record<string, boolean>>({});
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

  /** Persists an edited compose definition; the stack picks it up on next deploy. */
  const saveComposeText = async (compose: string): Promise<boolean> => {
    try {
      await api.put<Service>(`/services/${serviceId}`, { compose });
      await queryClient.invalidateQueries({
        queryKey: ["service-compose", serviceId],
      });
      await invalidate();
      return true;
    } catch (error) {
      toast.error(errorText(error));
      return false;
    }
  };

  const save = useMutation({
    mutationFn: () =>
      api.put<Service>(`/services/${serviceId}`, {
        name: form.name.trim(),
        description: form.description,
        endpointHost: form.endpointHost.trim(),
      }),
    onSuccess: async (_updated, _variables) => {
      toast.success("Service details saved");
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
  // The picker starts on the first running container and follows the stack
  // when that container disappears (stopped or recreated with a new name).
  const activeTerminalContainer =
    terminalContainer && containers.some((c) => c.name === terminalContainer && c.state === "running")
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

  const volumeMounts = useMemo(
    () => parseComposeVolumes(composeQuery.data?.compose ?? ""),
    [composeQuery.data?.compose],
  );

  const envEntries = useMemo(
    () => parseComposeEnv(composeQuery.data?.compose ?? ""),
    [composeQuery.data?.compose],
  );

  const filteredEnv = useMemo(() => {
    const q = envSearch.trim().toLowerCase();
    if (!q) return envEntries;
    return envEntries.filter(
      (item) =>
        item.key.toLowerCase().includes(q) ||
        item.service.toLowerCase().includes(q) ||
        item.value.toLowerCase().includes(q),
    );
  }, [envEntries, envSearch]);

  const dbCreds = useMemo(() => extractDatabaseCredentials(envEntries), [envEntries]);

  // The editable Developer View always covers every variable (never the
  // search-filtered subset), because saving rewrites compose env blocks.
  const developerEnvText = useMemo(() => {
    const groups = new Map<string, ParsedEnvEntry[]>();
    for (const entry of envEntries) {
      const list = groups.get(entry.service) ?? [];
      list.push(entry);
      groups.set(entry.service, list);
    }
    const blocks: string[] = [];
    for (const [svcName, items] of groups) {
      const lines = items.map((item) => `${item.key}=${item.value}`);
      blocks.push(`# ${svcName}\n${lines.join("\n")}`);
    }
    return blocks.join("\n\n");
  }, [envEntries]);

  const envDraftText = envDraft ?? developerEnvText;
  const envDirty = envDraft !== null && envDraft !== developerEnvText;

  const saveDeveloperEnv = async () => {
    const compose = composeQuery.data?.compose;
    if (!compose || !envDirty) return;
    const next = applyEnvEntriesToCompose(compose, parseDeveloperEnv(envDraftText));
    if (next === compose) {
      toast.info("No environment changes detected");
      return;
    }
    setComposeSaving(true);
    const ok = await saveComposeText(next);
    setComposeSaving(false);
    if (ok) {
      toast.success("Environment saved — redeploy to apply");
      setEnvDraft(null);
    }
  };

  // Opening the compose editor starts from the stored definition.
  useEffect(() => {
    if (composeOpen) {
      setComposeDraft(composeQuery.data?.compose ?? "");
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [composeOpen, composeQuery.data?.compose]);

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
  const creds = credentialsQuery.data;
  const deployLog = deployLogQuery.data?.log ?? "";
  const kindTileClass =
    service.kind === "appwrite"
      ? "bg-pink-500/15 text-pink-600 dark:text-pink-300"
      : service.kind === "supabase"
        ? "bg-emerald-500/15 text-emerald-600 dark:text-emerald-300"
        : service.kind === "directus"
          ? "bg-violet-500/15 text-violet-600 dark:text-violet-300"
          : service.kind === "pocketbase"
            ? "bg-amber-500/15 text-amber-600 dark:text-amber-300"
            : "bg-brand/15 text-brand";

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
            {service.pendingRedeploy && (
              <span title="Saved compose or environment changes are not deployed yet">
                <Badge className="border-warn/25 bg-warn/12 text-warn">
                  Pending redeploy
                </Badge>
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
              title={running ? "Recreate the stack with the saved configuration" : "Deploy this service"}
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
            <>
              {service.status === "error" && service.lastOperationLog && (
                <div className="rounded-lg border border-danger/30 bg-danger/8 px-3.5 py-3 text-[12px] text-danger">
                  <div className="font-medium">Last operation failed</div>
                  <p className="mt-1 break-words whitespace-pre-wrap">{service.lastOperationLog}</p>
                </div>
              )}

              <Card>
                <CardHeader>
                  <CardTitle className="inline-flex items-center gap-2">
                    <span
                      className={cn(
                        "flex h-7 w-7 items-center justify-center rounded-lg text-[11px] font-bold",
                        kindTileClass,
                      )}
                    >
                      {monogram}
                    </span>
                    Service details
                  </CardTitle>
                </CardHeader>
                <CardContent className="space-y-3">
                  <div className="grid gap-3 sm:grid-cols-2">
                    <div>
                      <Label htmlFor="service-name">Name *</Label>
                      <Input
                        id="service-name"
                        value={form.name}
                        disabled={!isAdmin}
                        onChange={(event) => setForm({ ...form, name: event.target.value })}
                      />
                    </div>
                    <div>
                      <Label htmlFor="service-desc">Description</Label>
                      <Input
                        id="service-desc"
                        value={form.description}
                        disabled={!isAdmin}
                        onChange={(event) => setForm({ ...form, description: event.target.value })}
                        placeholder="Optional"
                      />
                    </div>
                  </div>
                  <div className="grid gap-3 sm:grid-cols-2">
                    <div>
                      <Label>Service type</Label>
                      <Input value={label} disabled readOnly />
                    </div>
                    <div>
                      <Label>Server</Label>
                      <Input
                        value={
                          service.nodeId && service.nodeId !== "local" ? service.nodeId : "This server"
                        }
                        disabled
                        readOnly
                      />
                    </div>
                  </div>
                  <div>
                    <Label htmlFor="service-endpoint-host">Public endpoint host</Label>
                    <Input
                      id="service-endpoint-host"
                      value={form.endpointHost}
                      disabled={!isAdmin}
                      onChange={(event) =>
                        setForm({ ...form, endpointHost: event.target.value })
                      }
                      placeholder={service.suggestedEndpointHost || `${service.kind}.example.com`}
                      className="font-mono"
                      spellCheck={false}
                    />
                    <p className="mt-1 text-[11px] text-faint">
                      Hostname routed through the proxy with HTTPS. Leave empty to derive it from
                      the panel domain or the server&apos;s public IP. Changing it re-renders the
                      service configuration and redeploys the stack without rotating credentials.
                    </p>
                  </div>
                </CardContent>
              </Card>

              <Card>
                <CardHeader>
                  <CardTitle>Endpoints</CardTitle>
                </CardHeader>
                <CardContent className="space-y-2">
                  {service.endpointHost ? (
                    <>
                      {service.kind === "appwrite" ? (
                        <>
                          <EndpointRow
                            label="Console URL"
                            value={service.consoleUrl ?? service.publicUrl ?? ""}
                            href={service.consoleUrl ?? service.publicUrl}
                          />
                          <EndpointRow
                            label="API endpoint"
                            value={service.apiUrl ?? ""}
                            href={service.apiUrl}
                            note="Use this URL as the endpoint in Appwrite SDKs and the console."
                          />
                        </>
                      ) : (
                        <EndpointRow
                          label="Dashboard & API URL"
                          value={service.publicUrl ?? ""}
                          href={service.publicUrl}
                          note="Studio and the Supabase API gateway share this URL."
                        />
                      )}
                    </>
                  ) : (
                    <p className="text-[12px] text-muted">
                      No public hostname is configured yet.
                      {service.suggestedEndpointHost
                        ? ` Suggested host: ${service.suggestedEndpointHost}.`
                        : ""}
                    </p>
                  )}
                  <EndpointRow label="Compose project" value={`meghify-svc-${service.id}`} />
                  <p className="pt-1 text-[11px] leading-relaxed text-faint">
                    Traefik terminates TLS for the public hostname and forwards requests to the
                    service containers over the shared <span className="font-mono">meghify</span>{" "}
                    network.
                  </p>
                </CardContent>
              </Card>

              {isAdmin && dbCreds.length > 0 && (
                <Card>
                  <CardHeader>
                    <CardTitle>Service configuration</CardTitle>
                    <span className="text-[11px] text-faint">
                      Database credentials detected in this stack
                    </span>
                  </CardHeader>
                  <CardContent>
                    <div className="grid gap-3 sm:grid-cols-2">
                      {dbCreds.map((item) => {
                        const shown = !item.secret || Boolean(revealedDbCreds[item.id]);
                        return (
                          <div key={item.id} className="space-y-1.5">
                            <Label>{item.label}</Label>
                            <div className="flex items-center gap-1.5 rounded-[var(--radius-sm)] border border-line bg-recessed px-2.5 py-1.5">
                              <span
                                className={cn(
                                  "min-w-0 flex-1 truncate font-mono text-[12px]",
                                  shown ? "text-ink" : "tracking-wider text-faint",
                                )}
                              >
                                {shown ? item.value : "••••••••••••••••"}
                              </span>
                              {item.secret && (
                                <Button
                                  variant="ghost"
                                  size="icon"
                                  className="h-6 w-6 shrink-0"
                                  title={shown ? "Hide value" : "Reveal value"}
                                  onClick={() =>
                                    setRevealedDbCreds((prev) => ({
                                      ...prev,
                                      [item.id]: !prev[item.id],
                                    }))
                                  }
                                >
                                  {shown ? (
                                    <EyeOff className="h-3.5 w-3.5" />
                                  ) : (
                                    <Eye className="h-3.5 w-3.5" />
                                  )}
                                </Button>
                              )}
                              <Button
                                variant="ghost"
                                size="icon"
                                className="h-6 w-6 shrink-0"
                                title={`Copy ${item.label}`}
                                onClick={() => void copyText(item.label, item.value)}
                              >
                                <Copy className="h-3.5 w-3.5" />
                              </Button>
                            </div>
                          </div>
                        );
                      })}
                    </div>
                  </CardContent>
                </Card>
              )}

              <Card>
                <CardHeader>
                  <CardTitle>Containers</CardTitle>
                  {isAdmin && (
                    <Button variant="neutral" size="sm" onClick={() => setComposeOpen(true)}>
                      View compose file
                    </Button>
                  )}
                </CardHeader>
                <CardContent className="p-0">
                  {containers.length === 0 ? (
                    <p className="px-4 py-8 text-center text-[12px] text-muted">
                      {deploying
                        ? "Containers are being created..."
                        : "No containers were found for this service stack yet."}
                    </p>
                  ) : (
                    <Table
                      head={
                        <>
                          <Th>Container</Th>
                          <Th>Compose service</Th>
                          <Th>Image</Th>
                          <Th>Status</Th>
                        </>
                      }
                    >
                      {containers.map((container) => (
                        <Tr key={container.name}>
                          <Td className="font-mono text-[11.5px] text-ink">{container.name}</Td>
                          <Td className="text-ink">{container.service}</Td>
                          <Td className="max-w-64 truncate font-mono text-[11.5px] text-muted">
                            {container.image}
                          </Td>
                          <Td>
                            <span className="inline-flex items-center gap-1.5 text-[12px] text-muted">
                              <span
                                className={cn(
                                  "h-2 w-2 rounded-full",
                                  container.state === "running" && "bg-ok",
                                  container.state === "exited" && "bg-faint",
                                  container.state !== "running" &&
                                    container.state !== "exited" &&
                                    container.state !== "created" &&
                                    "bg-danger",
                                  container.state === "created" && "bg-warn",
                                )}
                              />
                              {container.state || "unknown"}
                            </span>
                          </Td>
                        </Tr>
                      ))}
                    </Table>
                  )}
                </CardContent>
              </Card>

              <div className="flex justify-end">
                <Button
                  variant="primary"
                  loading={save.isPending}
                  disabled={!isAdmin || !dirty || form.name.trim() === ""}
                  onClick={() => save.mutate()}
                >
                  {save.isPending ? "Saving..." : "Save changes"}
                </Button>
              </div>

              <Modal
                open={composeOpen}
                onClose={() => setComposeOpen(false)}
                title="Docker Compose"
                description="The generated definition this service deploys from, with credentials and public host applied. Config files are materialized from the stored asset bundle at deploy time."
                size="xl"
                footer={
                  <>
                    <Button
                      variant="neutral"
                      onClick={() => void copyText("Compose file", composeDraft)}
                      disabled={!composeDraft}
                    >
                      <Copy className="h-3.5 w-3.5" /> Copy
                    </Button>
                    <Button variant="ghost" onClick={() => setComposeOpen(false)}>
                      Cancel
                    </Button>
                    <Button
                      variant="primary"
                      loading={composeSaving}
                      disabled={
                        !isAdmin ||
                        !composeQuery.data ||
                        composeDraft === (composeQuery.data?.compose ?? "")
                      }
                      onClick={() => {
                        void (async () => {
                          setComposeSaving(true);
                          const ok = await saveComposeText(composeDraft);
                          setComposeSaving(false);
                          if (ok) {
                            toast.success("Compose saved — redeploy to apply");
                            setEnvDraft(null);
                            setComposeOpen(false);
                          }
                        })();
                      }}
                    >
                      {composeSaving ? "Saving…" : "Save Changes"}
                    </Button>
                  </>
                }
              >
                {composeQuery.isLoading ? (
                  <p className="py-6 text-center text-[12px] text-muted">Loading compose...</p>
                ) : composeQuery.isError ? (
                  <p className="text-[12px] text-danger">{errorText(composeQuery.error)}</p>
                ) : (
                  <div className="space-y-2.5">
                    <p className="flex items-start gap-2 rounded-lg border border-line/70 bg-recessed/50 px-3 py-2 text-[11.5px] leading-relaxed text-muted">
                      <HardDrive className="mt-0.5 h-3.5 w-3.5 shrink-0 text-faint" />
                      <span>
                        Volume names already carry this service&apos;s unique prefix — keep them
                        unique to this service when you edit, so other stacks do not collide.
                        Saved changes apply on the next deploy.
                      </span>
                    </p>
                    <div className="flex overflow-hidden rounded-lg border border-line bg-[#0f1117]">
                      <div
                        ref={composeGutterRef}
                        aria-hidden
                        className="h-[52vh] shrink-0 overflow-hidden py-3.5 pr-2.5 pl-3 text-right font-mono text-[11px] leading-relaxed whitespace-pre text-zinc-500 select-none"
                      >
                        {composeDraft.split("\n").map((_, idx) => idx + 1).join("\n")}
                      </div>
                      <textarea
                        value={composeDraft}
                        onChange={(event) => setComposeDraft(event.target.value)}
                        onScroll={(event) => {
                          if (composeGutterRef.current) {
                            composeGutterRef.current.scrollTop = event.currentTarget.scrollTop;
                          }
                        }}
                        onKeyDown={(event) => {
                          if (event.key !== "Tab") return;
                          event.preventDefault();
                          const target = event.currentTarget;
                          const { selectionStart, selectionEnd } = target;
                          const next =
                            composeDraft.slice(0, selectionStart) +
                            "  " +
                            composeDraft.slice(selectionEnd);
                          setComposeDraft(next);
                          requestAnimationFrame(() => {
                            target.selectionStart = target.selectionEnd = selectionStart + 2;
                          });
                        }}
                        spellCheck={false}
                        readOnly={!isAdmin}
                        aria-label="Docker Compose definition"
                        className="h-[52vh] min-w-0 flex-1 resize-none overflow-auto bg-transparent py-3.5 pr-3.5 pl-2 font-mono text-[11px] leading-relaxed whitespace-pre text-zinc-200 outline-none"
                      />
                    </div>
                  </div>
                )}
              </Modal>
            </>
          )}

          {section === "credentials" && (
            <Card>
              <CardHeader>
                <CardTitle>Credentials</CardTitle>
                <span className="text-[11px] text-faint">
                  Generated when the service was created
                </span>
              </CardHeader>
              <CardContent className="space-y-3">
                {!isAdmin ? (
                  <p className="text-[12px] text-muted">
                    Viewing managed service credentials requires an administrator.
                  </p>
                ) : !revealCredentials ? (
                  <div className="flex flex-wrap items-center justify-between gap-3">
                    <p className="max-w-md text-[12px] leading-relaxed text-muted">
                      Credentials are sealed at rest and only decrypted when viewed. Revealing
                      them is recorded in the audit log.
                    </p>
                    <Button variant="primary" onClick={() => setRevealCredentials(true)}>
                      <KeyRound className="h-3.5 w-3.5" /> Reveal credentials
                    </Button>
                  </div>
                ) : credentialsQuery.isLoading ? (
                  <p className="text-[12px] text-muted">Loading credentials...</p>
                ) : credentialsQuery.isError ? (
                  <p className="text-[12px] text-danger">{errorText(credentialsQuery.error)}</p>
                ) : creds ? (
                  <div className="space-y-3">
                    {creds.kind === "appwrite" ? (
                      <>
                        <EndpointRow
                          label="Console URL"
                          value={creds.consoleUrl || creds.endpoint}
                          href={creds.consoleUrl || creds.endpoint}
                        />
                        <EndpointRow label="API endpoint" value={creds.apiUrl ?? ""} href={creds.apiUrl} />
                        <p className="rounded-lg border border-line/60 bg-recessed/35 px-3 py-2 text-[11.5px] leading-relaxed text-muted">
                          {creds.note ||
                            "Open the console to create the first administrator account and your first project."}
                        </p>
                      </>
                    ) : creds.kind === "supabase" ? (
                      <>
                        <EndpointRow
                          label="Dashboard & API URL"
                          value={creds.dashboardUrl || creds.endpoint}
                          href={creds.dashboardUrl || creds.endpoint}
                        />
                        <div className="grid gap-2">
                          <CredentialRow label="Studio username" value={creds.username} />
                          <CredentialRow label="Studio password" value={creds.password} />
                          <CredentialRow label="Anon key" value={creds.anonKey} multiline />
                          <CredentialRow label="Service role key" value={creds.serviceRoleKey} multiline />
                          <CredentialRow label="JWT secret" value={creds.jwtSecret} multiline />
                          <CredentialRow label="Postgres password" value={creds.postgresPassword} />
                          <CredentialRow label="Environment snippet" value={creds.envSnippet} multiline />
                        </div>
                        {creds.note && (
                          <p className="rounded-lg border border-line/60 bg-recessed/35 px-3 py-2 text-[11.5px] leading-relaxed text-muted">
                            {creds.note}
                          </p>
                        )}
                      </>
                    ) : (
                      <>
                        <EndpointRow
                          label="Dashboard & API URL"
                          value={creds.dashboardUrl || creds.endpoint}
                          href={creds.dashboardUrl || creds.endpoint}
                        />
                        <div className="grid gap-2">
                          <CredentialRow label="Admin email" value={creds.username} />
                          <CredentialRow label="Admin password" value={creds.password} />
                          {creds.postgresPassword && (
                            <CredentialRow label="Postgres password" value={creds.postgresPassword} />
                          )}
                        </div>
                        {creds.note && (
                          <p className="rounded-lg border border-line/60 bg-recessed/35 px-3 py-2 text-[11.5px] leading-relaxed text-muted">
                            {creds.note}
                          </p>
                        )}
                      </>
                    )}
                  </div>
                ) : null}
              </CardContent>
            </Card>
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
                    const blob = new Blob([deployLog], {
                      type: "text/plain;charset=utf-8",
                    });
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
            <Card>
              <CardHeader>
                <CardTitle>
                  <span className="inline-flex items-center gap-2">
                    <Globe className="h-4 w-4 text-muted" />
                    Domains &amp; routing
                  </span>
                </CardTitle>
                {service.publicUrl && <LiveIndicator label="HTTPS active" />}
              </CardHeader>
              <CardContent className="space-y-4">
                <div>
                  <div className="flex items-center justify-between gap-2">
                    <Label htmlFor="service-domain-host" className="mb-1">
                      Public endpoint host
                    </Label>
                    {service.suggestedEndpointHost &&
                      form.endpointHost.trim() !== service.suggestedEndpointHost && (
                        <Button
                          type="button"
                          variant="ghost"
                          size="sm"
                          onClick={() =>
                            setForm((current) => ({
                              ...current,
                              endpointHost: service.suggestedEndpointHost ?? "",
                            }))
                          }
                          className="h-auto px-0 text-[11px] font-medium text-brand hover:bg-transparent hover:text-brand hover:underline"
                        >
                          Use suggested ({service.suggestedEndpointHost})
                        </Button>
                      )}
                  </div>
                  <Input
                    id="service-domain-host"
                    value={form.endpointHost}
                    onChange={(event) =>
                      setForm((current) => ({ ...current, endpointHost: event.target.value }))
                    }
                    placeholder={service.suggestedEndpointHost || "service.example.com"}
                    className="font-mono"
                    disabled={!isAdmin}
                  />
                  <p className="mt-1.5 text-[11.5px] leading-relaxed text-faint">
                    Traefik routes HTTPS traffic for this hostname to the service gateway on the
                    shared network. Saving a new hostname re-renders the stack configuration.
                  </p>
                </div>

                <div className="space-y-2.5 rounded-xl border border-line/60 bg-recessed/35 p-3.5">
                  <EndpointRow
                    label="Console URL"
                    value={service.consoleUrl ?? ""}
                    href={service.consoleUrl}
                  />
                  <EndpointRow
                    label="API endpoint"
                    value={service.apiUrl ?? ""}
                    href={service.apiUrl}
                  />
                  <EndpointRow
                    label="Public URL"
                    value={service.publicUrl ?? ""}
                    href={service.publicUrl}
                  />
                </div>

                {isAdmin && (
                  <div className="flex justify-end border-t border-line/50 pt-3">
                    <Button
                      variant="primary"
                      size="sm"
                      loading={save.isPending}
                      disabled={!dirty || !form.name.trim()}
                      onClick={() => save.mutate()}
                    >
                      {save.isPending ? "Saving…" : "Save domain"}
                    </Button>
                  </div>
                )}
              </CardContent>
            </Card>
          )}


          {section === "env" && (
            <Card className="overflow-hidden">
              <CardHeader className="flex-wrap gap-y-2">
                <CardTitle>
                  <span className="inline-flex items-center gap-2">
                    <Variable className="h-4 w-4 text-muted" />
                    Environment variables
                  </span>
                </CardTitle>
                <div className="flex flex-wrap items-center gap-2">
                  <Badge>{filteredEnv.length} vars</Badge>
                  {service.pendingRedeploy && (
                    <span title="Saved changes apply on the next deploy">
                      <Badge className="border-warn/25 bg-warn/12 text-warn">
                        Pending redeploy
                      </Badge>
                    </span>
                  )}
                  {isAdmin && (
                    <>
                      <Button
                        variant="neutral"
                        size="sm"
                        onClick={() => {
                          if (envView === "normal" && envDraft === null) {
                            setEnvDraft(developerEnvText);
                          }
                          setEnvView(envView === "normal" ? "developer" : "normal");
                        }}
                      >
                        {envView === "normal" ? "Developer View" : "Normal View"}
                      </Button>
                      <Button variant="neutral" size="sm" onClick={() => setComposeOpen(true)}>
                        <FileCode2 className="h-3.5 w-3.5" />
                        Docker Compose
                      </Button>
                    </>
                  )}
                </div>
              </CardHeader>
              <CardContent className="space-y-3 p-4 pb-0">
                <div className="relative max-w-sm">
                  <Search className="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2 text-faint" />
                  <Input
                    value={envSearch}
                    onChange={(event) => setEnvSearch(event.target.value)}
                    placeholder="Filter by key, service, or value…"
                    className="pl-8"
                  />
                </div>
              </CardContent>
              <CardContent className="mt-3 p-0">
                {!isAdmin ? (
                  <EmptyState
                    compact
                    title="Environment variables are admin-only"
                    icon={<Variable className="h-4 w-4" />}
                  />
                ) : composeQuery.isLoading ? (
                  <EmptyState
                    compact
                    title="Reading compose environment…"
                    icon={<Variable className="h-4 w-4 animate-pulse" />}
                  />
                ) : filteredEnv.length === 0 ? (
                  <EmptyState
                    compact
                    title={envSearch ? "No variables match your search" : "No environment variables found"}
                    icon={<Variable className="h-4 w-4" />}
                  />
                ) : envView === "developer" ? (
                  <div className="space-y-2.5 p-4 pt-1">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <p className="text-[11.5px] text-muted">
                        Editable <span className="font-mono">.env</span> view of the service
                        Compose stack, grouped by service. Saving rewrites the matching
                        environment blocks; running containers keep the old values until you
                        redeploy.
                      </p>
                      <div className="flex items-center gap-2">
                        {envDirty && (
                          <Button
                            variant="ghost"
                            size="sm"
                            disabled={composeSaving}
                            onClick={() => setEnvDraft(developerEnvText)}
                          >
                            Reset
                          </Button>
                        )}
                        <Button
                          variant="neutral"
                          size="sm"
                          onClick={() => void copyText("Environment variables", envDraftText)}
                        >
                          <Copy className="h-3.5 w-3.5" />
                          Copy all
                        </Button>
                        <Button
                          variant="primary"
                          size="sm"
                          loading={composeSaving}
                          disabled={!envDirty}
                          onClick={() => void saveDeveloperEnv()}
                        >
                          {composeSaving ? "Saving…" : "Save environment"}
                        </Button>
                      </div>
                    </div>
                    <textarea
                      value={envDraftText}
                      onChange={(event) => setEnvDraft(event.target.value)}
                      spellCheck={false}
                      aria-label="Environment variables (.env)"
                      className="max-h-[520px] min-h-[280px] w-full resize-y overflow-auto rounded-[var(--radius-sm)] border border-line bg-recessed p-3.5 font-mono text-[12px] leading-relaxed text-ink outline-none focus:border-brand/60"
                    />
                    <p className="text-[11px] text-faint">
                      One <span className="font-mono">KEY=value</span> per line under a{" "}
                      <span className="font-mono"># service</span> header. Add lines to create
                      variables, delete lines to remove them.
                    </p>
                  </div>
                ) : (
                  <Table
                    head={
                      <>
                        <Th>Service</Th>
                        <Th>Key</Th>
                        <Th>Value</Th>
                        <Th align="right">Actions</Th>
                      </>
                    }
                  >
                    {filteredEnv.map((entry, idx) => {
                      const rowId = `${entry.service}:${entry.key}:${idx}`;
                      const isShown = !entry.sensitive || Boolean(revealedEnvKeys[rowId]);
                      return (
                        <Tr key={rowId}>
                          <Td className="whitespace-nowrap">
                            <Badge>{entry.service}</Badge>
                          </Td>
                          <Td className="font-mono text-[12px] font-medium text-ink whitespace-nowrap">
                            {entry.key}
                          </Td>
                          <Td className="max-w-xs">
                            <span
                              className={cn(
                                "block truncate font-mono text-[11.5px]",
                                isShown ? "text-muted" : "text-faint tracking-wider",
                              )}
                              title={isShown ? entry.value : "Hidden secret"}
                            >
                              {isShown ? (entry.value || "—") : "••••••••••••"}
                            </span>
                          </Td>
                          <Td align="right" className="whitespace-nowrap">
                            <span className="inline-flex items-center gap-1">
                              {entry.sensitive && (
                                <Button
                                  variant="ghost"
                                  size="icon"
                                  className="h-7 w-7"
                                  title={isShown ? "Hide value" : "Reveal value"}
                                  onClick={() =>
                                    setRevealedEnvKeys((prev) => ({
                                      ...prev,
                                      [rowId]: !prev[rowId],
                                    }))
                                  }
                                >
                                  {isShown ? (
                                    <EyeOff className="h-3.5 w-3.5" />
                                  ) : (
                                    <Eye className="h-3.5 w-3.5" />
                                  )}
                                </Button>
                              )}
                              <Button
                                variant="ghost"
                                size="icon"
                                className="h-7 w-7"
                                title="Copy value"
                                onClick={() => void copyText(entry.key, entry.value)}
                              >
                                <Copy className="h-3.5 w-3.5" />
                              </Button>
                            </span>
                          </Td>
                        </Tr>
                      );
                    })}
                  </Table>
                )}
              </CardContent>
            </Card>
          )}

          {section === "resources" && (
            <div className="space-y-4">
              <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
                <MetricTile
                  icon={<Cpu className="h-4 w-4" />}
                  label="Containers"
                  value={String(containers.length)}
                  detail="in compose stack"
                />
                <MetricTile
                  icon={<Activity className="h-4 w-4" />}
                  label="Running"
                  value={String(runningContainers)}
                  detail={stoppedContainers > 0 ? `${stoppedContainers} stopped` : "all healthy"}
                />
                <MetricTile
                  icon={<HardDrive className="h-4 w-4" />}
                  label="Stack"
                  value={label}
                  detail={composeProject}
                />
                <MetricTile
                  icon={<Globe className="h-4 w-4" />}
                  label="Status"
                  value={service.status}
                  detail={service.environmentName ?? "environment"}
                />
              </div>

              <Card>
                <CardHeader>
                  <CardTitle>Runtime &amp; resource limits</CardTitle>
                  <Badge>Docker Compose stack</Badge>
                </CardHeader>
                <CardContent className="space-y-2.5 text-[12px] leading-relaxed text-muted">
                  <p>
                    {label} runs as a multi-container Compose stack (
                    <span className="font-mono text-ink">{composeProject}</span>). Live CPU and
                    memory usage across every container is tracked under{" "}
                    <Button
                      type="button"
                      variant="ghost"
                      size="sm"
                      onClick={() => setSection("metrics")}
                      className="h-auto px-0 text-[12px] font-medium text-brand hover:bg-transparent hover:text-brand hover:underline"
                    >
                      Metrics
                    </Button>
                    .
                  </p>
                  <p className="text-[11.5px] text-faint">
                    To protect small servers, Meghify&apos;s Resource Guard monitors every container
                    in this stack automatically. Configure global CPU/RAM protection thresholds in{" "}
                    <Link to="/resources" className="font-medium text-brand hover:underline">
                      Resources
                    </Link>
                    .
                  </p>
                </CardContent>
              </Card>

              <Card className="overflow-hidden">
                <CardHeader>
                  <CardTitle>Stack containers</CardTitle>
                  <Link
                    to="/resources"
                    className="text-[11.5px] font-medium text-brand hover:underline"
                  >
                    Host resources →
                  </Link>
                </CardHeader>
                <CardContent className="p-0">
                  {containers.length === 0 ? (
                    <EmptyState
                      compact
                      title="No containers deployed yet"
                      description="Deploy this service to start its compose stack containers."
                      icon={<Cpu className="h-4 w-4" />}
                    />
                  ) : (
                    <Table
                      head={
                        <>
                          <Th>Service</Th>
                          <Th>Container</Th>
                          <Th>Image</Th>
                          <Th align="right">State</Th>
                        </>
                      }
                    >
                      {containers.map((container) => (
                        <Tr key={container.name}>
                          <Td className="font-medium text-ink">{container.service}</Td>
                          <Td className="font-mono text-[12px] text-muted">{container.name}</Td>
                          <Td className="max-w-xs truncate font-mono text-[11.5px] text-faint">
                            {container.image}
                          </Td>
                          <Td align="right">
                            <StatusBadge status={container.state} />
                          </Td>
                        </Tr>
                      ))}
                    </Table>
                  )}
                </CardContent>
              </Card>
            </div>
          )}

          {section === "metrics" && (
            <div className="space-y-4">
              <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
                <MetricTile
                  icon={<Cpu className="h-4 w-4" />}
                  label="Stack CPU"
                  value={`${usageTotals.cpu.toFixed(1)}%`}
                  detail={`across ${serviceUsage.length} sampled container${serviceUsage.length === 1 ? "" : "s"}`}
                  percent={Math.min(100, usageTotals.cpu)}
                  tone={usageTone(usageTotals.cpu)}
                />
                <MetricTile
                  icon={<MemoryStick className="h-4 w-4" />}
                  label="Stack memory"
                  value={formatBytes(usageTotals.memory)}
                  detail="combined live container RAM"
                />
                <MetricTile
                  icon={<Activity className="h-4 w-4" />}
                  label="Containers"
                  value={`${runningContainers}/${containers.length}`}
                  detail="running in stack"
                />
              </div>

              {isAdmin && (
                <ContainerMetrics endpoint={`/services/${serviceId}/metrics`} />
              )}

              <Card className="overflow-hidden">
                <CardHeader>
                  <CardTitle>Per-container usage</CardTitle>
                  <div className="flex items-center gap-2">
                    <LiveIndicator label="15s" />
                    <Link
                      to="/resources"
                      className="text-[11.5px] font-medium text-brand hover:underline"
                    >
                      Full history →
                    </Link>
                  </div>
                </CardHeader>
                <CardContent className="p-0">
                  {!isAdmin ? (
                    <EmptyState
                      compact
                      title="Metrics are admin-only"
                      icon={<Activity className="h-4 w-4" />}
                    />
                  ) : usageQuery.isLoading ? (
                    <EmptyState
                      compact
                      title="Sampling stack containers…"
                      icon={<Activity className="h-4 w-4 animate-pulse" />}
                    />
                  ) : serviceUsage.length === 0 ? (
                    <EmptyState
                      compact
                      title="No live samples for this service"
                      description={
                        running
                          ? "The resource guard updates container stats every ~15–30 seconds."
                          : "Start/deploy this service to begin collecting live container metrics."
                      }
                      icon={<Activity className="h-4 w-4" />}
                    />
                  ) : (
                    <Table
                      head={
                        <>
                          <Th>Container</Th>
                          <Th>CPU</Th>
                          <Th>Memory</Th>
                          <Th align="right">State</Th>
                        </>
                      }
                    >
                      {serviceUsage.map((row) => {
                        const limitSane =
                          row.memoryLimitBytes > 0 && row.memoryLimitBytes < 2 ** 60;
                        const memPct = limitSane
                          ? (row.memoryBytes / row.memoryLimitBytes) * 100
                          : 0;
                        return (
                          <Tr key={row.id}>
                            <Td>
                              <div className="font-mono text-[12px] font-medium text-ink">
                                {row.name}
                              </div>
                              <div className="max-w-xs truncate font-mono text-[10.5px] text-faint">
                                {row.image}
                              </div>
                            </Td>
                            <Td className="min-w-28">
                              <span className="font-mono text-[12px] tabular-nums text-ink">
                                {row.cpuPercent.toFixed(1)}%
                              </span>
                              <ProgressBar
                                percent={row.cpuPercent}
                                tone={usageTone(row.cpuPercent)}
                                className="mt-1"
                              />
                            </Td>
                            <Td className="min-w-36">
                              <span className="font-mono text-[12px] tabular-nums text-ink">
                                {formatBytes(row.memoryBytes)}
                              </span>
                              {limitSane && (
                                <>
                                  <span className="text-[10.5px] tabular-nums text-faint">
                                    {" "}
                                    of {formatBytes(row.memoryLimitBytes)} · {memPct.toFixed(0)}%
                                  </span>
                                  <ProgressBar
                                    percent={memPct}
                                    tone={usageTone(memPct)}
                                    className="mt-1"
                                  />
                                </>
                              )}
                            </Td>
                            <Td align="right">
                              <StatusBadge status={row.state} />
                            </Td>
                          </Tr>
                        );
                      })}
                    </Table>
                  )}
                </CardContent>
              </Card>
            </div>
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
            <Card className="overflow-hidden">
              <CardHeader>
                <CardTitle>
                  <span className="inline-flex items-center gap-2">
                    <HardDrive className="h-4 w-4 text-muted" />
                    Persistent storage
                  </span>
                </CardTitle>
                <Badge>{volumeMounts.length} mount{volumeMounts.length === 1 ? "" : "s"}</Badge>
              </CardHeader>
              <CardContent className="p-0">
                {!isAdmin ? (
                  <EmptyState
                    compact
                    title="Storage details are admin-only"
                    icon={<HardDrive className="h-4 w-4" />}
                  />
                ) : composeQuery.isLoading ? (
                  <EmptyState
                    compact
                    title="Reading compose volume definitions…"
                    icon={<HardDrive className="h-4 w-4 animate-pulse" />}
                  />
                ) : volumeMounts.length === 0 ? (
                  <EmptyState
                    compact
                    title="No volume mounts found"
                    description="Deploy this service or view its compose definition to see attached volumes."
                    icon={<HardDrive className="h-4 w-4" />}
                  />
                ) : (
                  <Table
                    head={
                      <>
                        <Th>Service</Th>
                        <Th>Volume / Source</Th>
                        <Th>Mount path</Th>
                        <Th align="right">Type</Th>
                      </>
                    }
                  >
                    {volumeMounts.map((mount, idx) => (
                      <Tr key={`${mount.service}:${mount.source}:${mount.target}:${idx}`}>
                        <Td className="font-medium text-ink">{mount.service}</Td>
                        <Td className="font-mono text-[12px] text-ink">{mount.source}</Td>
                        <Td className="font-mono text-[12px] text-muted">{mount.target}</Td>
                        <Td align="right">
                          <Badge>{mount.kind}</Badge>
                        </Td>
                      </Tr>
                    ))}
                  </Table>
                )}
              </CardContent>
              <div className="border-t border-line/50 bg-recessed/35 px-4 py-2.5 text-[11.5px] text-faint">
                Named volumes are retained across restarts and redeploys, and are only deleted if
                you permanently remove this managed service from the Danger zone.
              </div>
            </Card>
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
                        label: `Default (${service.kind === "supabase" ? "envoy" : (service.kind === "directus" ? "directus" : service.kind === "pocketbase" ? "pocketbase" : "api")})`,
                        searchText: `default ${service.kind === "supabase" ? "envoy" : (service.kind === "directus" ? "directus" : service.kind === "pocketbase" ? "pocketbase" : "api")}`,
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
