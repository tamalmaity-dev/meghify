import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Clock3 } from "lucide-react";
import {
  Area,
  AreaChart,
  CartesianGrid,
  ReferenceLine,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from "recharts";
import { api, formatBytes } from "@/lib/api";
import {
  METRICS_RANGES,
  axisTimeFormatter,
  metricsRefetchMs,
  rangeSeconds,
  refetchText,
  tooltipTimeFormatter,
  type MetricsRangeValue,
} from "@/lib/metrics";
import { ChartCard, useChartTheme } from "@/components/ui/chart";
import { Badge } from "@/components/ui/badge";
import { Dropdown } from "@/components/ui/dropdown";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";

interface MetricsResponse {
  range: string;
  bucketSeconds: number;
  points: { t: string; cpuPercent: number; memoryBytes: number }[];
  cpuLimit?: number;
  memoryLimit?: number;
}

interface SeriesPoint {
  t: number;
  cpu: number;
  memory: number;
}

const RANGE_OPTIONS = METRICS_RANGES.map((range) => ({
  value: range.value,
  label: range.label,
}));

/**
 * Per-container CPU/memory history for an application. Samples come from
 * the resource guard's 10-second pass (persisted every 30s, bucketed in SQL
 * per range), so long ranges stay as cheap to fetch as short ones. Polling
 * follows the shared range cadence.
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

  const points: SeriesPoint[] = (metrics.data?.points ?? []).map((point) => ({
    t: Date.parse(point.t),
    cpu: point.cpuPercent,
    memory: point.memoryBytes,
  }));
  const latest = points[points.length - 1];
  const peakCpu = points.reduce((max, p) => Math.max(max, p.cpu), 0);
  const peakMemory = points.reduce((max, p) => Math.max(max, p.memory), 0);
  const cpuMax = Math.max(10, Math.ceil(peakCpu * 1.2));
  const memoryLimit = metrics.data?.memoryLimit ?? 0;

  return (
    <div className="space-y-3">
      <Card>
        <CardHeader>
          <CardTitle>Metrics</CardTitle>
          <div className="flex items-center gap-2">
            <Badge className="inline-flex items-center gap-1.5">
              <span className="h-1.5 w-1.5 animate-pulse rounded-full bg-emerald-500" />
              Live
            </Badge>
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
        <CardContent className="pt-3 text-[11px] leading-relaxed text-faint">
          CPU is a percentage of total host capacity. Samples are taken every ~10 seconds and
          averaged per bucket for the selected range; this view refreshes every {refetchText(pollMs)}.
        </CardContent>
      </Card>

      {points.length === 0 ? (
        <Card>
          <CardContent className="py-8 text-center text-[12px] text-muted">
            {metrics.isError
              ? "Metrics are unavailable right now."
              : metrics.isLoading
                ? "Loading metrics…"
                : "No samples yet — history builds up as the resource guard samples this container every ~10 seconds. Check back in a minute."}
          </CardContent>
        </Card>
      ) : (
        <>
          <ChartCard
            title="CPU usage"
            legend={
              latest
                ? [{ label: `CPU ${latest.cpu.toFixed(1)}%`, color: theme.cpu }]
                : undefined
            }
          >
            <ResponsiveContainer width="100%" height={180}>
              <AreaChart data={points} margin={{ top: 6, right: 10, bottom: 0, left: -8 }}>
                <defs>
                  <linearGradient id="fill-container-cpu" x1="0" y1="0" x2="0" y2="1">
                    <stop offset="0%" stopColor={theme.cpu} stopOpacity={theme.isLight ? 0.24 : 0.32} />
                    <stop offset="100%" stopColor={theme.cpu} stopOpacity={0} />
                  </linearGradient>
                </defs>
                <CartesianGrid stroke={theme.gridStroke} strokeDasharray="3 3" vertical={false} />
                <XAxis
                  dataKey="t"
                  tickFormatter={axisTimeFormatter(seconds)}
                  tick={theme.axisTick}
                  axisLine={false}
                  tickLine={false}
                  minTickGap={48}
                />
                <YAxis
                  domain={[0, cpuMax]}
                  tickFormatter={(value) => `${Math.round(Number(value))}%`}
                  tick={theme.axisTick}
                  axisLine={false}
                  tickLine={false}
                  width={48}
                />
                <Tooltip
                  contentStyle={theme.tooltipStyle}
                  labelFormatter={tooltipTimeFormatter(seconds)}
                  formatter={(value) => `${Number(value).toFixed(1)}%`}
                />
                <Area
                  type="monotone"
                  dataKey="cpu"
                  name="CPU"
                  stroke={theme.cpu}
                  strokeWidth={1.75}
                  fill="url(#fill-container-cpu)"
                  dot={false}
                  isAnimationActive={false}
                />
              </AreaChart>
            </ResponsiveContainer>
          </ChartCard>

          <ChartCard
            title="Memory usage"
            legend={
              latest
                ? [{ label: `Memory ${formatBytes(latest.memory)}`, color: theme.memory }]
                : undefined
            }
          >
            <ResponsiveContainer width="100%" height={180}>
              <AreaChart data={points} margin={{ top: 6, right: 10, bottom: 0, left: -8 }}>
                <defs>
                  <linearGradient id="fill-container-memory" x1="0" y1="0" x2="0" y2="1">
                    <stop
                      offset="0%"
                      stopColor={theme.memory}
                      stopOpacity={theme.isLight ? 0.2 : 0.28}
                    />
                    <stop offset="100%" stopColor={theme.memory} stopOpacity={0} />
                  </linearGradient>
                </defs>
                <CartesianGrid stroke={theme.gridStroke} strokeDasharray="3 3" vertical={false} />
                <XAxis
                  dataKey="t"
                  tickFormatter={axisTimeFormatter(seconds)}
                  tick={theme.axisTick}
                  axisLine={false}
                  tickLine={false}
                  minTickGap={48}
                />
                <YAxis
                  domain={[0, Math.max(memoryLimit, peakMemory * 1.15, 1)]}
                  tickFormatter={(value) => formatBytes(Number(value))}
                  tick={theme.axisTick}
                  axisLine={false}
                  tickLine={false}
                  width={56}
                />
                <Tooltip
                  contentStyle={theme.tooltipStyle}
                  labelFormatter={tooltipTimeFormatter(seconds)}
                  formatter={(value) => formatBytes(Number(value))}
                />
                {memoryLimit > 0 && (
                  <ReferenceLine
                    y={memoryLimit}
                    stroke={theme.danger}
                    strokeDasharray="4 4"
                    label={{
                      value: `Limit ${formatBytes(memoryLimit)}`,
                      position: "insideTopRight",
                      fontSize: 10,
                      fill: theme.danger,
                    }}
                  />
                )}
                <Area
                  type="monotone"
                  dataKey="memory"
                  name="Memory"
                  stroke={theme.memory}
                  strokeWidth={1.75}
                  fill="url(#fill-container-memory)"
                  dot={false}
                  isAnimationActive={false}
                />
              </AreaChart>
            </ResponsiveContainer>
          </ChartCard>
        </>
      )}
    </div>
  );
}
