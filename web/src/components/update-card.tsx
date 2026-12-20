import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ArrowRight,
  ArrowUpCircle,
  Check,
  CheckCircle2,
  Copy,
  ExternalLink,
  Loader2,
  RefreshCw,
  TriangleAlert,
} from "lucide-react";
import { toast } from "sonner";
import { api, ApiError, formatDate } from "@/lib/api";
import { Badge, LiveIndicator } from "@/components/ui/badge";
import { Link } from "@/components/ui/link";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { ConfirmDialog } from "@/components/ui/modal";
import { cn, copyToClipboard } from "@/lib/utils";
import {
  beginUpdateSession,
  resetUpdateStatus,
  normVersion,
  refreshUpdateCheck,
  UPDATE_STEPS,
  useUpdateCheck,
  useUpdateLog,
  useUpdateState,
} from "@/lib/update";

async function copyCommand() {
  if (await copyToClipboard("meghify update")) {
    toast.success("Update command copied");
  } else {
    toast.error("Clipboard is unavailable. Run `meghify update` from a shell.");
  }
}

interface ApplyResponse {
  status: string;
  from: string;
  to: string;
  message: string;
}

interface ChangelogResponse {
  tag?: string;
  name?: string;
  publishedAt?: string;
  url?: string;
  body?: string;
  error?: string;
}

/** Inline markdown-lite: **bold**, `code`, and [text](url) links. */
function renderInline(text: string, keyPrefix: string): ReactNode[] {
  const parts = text.split(/(\*\*[^*]+\*\*|`[^`]+`|\[[^\]]+\]\([^)\s]+\))/g);
  return parts.map((part, index) => {
    const key = `${keyPrefix}-${index}`;
    if (part.startsWith("**") && part.endsWith("**") && part.length > 4) {
      return (
        <strong key={key} className="font-semibold text-ink">
          {part.slice(2, -2)}
        </strong>
      );
    }
    if (part.startsWith("`") && part.endsWith("`") && part.length > 2) {
      return (
        <code key={key} className="rounded bg-recessed px-1 py-0.5 font-mono text-[11px] text-ink">
          {part.slice(1, -1)}
        </code>
      );
    }
    const link = /^\[([^\]]+)\]\(([^)\s]+)\)$/.exec(part);
    if (link) {
      return (
        <Link
          key={key}
          href={link[2]}
          target="_blank"
          rel="noreferrer"
          className="font-medium text-brand hover:underline"
        >
          {link[1]}
        </Link>
      );
    }
    return <span key={key}>{part}</span>;
  });
}

function ChangelogBody({ body }: { body: string }) {
  const lines = body.split("\n");
  return (
    <div className="space-y-1 text-[12px] leading-relaxed text-muted">
      {lines.map((raw, index) => {
        const line = raw.trimEnd();
        if (line.startsWith("### ")) {
          return (
            <h4 key={index} className="pt-2 text-[12.5px] font-semibold text-ink">
              {renderInline(line.slice(4), `h-${index}`)}
            </h4>
          );
        }
        if (line.startsWith("## ") || line.startsWith("# ")) {
          const level = line.startsWith("## ") ? 3 : 2;
          const content = renderInline(line.slice(level === 3 ? 3 : 2), `h-${index}`);
          return level === 3 ? (
            <h3 key={index} className="pt-2.5 text-[13px] font-semibold text-ink">
              {content}
            </h3>
          ) : (
            <h3 key={index} className="pt-2.5 text-[13.5px] font-semibold text-ink">
              {content}
            </h3>
          );
        }
        if (line.startsWith("- ") || line.startsWith("* ")) {
          return (
            <p key={index} className="pl-4 -indent-3">
              <span className="text-faint">• </span>
              {renderInline(line.slice(2), `li-${index}`)}
            </p>
          );
        }
        if (line.trim() === "") {
          return <div key={index} className="h-1.5" />;
        }
        return <p key={index}>{renderInline(line, `p-${index}`)}</p>;
      })}
    </div>
  );
}

/**
 * "What's new" — the latest GitHub release's notes, served through the
 * panel's cached changelog endpoint so browsing here costs no extra
 * GitHub budget.
 */
export function WhatsNewCard() {
  const queryClient = useQueryClient();
  const [refreshing, setRefreshing] = useState(false);
  const changelog = useQuery({
    queryKey: ["update-changelog"],
    queryFn: () => api.get<ChangelogResponse>("/update/changelog"),
    staleTime: 30 * 60_000,
    retry: false,
  });

  const refresh = async () => {
    setRefreshing(true);
    try {
      const data = await api.get<ChangelogResponse>("/update/changelog?force=1");
      queryClient.setQueryData(["update-changelog"], data);
    } catch {
      toast.error("Could not refresh the release notes.");
    } finally {
      setRefreshing(false);
    }
  };

  const data = changelog.data;
  const body = data?.body?.trim() ?? "";

  return (
    <Card>
      <CardHeader>
        <CardTitle>What's new{data?.tag ? ` in ${data.tag}` : ""}</CardTitle>
        <div className="flex items-center gap-2">
          {data?.publishedAt && (
            <span className="text-[11px] text-faint">Published {formatDate(data.publishedAt)}</span>
          )}
          <Button
            variant="ghost"
            size="icon"
            title="Refresh release notes"
            onClick={() => void refresh()}
            disabled={refreshing}
          >
            <RefreshCw className={refreshing ? "h-3.5 w-3.5 animate-spin" : "h-3.5 w-3.5"} />
          </Button>
        </div>
      </CardHeader>
      <CardContent>
        {changelog.isLoading ? (
          <p className="text-[12px] text-muted">Loading release notes…</p>
        ) : data?.error || changelog.isError ? (
          <p className="text-[12px] text-muted">
            Couldn't load the release notes right now.{" "}
            {data?.url && (
              <Link
                href={data.url}
                target="_blank"
                rel="noreferrer"
                className="inline-flex items-center gap-1 font-medium text-brand hover:underline"
              >
                Read them on GitHub <ExternalLink className="h-3 w-3" />
              </Link>
            )}
          </p>
        ) : body ? (
          <ChangelogBody body={body} />
        ) : (
          <p className="text-[12px] text-muted">
            No notes were published for this release.{" "}
            {data?.url && (
              <Link
                href={data.url}
                target="_blank"
                rel="noreferrer"
                className="inline-flex items-center gap-1 font-medium text-brand hover:underline"
              >
                Read the release on GitHub <ExternalLink className="h-3 w-3" />
              </Link>
            )}
          </p>
        )}
      </CardContent>
    </Card>
  );
}

/**
 * Terminal-style transcript of the updater: the GitHub binary download, its
 * size, extraction and install steps, captured from the CLI's output.
 */
function UpdateTerminal({ log }: { log: string }) {
  const ref = useRef<HTMLPreElement>(null);
  const lines = useMemo(
    () => log.split("\n").filter((line) => line.trim() !== "").slice(-120),
    [log],
  );
  useEffect(() => {
    const node = ref.current;
    if (node) node.scrollTop = node.scrollHeight;
  }, [log]);
  return (
    <div className="overflow-hidden rounded-lg border border-line/70 bg-[#0f1117]">
      <div className="flex items-center justify-between border-b border-white/8 px-3 py-1.5">
        <span className="font-mono text-[10px] tracking-wide text-zinc-500">
          update terminal
        </span>
        <span className="flex gap-1" aria-hidden>
          <span className="h-1.5 w-1.5 rounded-full bg-white/15" />
          <span className="h-1.5 w-1.5 rounded-full bg-white/15" />
          <span className="h-1.5 w-1.5 rounded-full bg-white/15" />
        </span>
      </div>
      <pre
        ref={ref}
        className="max-h-40 min-h-16 overflow-auto p-3 font-mono text-[11px] leading-relaxed whitespace-pre-wrap text-zinc-300"
      >
        {lines.length === 0 ? (
          <span className="text-zinc-500">$ waiting for updater output…</span>
        ) : (
          lines.map((line, index) => (
            <div
              key={index}
              className={cn(
                line.startsWith("!!")
                  ? "text-rose-400"
                  : line.startsWith("==>")
                    ? "text-emerald-300/90"
                    : undefined,
              )}
            >
              {line}
            </div>
          ))
        )}
        <span className="animate-pulse text-zinc-400">▍</span>
      </pre>
    </div>
  );
}

export function UpdateCard({
  currentVersion,
  canUpdate = false,
}: {
  currentVersion?: string;
  canUpdate?: boolean;
}) {
  const queryClient = useQueryClient();
  const [confirming, setConfirming] = useState(false);
  const [refreshing, setRefreshing] = useState(false);

  // Shared with the shell badge, the dashboard banner and the global
  // progress banner: one cached check, one session, one progress poll.
  const update = useUpdateCheck();
  const {
    progress: upd,
    unreachable,
    updatingTo,
    completedTo,
    failed,
    stalled,
    stepIndex,
    percent,
  } = useUpdateState();
  const updateLog = useUpdateLog(updatingTo !== null || failed !== null);

  const status = update.data;
  const current = status?.current ?? currentVersion ?? "dev";
  const dev = current === "" || current === "dev" || current === "unknown";
  // While the completion banner is showing (panel already restarted onto
  // the target but this tab hasn't refreshed), don't re-prompt to update.
  const available =
    status?.available === true &&
    !(completedTo && status.latest && normVersion(completedTo) === normVersion(status.latest));
  const canApply = canUpdate && status?.canApply === true;

  const refresh = async () => {
    setRefreshing(true);
    try {
      const next = await refreshUpdateCheck(queryClient);
      if (next.error) {
        toast.error(`Update check failed: ${next.error}`);
      } else if (next.available && next.latest) {
        toast.success(`New release available: ${next.latest}`);
      } else {
        toast.success("You are on the latest release.");
      }
    } catch {
      toast.error("Could not check for updates. Try again in a moment.");
    } finally {
      setRefreshing(false);
    }
  };

  const apply = useMutation({
    mutationFn: () => api.post<ApplyResponse>("/update/apply"),
    onSuccess: (data) => {
      setConfirming(false);
      beginUpdateSession(data.to, data.from);
      toast.success(data.message);
    },
    onError: (error) => {
      if (error instanceof ApiError) {
        toast.error(error.message);
        return;
      }
      // A dropped connection right after apply usually means the panel is
      // already restarting into the new binary; track it like a success.
      setConfirming(false);
      beginUpdateSession(update.data?.latest ?? "the new release", current);
    },
  });

  return (
    <>
      <Card>
        <CardHeader className="flex-wrap gap-y-2">
          <div className="flex items-center gap-2.5">
            <CardTitle>Updates</CardTitle>
            {updatingTo ? (
              <LiveIndicator label={stalled ? "Stalled" : "Updating"} />
            ) : available ? (
              <span className="rounded-full border border-brand/25 bg-brand/12 px-2 py-0.5 text-[10.5px] font-medium text-brand">
                New release
              </span>
            ) : !dev && !status?.error && !update.isLoading ? (
              <Badge className="border-ok/25 bg-ok/10 text-ok">Up to date</Badge>
            ) : null}
          </div>
          <Button
            variant="neutral"
            size="sm"
            onClick={() => void refresh()}
            disabled={refreshing || updatingTo !== null}
          >
            <RefreshCw
              className={refreshing ? "h-3.5 w-3.5 animate-spin" : "h-3.5 w-3.5"}
            />
            {refreshing ? "Checking…" : "Check for updates"}
          </Button>
        </CardHeader>
        <CardContent className="space-y-3 text-[12px]">
          <div className="grid gap-2 sm:grid-cols-2">
            <div className="rounded-lg border border-line/65 bg-recessed/50 px-3 py-2">
              <div className="text-[10.5px] font-medium uppercase tracking-wider text-faint">
                Installed
              </div>
              <div className="mt-0.5 font-mono text-[14px] font-semibold text-ink">
                {current || "dev"}
              </div>
            </div>
            <div className="rounded-lg border border-line/65 bg-recessed/50 px-3 py-2">
              <div className="text-[10.5px] font-medium uppercase tracking-wider text-faint">
                Latest release
              </div>
              <div
                className={cn(
                  "mt-0.5 font-mono text-[14px] font-semibold",
                  available ? "text-brand" : "text-ink",
                )}
              >
                {status?.latest ?? (update.isLoading ? "Checking…" : "—")}
              </div>
            </div>
          </div>

          {available ? (
            <div
              className={cn(
                "space-y-3 rounded-xl border px-3.5 py-3 text-[11.5px] leading-relaxed text-ink",
                stalled ? "border-warn/30 bg-warn/8" : "border-brand/25 bg-brand/6",
              )}
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <p
                  className={cn(
                    "inline-flex items-center gap-1.5 font-medium",
                    stalled ? "text-warn" : "text-brand",
                  )}
                >
                  {stalled ? (
                    <TriangleAlert className="h-4 w-4 shrink-0" />
                  ) : (
                    <ArrowUpCircle className="h-4 w-4 shrink-0" />
                  )}
                  <span className="font-mono">{current}</span>
                  <ArrowRight className="h-3.5 w-3.5 opacity-70" />
                  <span className="font-mono">{status.latest}</span>
                  <span className="font-sans">
                    {stalled ? "download stalled" : "ready to install"}
                  </span>
                </p>
                {status.releaseUrl && (
                  <Link
                    href={status.releaseUrl}
                    target="_blank"
                    rel="noreferrer"
                    className="inline-flex items-center gap-1 font-medium text-brand hover:underline"
                  >
                    Release notes <ExternalLink className="h-3 w-3" />
                  </Link>
                )}
              </div>

              {updatingTo ? (
                <div className="space-y-2.5">
                  <div className="flex items-baseline justify-between gap-3">
                    <span className="text-muted">
                      {unreachable
                        ? "Panel is restarting — waiting for it to come back…"
                        : (upd?.message ?? `Updating to ${updatingTo}…`)}
                    </span>
                    {percent >= 0 && !stalled && (
                      <span className="font-mono font-medium tabular-nums text-ink">{percent}%</span>
                    )}
                  </div>
                  <div
                    className="h-2 overflow-hidden rounded-full bg-black/15 dark:bg-white/10"
                    role="progressbar"
                    aria-valuemin={0}
                    aria-valuemax={100}
                    aria-valuenow={percent >= 0 ? percent : undefined}
                    aria-label="Update progress"
                  >
                    <div
                      className={cn(
                        "h-full rounded-full transition-all duration-700 ease-out",
                        stalled ? "w-full bg-warn/70" : "bg-brand-solid",
                        !stalled && percent < 0 && "w-1/3 animate-pulse",
                      )}
                      style={!stalled && percent >= 0 ? { width: `${percent}%` } : undefined}
                    />
                  </div>
                  <ol className="flex justify-between gap-1 text-[10.5px]">
                    {UPDATE_STEPS.map((step, index) => (
                      <li
                        key={step.key}
                        className={cn(
                          "flex items-center gap-1",
                          index < stepIndex
                            ? "text-ok"
                            : index === stepIndex
                              ? "font-medium text-ink"
                              : "text-faint",
                        )}
                      >
                        {index < stepIndex ? (
                          <Check className="h-3 w-3" />
                        ) : index === stepIndex ? (
                          stalled ? (
                            <TriangleAlert className="h-3 w-3 text-warn" />
                          ) : (
                            <Loader2 className="h-3 w-3 animate-spin text-brand" />
                          )
                        ) : (
                          <span className="h-3 w-3 rounded-full border border-current" />
                        )}
                        {step.label}
                      </li>
                    ))}
                  </ol>
                  <UpdateTerminal log={updateLog.data?.log ?? ""} />
                  <div className="flex flex-wrap items-center justify-between gap-2 pt-0.5">
                    <p className="text-[11px] text-muted">
                      {stalled
                        ? "You can dismiss this status and retry, or run the CLI command below via SSH."
                        : "When the update finishes, the page reloads automatically into the new interface."}
                    </p>
                    {stalled && (
                      <Button
                        variant="neutral"
                        size="sm"
                        onClick={() => {
                          void (async () => {
                            await resetUpdateStatus();
                            await queryClient.invalidateQueries({ queryKey: ["update-status"] });
                          })();
                        }}
                      >
                        Reset status
                      </Button>
                    )}
                  </div>
                </div>
              ) : canApply ? (
                <div className="flex flex-wrap items-center gap-2">
                  <Button variant="primary" size="sm" onClick={() => setConfirming(true)}>
                    <ArrowUpCircle className="h-3.5 w-3.5" />
                    Update now
                  </Button>
                  <span className="text-[11px] text-muted">
                    Downloads, verifies, and restarts automatically.
                  </span>
                </div>
              ) : (
                <p className="text-muted">
                  {canUpdate
                    ? status.applyBlockedReason ?? "This install cannot update from the panel."
                    : "Ask an administrator to apply the update."}
                </p>
              )}

              {!updatingTo && failed && (
                <div className="space-y-2">
                  <p className="text-[11px] text-danger">{failed.message ?? "The update failed."}</p>
                  <UpdateTerminal log={updateLog.data?.log ?? ""} />
                </div>
              )}

              <div className="flex items-center gap-2 border-t border-line/45 pt-2.5">
                <span className="text-[11px] text-faint">Or via SSH:</span>
                <code className="rounded border border-line/70 bg-recessed px-2 py-0.5 font-mono text-[11px] text-ink">
                  meghify update
                </code>
                <Button
                  variant="ghost"
                  size="icon"
                  className="h-6 w-6"
                  title="Copy update command"
                  onClick={copyCommand}
                >
                  <Copy className="h-3 w-3" />
                </Button>
              </div>
            </div>
          ) : status?.error ? (
            <p className="text-[11.5px] text-danger">Could not check for updates: {status.error}</p>
          ) : update.isLoading ? (
            <p className="flex items-center gap-2 text-[11.5px] text-muted">
              <Loader2 className="h-3.5 w-3.5 animate-spin text-brand" />
              Checking for updates…
            </p>
          ) : update.isError ? (
            <p className="text-[11.5px] text-muted">
              Could not check for updates. Try again in a moment.
            </p>
          ) : dev ? (
            <p className="text-[11.5px] text-muted">
              Development build — update checks are informational only.
            </p>
          ) : (
            <div className="flex items-center gap-1.5 text-[12px] font-medium text-ok">
              <CheckCircle2 className="h-4 w-4" />
              You are running the latest release.
            </div>
          )}

          {status?.checkedAt && (
            <p className="pt-0.5 text-[10.5px] text-faint">
              Last checked {new Date(status.checkedAt).toLocaleString()}
            </p>
          )}
        </CardContent>
      </Card>

      <ConfirmDialog
        open={confirming}
        onClose={() => setConfirming(false)}
        onConfirm={() => apply.mutate()}
        title={`Update to ${status?.latest ?? "new release"}?`}
        description="Meghify downloads the new release binary, swaps it in place, restarts the panel, and rolls back automatically if the health check fails."
        confirmLabel={apply.isPending ? "Starting…" : "Update now"}
        variant="primary"
        loading={apply.isPending}
      />
    </>
  );
}
