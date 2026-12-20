/** Shared React Query polling intervals (milliseconds) to keep VPS load intentional. */
export const POLL = {
  /** Active deploys, in-flight updates, and live startup logs. */
  fast: 2_000,
  /** Transitional resource states (deploying, restarting). */
  active: 2_500,
  /** Live container usage & system metrics. */
  normal: 15_000,
  /** Background health & summary views. */
  slow: 30_000,
  /** Heavy scans such as Docker disk usage. */
  rare: 15 * 60_000,
} as const;
