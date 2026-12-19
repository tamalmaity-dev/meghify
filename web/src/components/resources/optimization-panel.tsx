import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import {
  AlertTriangle,
  CheckCircle2,
  Info,
  MemoryStick,
  Power,
  Trash2,
} from "lucide-react";
import { toast } from "sonner";
import { api, formatBytes } from "@/lib/api";
import { DOCKER_USAGE_QUERY_KEY, useDockerDiskUsage } from "@/lib/docker-usage";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import type {
  DockerCleanupResult,
  DockerResourceLimits,
  NodeMetrics,
} from "@/lib/types";

const errorText = (error: unknown) => (error instanceof Error ? error.message : String(error));

function formatIdle(seconds: number): string {
  if (seconds <= 0) return "never (disabled)";
  if (seconds % 3600 === 0) return `${seconds / 3600}h`;
  if (seconds % 60 === 0) return `${seconds / 60}m`;
  return `${seconds}s`;
}

interface ChecklistItem {
  tone: "ok" | "warn" | "info";
  text: string;
}

export function OptimizationPanel() {
  const queryClient = useQueryClient();

  const limits = useQuery({
    queryKey: ["docker-limits"],
    queryFn: () => api.get<DockerResourceLimits>("/docker/limits"),
    // Engine info + sandbox inspect: settings change rarely, so poll slowly.
    refetchInterval: 60_000,
  });
  // Shared cache entry with the Docker storage card: opening the page issues
  // one request instead of two.
  const df = useDockerDiskUsage();
  const metrics = useQuery({
    queryKey: ["node-metrics", "local", "1h"],
    queryFn: () => api.get<NodeMetrics[]>("/nodes/local/metrics?since=1h"),
    refetchInterval: 15_000,
  });

  const invalidate = () => {
    void queryClient.invalidateQueries({ queryKey: ["docker-limits"] });
    void queryClient.invalidateQueries({ queryKey: DOCKER_USAGE_QUERY_KEY });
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
            <Button loading={stopSandbox.isPending}
              variant="neutral"
              size="sm"
              disabled={!lim?.sandboxRunning || stopSandbox.isPending}
              onClick={() => stopSandbox.mutate()}
            >
              <Power className="h-3.5 w-3.5" />
              {stopSandbox.isPending ? "Stopping…" : "Stop sandbox now"}
            </Button>
            <Button loading={cleanup.isPending}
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
