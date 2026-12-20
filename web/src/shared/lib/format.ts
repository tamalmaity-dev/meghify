/**
 * Shared formatting and parsing utilities across features.
 * `formatBytes` and `formatDate` are re-exported from `@/lib/api` so new code
 * can import every formatter from one place.
 */
export { formatBytes, formatDate } from "@/lib/api";

const GIB = 1024 * 1024 * 1024;
const MIB = 1024 * 1024;
const KIB = 1024;

/** Formats a duration in milliseconds as a concise human-readable string. */
export function formatDuration(ms: number): string {
  if (!ms || ms <= 0) return "—";
  if (ms < 1000) return `${Math.round(ms)} ms`;
  if (ms < 60_000) return `${(ms / 1000).toFixed(1)}s`;
  const totalSeconds = Math.round(ms / 1000);
  const minutes = Math.floor(totalSeconds / 60);
  const seconds = totalSeconds % 60;
  return seconds ? `${minutes}m ${seconds}s` : `${minutes}m`;
}

/** Parses human byte sizes such as "512MB", "2 GiB", or "1024k" into bytes. */
export function parseSize(text: string): number | null {
  const match = text
    .trim()
    .toLowerCase()
    .match(/^([0-9]+(?:\.[0-9]+)?)\s*(k|kb|kib|m|mb|mib|g|gb|gib)?$/);
  if (!match) return null;
  const value = parseFloat(match[1]);
  const unit = match[2] ?? "";
  const mult = unit.startsWith("g")
    ? GIB
    : unit.startsWith("m")
      ? MIB
      : unit.startsWith("k")
        ? KIB
        : 1;
  return Math.round(value * mult);
}
