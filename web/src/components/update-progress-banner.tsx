import { useEffect, useRef } from "react";
import { useQuery } from "@tanstack/react-query";
import { Check, Loader2 } from "lucide-react";
import { toast } from "sonner";
import { api } from "@/lib/api";
import { cn } from "@/lib/utils";
import {
  clearUpdateSession,
  UPDATE_STEPS,
  useUpdateState,
} from "@/lib/update";

/**
 * Global update-progress bar, mounted in the shell under the header so an
 * in-flight panel update (download % → install → restart → health check)
 * is visible from every page and survives the panel's own restart reload.
 * Owns the session lifecycle: success reload, failure toast, timeout.
 */
export function UpdateProgressBanner() {
  const { session, progress, unreachable, updatingTo, updatingFrom, stepIndex, percent } =
    useUpdateState();
  const reloading = useRef(false);

  // Watch /version: when the panel comes back on a different version than
  // the session started from, the update landed — reload onto it.
  const versionPoll = useQuery({
    queryKey: ["panel-version", updatingTo],
    queryFn: () => api.get<{ version: string }>("/version"),
    enabled: updatingTo !== null,
    refetchInterval: 3_000,
    retry: 1,
  });

  useEffect(() => {
    if (!updatingTo || reloading.current) return;
    const next = versionPoll.data?.version;
    if (next && updatingFrom && next !== updatingFrom) {
      reloading.current = true;
      clearUpdateSession();
      toast.success(`Updated to ${next}`);
      window.location.reload();
    }
  }, [updatingTo, updatingFrom, versionPoll.data]);

  useEffect(() => {
    if (!updatingTo || progress?.status !== "failed") return;
    toast.error(progress.message ?? "The update failed — the previous version is back.");
    clearUpdateSession();
  }, [updatingTo, progress]);

  // A session that never completes (panel died mid-update, updater wedged)
  // expires instead of pinning the banner forever.
  useEffect(() => {
    if (!session) return;
    const remaining = 15 * 60_000 - (Date.now() - session.startedAt);
    const timer = window.setTimeout(() => {
      clearUpdateSession();
      toast.error(
        "The update did not finish. Check `journalctl -u meghify-update`.",
      );
    }, Math.max(remaining, 0));
    return () => window.clearTimeout(timer);
  }, [session]);

  if (!updatingTo) return null;

  const stepLabel = UPDATE_STEPS[stepIndex]?.label ?? "Updating";
  const detail = unreachable
    ? "Panel is restarting — waiting for it to come back…"
    : (progress?.message ?? `Updating to ${updatingTo}…`);

  return (
    <div className="border-b border-brand/20 bg-brand/8 px-4 py-2.5" role="status">
      <div className="mx-auto flex max-w-6xl flex-wrap items-center gap-x-3 gap-y-1.5">
        <Loader2 className="h-4 w-4 shrink-0 animate-spin text-brand" />
        <span className="text-[12px] font-medium text-ink">
          Updating to <span className="font-mono">{updatingTo}</span>
          <span className="text-muted"> — {stepLabel}</span>
        </span>
        <span className="min-w-0 flex-1 truncate text-[11.5px] text-muted">{detail}</span>
        {percent >= 0 && (
          <span className="font-mono text-[11.5px] font-medium text-ink">{percent}%</span>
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
