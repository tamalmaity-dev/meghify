import { useQuery } from "@tanstack/react-query";
import { HardDrive } from "lucide-react";
import {
  Area,
  AreaChart,
  CartesianGrid,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from "recharts";
import { api, formatBytes } from "@/lib/api";
import {
  axisTimeFormatter,
  metricsRangeLabel,
  metricsRefetchMs,
  rangeSeconds,
  rangeSince,
  tooltipTimeFormatter,
  type MetricsRangeValue,
} from "@/lib/metrics";
import { ChartCard, useChartTheme } from "@/components/ui/chart";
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
  const series = rows.map((row) => ({
    t: Date.parse(row.recordedAt),
    disk: row.diskTotal > 0 ? (row.diskUsed / row.diskTotal) * 100 : 0,
  }));
  const latest = rows[rows.length - 1];
  const diskPercent =
    latest && latest.diskTotal > 0 ? (latest.diskUsed / latest.diskTotal) * 100 : 0;

  return (
    <ChartCard
      className="mb-5"
      title="Disk usage history"
      icon={<HardDrive className="h-4 w-4 text-muted" />}
      meta={latest && latest.diskTotal > 0 ? `${diskPercent.toFixed(0)}% used` : undefined}
      footer={
        latest ? (
          <div className="mt-2 flex flex-wrap gap-x-4 gap-y-1 text-[11.5px] text-muted">
            <span className="tabular-nums">
              Used <span className="text-ink">{formatBytes(latest.diskUsed)}</span>
            </span>
            <span className="tabular-nums">
              Free{" "}
              <span className="text-ink">
                {formatBytes(Math.max(0, latest.diskTotal - latest.diskUsed))}
              </span>
            </span>
            <span className="tabular-nums">
              Total <span className="text-ink">{formatBytes(latest.diskTotal)}</span>
            </span>
            <span className="text-faint">{metricsRangeLabel(range)} · downsampled for display</span>
          </div>
        ) : undefined
      }
    >
      {rows.length === 0 ? (
        <p className="py-6 text-center text-[12px] text-muted">
          {metrics.isError
            ? "Disk history is unavailable right now."
            : "Collecting the first sample — history appears within 15 seconds."}
        </p>
      ) : (
        <ResponsiveContainer width="100%" height={170}>
          <AreaChart data={series} margin={{ top: 6, right: 10, bottom: 0, left: -16 }}>
            <defs>
              <linearGradient id="fill-disk-history" x1="0" y1="0" x2="0" y2="1">
                <stop
                  offset="0%"
                  stopColor={theme.disk}
                  stopOpacity={theme.isLight ? 0.22 : 0.3}
                />
                <stop offset="100%" stopColor={theme.disk} stopOpacity={0} />
              </linearGradient>
            </defs>
            <CartesianGrid stroke={theme.gridStroke} strokeDasharray="3 3" vertical={false} />
            <XAxis
              dataKey="t"
              tickFormatter={axisTimeFormatter(seconds)}
              tick={theme.axisTick}
              axisLine={false}
              tickLine={false}
              minTickGap={56}
            />
            <YAxis
              domain={[0, 100]}
              ticks={[0, 25, 50, 75, 100]}
              tick={theme.axisTick}
              axisLine={false}
              tickLine={false}
              width={44}
            />
            <Tooltip
              contentStyle={theme.tooltipStyle}
              labelFormatter={tooltipTimeFormatter(seconds)}
              formatter={(value) => `${Number(value).toFixed(1)}% of disk`}
            />
            <Area
              type="monotone"
              dataKey="disk"
              name="Disk"
              stroke={theme.disk}
              strokeWidth={1.75}
              fill="url(#fill-disk-history)"
              dot={false}
              isAnimationActive={false}
            />
          </AreaChart>
        </ResponsiveContainer>
      )}
    </ChartCard>
  );
}
