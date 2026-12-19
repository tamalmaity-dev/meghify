import type { CSSProperties, ReactNode } from "react";
import { useTheme } from "@/lib/theme";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { cn } from "@/lib/utils";

/** One series swatch shown in a chart card's header. */
export interface LegendItem {
  label: string;
  color: string;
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
}

/**
 * Theme-aware Recharts styling. Kept in one place (previously duplicated in
 * system-metrics, resources and container-metrics) so a chart added anywhere
 * looks native in both light and dark modes.
 */
export function useChartTheme(): ChartTheme {
  const { resolvedTheme } = useTheme();
  const isLight = resolvedTheme === "light";

  return {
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
        },
    axisTick: {
      fontSize: 10,
      fill: isLight ? "rgba(71, 85, 105, 0.85)" : "rgba(161, 161, 170, 0.85)",
    },
    gridStroke: isLight ? "rgba(15, 23, 42, 0.08)" : "rgba(255, 255, 255, 0.08)",
  };
}

/** Inline swatch legend for a chart header. */
export function ChartLegend({ items }: { items: LegendItem[] }) {
  return (
    <span className="flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] text-muted">
      {items.map((item) => (
        <span key={item.label} className="flex items-center gap-1.5">
          <span className="h-2 w-2 rounded-full" style={{ background: item.color }} />
          {item.label}
        </span>
      ))}
    </span>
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
  footer,
  children,
  className,
  contentClassName,
}: {
  title: ReactNode;
  icon?: ReactNode;
  legend?: LegendItem[];
  meta?: ReactNode;
  footer?: ReactNode;
  children: ReactNode;
  className?: string;
  contentClassName?: string;
}) {
  return (
    <Card className={className}>
      <CardHeader>
        <CardTitle>
          <span className="inline-flex items-center gap-2">
            {icon}
            {title}
          </span>
        </CardTitle>
        {legend && legend.length > 0 ? (
          <ChartLegend items={legend} />
        ) : meta ? (
          <span className="text-[11px] text-faint">{meta}</span>
        ) : null}
      </CardHeader>
      <CardContent className={cn("pt-3", contentClassName)}>
        {children}
        {footer}
      </CardContent>
    </Card>
  );
}
