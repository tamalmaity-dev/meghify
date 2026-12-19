import { useId, useMemo, type CSSProperties, type ReactNode } from "react";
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
import { Activity, AlertCircle } from "lucide-react";
import { useTheme } from "@/lib/theme";
import { axisTimeFormatter, tooltipTimeFormatter } from "@/lib/metrics";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { cn } from "@/lib/utils";

/** One series swatch shown in a chart card's header. */
export interface LegendItem {
  label: string;
  color: string;
  /** Optional secondary value (e.g. peak or average) shown dimmed next to label. */
  meta?: string;
}

export interface ChartTheme {
  isLight: boolean;
  /** Shared series palette so CPU/memory/disk/network read the same on every chart. */
  cpu: string;
  memory: string;
  disk: string;
  rx: string;
  tx: string;
  danger: string;
  tooltipStyle: CSSProperties;
  axisTick: { fontSize: number; fill: string };
  gridStroke: string;
  cursorStroke: string;
}

/**
 * Memoized, theme-aware Recharts styling. Returns a stable object reference
 * until the active theme changes, avoiding unnecessary chart re-renders.
 */
export function useChartTheme(): ChartTheme {
  const { resolvedTheme } = useTheme();
  const isLight = resolvedTheme === "light";

  return useMemo(
    () => ({
      isLight,
      cpu: isLight ? "#7c3aed" : "#a78bfa",
      memory: isLight ? "#059669" : "#34d399",
      disk: isLight ? "#0284c7" : "#38bdf8",
      rx: isLight ? "#0284c7" : "#38bdf8",
      tx: isLight ? "#d97706" : "#fbbf24",
      danger: isLight ? "#dc2626" : "#f87171",
      tooltipStyle: isLight
        ? {
            background: "rgba(255, 255, 255, 0.96)",
            border: "1px solid rgba(15, 23, 42, 0.12)",
            borderRadius: 10,
            color: "#18181b",
            fontSize: 12,
            padding: "8px 12px",
            boxShadow: "0 10px 26px rgba(15, 23, 42, 0.12)",
            backdropFilter: "blur(8px)",
          }
        : {
            background: "rgba(22, 22, 28, 0.94)",
            border: "1px solid rgba(255, 255, 255, 0.12)",
            borderRadius: 10,
            color: "#f4f4f5",
            fontSize: 12,
            padding: "8px 12px",
            boxShadow: "0 12px 28px rgba(0, 0, 0, 0.48)",
            backdropFilter: "blur(8px)",
          },
      axisTick: {
        fontSize: 10.5,
        fill: isLight ? "rgba(71, 85, 105, 0.88)" : "rgba(161, 161, 170, 0.85)",
      },
      gridStroke: isLight ? "rgba(15, 23, 42, 0.08)" : "rgba(255, 255, 255, 0.07)",
      cursorStroke: isLight ? "rgba(15, 23, 42, 0.22)" : "rgba(255, 255, 255, 0.22)",
    }),
    [isLight],
  );
}

/** Inline swatch legend for a chart header. */
export function ChartLegend({ items }: { items: LegendItem[] }) {
  return (
    <span className="flex flex-wrap items-center gap-x-3.5 gap-y-1 text-[11.5px] text-muted">
      {items.map((item) => (
        <span key={item.label} className="inline-flex items-center gap-1.5">
          <span
            className="h-2 w-2 shrink-0 rounded-full ring-2 ring-current/10"
            style={{ background: item.color }}
          />
          <span className="tabular-nums font-medium text-ink/90">{item.label}</span>
          {item.meta ? (
            <span className="tabular-nums text-[10.5px] text-faint">{item.meta}</span>
          ) : null}
        </span>
      ))}
    </span>
  );
}

/** Consistent custom tooltip for all trend charts with crisp tabular alignment. */
export function ChartTooltip({
  active,
  payload,
  label,
  labelFormatter,
  valueFormatter,
}: {
  active?: boolean;
  payload?: Array<{
    name?: string;
    value?: number | string;
    color?: string;
    dataKey?: string;
  }>;
  label?: unknown;
  labelFormatter?: (value: unknown) => string;
  valueFormatter?: (value: number, name: string) => string;
}) {
  if (!active || !payload || payload.length === 0) return null;

  const formattedLabel = labelFormatter ? labelFormatter(label) : String(label ?? "");

  return (
    <div className="min-w-[148px] rounded-xl border border-line/85 bg-base/95 px-3 py-2 shadow-[var(--shadow-dropdown)] backdrop-blur-md">
      {formattedLabel && (
        <div className="mb-1.5 border-b border-line/50 pb-1 text-[10.5px] font-medium text-faint tabular-nums">
          {formattedLabel}
        </div>
      )}
      <div className="space-y-1">
        {payload.map((entry, idx) => {
          const name = entry.name ?? String(entry.dataKey ?? idx);
          const numeric = Number(entry.value ?? 0);
          const formattedValue = valueFormatter ? valueFormatter(numeric, name) : String(entry.value ?? "");
          return (
            <div key={String(entry.dataKey ?? idx)} className="flex items-center justify-between gap-4 text-[11.5px]">
              <span className="flex items-center gap-1.5 text-muted">
                <span
                  className="h-2 w-2 shrink-0 rounded-full"
                  style={{ background: entry.color }}
                />
                {name}
              </span>
              <span className="font-mono text-[11.5px] font-medium tabular-nums text-ink">
                {formattedValue}
              </span>
            </div>
          );
        })}
      </div>
    </div>
  );
}

/** Consistent empty/loading/error panel inside a chart card. */
export function ChartEmptyState({
  message,
  variant = "empty",
  className,
}: {
  message: ReactNode;
  variant?: "empty" | "loading" | "error";
  className?: string;
}) {
  return (
    <div
      className={cn(
        "flex min-h-[150px] flex-col items-center justify-center gap-2 rounded-lg border border-dashed border-line/65 bg-recessed/25 px-4 py-6 text-center",
        className,
      )}
    >
      {variant === "error" ? (
        <AlertCircle className="h-4.5 w-4.5 text-danger/80" />
      ) : (
        <Activity
          className={cn(
            "h-4.5 w-4.5 text-faint",
            variant === "loading" && "animate-pulse text-brand",
          )}
        />
      )}
      <p className={cn("max-w-sm text-[12px] leading-relaxed", variant === "error" ? "text-danger" : "text-muted")}>
        {message}
      </p>
    </div>
  );
}

/**
 * Card shell for every trend chart: title, optional legend/meta and the chart
 * body with consistent padding. Pages provide the data and axes.
 */
export function ChartCard({
  title,
  icon,
  legend,
  meta,
  action,
  footer,
  children,
  className,
  contentClassName,
}: {
  title: ReactNode;
  icon?: ReactNode;
  legend?: LegendItem[];
  meta?: ReactNode;
  action?: ReactNode;
  footer?: ReactNode;
  children: ReactNode;
  className?: string;
  contentClassName?: string;
}) {
  return (
    <Card className={cn("overflow-hidden", className)}>
      <CardHeader className="flex-wrap gap-y-2">
        <CardTitle>
          <span className="inline-flex items-center gap-2">
            {icon}
            {title}
          </span>
        </CardTitle>
        <div className="flex flex-wrap items-center gap-3">
          {legend && legend.length > 0 ? (
            <ChartLegend items={legend} />
          ) : meta ? (
            <span className="text-[11px] text-faint tabular-nums">{meta}</span>
          ) : null}
          {action}
        </div>
      </CardHeader>
      <CardContent className={cn("pt-3.5", contentClassName)}>
        {children}
        {footer}
      </CardContent>
    </Card>
  );
}

export interface AreaSeriesConfig {
  dataKey: string;
  name: string;
  color: string;
  fillOpacity?: number;
  strokeWidth?: number;
}

/**
 * Optimized reusable area trend chart with unique SVG gradient IDs (`useId`),
 * range-aware axis/tooltip formatters, active hover dot, and optional limit
 * reference line.
 */
export function AreaTrendChart<T extends { t: number }>({
  data,
  series,
  height = 176,
  seconds = 3_600,
  yDomain,
  yTicks,
  yWidth = 48,
  yTickFormatter,
  valueFormatter,
  minTickGap = 52,
  referenceLine,
  margin,
}: {
  data: T[];
  series: AreaSeriesConfig[];
  height?: number;
  seconds?: number;
  yDomain?: [number, number];
  yTicks?: number[];
  yWidth?: number;
  yTickFormatter?: (value: unknown) => string;
  valueFormatter: (value: number, name: string) => string;
  minTickGap?: number;
  referenceLine?: { y: number; label: string; color: string };
  margin?: { top?: number; right?: number; bottom?: number; left?: number };
}) {
  const theme = useChartTheme();
  const gradientPrefix = useId().replace(/:/g, "");

  const xFormatter = useMemo(() => axisTimeFormatter(seconds), [seconds]);
  const tooltipLabelFmt = useMemo(() => tooltipTimeFormatter(seconds), [seconds]);

  return (
    <ResponsiveContainer width="100%" height={height}>
      <AreaChart
        data={data}
        margin={{
          top: margin?.top ?? 8,
          right: margin?.right ?? 10,
          bottom: margin?.bottom ?? 0,
          left: margin?.left ?? -10,
        }}
      >
        <defs>
          {series.map((s) => {
            const topOpacity = s.fillOpacity ?? (theme.isLight ? 0.22 : 0.3);
            return (
              <linearGradient
                key={s.dataKey}
                id={`${gradientPrefix}-${s.dataKey}`}
                x1="0"
                y1="0"
                x2="0"
                y2="1"
              >
                <stop offset="0%" stopColor={s.color} stopOpacity={topOpacity} />
                <stop offset="100%" stopColor={s.color} stopOpacity={0} />
              </linearGradient>
            );
          })}
        </defs>
        <CartesianGrid stroke={theme.gridStroke} strokeDasharray="3 3" vertical={false} />
        <XAxis
          dataKey="t"
          tickFormatter={xFormatter}
          tick={theme.axisTick}
          axisLine={false}
          tickLine={false}
          minTickGap={minTickGap}
          dy={4}
        />
        <YAxis
          domain={yDomain}
          ticks={yTicks}
          tickFormatter={yTickFormatter}
          tick={theme.axisTick}
          axisLine={false}
          tickLine={false}
          width={yWidth}
        />
        <Tooltip
          cursor={{ stroke: theme.cursorStroke, strokeWidth: 1, strokeDasharray: "3 3" }}
          content={
            <ChartTooltip
              labelFormatter={tooltipLabelFmt}
              valueFormatter={valueFormatter}
            />
          }
        />
        {referenceLine && (
          <ReferenceLine
            y={referenceLine.y}
            stroke={referenceLine.color}
            strokeDasharray="4 4"
            strokeOpacity={0.85}
            label={{
              value: referenceLine.label,
              position: "insideTopRight",
              fontSize: 10,
              fontWeight: 500,
              fill: referenceLine.color,
            }}
          />
        )}
        {series.map((s) => (
          <Area
            key={s.dataKey}
            type="monotone"
            dataKey={s.dataKey}
            name={s.name}
            stroke={s.color}
            strokeWidth={s.strokeWidth ?? 1.85}
            fill={`url(#${gradientPrefix}-${s.dataKey})`}
            dot={false}
            activeDot={{ r: 3.5, strokeWidth: 2, stroke: theme.isLight ? "#fff" : "#18181f", fill: s.color }}
            isAnimationActive={false}
          />
        ))}
      </AreaChart>
    </ResponsiveContainer>
  );
}
