import { useMemo } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { HardDrive, RefreshCw, Trash2 } from "lucide-react";
import { Cell, Pie, PieChart, ResponsiveContainer, Tooltip } from "recharts";
import { toast } from "sonner";
import { api, formatBytes } from "@/lib/api";
import { DOCKER_USAGE_QUERY_KEY, useDockerDiskUsage, useRefreshDockerDiskUsage } from "@/lib/docker-usage";
import { ChartCard, ChartEmptyState, useChartTheme } from "@/components/ui/chart";
import { SectionHeading } from "@/components/ui/section";
import { ProgressBar } from "@/components/ui/stat";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";
import type { DockerCleanupResult, DockerUsageItem } from "@/lib/types";

const errorText = (error: unknown) => (error instanceof Error ? error.message : String(error));

const kindLabel: Record<DockerUsageItem["kind"], string> = {
  image: "image",
  container: "container",
  volume: "volume",
};

export function DockerDiskUsage() {
  const theme = useChartTheme();
  const queryClient = useQueryClient();
  const usage = useDockerDiskUsage();
  const refreshUsage = useRefreshDockerDiskUsage();

  const refresh = useMutation({
    mutationFn: refreshUsage,
    onError: (error) => toast.error(errorText(error)),
  });

  const cleanup = useMutation({
    mutationFn: () => api.post<DockerCleanupResult>("/docker/cleanup"),
    onSuccess: (result) => {
      void queryClient.invalidateQueries({ queryKey: DOCKER_USAGE_QUERY_KEY });
      const details = [
        formatBytes(result.reclaimed) + " reclaimed",
        `${result.imagesRemoved} image${result.imagesRemoved === 1 ? "" : "s"} removed`,
        result.sandbox ? "build cache bounded" : null,
      ].filter(Boolean);
      toast.success(`Free space reclaimed — ${details.join(" · ")}`);
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const colors = {
    images: theme.cpu,
    buildCache: theme.disk,
    volumes: theme.memory,
    containers: theme.tx,
  };

  const engine = usage.data?.engine;
  const sandbox = usage.data?.sandbox;
  const top = usage.data?.top ?? [];
  const sampledAt = usage.data?.sampledAt
    ? new Date(usage.data.sampledAt).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })
    : "";

  if (usage.isError) {
    return (
      <section className="mb-5">
        <SectionHeading title="Docker storage" />
        <ChartEmptyState
          variant="error"
          message={`Docker disk usage is unavailable right now — ${errorText(usage.error)}`}
        />
      </section>
    );
  }

  const slices = useMemo(
    () =>
      engine
        ? [
            { name: "Images", value: engine.images, color: colors.images },
            { name: "Build cache", value: engine.buildCache, color: colors.buildCache },
            { name: "Volumes", value: engine.volumes, color: colors.volumes },
            { name: "Containers", value: engine.containers, color: colors.containers },
          ].filter((slice) => slice.value > 0)
        : [],
    [engine, colors.images, colors.buildCache, colors.volumes, colors.containers],
  );
  const totalBytes = engine?.total ?? 0;
  const empty = slices.length === 0;

  return (
    <section className="mb-5">
      <SectionHeading
        title="Docker storage"
        meta={
          <>
            {sampledAt ? `measured ${sampledAt} · ` : ""}refreshes every 15 min
          </>
        }
      />

      <ChartCard
        title="Docker disk usage"
        icon={<HardDrive className="h-4 w-4 text-muted" />}
        contentClassName="pt-4"
      >
        <div className="grid gap-5 lg:grid-cols-2">
          <div className="flex flex-col gap-4 sm:flex-row sm:items-center">
            <div className="relative h-[168px] w-[168px] shrink-0 self-center">
              {usage.isLoading || empty ? (
                <div className="flex h-full items-center justify-center rounded-full border border-dashed border-line text-[12px] text-faint">
                  {usage.isLoading ? "Measuring…" : "Nothing stored yet"}
                </div>
              ) : (
                <>
                  <ResponsiveContainer width="100%" height="100%">
                    <PieChart>
                      <Pie
                        data={slices}
                        dataKey="value"
                        nameKey="name"
                        innerRadius={58}
                        outerRadius={80}
                        paddingAngle={2.5}
                        cornerRadius={5}
                        strokeWidth={0}
                        isAnimationActive={false}
                      >
                        {slices.map((slice) => (
                          <Cell key={slice.name} fill={slice.color} />
                        ))}
                      </Pie>
                      <Tooltip
                        content={({ active, payload }) => {
                          if (!active || !payload?.length) return null;
                          const item = payload[0];
                          const val = Number(item.value ?? 0);
                          const pct = totalBytes > 0 ? ((val / totalBytes) * 100).toFixed(1) : "0.0";
                          return (
                            <div className="rounded-xl border border-line/85 bg-base/95 px-2.5 py-1.5 text-[11.5px] shadow-[var(--shadow-dropdown)] backdrop-blur-md">
                              <div className="flex items-center gap-1.5 font-medium text-ink">
                                <span
                                  className="h-2 w-2 rounded-full"
                                  style={{ background: String((item.payload as { color?: string })?.color ?? theme.cpu) }}
                                />
                                {item.name}
                              </div>
                              <div className="mt-0.5 font-mono text-[11px] tabular-nums text-muted">
                                {formatBytes(val)} · {pct}%
                              </div>
                            </div>
                          );
                        }}
                      />
                    </PieChart>
                  </ResponsiveContainer>
                  <div className="pointer-events-none absolute inset-0 flex flex-col items-center justify-center">
                    <div className="text-[15px] font-semibold tabular-nums text-ink">
                      {formatBytes(engine?.total)}
                    </div>
                    <div className="text-[10px] uppercase tracking-wider text-faint">
                      Docker usage
                    </div>
                  </div>
                </>
              )}
            </div>

            <div className="min-w-0 flex-1 space-y-1.5 text-[12px]">
              {(
                [
                  ["Images", colors.images, engine?.images],
                  ["Build cache", colors.buildCache, engine?.buildCache],
                  ["Volumes", colors.volumes, engine?.volumes],
                  ["Containers", colors.containers, engine?.containers],
                ] as const
              ).map(([label, color, bytes]) => (
                <div key={label} className="flex items-center justify-between gap-2">
                  <span className="flex min-w-0 items-center gap-1.5">
                    <span className="h-2 w-2 shrink-0 rounded-full" style={{ background: color }} />
                    <span className="truncate text-muted">{label}</span>
                  </span>
                  <span className="shrink-0 font-mono text-[11.5px] tabular-nums text-ink">
                    {formatBytes(bytes)}
                  </span>
                </div>
              ))}
              {sandbox && (
                <p className="pt-1 text-[11px] text-faint">
                  Build sandbox stores{" "}
                  <span className="tabular-nums text-muted">{formatBytes(sandbox.total)}</span> of
                  that — images {formatBytes(sandbox.images)}, cache{" "}
                  {formatBytes(sandbox.buildCache)}
                </p>
              )}
              <div className="flex flex-wrap gap-2 pt-2">
                <Button
                  variant="neutral"
                  size="sm"
                  disabled={usage.isFetching || refresh.isPending}
                  onClick={() => refresh.mutate()}
                >
                  <RefreshCw
                    className={cn(
                      "h-3.5 w-3.5",
                      (usage.isFetching || refresh.isPending) && "animate-spin",
                    )}
                  />
                  Refresh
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
              <p className="pt-1 text-[11px] leading-relaxed text-faint">
                Old panel-built images, superseded proxy versions and retired helpers are pruned
                automatically after releases, at startup and by the hourly GC.
              </p>
            </div>
          </div>

          <div>
            <p className="mb-2.5 text-[11px] font-semibold uppercase tracking-wider text-faint">
              Largest items
            </p>
            <div className="space-y-2">
              {top.length === 0 && <p className="text-[12px] text-faint">Nothing measured yet.</p>}
              {top.map((item) => (
                <TopRow
                  key={`${item.kind}:${item.name}`}
                  item={item}
                  total={engine?.total ?? 0}
                  color={
                    item.kind === "volume"
                      ? colors.volumes
                      : item.kind === "image"
                        ? colors.images
                        : colors.containers
                  }
                />
              ))}
            </div>
          </div>
        </div>
      </ChartCard>
    </section>
  );
}

function TopRow({ item, total, color }: { item: DockerUsageItem; total: number; color: string }) {
  const width = total > 0 ? Math.max(2, Math.round((item.bytes / total) * 100)) : 0;
  return (
    <div className="text-[12px]">
      <div className="flex items-baseline justify-between gap-2">
        <span className="truncate font-mono text-[11.5px] text-ink" title={item.name}>
          {item.name}
        </span>
        <span className="shrink-0 text-muted">
          <span className="tabular-nums">{formatBytes(item.bytes)}</span>
          <span className="ml-1.5 text-[10px] uppercase tracking-wide text-faint">
            {kindLabel[item.kind]}
          </span>
        </span>
      </div>
      <ProgressBar percent={width} color={color} className="mt-1 opacity-80" />
    </div>
  );
}
