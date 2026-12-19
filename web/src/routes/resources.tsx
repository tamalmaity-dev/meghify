import { useState } from "react";
import type { CSSProperties } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, createFileRoute } from "@tanstack/react-router";
import {
  AlertTriangle,
  CheckCircle2,
  Cpu,
  HardDrive,
  Info,
  MemoryStick,
  Power,
  Trash2,
} from "lucide-react";
import {
  Area,
  AreaChart,
  CartesianGrid,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from "recharts";
import { toast } from "sonner";
import { api, formatBytes } from "@/lib/api";
import { useSession } from "@/lib/session";
import { useTheme } from "@/lib/theme";
import { PageHeader } from "@/components/app-shell";
import {
  METRICS_RANGES,
  SystemMetrics,
  metricsRangeLabel,
  metricsRefetchMs,
  type MetricsRange,
} from "@/components/system-metrics";
import { DockerDiskUsage } from "@/components/docker-disk";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { StatusBadge } from "@/components/ui/badge";
import { Table, Td, Th, Tr } from "@/components/ui/table";
import { cn } from "@/lib/utils";
import type {
  DockerCleanupResult,
  DockerContainerUsage,
  DockerDiskUsage as DockerDiskUsageData,
  DockerResourceLimits,
  NodeMetrics,
  S3Storage,
} from "@/lib/types";

const errorText = (error: unknown) => (error instanceof Error ? error.message : String(error));

const usageTone = (percent: number) =>
  percent >= 92 ? "bg-danger" : percent >= 80 ? "bg-warn" : "bg-brand-solid";

function formatIdle(seconds: number): string {
  if (seconds <= 0) return "never (disabled)";
  if (seconds % 3600 === 0) return `${seconds / 3600}h`;
  if (seconds % 60 === 0) return `${seconds / 60}m`;
  return `${seconds}s`;
}

/**
 * Resources: the machine-wide view the dashboard only summarizes — live
 * per-container usage, a disk history chart, Docker storage breakdown, and
 * the optimization panel (effective sandbox/cache limits with one-click
 * sandbox stop and cleanup). Admin-only, like the dashboard's machine cards.
 */
export function ResourcesPage() {
  const { user } = useSession();
  const isAdmin = user?.role === "admin";
  const [range, setRange] = useState<MetricsRange>("24h");

  return (
    <>
      <PageHeader
        title="Resources"
        description="Live RAM, CPU and disk usage for this server — with the limits and cleanup actions that keep small nodes healthy."
        actions={
          isAdmin ? (
            <div
              className="inline-flex rounded-lg border border-line/80 bg-base p-0.5"
              role="group"
              aria-label="Metrics range"
            >
              {METRICS_RANGES.map((item) => (
                <button
                  key={item.value}
                  type="button"
                  onClick={() => setRange(item.value)}
                  className={cn(
                    "rounded-md px-2.5 py-1 text-[11.5px] font-medium transition-colors",
                    range === item.value
                      ? "bg-brand/12 text-brand"
                      : "text-muted hover:text-ink",
                  )}
                >
                  {item.label}
                </button>
              ))}
            </div>
          ) : undefined
        }
      />
      {!isAdmin ? (
        <Card>
          <CardContent className="py-8 text-center text-[12.5px] text-muted">
            Resource usage is visible to administrators only.
          </CardContent>
        </Card>
      ) : (
        <>
          <SystemMetrics since={range} />
          <DiskHistoryChart since={range} />
          <ContainerUsageTable />
          <S3ObjectStorageCard />
          <DockerDiskUsage />
          <OptimizationPanel />
        </>
      )}
    </>
  );
}

/** Object storage at a glance: every deployed S3 engine (SeaweedFS/Garage)
 * with its status, linking to its detail page. The per-container table
 * above already shows their live CPU/RAM like any other workload. */
function S3ObjectStorageCard() {
  const storages = useQuery({
    queryKey: ["s3-storages"],
    queryFn: () => api.get<S3Storage[]>("/s3-storages"),
  });
  const list = storages.data ?? [];

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <HardDrive className="h-4 w-4 text-muted" />
          Object storage (S3)
        </CardTitle>
        <span className="text-[11px] text-faint">
          {list.length === 1 ? "1 storage" : `${list.length} storages`}
        </span>
      </CardHeader>
      <CardContent className="p-0">
        {storages.isLoading ? (
          <p className="px-4 py-6 text-center text-[12px] text-muted">Loading storages…</p>
        ) : list.length === 0 ? (
          <p className="px-4 py-6 text-center text-[12px] text-muted">
            No S3 storage deployed yet — create one from a project (New resource → Object
            storage), choosing SeaweedFS or Garage.
          </p>
        ) : (
          <Table
            head={
              <>
                <Th>Name</Th>
                <Th>Engine</Th>
                <Th>Status</Th>
                <Th>Public endpoint</Th>
              </>
            }
          >
            {list.map((storage) => (
              <Tr key={storage.id}>
                <Td>
                  <Link
                    to="/s3-storages/$storageId"
                    params={{ storageId: storage.id }}
                    className="font-medium text-ink transition-colors hover:text-brand"
                  >
                    {storage.name}
                  </Link>
                </Td>
                <Td className="text-muted">
                  {storage.engine === "garage" ? "Garage" : "SeaweedFS"}
                </Td>
                <Td>
                  <StatusBadge status={storage.status} />
                </Td>
                <Td className="font-mono text-[12px] text-muted">
                  {storage.endpointHost ? `https://${storage.endpointHost}` : "—"}
                </Td>
              </Tr>
            ))}
          </Table>
        )}
      </CardContent>
    </Card>
  );
}

function DiskHistoryChart({ since }: { since: MetricsRange }) {
  const { resolvedTheme } = useTheme();
  const isLight = resolvedTheme === "light";
  const color = isLight ? "#0284c7" : "#38bdf8";

  const tooltipStyle: CSSProperties = isLight
    ? {
        background: "rgba(255, 255, 255, 0.96)",
        border: "1px solid rgba(15, 23, 42, 0.12)",
        borderRadius: 10,
        color: "#18181b",
        fontSize: 12,
        padding: "6px 10px",
        boxShadow: "0 8px 20px rgba(15, 23, 42, 0.1)",
      }
    : {
        background: "rgba(24, 24, 30, 0.96)",
        border: "1px solid rgba(255, 255, 255, 0.12)",
        borderRadius: 10,
        color: "#f4f4f5",
        fontSize: 12,
        padding: "6px 10px",
        boxShadow: "0 8px 20px rgba(0, 0, 0, 0.4)",
      };
  const axisTick = {
    fontSize: 10,
    fill: isLight ? "rgba(71, 85, 105, 0.85)" : "rgba(161, 161, 170, 0.85)",
  };
  const gridStroke = isLight ? "rgba(15, 23, 42, 0.08)" : "rgba(255, 255, 255, 0.08)";

  // Same key and fetcher as SystemMetrics for this range, so the query cache
  // is shared and only one request covers both charts.
  const metrics = useQuery({
    queryKey: ["node-metrics", "local", since],
    queryFn: () =>
      api.get<NodeMetrics[]>(`/nodes/local/metrics?since=${encodeURIComponent(since)}`),
    refetchInterval: metricsRefetchMs(since),
  });

  const rows = metrics.data ?? [];
  const series = rows.map((row) => ({
    t: Date.parse(row.recordedAt),
    disk: row.diskTotal > 0 ? (row.diskUsed / row.diskTotal) * 100 : 0,
  }));
  const latest = rows[rows.length - 1];

  return (
    <Card className="mb-5">
      <CardHeader>
        <CardTitle>
          <span className="inline-flex items-center gap-2">
            <HardDrive className="h-4 w-4 text-muted" />
            Disk usage history
          </span>
        </CardTitle>
        {latest && latest.diskTotal > 0 && (
          <span className="text-[11px] text-faint">
            {((latest.diskUsed / latest.diskTotal) * 100).toFixed(0)}% used
          </span>
        )}
      </CardHeader>
      <CardContent className="pt-3">
        {rows.length === 0 ? (
          <p className="py-6 text-center text-[12px] text-muted">
            {metrics.isError
              ? "Disk history is unavailable right now."
              : "Collecting the first sample — history appears within 15 seconds."}
          </p>
        ) : (
          <>
            <ResponsiveContainer width="100%" height={170}>
              <AreaChart data={series} margin={{ top: 6, right: 10, bottom: 0, left: -16 }}>
                <defs>
                  <linearGradient id="fill-disk-history" x1="0" y1="0" x2="0" y2="1">
                    <stop offset="0%" stopColor={color} stopOpacity={isLight ? 0.22 : 0.3} />
                    <stop offset="100%" stopColor={color} stopOpacity={0} />
                  </linearGradient>
                </defs>
                <CartesianGrid stroke={gridStroke} strokeDasharray="3 3" vertical={false} />
                <XAxis
                  dataKey="t"
                  tickFormatter={(value) =>
                    new Date(Number(value)).toLocaleTimeString([], {
                      hour: "2-digit",
                      minute: "2-digit",
                    })
                  }
                  tick={axisTick}
                  axisLine={false}
                  tickLine={false}
                  minTickGap={56}
                />
                <YAxis
                  domain={[0, 100]}
                  ticks={[0, 25, 50, 75, 100]}
                  tick={axisTick}
                  axisLine={false}
                  tickLine={false}
                  width={44}
                />
                <Tooltip
                  contentStyle={tooltipStyle}
                  labelFormatter={(value) => new Date(Number(value)).toLocaleTimeString()}
                  formatter={(value) => `${Number(value).toFixed(1)}% of disk`}
                />
                <Area
                  type="monotone"
                  dataKey="disk"
                  name="Disk"
                  stroke={color}
                  strokeWidth={1.75}
                  fill="url(#fill-disk-history)"
                  dot={false}
                  isAnimationActive={false}
                />
              </AreaChart>
            </ResponsiveContainer>
            {latest && (
              <div className="mt-2 flex flex-wrap gap-x-4 gap-y-1 text-[11.5px] text-muted">
                <span className="tabular-nums">
                  Used <span className="text-ink">{formatBytes(latest.diskUsed)}</span>
                </span>
                <span className="tabular-nums">
                  Free <span className="text-ink">{formatBytes(Math.max(0, latest.diskTotal - latest.diskUsed))}</span>
                </span>
                <span className="tabular-nums">
                  Total <span className="text-ink">{formatBytes(latest.diskTotal)}</span>
                </span>
                <span className="text-faint">{metricsRangeLabel(since)} · downsampled for display</span>
              </div>
            )}
          </>
        )}
      </CardContent>
    </Card>
  );
}

function miniBar(percent: number, tone = usageTone(percent)) {
  return (
    <div className="mt-1 h-1.5 w-full min-w-16 overflow-hidden rounded-full bg-subtle">
      <div
        className={cn("h-full rounded-full transition-[width] duration-500", tone)}
        style={{ width: `${Math.min(100, Math.max(0, percent))}%` }}
      />
    </div>
  );
}

function ContainerUsageTable() {
  // Sampling every container is the most expensive poll on this page: the
  // engine collects cgroup stats for each running container. 30s is plenty
  // for an at-a-glance table and halves the engine load.
  const usage = useQuery({
    queryKey: ["docker-container-usage"],
    queryFn: () => api.get<DockerContainerUsage[]>("/docker/containers/usage"),
    refetchInterval: 30_000,
  });
  const rows = usage.data ?? [];

  return (
    <Card className="mb-5">
      <CardHeader>
        <CardTitle>
          <span className="inline-flex items-center gap-2">
            <Cpu className="h-4 w-4 text-muted" />
            Containers right now
          </span>
        </CardTitle>
      </CardHeader>
      <CardContent className="p-0">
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
          {rows.map((row) => {
            const limitSane = row.memoryLimitBytes > 0 && row.memoryLimitBytes < 2 ** 60;
            const memPercent = limitSane ? (row.memoryBytes / row.memoryLimitBytes) * 100 : 0;
            return (
              <Tr key={row.id}>
                <Td>
                  <div className="font-mono text-[12px] font-medium text-ink">{row.name}</div>
                  <div className="max-w-56 truncate font-mono text-[10.5px] text-faint">
                    {row.image}
                  </div>
                </Td>
                <Td className="min-w-28">
                  <span className="tabular-nums text-[12px] text-ink">
                    {row.cpuPercent.toFixed(1)}%
                  </span>
                  {miniBar(row.cpuPercent)}
                </Td>
                <Td className="min-w-36">
                  <span className="tabular-nums text-[12px] text-ink">
                    {formatBytes(row.memoryBytes)}
                  </span>
                  {limitSane && (
                    <>
                      <span className="tabular-nums text-[10.5px] text-faint">
                        {" "}
                        of {formatBytes(row.memoryLimitBytes)} · {memPercent.toFixed(0)}%
                      </span>
                      {miniBar(memPercent)}
                    </>
                  )}
                </Td>
                <Td align="right" className="text-faint">
                  {row.state}
                </Td>
              </Tr>
            );
          })}
          {!usage.isFetching && rows.length === 0 && (
            <tr>
              <td colSpan={4} className="px-4 py-8 text-center text-[12px] text-muted">
                {usage.isError
                  ? `Container usage is unavailable right now — ${errorText(usage.error)}`
                  : "No running containers to sample."}
              </td>
            </tr>
          )}
          {usage.isFetching && rows.length === 0 && (
            <tr>
              <td colSpan={4} className="px-4 py-8 text-center text-[12px] text-muted">
                Sampling containers…
              </td>
            </tr>
          )}
        </Table>
      </CardContent>
    </Card>
  );
}

interface ChecklistItem {
  tone: "ok" | "warn" | "info";
  text: string;
}

function OptimizationPanel() {
  const queryClient = useQueryClient();

  const limits = useQuery({
    queryKey: ["docker-limits"],
    queryFn: () => api.get<DockerResourceLimits>("/docker/limits"),
    // Engine info + sandbox inspect: settings change rarely, so poll slowly.
    refetchInterval: 60_000,
  });
  // Same server-side cache as the storage card, own query key to avoid
  // observer fn collisions with the card's manual-refresh logic.
  const df = useQuery({
    queryKey: ["docker-df-resources"],
    queryFn: () => api.get<DockerDiskUsageData>("/docker/df"),
  });
  const metrics = useQuery({
    queryKey: ["node-metrics", "local", "1h"],
    queryFn: () => api.get<NodeMetrics[]>("/nodes/local/metrics?since=1h"),
    refetchInterval: 15_000,
  });

  const invalidate = () => {
    void queryClient.invalidateQueries({ queryKey: ["docker-limits"] });
    void queryClient.invalidateQueries({ queryKey: ["docker-df"] });
    void queryClient.invalidateQueries({ queryKey: ["docker-df-resources"] });
    void queryClient.invalidateQueries({ queryKey: ["docker-container-usage"] });
  };

  const stopSandbox = useMutation({
    mutationFn: () => api.post<{ stopped: number }>("/docker/sandbox/stop"),
    onSuccess: (result) => {
      toast.success(
        result.stopped > 0
          ? "Build sandbox stopped — its RAM is released until the next deployment"
          : "The build sandbox was not running",
      );
      invalidate();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const cleanup = useMutation({
    mutationFn: () => api.post<DockerCleanupResult>("/docker/cleanup"),
    onSuccess: (result) => {
      invalidate();
      const details = [
        formatBytes(result.reclaimed) + " reclaimed",
        `${result.imagesRemoved} image${result.imagesRemoved === 1 ? "" : "s"} removed`,
        result.sandbox ? "build cache bounded" : null,
      ].filter(Boolean);
      toast.success(`Free space reclaimed — ${details.join(" · ")}`);
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const lim = limits.data;
  const latest = metrics.data?.[metrics.data.length - 1];
  const memPercent = latest && latest.memTotal > 0 ? (latest.memUsed / latest.memTotal) * 100 : 0;
  const diskPercent =
    latest && latest.diskTotal > 0 ? (latest.diskUsed / latest.diskTotal) * 100 : 0;

  const checklist: ChecklistItem[] = [];
  if (latest) {
    checklist.push(
      memPercent >= 80
        ? {
            tone: "warn",
            text: `Memory is at ${memPercent.toFixed(0)}% — consider lowering BUILD_MEMORY_LIMIT or checking the heaviest containers above.`,
          }
        : {
            tone: "ok",
            text: `Memory comfortable at ${memPercent.toFixed(0)}% of ${formatBytes(latest.memTotal)}.`,
          },
    );
    checklist.push(
      diskPercent >= 80
        ? {
            tone: "warn",
            text: `Disk is at ${diskPercent.toFixed(0)}% — run Free up space below, or lower BUILD_CACHE_KEEP.`,
          }
        : {
            tone: "ok",
            text: `Disk comfortable at ${diskPercent.toFixed(0)}% of ${formatBytes(latest.diskTotal)}.`,
          },
    );
  }
  if (lim) {
    checklist.push(
      lim.sandboxRunning
        ? {
            tone: "info",
            text: `Build sandbox is running; it stops itself after ${formatIdle(lim.sandboxIdleSeconds)} idle, or stop it now below.`,
          }
        : {
            tone: "ok",
            text: "Build sandbox is stopped — its RAM is released until the next deployment.",
          },
    );
    if (df.data?.sandbox && lim.buildCacheKeepBytes > 0) {
      const cache = df.data.sandbox.buildCache;
      checklist.push(
        cache > lim.buildCacheKeepBytes
          ? {
              tone: "warn",
              text: `Sandbox cache is ${formatBytes(cache)}, above the ${formatBytes(lim.buildCacheKeepBytes)} ceiling — the next cleanup prunes it back.`,
            }
          : {
              tone: "ok",
              text: `Sandbox cache ${formatBytes(cache)} is within the ${formatBytes(lim.buildCacheKeepBytes)} ceiling.`,
            },
      );
    }
  }
  checklist.push({
    tone: "info",
    text: "Runaway workloads are throttled, then stopped, by the resource guard — tune thresholds under Servers → Resource guard.",
  });

  const limitRows: [string, string][] = lim
    ? [
        [
          "Sandbox state",
          lim.sandboxRunning ? "Running" : "Stopped (starts on next deploy)",
        ],
        [
          "Sandbox CPU cap",
          `${lim.sandboxCpu} core${lim.sandboxCpu === 1 ? "" : "s"}`,
        ],
        ["Sandbox memory cap", formatBytes(lim.sandboxMemoryBytes)],
        ["Limit source", lim.sandboxExplicit ? "Explicit (BUILD_*_LIMIT)" : "Auto (half node)"],
        ["Build concurrency", String(lim.buildConcurrency)],
        ["Idle stop after", formatIdle(lim.sandboxIdleSeconds)],
        [
          "Cache ceiling (each)",
          lim.buildCacheKeepBytes > 0 ? formatBytes(lim.buildCacheKeepBytes) : "Unbounded",
        ],
        ["Images kept per app", String(lim.imageKeep)],
      ]
    : [];

  return (
    <div className="grid gap-3 lg:grid-cols-2">
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <MemoryStick className="h-4 w-4 text-muted" />
            Build sandbox &amp; caches
          </CardTitle>
        </CardHeader>
        <CardContent className="pt-3">
          {limits.isError ? (
            <p className="text-[12px] text-danger">
              Limits unavailable — {errorText(limits.error)}
            </p>
          ) : (
            <dl className="space-y-1.5 text-[12px]">
              {limitRows.map(([label, value]) => (
                <div key={label} className="flex items-baseline justify-between gap-3">
                  <dt className="text-muted">{label}</dt>
                  <dd className="tabular-nums font-medium text-ink">{value}</dd>
                </div>
              ))}
              {limitRows.length === 0 && <p className="text-faint">Loading limits…</p>}
            </dl>
          )}
          <div className="mt-4 flex flex-wrap gap-2 border-t border-line/60 pt-3">
            <Button
              variant="neutral"
              size="sm"
              disabled={!lim?.sandboxRunning || stopSandbox.isPending}
              onClick={() => stopSandbox.mutate()}
            >
              <Power className="h-3.5 w-3.5" />
              {stopSandbox.isPending ? "Stopping…" : "Stop sandbox now"}
            </Button>
            <Button
              variant="danger"
              size="sm"
              disabled={cleanup.isPending}
              onClick={() => cleanup.mutate()}
            >
              <Trash2 className="h-3.5 w-3.5" />
              {cleanup.isPending ? "Cleaning up…" : "Free up space"}
            </Button>
          </div>
          <p className="pt-2 text-[11px] leading-relaxed text-faint">
            Limits come from <span className="font-mono">BUILD_MEMORY_LIMIT</span> /{" "}
            <span className="font-mono">BUILD_CPU_LIMIT</span> /{" "}
            <span className="font-mono">BUILD_CACHE_KEEP</span> — change them in the panel
            environment and restart. Full tuning guide:{" "}
            <span className="font-mono">docs/resource-usage.md</span> ·{" "}
            <Link to="/cleanup" className="text-brand hover:underline">
              Open Cleanup to pick images by hand
            </Link>
          </p>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <CheckCircle2 className="h-4 w-4 text-muted" />
            Optimization status
          </CardTitle>
        </CardHeader>
        <CardContent className="pt-3">
          <ul className="space-y-2.5 text-[12px] leading-relaxed">
            {checklist.map((item, index) => (
              <li key={index} className="flex gap-2">
                {item.tone === "ok" && (
                  <CheckCircle2 className="mt-0.5 h-3.5 w-3.5 shrink-0 text-ok" />
                )}
                {item.tone === "warn" && (
                  <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0 text-warn" />
                )}
                {item.tone === "info" && <Info className="mt-0.5 h-3.5 w-3.5 shrink-0 text-faint" />}
                <span className="text-muted">{item.text}</span>
              </li>
            ))}
            {checklist.length === 0 && <li className="text-faint">Collecting signals…</li>}
          </ul>
          <p className="mt-3 border-t border-line/60 pt-3 text-[11px] text-faint">
            Resource guard policy lives under{" "}
            <Link to="/nodes" className="text-brand hover:underline">
              Servers → Resource guard
            </Link>
            .
          </p>
        </CardContent>
      </Card>
    </div>
  );
}

export const Route = createFileRoute("/resources")({
  component: ResourcesPage,
});
