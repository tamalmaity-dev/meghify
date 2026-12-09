import { useState, type ReactNode } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ArrowUpCircle,
  Check,
  CheckCircle2,
  Copy,
  ExternalLink,
  Loader2,
  RefreshCw,
} from "lucide-react";
import { toast } from "sonner";
import { api, ApiError, formatDate } from "@/lib/api";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { cn } from "@/lib/utils";
import {
  beginUpdateSession,
  normVersion,
  refreshUpdateCheck,
  UPDATE_STEPS,
  useUpdateCheck,
  useUpdateState,
} from "@/lib/update";

async function copyCommand() {
  try {
    await navigator.clipboard.writeText("meghify update");
    toast.success("Update command copied");
  } catch {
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
        <a
          key={key}
          href={link[2]}
          target="_blank"
          rel="noreferrer"
          className="font-medium text-brand hover:underline"
        >
          {link[1]}
        </a>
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
              <a
                href={data.url}
                target="_blank"
                rel="noreferrer"
                className="inline-flex items-center gap-1 font-medium text-brand hover:underline"
              >
                Read them on GitHub <ExternalLink className="h-3 w-3" />
              </a>
            )}
          </p>
        ) : body ? (
          <ChangelogBody body={body} />
        ) : (
          <p className="text-[12px] text-muted">
            No notes were published for this release.{" "}
            {data?.url && (
              <a
                href={data.url}
                target="_blank"
                rel="noreferrer"
                className="inline-flex items-center gap-1 font-medium text-brand hover:underline"
              >
                Read the release on GitHub <ExternalLink className="h-3 w-3" />
              </a>
            )}
          </p>
        )}
      </CardContent>
    </Card>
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
  const { progress: upd, unreachable, updatingTo, completedTo, stepIndex, percent } =
    useUpdateState();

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
      await refreshUpdateCheck(queryClient);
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
    <Card>
      <CardHeader>
        <div className="flex items-center gap-2">
          <CardTitle>Updates</CardTitle>
          {available && !updatingTo && (
            <span className="rounded-full border border-brand/25 bg-brand/12 px-2 py-0.5 text-[10px] font-medium text-brand">
              new release
            </span>
          )}
        </div>
        <Button
          variant="ghost"
          size="icon"
          title="Check for updates"
          onClick={() => void refresh()}
          disabled={refreshing || updatingTo !== null}
        >
          <RefreshCw
            className={refreshing ? "h-3.5 w-3.5 animate-spin" : "h-3.5 w-3.5"}
          />
        </Button>
      </CardHeader>
      <CardContent className="space-y-2.5 text-[12px]">
        <div className="flex items-baseline justify-between gap-4">
          <span className="text-muted">Installed</span>
          <span className="font-mono text-ink">{current || "dev"}</span>
        </div>

        {status?.latest && (
          <div className="flex items-baseline justify-between gap-4">
            <span className="text-muted">Latest release</span>
            <span className={available ? "font-mono font-medium text-brand" : "font-mono text-ink"}>
              {status.latest}
            </span>
          </div>
        )}

        {available ? (
          <div className="space-y-2 rounded-lg border border-brand/20 bg-brand/8 px-3 py-2.5 text-[11px] leading-relaxed text-ink">
            <p className="font-medium text-brand">
              <ArrowUpCircle className="mr-1 inline h-3.5 w-3.5" />
              A newer release is available.
            </p>

            {updatingTo ? (
              <div className="space-y-2.5">
                <div className="flex items-baseline justify-between gap-3">
                  <span className="text-muted">
                    {unreachable
                      ? "Panel is restarting — waiting for it to come back…"
                      : (upd?.message ?? `Updating to ${updatingTo}…`)}
                  </span>
                  {percent >= 0 && (
                    <span className="font-mono font-medium text-ink">{percent}%</span>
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
                      "h-full rounded-full bg-brand-solid transition-all duration-700 ease-out",
                      percent < 0 && "w-1/3 animate-pulse",
                    )}
                    style={percent >= 0 ? { width: `${percent}%` } : undefined}
                  />
                </div>
                <ol className="flex justify-between gap-1 text-[10px]">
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
                        <Loader2 className="h-3 w-3 animate-spin text-brand" />
                      ) : (
                        <span className="h-3 w-3 rounded-full border border-current" />
                      )}
                      {step.label}
                    </li>
                  ))}
                </ol>
                <p className="text-muted">
                  The page reloads automatically when the new version is back.
                </p>
              </div>
            ) : canApply ? (
              confirming ? (
                <div className="space-y-2">
                  <p className="text-muted">
                    Update to <span className="font-mono text-ink">{status.latest}</span> now? The
                    panel restarts when the new binary is in place.
                  </p>
                  <div className="flex gap-2">
                    <Button
                      variant="primary"
                      size="sm"
                      onClick={() => apply.mutate()}
                      disabled={apply.isPending}
                    >
                      {apply.isPending ? "Starting…" : "Update now"}
                    </Button>
                    <Button
                      variant="neutral"
                      size="sm"
                      onClick={() => setConfirming(false)}
                      disabled={apply.isPending}
                    >
                      Cancel
                    </Button>
                  </div>
                </div>
              ) : (
                <Button variant="primary" size="sm" onClick={() => setConfirming(true)}>
                  Update now
                </Button>
              )
            ) : (
              <p className="text-muted">
                {canUpdate
                  ? status.applyBlockedReason ?? "This install cannot update from the panel."
                  : "Ask an administrator to apply the update."}
              </p>
            )}

            <div className="flex items-center gap-2">
              <code className="rounded border border-line/70 bg-recessed px-2 py-1 font-mono text-[11px] text-ink">
                meghify update
              </code>
              <Button
                variant="ghost"
                size="icon"
                title="Copy update command"
                onClick={copyCommand}
              >
                <Copy className="h-3.5 w-3.5" />
              </Button>
            </div>
            {status.releaseUrl && (
              <a
                href={status.releaseUrl}
                target="_blank"
                rel="noreferrer"
                className="inline-flex items-center gap-1 font-medium text-brand hover:underline"
              >
                Release notes <ExternalLink className="h-3 w-3" />
              </a>
            )}
          </div>
        ) : status?.error ? (
          <p className="text-[11px] text-muted">Could not check for updates: {status.error}</p>
        ) : update.isLoading ? (
          <p className="text-[11px] text-muted">Checking for updates…</p>
        ) : update.isError ? (
          <p className="text-[11px] text-muted">
            Could not check for updates. Try again in a moment.
          </p>
        ) : dev ? (
          <p className="text-[11px] text-muted">
            Development build — update checks are informational only.
          </p>
        ) : (
          <div className="flex items-center gap-1.5 text-[11px] font-medium text-ok">
            <CheckCircle2 className="h-3.5 w-3.5" />
            You are on the latest release.
          </div>
        )}

        {status?.checkedAt && (
          <p className="pt-1 text-[10px] text-faint">
            Checked {new Date(status.checkedAt).toLocaleString()}
          </p>
        )}
      </CardContent>
    </Card>
  );
}
