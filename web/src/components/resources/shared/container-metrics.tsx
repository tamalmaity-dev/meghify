import { useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Clock3, Cpu, HardDrive, MemoryStick } from "lucide-react";
import { api, formatBytes } from "@/lib/api";
import {
  METRICS_RANGES,
  metricsRefetchMs,
  rangeSeconds,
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
import { Dropdown } from "@/components/ui/dropdown";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";

interface MetricsResponse {
  range: string;
  bucketSeconds: number;
  points: {
    t: string;
    cpuPercent: number;
    memoryBytes: number;
    storageBytes: number;
    containers: number;
  }[];
  cpuLimit?: number;
  memoryLimit?: number;
}

interface SeriesPoint {
  t: number;
  cpu: number;
  memory: number;
  storage: number;
  containers: number;
}

const RANGE_OPTIONS = METRICS_RANGES.map((range) => ({
  value: range.value,
  label: range.label,
}));

/**
 * Combined CPU/memory/storage history for one workload. Samples come from
 * the resource guard's 10-second pass (persisted every 30s, bucketed in SQL
 * per range), so long ranges stay as cheap to fetch as short ones. Polling
 * follows the shared range cadence. Aggregation sums every container the
 * workload had at each sample instant first, then averages buckets — a
 * multi-container stack charts the total the service actually used, and
 * storage is the containers' writable layers plus attached volume data,
 * re-measured by the guard every ~5 minutes.
 */
export function ContainerMetrics({ endpoint }: { endpoint: string }) {
  const theme = useChartTheme();
  const [range, setRange] = useState<MetricsRangeValue>("5m");
  const seconds = rangeSeconds(range);
  const pollMs = metricsRefetchMs(range);

  const metrics = useQuery({
    queryKey: ["workload-metrics", endpoint, range],
    queryFn: () => api.get<MetricsResponse>(`${endpoint}?range=${range}`),
    refetchInterval: pollMs,
    retry: false,
  });

  const points: SeriesPoint[] = useMemo(
    () =>
      (metrics.data?.points ?? []).map((point) => ({
        t: Date.parse(point.t),
        cpu: point.cpuPercent,
        memory: point.memoryBytes,
        storage: point.storageBytes ?? 0,
        containers: point.containers ?? 1,
      })),
    [metrics.data?.points],
  );

  const stats = useMemo(() => {
    if (points.length === 0) return null;
    let peakCpu = 0;
    let sumCpu = 0;
    let peakMemory = 0;
    let sumMemory = 0;
    let peakStorage = 0;
    let sumStorage = 0;
    for (const p of points) {
      if (p.cpu > peakCpu) peakCpu = p.cpu;
      if (p.memory > peakMemory) peakMemory = p.memory;
      if (p.storage > peakStorage) peakStorage = p.storage;
      sumCpu += p.cpu;
      sumMemory += p.memory;
      sumStorage += p.storage;
    }
    return {
      peakCpu,
      avgCpu: sumCpu / points.length,
      peakMemory,
      avgMemory: sumMemory / points.length,
      peakStorage,
      avgStorage: sumStorage / points.length,
    };
  }, [points]);

  const cpuSeries = useMemo(
    () => [{ dataKey: "cpu", name: "CPU", color: theme.cpu }],
    [theme.cpu],
  );
  const memorySeries = useMemo(
    () => [{ dataKey: "memory", name: "Memory", color: theme.memory }],
    [theme.memory],
  );
  const storageSeries = useMemo(
    () => [{ dataKey: "storage", name: "Storage", color: theme.disk }],
    [theme.disk],
  );

  const latest = points[points.length - 1];
  const cpuMax = Math.max(10, Math.ceil((stats?.peakCpu ?? 0) * 1.2));
  // Stacks (compose applications and managed services) run several
  // containers: the charts then show their combined totals.
  const combined = (latest?.containers ?? 1) > 1;
  const combinedNote = combined ? ` · across ~${Math.round(latest?.containers ?? 1)} containers` : "";
  const memoryLimit = metrics.data?.memoryLimit ?? 0;

  return (
    <div className="space-y-3">
      <Card>
        <CardHeader className="flex-wrap gap-y-2">
          <CardTitle>Metrics</CardTitle>
          <div className="flex items-center gap-2">
            <LiveIndicator label="Live" />
            <Dropdown
              value={range}
              options={RANGE_OPTIONS}
              onChange={setRange}
              ariaLabel="Metrics range"
              icon={<Clock3 className="h-3.5 w-3.5" />}
              className="w-48"
            />
          </div>
        </CardHeader>
        <CardContent className="pt-3 text-[11.5px] leading-relaxed text-faint">
          Combined usage of every container in this workload: CPU is a percentage of total host
          capacity, memory is total RAM, and storage is the containers&apos; writable layers plus
          attached volume data. CPU/RAM samples are taken every ~10 seconds and averaged per
          bucket for the selected range; storage is re-measured every ~5 minutes. This view
          refreshes every {refetchText(pollMs)}.
        </CardContent>
      </Card>

      {points.length === 0 ? (
        <ChartEmptyState
          variant={metrics.isError ? "error" : metrics.isLoading ? "loading" : "empty"}
          message={
            metrics.isError
              ? "Metrics are unavailable right now."
              : metrics.isLoading
                ? "Loading metrics…"
                : "No samples yet — history builds up as the resource guard samples this workload's containers every ~10 seconds. Check back in a minute."
          }
        />
      ) : (
        <div className="space-y-3">
        <div className="grid gap-3 lg:grid-cols-2">
          <ChartCard
            title={combined ? "Combined CPU usage" : "CPU usage"}
            icon={<Cpu className="h-4 w-4 text-muted" />}
            legend={
              latest
                ? [
                    {
                      label: `${latest.cpu.toFixed(1)}%`,
                      color: theme.cpu,
                      meta: stats
                        ? `avg ${stats.avgCpu.toFixed(1)}% · pk ${stats.peakCpu.toFixed(1)}%${combinedNote}`
                        : undefined,
                    },
                  ]
                : undefined
            }
          >
            <AreaTrendChart
              data={points}
              series={cpuSeries}
              height={186}
              seconds={seconds}
              yDomain={[0, cpuMax]}
              yWidth={46}
              yTickFormatter={(v) => `${Math.round(Number(v))}%`}
              valueFormatter={(value) => `${value.toFixed(1)}%`}
              minTickGap={48}
              margin={{ left: -10 }}
            />
          </ChartCard>

          <ChartCard
            title={combined ? "Combined memory usage" : "Memory usage"}
            icon={<MemoryStick className="h-4 w-4 text-muted" />}
            legend={
              latest
                ? [
                    {
                      label: formatBytes(latest.memory),
                      color: theme.memory,
                      meta: stats
                        ? `avg ${formatBytes(stats.avgMemory)} · pk ${formatBytes(stats.peakMemory)}`
                        : undefined,
                    },
                  ]
                : undefined
            }
          >
            <AreaTrendChart
              data={points}
              series={memorySeries}
              height={186}
              seconds={seconds}
              yDomain={[0, Math.max(memoryLimit, (stats?.peakMemory ?? 0) * 1.15, 1)]}
              yWidth={58}
              yTickFormatter={(v) => formatBytes(Number(v))}
              valueFormatter={(value) => formatBytes(value)}
              minTickGap={48}
              referenceLine={
                memoryLimit > 0
                  ? {
                      y: memoryLimit,
                      label: `Limit ${formatBytes(memoryLimit)}`,
                      color: theme.danger,
                    }
                  : undefined
              }
              margin={{ left: -6 }}
            />
          </ChartCard>
        </div>

        <ChartCard
          title={combined ? "Combined storage usage" : "Storage usage"}
          icon={<HardDrive className="h-4 w-4 text-muted" />}
          legend={
            latest && (stats?.peakStorage ?? 0) > 0
              ? [
                  {
                    label: formatBytes(latest.storage),
                    color: theme.disk,
                    meta: stats
                      ? `avg ${formatBytes(stats.avgStorage)} · pk ${formatBytes(stats.peakStorage)}${combinedNote}`
                      : undefined,
                  },
                ]
              : undefined
          }
        >
          {(stats?.peakStorage ?? 0) > 0 ? (
            <AreaTrendChart
              data={points}
              series={storageSeries}
              height={186}
              seconds={seconds}
              yDomain={[0, Math.max((stats?.peakStorage ?? 0) * 1.15, 1)]}
              yWidth={58}
              yTickFormatter={(v) => formatBytes(Number(v))}
              valueFormatter={(value) => formatBytes(value)}
              minTickGap={48}
              margin={{ left: -6 }}
            />
          ) : (
            <ChartEmptyState message="Storage history builds up as the resource guard measures this workload's on-disk footprint (container layers and volumes) every ~5 minutes. Check back after the next measurement." />
          )}
        </ChartCard>
        </div>
      )}
    </div>
  );
}
