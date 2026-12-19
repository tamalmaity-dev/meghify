import type { ReactNode } from "react";
import { Link } from "@tanstack/react-router";
import { Card, CardContent } from "@/components/ui/card";
import { cn } from "@/lib/utils";

export function usageTone(percent: number): string {
  if (percent >= 92) return "bg-danger";
  if (percent >= 80) return "bg-warn";
  return "bg-brand-solid";
}

/** Thin usage meter used in tiles and container rows. */
export function ProgressBar({
  percent,
  tone,
  color,
  className,
}: {
  percent: number;
  tone?: string;
  color?: string;
  className?: string;
}) {
  return (
    <div className={cn("h-1.5 w-full overflow-hidden rounded-full bg-subtle", className)}>
      <div
        className={cn(
          "h-full rounded-full transition-[width] duration-500",
          color ? undefined : (tone ?? "bg-brand-solid"),
        )}
        style={{
          width: `${Math.min(100, Math.max(0, percent))}%`,
          ...(color ? { background: color } : null),
        }}
      />
    </div>
  );
}

/** Compact live metric tile: icon, label, value, detail and optional meter. */
export function MetricTile({
  icon,
  label,
  value,
  detail,
  percent,
  tone,
}: {
  icon: ReactNode;
  label: string;
  value: string;
  detail: string;
  percent?: number;
  tone?: string;
}) {
  return (
    <Card>
      <CardContent className="pt-4">
        <div className="flex items-center gap-2">
          <div className="flex h-6.5 w-6.5 items-center justify-center rounded-md border border-line/60 bg-recessed text-muted">
            {icon}
          </div>
          <span className="text-[11px] font-semibold uppercase tracking-wider text-muted">
            {label}
          </span>
        </div>
        <div className="mt-3 text-[20px] font-semibold tabular-nums text-ink">{value}</div>
        {percent !== undefined && (
          <ProgressBar
            percent={percent}
            tone={tone ?? usageTone(percent)}
            className="mt-2"
          />
        )}
        <div className={cn("text-[11px] text-faint", percent !== undefined ? "mt-1.5" : "mt-2.5")}>
          {detail}
        </div>
      </CardContent>
    </Card>
  );
}

/**
 * Dashboard summary card. Renders as a button-like link when `to` is set and
 * a plain card otherwise (members do not receive admin-only destinations).
 */
export function StatCard({
  icon,
  label,
  value,
  hint,
  to,
}: {
  icon: ReactNode;
  label: string;
  value: ReactNode;
  hint: string;
  to?: string;
}) {
  const inner = (
    <Card
      className={cn(
        "min-h-28",
        to &&
          "transition-[border-color,transform] hover:-translate-y-px hover:border-brand/45",
      )}
    >
      <CardContent className="pt-4">
        <div className="flex items-center justify-between">
          <div className="flex h-7 w-7 items-center justify-center rounded-lg border border-line/60 bg-recessed text-brand">
            {icon}
          </div>
          <span className="text-[11px] font-semibold uppercase tracking-wider text-muted">
            {label}
          </span>
        </div>
        <div className="mt-3 text-[22px] font-semibold tabular-nums text-ink">{value}</div>
        <div className="mt-1 text-[11px] text-faint">{hint}</div>
      </CardContent>
    </Card>
  );
  return to ? <Link to={to}>{inner}</Link> : inner;
}
