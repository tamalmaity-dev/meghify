import { useEffect, useState } from "react";
import { useQuery, type QueryClient } from "@tanstack/react-query";
import { api } from "@/lib/api";
import type { UpdateProgress, UpdateStatus } from "@/lib/types";

/**
 * Shared update-check + update-session state.
 *
 * The check itself is cached server-side for an hour (GitHub budget), so
 * polling it from the shell, the dashboard and Settings at once costs one
 * request per tab per interval — React Query dedupes them into one.
 *
 * An update *session* (started from the panel) is persisted in
 * localStorage so the progress view survives navigation. Completion is
 * detected by the running version *equalling the target version* — never
 * by "version changed" — and the UI never auto-reloads: a finished update
 * shows a dismissible success banner with a manual Refresh button. (The
 * previous auto-reload-on-any-version-change looped forever while the CLI
 * progress file still said "healthcheck": every reload re-derived the
 * session from the active progress snapshot and reloaded again.)
 */

export function useUpdateCheck() {
  return useQuery({
    queryKey: ["update-check"],
    queryFn: () => api.get<UpdateStatus>("/update/check"),
    staleTime: 5 * 60_000,
    refetchInterval: 5 * 60_000,
    refetchOnWindowFocus: true,
    retry: false,
  });
}

export async function refreshUpdateCheck(client: QueryClient) {
  const status = await api.get<UpdateStatus>("/update/check?force=1");
  client.setQueryData(["update-check"], status);
  return status;
}

export function normVersion(v: string | undefined | null): string {
  return (v ?? "").trim().replace(/^v/i, "");
}

const SESSION_KEY = "meghify.update-session";
const COMPLETED_KEY = "meghify.update-completed";
const SESSION_EVENT = "meghify-update-session";
const SESSION_TTL_MS = 5 * 60_000;

export interface UpdateSession {
  to: string;
  from: string;
  startedAt: number;
}

export function readUpdateSession(): UpdateSession | null {
  try {
    const raw = window.localStorage.getItem(SESSION_KEY);
    if (!raw) return null;
    const parsed = JSON.parse(raw) as Partial<UpdateSession>;
    if (typeof parsed.to !== "string" || typeof parsed.startedAt !== "number") return null;
    return { to: parsed.to, from: parsed.from ?? "", startedAt: parsed.startedAt };
  } catch {
    return null;
  }
}

function dispatchSessionChanged() {
  window.dispatchEvent(new Event(SESSION_EVENT));
}

export function beginUpdateSession(to: string, from: string) {
  try {
    window.localStorage.setItem(
      SESSION_KEY,
      JSON.stringify({ to, from, startedAt: Date.now() } satisfies UpdateSession),
    );
  } catch {
    // Private mode etc.: the in-page state still updates via the event.
  }
  dispatchSessionChanged();
}

export function clearUpdateSession() {
  try {
    window.localStorage.removeItem(SESSION_KEY);
  } catch {
    // ignore
  }
  dispatchSessionChanged();
}

export function readCompletedMarker(): string | null {
  try {
    return window.localStorage.getItem(COMPLETED_KEY);
  } catch {
    return null;
  }
}

export function setCompletedMarker(version: string) {
  try {
    window.localStorage.setItem(COMPLETED_KEY, version);
  } catch {
    // ignore
  }
  dispatchSessionChanged();
}

/**
 * Resets a wedged update attempt end to end: the server snapshot, transcript
 * and apply lockout (POST /update/reset), then the local session. Clearing
 * only browser storage left the stale progress file re-deriving the stalled
 * banner and retry hitting the lockout.
 */
export async function resetUpdateStatus() {
  try {
    await api.post("/update/reset");
  } catch {
    // Panel may be mid-restart; the local clear still applies.
  }
  clearUpdateSession();
}

export function clearCompletedMarker() {
  try {
    window.localStorage.removeItem(COMPLETED_KEY);
  } catch {
    // ignore
  }
  dispatchSessionChanged();
}

export function useUpdateSession(): UpdateSession | null {
  const [session, setSession] = useState<UpdateSession | null>(() => readUpdateSession());
  useEffect(() => {
    const sync = () => setSession(readUpdateSession());
    window.addEventListener("storage", sync);
    window.addEventListener(SESSION_EVENT, sync);
    return () => {
      window.removeEventListener("storage", sync);
      window.removeEventListener(SESSION_EVENT, sync);
    };
  }, []);
  return session;
}

function useCompletedMarker(): string | null {
  const [marker, setMarker] = useState<string | null>(() => readCompletedMarker());
  useEffect(() => {
    const sync = () => setMarker(readCompletedMarker());
    window.addEventListener("storage", sync);
    window.addEventListener(SESSION_EVENT, sync);
    return () => {
      window.removeEventListener("storage", sync);
      window.removeEventListener(SESSION_EVENT, sync);
    };
  }, []);
  return marker;
}

/** The four phases shown while `meghify update` runs. */
export const UPDATE_STEPS = [
  { key: "downloading", label: "Downloading" },
  { key: "installing", label: "Installing" },
  { key: "restarting", label: "Restarting" },
  { key: "finishing", label: "Finishing" },
] as const;

export function updateStepIndex(status: string | undefined): number {
  switch (status) {
    case "downloading":
      return 0;
    case "extracting":
    case "installing":
    case "building":
      return 1;
    case "restarting":
      return 2;
    case "healthcheck":
    case "done":
      return 3;
    default:
      return 0;
  }
}

const ACTIVE_STATUSES = new Set([
  "downloading",
  "extracting",
  "installing",
  "building",
  "restarting",
  "healthcheck",
]);

/**
 * Polls the CLI updater's progress snapshot. Fast (1.5s) while a
 * panel-started session is active; otherwise a slow 30s watch so an
 * update started from a shell (`meghify update`) shows up here too. The
 * endpoint just reads a small status file, so the idle poll is cheap.
 */
export function useUpdateProgress(active: boolean) {
  return useQuery({
    queryKey: ["update-status"],
    queryFn: () => api.get<UpdateProgress>("/update/status"),
    refetchInterval: active ? 1_500 : 30_000,
    retry: false,
  });
}

/**
 * Polls the updater transcript (the CLI's captured output) for the terminal
 * shown under the progress bar. Fast while an update is in flight, slow
 * otherwise so a shell-started `meghify update` is still picked up.
 */
export function useUpdateLog(active: boolean) {
  return useQuery({
    queryKey: ["update-log"],
    queryFn: () => api.get<{ log: string }>("/update/log"),
    refetchInterval: active ? 1_500 : 30_000,
    retry: false,
  });
}

export interface UpdateState {
  session: UpdateSession | null;
  /** Non-stale progress snapshot, or null when idle/stale. */
  progress: UpdateProgress | null;
  /** A panel-started update is in flight but the panel isn't answering. */
  unreachable: boolean;
  /** Target version while an update is genuinely in flight; null once done/failed. */
  updatingTo: string | null;
  updatingFrom: string | null;
  /** The version the panel is now running after a completed update. */
  completedTo: string | null;
  /** Terminal failure snapshot while it's fresh. */
  failed: UpdateProgress | null;
  /** True when the download hasn't reported progress for > 2 minutes. */
  stalled: boolean;
  stepIndex: number;
  /** 0-100, or -1 when unknown. */
  percent: number;
}

export function useUpdateState(): UpdateState {
  const session = useUpdateSession();
  const marker = useCompletedMarker();
  const progressQuery = useUpdateProgress(session !== null);
  const raw = progressQuery.data;
  const progress = raw && !raw.stale ? raw : null;
  const cliActive = !!progress && ACTIVE_STATUSES.has(progress.status);
  // A forgotten session (tab closed mid-restart, then reopened much later)
  // must not pin the banner forever; a live CLI update keeps it valid.
  const validSession =
    session && (cliActive || Date.now() - session.startedAt <= SESSION_TTL_MS)
      ? session
      : null;
  const candidateTo = validSession?.to ?? (cliActive ? progress?.toVersion ?? null : null);
  const candidateFrom = validSession?.from ?? progress?.fromVersion ?? null;

  // Poll the running version while an update is in flight (or while a
  // completion marker is showing) so completion is detected by equality
  // with the target — this is the signal that terminates the state.
  const versionQuery = useQuery({
    queryKey: ["panel-version", candidateTo ?? marker],
    queryFn: () => api.get<{ version: string }>("/version"),
    enabled: candidateTo !== null || marker !== null,
    refetchInterval: 3_000,
    retry: 1,
  });
  const polledVersion = versionQuery.data?.version ?? null;

  const completedRaw =
    candidateTo && polledVersion && normVersion(polledVersion) === normVersion(candidateTo)
      ? candidateTo
      : marker && (!polledVersion || normVersion(polledVersion) === normVersion(marker))
        ? marker
        : null;
  // Once this tab already auto-reloaded into the new version, the completion
  // banner must not re-derive from the surviving completion marker — that
  // pinned it forever (Refresh only cleared the marker, the effect re-set
  // it from the still-matching version poll on reload).
  let completedTo = completedRaw;
  if (completedRaw) {
    try {
      if (window.sessionStorage.getItem(`meghify.update-autorefresh.${completedRaw}`)) {
        completedTo = null;
      }
    } catch {
      // ignore
    }
  }

  const failed = progress?.status === "failed" ? progress : null;
  const updatingTo = completedTo || failed ? null : candidateTo;
  const unreachable = progressQuery.isError && validSession !== null && !completedTo;

  return {
    session: validSession,
    progress,
    unreachable,
    updatingTo,
    updatingFrom: candidateFrom,
    completedTo,
    failed,
    stalled: Boolean(progress?.stalled),
    stepIndex: unreachable ? 2 : updateStepIndex(progress?.status),
    percent: progress && progress.percent >= 0 ? progress.percent : -1,
  };
}
