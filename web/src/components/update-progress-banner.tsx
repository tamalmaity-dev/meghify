import { useEffect, useRef, useState } from "react";
import { Check, CheckCircle2, Loader2, TriangleAlert, X } from "lucide-react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";
import {
  clearCompletedMarker,
  clearUpdateSession,
  resetUpdateStatus,
  UPDATE_STEPS,
  useUpdateState,
} from "@/lib/update";

const FAILED_DISMISSED_KEY = "meghify.update-failed-dismissed";

/**
 * Global update banner, mounted in the shell under the header so an
 * in-flight panel update (download % → install → restart → health check)
 * is visible from every page and survives the panel's own restart.
 *
 * Completion is detected by the running version equalling the target —
 * the banner then reloads into the new interface exactly once (guarded
 * per version per tab, so a stale snapshot can never loop reloads; the
 * old unconditional reload-on-version-change looped forever while the
 * CLI progress file still reported an in-flight phase). A manual Refresh
 * button stays as a fallback.
 */
export function UpdateProgressBanner() {
  const { session, progress, unreachable, updatingTo, completedTo, failed, stalled, stepIndex, percent } =
    useUpdateState();
  const settledFor = useRef<string | null>(null);
  const [failedDismissed, setFailedDismissed] = useState<string>(() => {
    try {
      return window.localStorage.getItem(FAILED_DISMISSED_KEY) ?? "";
    } catch {
      return "";
    }
  });

  // Completion transition (once per target version): drop the session, then
  // reload into the new interface automatically — once per version per tab
  // (sessionStorage guard, checked in useUpdateState so the banner is
  // suppressed after that reload instead of re-deriving forever). No
  // cleanup on the timer: the completion state flips to suppressed after
  // the flag is set, which must not cancel the pending reload.
  useEffect(() => {
    if (!completedTo || settledFor.current === completedTo) return;
    settledFor.current = completedTo;
    clearUpdateSession();
    const key = `meghify.update-autorefresh.${completedTo}`;
    try {
      if (window.sessionStorage.getItem(key)) return;
      window.sessionStorage.setItem(key, "1");
    } catch {
      return;
    }
    window.setTimeout(() => window.location.reload(), 1500);
  }, [completedTo]);

  // Failure transition (once per failure snapshot): notify, drop session.
  // The error banner itself stays until dismissed or the snapshot stales.
  useEffect(() => {
    if (!failed) return;
    const key = `failed:${failed.updatedAt ?? ""}`;
    if (settledFor.current === key) return;
    settledFor.current = key;
    toast.error(failed.message ?? "The update failed — the previous version is back.");
    clearUpdateSession();
  }, [failed]);

  // A session that never completes (panel died mid-update, updater wedged)
  // expires instead of pinning the banner forever.
  useEffect(() => {
    if (!session) return;
    const remaining = 5 * 60_000 - (Date.now() - session.startedAt);
    const timer = window.setTimeout(() => {
      clearUpdateSession();
      toast.error("The update did not finish. Check `journalctl -u meghify-update` or retry from Settings → Updates.");
    }, Math.max(remaining, 0));
    return () => window.clearTimeout(timer);
  }, [session]);

  if (completedTo) {
    return (
      <div className="border-b border-ok/30 bg-ok/10 px-4 py-2.5" role="status">
        <div className="mx-auto flex max-w-6xl flex-wrap items-center gap-x-3 gap-y-1.5">
          <CheckCircle2 className="h-4 w-4 shrink-0 text-ok" />
          <span className="text-[12px] font-medium text-ink">
            Updated to <span className="font-mono">{completedTo}</span>
            <span className="text-muted"> — refresh the page to load the new interface.</span>
          </span>
          <span className="flex-1" />
          <Button
            variant="primary"
            size="sm"
            onClick={() => {
              clearCompletedMarker();
              window.location.reload();
            }}
          >
            Refresh page
          </Button>
          <Button
            variant="ghost"
            size="icon"
            title="Dismiss"
            aria-label="Dismiss update completion notice"
            onClick={() => clearCompletedMarker()}
            className="h-6 w-6"
          >
            <X className="h-3.5 w-3.5" />
          </Button>
        </div>
      </div>
    );
  }

  if (failed && failedDismissed !== (failed.updatedAt ?? "")) {
    return (
      <div className="border-b border-danger/30 bg-danger/10 px-4 py-2.5" role="alert">
        <div className="mx-auto flex max-w-6xl flex-wrap items-center gap-x-3 gap-y-1.5">
          <TriangleAlert className="h-4 w-4 shrink-0 text-danger" />
          <span className="min-w-0 flex-1 truncate text-[12px] text-ink">
            {failed.message ?? "The update failed — the previous version is back."}
          </span>
          <Button
            variant="ghost"
            size="icon"
            title="Dismiss"
            aria-label="Dismiss update failure notice"
            className="h-6 w-6"
            onClick={() => {
              const key = failed.updatedAt ?? "";
              try {
                window.localStorage.setItem(FAILED_DISMISSED_KEY, key);
              } catch {
                // ignore
              }
              setFailedDismissed(key);
            }}
          >
            <X className="h-3.5 w-3.5" />
          </Button>
        </div>
      </div>
    );
  }

  if (!updatingTo) return null;

  const stepLabel = UPDATE_STEPS[stepIndex]?.label ?? "Updating";
  const detail = unreachable
    ? "Panel is restarting — waiting for it to come back…"
    : (progress?.message ?? `Updating to ${updatingTo}…`);

  return (
    <div
      className={cn(
        "border-b px-4 py-2.5",
        stalled ? "border-warn/30 bg-warn/10" : "border-brand/20 bg-brand/8",
      )}
      role="status"
    >
      <div className="mx-auto flex max-w-6xl flex-wrap items-center gap-x-3 gap-y-1.5">
        {stalled ? (
          <TriangleAlert className="h-4 w-4 shrink-0 text-warn" />
        ) : (
          <Loader2 className="h-4 w-4 shrink-0 animate-spin text-brand" />
        )}
        <span className="text-[12px] font-medium text-ink">
          {stalled ? (
            <>
              Update to <span className="font-mono">{updatingTo}</span> stalled
            </>
          ) : (
            <>
              Updating to <span className="font-mono">{updatingTo}</span>
              <span className="text-muted"> — {stepLabel}</span>
            </>
          )}
        </span>
        <span className="min-w-0 flex-1 truncate text-[11.5px] text-muted">{detail}</span>
        {percent >= 0 && !stalled && (
          <span className="font-mono text-[11.5px] font-medium tabular-nums text-ink">{percent}%</span>
        )}
        {stalled && (
          <Button
            variant="neutral"
            size="sm"
            onClick={() => void resetUpdateStatus()}
            className="h-6 px-2 text-[11px]"
          >
            Dismiss
          </Button>
        )}
      </div>
      <div className="mx-auto mt-2 flex max-w-6xl items-center gap-3">
        <div
          className="h-1.5 flex-1 overflow-hidden rounded-full bg-black/15 dark:bg-white/10"
          role="progressbar"
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={percent >= 0 ? percent : undefined}
          aria-label="Update progress"
        >
          <div
            className={cn(
              "h-full rounded-full bg-brand-solid transition-all duration-700 ease-out",
              percent < 0 && "w-1/3 animate-pulse",
            )}
            style={percent >= 0 ? { width: `${percent}%` } : undefined}
          />
        </div>
        <ol className="flex shrink-0 items-center gap-2.5 text-[10px]">
          {UPDATE_STEPS.map((step, index) => (
            <li
              key={step.key}
              className={cn(
                "flex items-center gap-1",
                index < stepIndex ? "text-ok" : index === stepIndex ? "font-medium text-ink" : "text-faint",
              )}
            >
              {index < stepIndex ? (
                <Check className="h-3 w-3" />
              ) : index === stepIndex ? (
                <Loader2 className="h-3 w-3 animate-spin text-brand" />
              ) : (
                <span className="h-3 w-3 rounded-full border border-current" />
              )}
              <span className="hidden sm:inline">{step.label}</span>
            </li>
          ))}
        </ol>
      </div>
    </div>
  );
}
