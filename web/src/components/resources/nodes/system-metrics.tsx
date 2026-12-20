import { useMemo } from "react";
import { useQuery } from "@tanstack/react-query";
import { Activity, Cpu, HardDrive, MemoryStick, Network } from "lucide-react";
import { api, formatBytes } from "@/lib/api";
import {
  clockTime,
  metricsRangeLabel,
  metricsRefetchMs,
  rangeSeconds,
  rangeSince,
  refetchText,
  type MetricsRangeValue,
} from "@/lib/metrics";
import {
  AreaTrendChart,
  ChartCard,
  ChartEmptyState,
  useChartTheme,
} from "@/components/ui/chart";
import { LiveIndicator } from "@/components/ui/badge";
import { MetricTile, usageTone } from "@/components/ui/stat";
import { SectionHeading } from "@/components/ui/section";
import type { NodeMetrics } from "@/lib/types";

const LIVE_REFETCH_MS = 15_000;

interface SeriesPoint {
  t: number;
  cpu: number;
  memory: number;
  rx: number;
  tx: number;
  load1: number;
  load5: number;
  load15: number;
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
      load1: row.load1 ?? 0,
      load5: row.load5 ?? 0,
      load15: row.load15 ?? 0,
    };
  });
}

/**
 * The machine section of the dashboard: live CPU, memory, storage, load average
 * and network for the server the panel runs on, with history behind each chart.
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
  const seconds = rangeSeconds(range);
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
  const series = useMemo(() => buildSeries(historyRows), [historyRows]);
  const summary = useMemo(() => {
    if (series.length === 0) return null;
    let peakCpu = 0;
    let peakMem = 0;
    let peakRx = 0;
    let peakTx = 0;
    let peakLoad = 0;
    for (const pt of series) {
      if (pt.cpu > peakCpu) peakCpu = pt.cpu;
      if (pt.memory > peakMem) peakMem = pt.memory;
      if (pt.rx > peakRx) peakRx = pt.rx;
      if (pt.tx > peakTx) peakTx = pt.tx;
      if (pt.load1 > peakLoad) peakLoad = pt.load1;
      if (pt.load5 > peakLoad) peakLoad = pt.load5;
      if (pt.load15 > peakLoad) peakLoad = pt.load15;
    }
    return { peakCpu, peakMem, peakRx, peakTx, peakLoad };
  }, [series]);

  const cpuMemorySeries = useMemo(
    () => [
      { dataKey: "cpu", name: "CPU", color: theme.cpu },
      { dataKey: "memory", name: "Memory", color: theme.memory },
    ],
    [theme.cpu, theme.memory],
  );

  const networkSeries = useMemo(
    () => [
      { dataKey: "rx", name: "Down", color: theme.rx },
      { dataKey: "tx", name: "Up", color: theme.tx },
    ],
    [theme.rx, theme.tx],
  );

  const loadSeries = useMemo(
    () => [
      { dataKey: "load1", name: "1m", color: theme.cpu },
      { dataKey: "load5", name: "5m", color: theme.disk, fillOpacity: theme.isLight ? 0.12 : 0.16 },
      { dataKey: "load15", name: "15m", color: theme.tx, fillOpacity: theme.isLight ? 0.08 : 0.12 },
    ],
    [theme.cpu, theme.disk, theme.tx, theme.isLight],
  );

  if (historyRows.length === 0) {
    return (
      <section className="mb-5">
        <SectionHeading title="Machine" />
        <ChartEmptyState
          variant={metrics.isError ? "error" : "loading"}
          message={
            metrics.isError
              ? "Metrics are unavailable right now — the panel retries automatically."
              : "Collecting the first sample — machine metrics appear within 15 seconds."
          }
        />
      </section>
    );
  }

  const liveRows = live.data ?? [];
  const latest = liveRows[liveRows.length - 1] ?? historyRows[historyRows.length - 1];
  const last = series[series.length - 1];

  const memPercent = latest.memTotal > 0 ? (latest.memUsed / latest.memTotal) * 100 : 0;
  const diskPercent = latest.diskTotal > 0 ? (latest.diskUsed / latest.diskTotal) * 100 : 0;
  const load1 = latest.load1 ?? 0;
  const load5 = latest.load5 ?? 0;
  const load15 = latest.load15 ?? 0;
  const sampledAt = latest.recordedAt ? Date.parse(latest.recordedAt) : last.t;

  return (
    <section className="mb-5">
      <SectionHeading
        title="Machine"
        meta={
          <>
            <LiveIndicator label={`sampled ${clockTime(sampledAt)}`} />
            <span>
              {metricsRangeLabel(range)} · refreshes every{" "}
              {refetchText(since === "1h" ? LIVE_REFETCH_MS : refetchMs)}
            </span>
          </>
        }
      />

      <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-5">
        <MetricTile
          icon={<Cpu className="h-4 w-4" />}
          label="CPU"
          value={`${latest.cpuPercent.toFixed(1)}%`}
          detail={
            summary ? `peak ${summary.peakCpu.toFixed(1)}%` : "CPU time in use"
          }
          percent={latest.cpuPercent}
          tone={usageTone(latest.cpuPercent)}
        />
        <MetricTile
          icon={<Activity className="h-4 w-4" />}
          label="Load avg"
          value={load1.toFixed(2)}
          detail={`5m ${load5.toFixed(2)} · 15m ${load15.toFixed(2)}`}
        />
        <MetricTile
          icon={<MemoryStick className="h-4 w-4" />}
          label="Memory"
          value={formatBytes(latest.memUsed)}
          detail={`of ${formatBytes(latest.memTotal)}${summary ? ` · pk ${summary.peakMem.toFixed(0)}%` : ""}`}
          percent={memPercent}
          tone={usageTone(memPercent)}
        />
        <MetricTile
          icon={<HardDrive className="h-4 w-4" />}
          label="Storage"
          value={formatBytes(latest.diskUsed)}
          detail={`${formatBytes(Math.max(0, latest.diskTotal - latest.diskUsed))} free`}
          percent={diskPercent}
          tone={usageTone(diskPercent)}
        />
        <MetricTile
          icon={<Network className="h-4 w-4" />}
          label="Network"
          value={`↓ ${formatBytes(last.rx)}/s`}
          detail={`↑ ${formatBytes(last.tx)}/s`}
        />
      </div>

      <p className="mt-2.5 text-[11px] leading-relaxed text-faint">
        Memory is host-wide: it includes the panel, Docker, the build sandbox, the proxy and every
        application. Load average tracks runnable &amp; uninterruptible processes over 1, 5 and 15 minutes.
      </p>

      <div className="mt-3 grid gap-3 lg:grid-cols-2">
        <ChartCard
          title="CPU & memory"
          legend={[
            {
              label: `CPU ${latest.cpuPercent.toFixed(1)}%`,
              color: theme.cpu,
              meta: summary ? `pk ${summary.peakCpu.toFixed(0)}%` : undefined,
            },
            {
              label: `Memory ${memPercent.toFixed(0)}%`,
              color: theme.memory,
              meta: summary ? `pk ${summary.peakMem.toFixed(0)}%` : undefined,
            },
          ]}
        >
          <AreaTrendChart
            data={series}
            series={cpuMemorySeries}
            height={180}
            seconds={seconds}
            yDomain={[0, 100]}
            yTicks={[0, 25, 50, 75, 100]}
            yWidth={44}
            yTickFormatter={(v) => `${Math.round(Number(v))}%`}
            valueFormatter={(value) => `${value.toFixed(1)}%`}
            margin={{ left: -14 }}
          />
        </ChartCard>

        <ChartCard
          title="Network"
          legend={[
            {
              label: `Down ${formatBytes(last.rx)}/s`,
              color: theme.rx,
              meta: summary ? `pk ${formatBytes(summary.peakRx)}/s` : undefined,
            },
            {
              label: `Up ${formatBytes(last.tx)}/s`,
              color: theme.tx,
              meta: summary ? `pk ${formatBytes(summary.peakTx)}/s` : undefined,
            },
          ]}
        >
          <AreaTrendChart
            data={series}
            series={networkSeries}
            height={180}
            seconds={seconds}
            yWidth={58}
            yTickFormatter={(v) => formatBytes(Number(v))}
            valueFormatter={(value) => `${formatBytes(value)}/s`}
            margin={{ left: -4 }}
          />
        </ChartCard>
      </div>

      <div className="mt-3">
        <ChartCard
          title="Load average"
          icon={<Activity className="h-4 w-4 text-muted" />}
          legend={[
            { label: `1m ${load1.toFixed(2)}`, color: theme.cpu },
            { label: `5m ${load5.toFixed(2)}`, color: theme.disk },
            { label: `15m ${load15.toFixed(2)}`, color: theme.tx },
          ]}
          meta={summary ? `peak ${summary.peakLoad.toFixed(2)}` : undefined}
        >
          <AreaTrendChart
            data={series}
            series={loadSeries}
            height={165}
            seconds={seconds}
            yDomain={[0, Math.max(1, Math.ceil(((summary?.peakLoad ?? 0) * 1.2) * 10) / 10)]}
            yWidth={44}
            yTickFormatter={(v) => Number(v).toFixed(1)}
            valueFormatter={(value) => value.toFixed(2)}
            margin={{ left: -14 }}
          />
        </ChartCard>
      </div>
    </section>
  );
}
