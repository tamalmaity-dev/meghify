import { useMemo } from "react";
import { useQuery } from "@tanstack/react-query";
import { HardDrive } from "lucide-react";
import { api, formatBytes } from "@/lib/api";
import {
  metricsRangeLabel,
  metricsRefetchMs,
  rangeSeconds,
  rangeSince,
  type MetricsRangeValue,
} from "@/lib/metrics";
import {
  AreaTrendChart,
  ChartCard,
  ChartEmptyState,
  useChartTheme,
} from "@/components/ui/chart";
import type { NodeMetrics } from "@/lib/types";

export function DiskHistoryChart({ range }: { range: MetricsRangeValue }) {
  const theme = useChartTheme();
  const since = rangeSince(range);
  const seconds = rangeSeconds(range);

  // Same key and fetcher as SystemMetrics for this range, so the query cache
  // is shared and only one request covers both charts.
  const metrics = useQuery({
    queryKey: ["node-metrics", "local", since],
    queryFn: () =>
      api.get<NodeMetrics[]>(`/nodes/local/metrics?since=${encodeURIComponent(since)}`),
    refetchInterval: metricsRefetchMs(range),
  });

  const rows = metrics.data ?? [];
  const series = useMemo(
    () =>
      rows.map((row) => ({
        t: Date.parse(row.recordedAt),
        disk: row.diskTotal > 0 ? (row.diskUsed / row.diskTotal) * 100 : 0,
      })),
    [rows],
  );
  const diskSeries = useMemo(
    () => [{ dataKey: "disk", name: "Disk used", color: theme.disk }],
    [theme.disk],
  );

  const latest = rows[rows.length - 1];
  const diskPercent =
    latest && latest.diskTotal > 0 ? (latest.diskUsed / latest.diskTotal) * 100 : 0;

  return (
    <ChartCard
      className="mb-5"
      title="Disk usage history"
      icon={<HardDrive className="h-4 w-4 text-muted" />}
      meta={latest && latest.diskTotal > 0 ? `${diskPercent.toFixed(1)}% used` : undefined}
      footer={
        latest ? (
          <div className="mt-3 flex flex-wrap items-center gap-x-4 gap-y-1 border-t border-line/45 pt-2.5 text-[11.5px] text-muted">
            <span className="tabular-nums">
              Used <span className="font-mono font-medium text-ink">{formatBytes(latest.diskUsed)}</span>
            </span>
            <span className="tabular-nums">
              Free{" "}
              <span className="font-mono font-medium text-ink">
                {formatBytes(Math.max(0, latest.diskTotal - latest.diskUsed))}
              </span>
            </span>
            <span className="tabular-nums">
              Total <span className="font-mono font-medium text-ink">{formatBytes(latest.diskTotal)}</span>
            </span>
            <span className="ml-auto text-faint">
              {metricsRangeLabel(range)} · downsampled for display
            </span>
          </div>
        ) : undefined
      }
    >
      {rows.length === 0 ? (
        <ChartEmptyState
          variant={metrics.isError ? "error" : "loading"}
          message={
            metrics.isError
              ? "Disk history is unavailable right now."
              : "Collecting the first sample — history appears within 15 seconds."
          }
        />
      ) : (
        <AreaTrendChart
          data={series}
          series={diskSeries}
          height={176}
          seconds={seconds}
          yDomain={[0, 100]}
          yTicks={[0, 25, 50, 75, 100]}
          yWidth={44}
          yTickFormatter={(v) => `${Math.round(Number(v))}%`}
          valueFormatter={(value) => `${value.toFixed(1)}% of disk`}
          minTickGap={56}
          margin={{ left: -14 }}
        />
      )}
    </ChartCard>
  );
}
