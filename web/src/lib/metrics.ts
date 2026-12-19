/**
 * Metrics ranges and polling cadence shared by the Resources page, the
 * dashboard tiles and per-workload Metrics charts.
 *
 * `value` is the range key used by workload metrics APIs (`?range=24h`).
 * `since` is the Go duration used by node metrics APIs (`?since=24h`).
 * Keeping both on one record means every chart offers the same choices and
 * never drifts out of sync with the server's accepted ranges.
 */
export interface MetricsRangeOption {
  value: MetricsRangeValue;
  since: string;
  label: string;
  short: string;
  seconds: number;
}

export type MetricsRangeValue =
  | "5m"
  | "30m"
  | "1h"
  | "6h"
  | "12h"
  | "24h"
  | "7d"
  | "15d"
  | "30d";

export const METRICS_RANGES: readonly MetricsRangeOption[] = [
  { value: "5m", since: "5m", label: "Last 5 minutes", short: "5m", seconds: 300 },
  { value: "30m", since: "30m", label: "Last 30 minutes", short: "30m", seconds: 1_800 },
  { value: "1h", since: "1h", label: "Last hour", short: "1h", seconds: 3_600 },
  { value: "6h", since: "6h", label: "Last 6 hours", short: "6h", seconds: 21_600 },
  { value: "12h", since: "12h", label: "Last 12 hours", short: "12h", seconds: 43_200 },
  { value: "24h", since: "24h", label: "Last 24 hours", short: "24h", seconds: 86_400 },
  { value: "7d", since: "168h", label: "Last 7 days", short: "7d", seconds: 604_800 },
  { value: "15d", since: "360h", label: "Last 15 days", short: "15d", seconds: 1_296_000 },
  { value: "30d", since: "720h", label: "Last 30 days", short: "30d", seconds: 2_592_000 },
];

export function metricsRange(value: string): MetricsRangeOption {
  return (
    METRICS_RANGES.find((range) => range.value === value || range.since === value) ??
    METRICS_RANGES[2]
  );
}

/** The Go duration to send as `?since=` to node metrics endpoints. */
export function rangeSince(value: string): string {
  return metricsRange(value).since;
}

export function rangeSeconds(value: string): number {
  return metricsRange(value).seconds;
}

export function metricsRangeLabel(value: string): string {
  return metricsRange(value).label;
}

/**
 * Long ranges change slowly; polling them every 15s would only re-read data.
 * Live ranges keep the dashboard's 15s cadence.
 */
export function metricsRefetchMs(value: string): number {
  const seconds = rangeSeconds(value);
  if (seconds <= 3_600) return 15_000;
  if (seconds <= 86_400) return 30_000;
  return 5 * 60_000;
}

/** Human text for a poll interval, e.g. `30s` or `5m`. */
export function refetchText(ms: number): string {
  return ms >= 60_000 ? `${Math.round(ms / 60_000)}m` : `${Math.round(ms / 1000)}s`;
}

export function clockTime(t: number): string {
  return new Date(t).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
}

/** Axis formatter that switches precision with the selected range. */
export function axisTimeFormatter(seconds: number): (value: unknown) => string {
  if (seconds <= 3_600) {
    return (value) =>
      new Date(Number(value)).toLocaleTimeString([], {
        hour: "2-digit",
        minute: "2-digit",
        second: "2-digit",
      });
  }
  if (seconds <= 86_400) {
    return (value) =>
      new Date(Number(value)).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
  }
  return (value) =>
    new Date(Number(value)).toLocaleString([], {
      month: "short",
      day: "numeric",
      hour: "2-digit",
    });
}

/** Tooltip label with enough detail for the selected range. */
export function tooltipTimeFormatter(seconds: number): (value: unknown) => string {
  if (seconds <= 86_400) return (value) => new Date(Number(value)).toLocaleString();
  return (value) =>
    new Date(Number(value)).toLocaleString([], {
      month: "short",
      day: "numeric",
      hour: "2-digit",
      minute: "2-digit",
    });
}
