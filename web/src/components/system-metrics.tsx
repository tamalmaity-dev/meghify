import { useQuery } from "@tanstack/react-query";
import { Cpu, HardDrive, MemoryStick, Network } from "lucide-react";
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
  clockTime,
  metricsRangeLabel,
  metricsRefetchMs,
  rangeSince,
  refetchText,
  type MetricsRangeValue,
} from "@/lib/metrics";
import { ChartCard, useChartTheme } from "@/components/ui/chart";
import { MetricTile, usageTone } from "@/components/ui/stat";
import { SectionHeading } from "@/components/ui/section";
import { Card, CardContent } from "@/components/ui/card";
import type { NodeMetrics } from "@/lib/types";

const LIVE_REFETCH_MS = 15_000;

interface SeriesPoint {
  t: number;
  cpu: number;
  memory: number;
  rx: number;
  tx: number;
}

/**
 * Folds raw samples into chart points. The network counters are cumulative
 * odometers, so consecutive samples become per-second rates.
 */
function buildSeries(rows: NodeMetrics[]): SeriesPoint[] {
  return rows.map((row, index) => {
    const previous = index > 0 ? rows[index - 1] : undefined;
    let rx = 0;
    let tx = 0;
    if (previous) {
      const seconds = (Date.parse(row.recordedAt) - Date.parse(previous.recordedAt)) / 1000;
      if (seconds > 0) {
        rx = Math.max(0, (row.netRx - previous.netRx) / seconds);
        tx = Math.max(0, (row.netTx - previous.netTx) / seconds);
      }
    }
    return {
      t: Date.parse(row.recordedAt),
      cpu: row.cpuPercent,
      memory: row.memTotal > 0 ? (row.memUsed / row.memTotal) * 100 : 0,
      rx,
      tx,
    };
  });
}

/**
 * The machine section of the dashboard: live CPU, memory, storage and network
 * for the server the panel runs on, with history behind each chart. Pass a
 * nodeId to render the same charts for another server and a range to follow
 * the shared Resources range selector.
 */
export function SystemMetrics({
  nodeId = "local",
  range = "1h",
}: {
  nodeId?: string;
  range?: MetricsRangeValue;
}) {
  const theme = useChartTheme();
  const since = rangeSince(range);
  const refetchMs = metricsRefetchMs(range);

  // The tiles always show the current reading, so they keep the raw 1h query.
  const live = useQuery({
    queryKey: ["node-metrics", nodeId, "1h"],
    queryFn: () => api.get<NodeMetrics[]>(`/nodes/${nodeId}/metrics?since=1h`),
    refetchInterval: LIVE_REFETCH_MS,
  });
  // The charts follow the selected range. The API aggregates long ranges into
  // ~240 buckets, so a month costs the same to render as an hour.
  const history = useQuery({
    queryKey: ["node-metrics", nodeId, since],
    queryFn: () =>
      api.get<NodeMetrics[]>(`/nodes/${nodeId}/metrics?since=${encodeURIComponent(since)}`),
    refetchInterval: refetchMs,
    enabled: since !== "1h",
  });
  const metrics = since === "1h" ? live : history;

  const historyRows = metrics.data ?? live.data ?? [];
  if (historyRows.length === 0) {
    return (
      <Card className="mb-4">
        <CardContent className="py-6 text-center text-[12px] text-muted">
          {metrics.isError
            ? "Metrics are unavailable right now — the panel retries automatically."
            : "Collecting the first sample — machine metrics appear within 15 seconds."}
        </CardContent>
      </Card>
    );
  }

  const liveRows = live.data ?? [];
  const latest = liveRows[liveRows.length - 1] ?? historyRows[historyRows.length - 1];
  const series = buildSeries(historyRows);
  const last = series[series.length - 1];

  const memPercent = latest.memTotal > 0 ? (latest.memUsed / latest.memTotal) * 100 : 0;
  const diskPercent = latest.diskTotal > 0 ? (latest.diskUsed / latest.diskTotal) * 100 : 0;
  const sampledAt = latest.recordedAt ? Date.parse(latest.recordedAt) : last.t;

  return (
    <section className="mb-5">
      <SectionHeading
        title="Machine"
        meta={
          <>
            sampled at {clockTime(sampledAt)} · {metricsRangeLabel(range)} · refreshes every{" "}
            {refetchText(since === "1h" ? LIVE_REFETCH_MS : refetchMs)}
          </>
        }
      />

      <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
        <MetricTile
          icon={<Cpu className="h-4 w-4" />}
          label="CPU"
          value={`${latest.cpuPercent.toFixed(1)}%`}
          detail="CPU time in use"
          percent={latest.cpuPercent}
          tone={usageTone(latest.cpuPercent)}
        />
        <MetricTile
          icon={<MemoryStick className="h-4 w-4" />}
          label="Memory"
          value={formatBytes(latest.memUsed)}
          detail={`of ${formatBytes(latest.memTotal)} · ${memPercent.toFixed(0)}% in use`}
          percent={memPercent}
          tone={usageTone(memPercent)}
        />
        <MetricTile
          icon={<HardDrive className="h-4 w-4" />}
          label="Storage"
          value={formatBytes(latest.diskUsed)}
          detail={`of ${formatBytes(latest.diskTotal)} · ${diskPercent.toFixed(0)}% in use`}
          percent={diskPercent}
          tone={usageTone(diskPercent)}
        />
        <MetricTile
          icon={<Network className="h-4 w-4" />}
          label="Network"
          value={`↓ ${formatBytes(last.rx)}/s`}
          detail={`↑ ${formatBytes(last.tx)}/s · total ↓ ${formatBytes(latest.netRx)} ↑ ${formatBytes(latest.netTx)}`}
        />
      </div>

      <p className="mt-2.5 text-[11px] leading-relaxed text-faint">
        Memory is host-wide: it includes the panel, Docker, the build sandbox, the proxy and every
        application. Docker images and build cache count toward storage, not this memory figure.
        An idle build sandbox is stopped automatically and starts again on the next deployment.
      </p>

      <div className="mt-3 grid gap-3 lg:grid-cols-2">
        <ChartCard
          title="CPU & memory"
          legend={[
            { label: `CPU ${latest.cpuPercent.toFixed(1)}%`, color: theme.cpu },
            { label: `Memory ${memPercent.toFixed(0)}%`, color: theme.memory },
          ]}
        >
          <ResponsiveContainer width="100%" height={170}>
            <AreaChart data={series} margin={{ top: 6, right: 10, bottom: 0, left: -16 }}>
              <defs>
                <linearGradient id="fill-cpu" x1="0" y1="0" x2="0" y2="1">
                  <stop offset="0%" stopColor={theme.cpu} stopOpacity={theme.isLight ? 0.24 : 0.32} />
                  <stop offset="100%" stopColor={theme.cpu} stopOpacity={0} />
                </linearGradient>
                <linearGradient id="fill-memory" x1="0" y1="0" x2="0" y2="1">
                  <stop offset="0%" stopColor={theme.memory} stopOpacity={theme.isLight ? 0.2 : 0.28} />
                  <stop offset="100%" stopColor={theme.memory} stopOpacity={0} />
                </linearGradient>
              </defs>
              <CartesianGrid stroke={theme.gridStroke} strokeDasharray="3 3" vertical={false} />
              <XAxis
                dataKey="t"
                tickFormatter={(value) => clockTime(Number(value))}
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
                labelFormatter={(value) => new Date(Number(value)).toLocaleTimeString()}
                formatter={(value) => `${Number(value).toFixed(1)}%`}
              />
              <Area
                type="monotone"
                dataKey="cpu"
                name="CPU"
                stroke={theme.cpu}
                strokeWidth={1.75}
                fill="url(#fill-cpu)"
                dot={false}
                isAnimationActive={false}
              />
              <Area
                type="monotone"
                dataKey="memory"
                name="Memory"
                stroke={theme.memory}
                strokeWidth={1.75}
                fill="url(#fill-memory)"
                dot={false}
                isAnimationActive={false}
              />
            </AreaChart>
          </ResponsiveContainer>
        </ChartCard>

        <ChartCard
          title="Network"
          legend={[
            { label: `Down ${formatBytes(last.rx)}/s`, color: theme.rx },
            { label: `Up ${formatBytes(last.tx)}/s`, color: theme.tx },
          ]}
        >
          <ResponsiveContainer width="100%" height={170}>
            <AreaChart data={series} margin={{ top: 6, right: 10, bottom: 0, left: -6 }}>
              <defs>
                <linearGradient id="fill-rx" x1="0" y1="0" x2="0" y2="1">
                  <stop offset="0%" stopColor={theme.rx} stopOpacity={theme.isLight ? 0.22 : 0.3} />
                  <stop offset="100%" stopColor={theme.rx} stopOpacity={0} />
                </linearGradient>
                <linearGradient id="fill-tx" x1="0" y1="0" x2="0" y2="1">
                  <stop offset="0%" stopColor={theme.tx} stopOpacity={theme.isLight ? 0.2 : 0.26} />
                  <stop offset="100%" stopColor={theme.tx} stopOpacity={0} />
                </linearGradient>
              </defs>
              <CartesianGrid stroke={theme.gridStroke} strokeDasharray="3 3" vertical={false} />
              <XAxis
                dataKey="t"
                tickFormatter={(value) => clockTime(Number(value))}
                tick={theme.axisTick}
                axisLine={false}
                tickLine={false}
                minTickGap={56}
              />
              <YAxis
                tickFormatter={(value) => formatBytes(Number(value))}
                tick={theme.axisTick}
                axisLine={false}
                tickLine={false}
                width={56}
              />
              <Tooltip
                contentStyle={theme.tooltipStyle}
                labelFormatter={(value) => new Date(Number(value)).toLocaleTimeString()}
                formatter={(value) => `${formatBytes(Number(value))}/s`}
              />
              <Area
                type="monotone"
                dataKey="rx"
                name="Down"
                stroke={theme.rx}
                strokeWidth={1.75}
                fill="url(#fill-rx)"
                dot={false}
                isAnimationActive={false}
              />
              <Area
                type="monotone"
                dataKey="tx"
                name="Up"
                stroke={theme.tx}
                strokeWidth={1.75}
                fill="url(#fill-tx)"
                dot={false}
                isAnimationActive={false}
              />
            </AreaChart>
          </ResponsiveContainer>
        </ChartCard>
      </div>
    </section>
  );
}
