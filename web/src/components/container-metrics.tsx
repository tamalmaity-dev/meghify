import { useState, type CSSProperties } from "react";
import { useQuery } from "@tanstack/react-query";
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
import { useTheme } from "@/lib/theme";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Label, Select } from "@/components/ui/input";

const RANGES = [
  { value: "5m", label: "Last 5 minutes", seconds: 300 },
  { value: "15m", label: "Last 15 minutes", seconds: 900 },
  { value: "1h", label: "Last hour", seconds: 3600 },
  { value: "6h", label: "Last 6 hours", seconds: 21600 },
  { value: "24h", label: "Last 24 hours", seconds: 86400 },
  { value: "7d", label: "Last 7 days", seconds: 604800 },
] as const;

type RangeKey = (typeof RANGES)[number]["value"];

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

/**
 * Per-container CPU/memory history for an application. Samples come from
 * the resource guard's 10-second pass (persisted server-side, bucketed
 * per range), so short ranges refresh live every 5 seconds and long
 * ranges every minute.
 */
export function ContainerMetrics({ applicationId }: { applicationId: string }) {
  const { resolvedTheme } = useTheme();
  const isLight = resolvedTheme === "light";
  const [range, setRange] = useState<RangeKey>("5m");
  const rangeSeconds = RANGES.find((r) => r.value === range)?.seconds ?? 300;
  const liveMs = rangeSeconds <= 3600 ? 5_000 : 60_000;

  const metrics = useQuery({
    queryKey: ["container-metrics", applicationId, range],
    queryFn: () =>
      api.get<MetricsResponse>(`/applications/${applicationId}/metrics?range=${range}`),
    refetchInterval: liveMs,
    retry: false,
  });

  const cpuColor = isLight ? "#2563eb" : "#60a5fa";
  const memoryColor = isLight ? "#0d9488" : "#2dd4bf";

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

  const tickFormatter = (value: unknown) => {
    const date = new Date(Number(value));
    if (rangeSeconds <= 3600) {
      return date.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" });
    }
    if (rangeSeconds <= 86400) {
      return date.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
    }
    return date.toLocaleString([], { month: "short", day: "numeric", hour: "2-digit" });
  };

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
          <span className="inline-flex items-center gap-1.5 rounded-full border border-line/60 bg-recessed px-2 py-0.5 text-[10px] font-medium text-muted">
            <span className="h-1.5 w-1.5 animate-pulse rounded-full bg-emerald-500" />
            Live
          </span>
        </CardHeader>
        <CardContent className="space-y-2">
          <div>
            <Label htmlFor="metrics-range">Time range</Label>
            <Select
              id="metrics-range"
              value={range}
              className="max-w-56"
              onChange={(event) => setRange(event.target.value as RangeKey)}
            >
              {RANGES.map((option) => (
                <option key={option.value} value={option.value}>
                  {option.label}
                </option>
              ))}
            </Select>
          </div>
          <p className="text-[11px] text-faint">
            Ranges up to one hour refresh live every five seconds. Longer ranges refresh every
            minute. CPU is a percentage of total host capacity; samples are taken every ~10
            seconds and averaged per bucket.
          </p>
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
          <Card>
            <CardHeader>
              <CardTitle>CPU usage</CardTitle>
              <span className="inline-flex items-center gap-1.5 text-[11px] font-medium text-ink">
                <span className="h-2 w-2 rounded-full" style={{ background: cpuColor }} />
                CPU {latest ? `${latest.cpu.toFixed(1)}%` : "—"}
              </span>
            </CardHeader>
            <CardContent className="pt-3">
              <ResponsiveContainer width="100%" height={180}>
                <AreaChart data={points} margin={{ top: 6, right: 10, bottom: 0, left: -8 }}>
                  <defs>
                    <linearGradient id="fill-container-cpu" x1="0" y1="0" x2="0" y2="1">
                      <stop offset="0%" stopColor={cpuColor} stopOpacity={isLight ? 0.24 : 0.32} />
                      <stop offset="100%" stopColor={cpuColor} stopOpacity={0} />
                    </linearGradient>
                  </defs>
                  <CartesianGrid stroke={gridStroke} strokeDasharray="3 3" vertical={false} />
                  <XAxis
                    dataKey="t"
                    tickFormatter={tickFormatter}
                    tick={axisTick}
                    axisLine={false}
                    tickLine={false}
                    minTickGap={48}
                  />
                  <YAxis
                    domain={[0, cpuMax]}
                    tickFormatter={(value) => `${Math.round(Number(value))}%`}
                    tick={axisTick}
                    axisLine={false}
                    tickLine={false}
                    width={48}
                  />
                  <Tooltip
                    contentStyle={tooltipStyle}
                    labelFormatter={(value) => new Date(Number(value)).toLocaleString()}
                    formatter={(value) => `${Number(value).toFixed(1)}%`}
                  />
                  <Area
                    type="monotone"
                    dataKey="cpu"
                    name="CPU"
                    stroke={cpuColor}
                    strokeWidth={1.75}
                    fill="url(#fill-container-cpu)"
                    dot={false}
                    isAnimationActive={false}
                  />
                </AreaChart>
              </ResponsiveContainer>
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <CardTitle>Memory usage</CardTitle>
              <span className="inline-flex items-center gap-1.5 text-[11px] font-medium text-ink">
                <span className="h-2 w-2 rounded-full" style={{ background: memoryColor }} />
                Memory {latest ? formatBytes(latest.memory) : "—"}
              </span>
            </CardHeader>
            <CardContent className="pt-3">
              <ResponsiveContainer width="100%" height={180}>
                <AreaChart data={points} margin={{ top: 6, right: 10, bottom: 0, left: -8 }}>
                  <defs>
                    <linearGradient id="fill-container-memory" x1="0" y1="0" x2="0" y2="1">
                      <stop offset="0%" stopColor={memoryColor} stopOpacity={isLight ? 0.2 : 0.28} />
                      <stop offset="100%" stopColor={memoryColor} stopOpacity={0} />
                    </linearGradient>
                  </defs>
                  <CartesianGrid stroke={gridStroke} strokeDasharray="3 3" vertical={false} />
                  <XAxis
                    dataKey="t"
                    tickFormatter={tickFormatter}
                    tick={axisTick}
                    axisLine={false}
                    tickLine={false}
                    minTickGap={48}
                  />
                  <YAxis
                    domain={[0, Math.max(memoryLimit, peakMemory * 1.15, 1)]}
                    tickFormatter={(value) => formatBytes(Number(value))}
                    tick={axisTick}
                    axisLine={false}
                    tickLine={false}
                    width={56}
                  />
                  <Tooltip
                    contentStyle={tooltipStyle}
                    labelFormatter={(value) => new Date(Number(value)).toLocaleString()}
                    formatter={(value) => formatBytes(Number(value))}
                  />
                  {memoryLimit > 0 && (
                    <ReferenceLine
                      y={memoryLimit}
                      stroke={isLight ? "#dc2626" : "#f87171"}
                      strokeDasharray="4 4"
                      label={{
                        value: `Limit ${formatBytes(memoryLimit)}`,
                        position: "insideTopRight",
                        fontSize: 10,
                        fill: isLight ? "#dc2626" : "#f87171",
                      }}
                    />
                  )}
                  <Area
                    type="monotone"
                    dataKey="memory"
                    name="Memory"
                    stroke={memoryColor}
                    strokeWidth={1.75}
                    fill="url(#fill-container-memory)"
                    dot={false}
                    isAnimationActive={false}
                  />
                </AreaChart>
              </ResponsiveContainer>
            </CardContent>
          </Card>
        </>
      )}
    </div>
  );
}
