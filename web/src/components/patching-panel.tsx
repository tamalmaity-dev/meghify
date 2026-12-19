import { useEffect, useMemo, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  CheckCircle2,
  ChevronDown,
  Info,
  RefreshCw,
  Search,
  Trash2,
  TriangleAlert,
  Wrench,
} from "lucide-react";
import { toast } from "sonner";
import { api, ApiError, formatDate } from "@/lib/api";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input, Label, Select } from "@/components/ui/input";
import { Modal } from "@/components/ui/modal";
import { Table, Td, Th, Tr } from "@/components/ui/table";
import { cn } from "@/lib/utils";
import type { PatchRun, PatchStatus } from "@/lib/types";

function errorMessage(error: unknown, fallback: string) {
  return error instanceof ApiError ? error.message : fallback;
}

function timeAgo(iso: string | undefined): string {
  if (!iso) return "Never";
  const seconds = Math.max(0, Math.floor((Date.now() - new Date(iso).getTime()) / 1000));
  if (seconds < 60) return `${seconds} second${seconds === 1 ? "" : "s"} ago`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes} minute${minutes === 1 ? "" : "s"} ago`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours} hour${hours === 1 ? "" : "s"} ago`;
  const days = Math.floor(hours / 24);
  return `${days} day${days === 1 ? "" : "s"} ago`;
}

function formatDuration(ms: number) {
  if (ms <= 0) return "—";
  const seconds = Math.floor(ms / 1000);
  if (seconds < 60) return `${seconds}s`;
  return `${Math.floor(seconds / 60)}m ${seconds % 60}s`;
}

/**
 * OS package patching for the local server, modelled on the familiar
 * patching screen: last-checked freshness, check frequency, automatic
 * security updates inside a maintenance window, a selectable package list,
 * and held-back updates reported separately (never auto-applied).
 */
export function PatchingPanel() {
  const queryClient = useQueryClient();
  const [search, setSearch] = useState("");
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [confirmNames, setConfirmNames] = useState<string[] | null>(null);
  const [actionsOpen, setActionsOpen] = useState(false);
  const [unusedOpen, setUnusedOpen] = useState(false);
  const [unusedList, setUnusedList] = useState<string[] | null>(null);
  const [unusedSelected, setUnusedSelected] = useState<Set<string>>(new Set());
  const [windowDraft, setWindowDraft] = useState<string | null>(null);
  const [now, setNow] = useState(() => Date.now());

  const status = useQuery({
    queryKey: ["patching-status"],
    queryFn: () => api.get<PatchStatus>("/patching/status"),
    refetchInterval: (query) => (query.state.data?.running ? 2000 : false),
  });
  const data = status.data;
  const settings = data?.settings;
  const running: PatchRun | null = data?.running ?? null;
  const noManager = data !== undefined && data.manager === "";

  useEffect(() => {
    if (!running) return;
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [running]);

  const invalidate = () =>
    queryClient.invalidateQueries({ queryKey: ["patching-status"] });

  const saveSettings = useMutation({
    mutationFn: (body: Record<string, unknown>) => api.put<PatchStatus>("/patching/settings", body),
    onSuccess: async () => {
      setWindowDraft(null);
      await invalidate();
    },
    onError: (error) => {
      setWindowDraft(null);
      toast.error(errorMessage(error, "Could not save the patching settings"));
    },
  });

  const check = useMutation({
    mutationFn: () => api.post<{ run: PatchRun }>("/patching/check"),
    onSuccess: async () => {
      toast.success("Checking for package updates…");
      await invalidate();
    },
    onError: (error) => toast.error(errorMessage(error, "Could not start the check")),
  });

  const listUnused = useMutation({
    mutationFn: () => api.post<{ packages: string[]; supported: boolean }>("/patching/unused"),
    onSuccess: (data) => {
      setUnusedList(data.packages);
      setUnusedSelected(new Set(data.packages));
    },
    onError: (error) => {
      setUnusedOpen(false);
      toast.error(errorMessage(error, "Could not list unused packages"));
    },
  });

  const removeUnused = useMutation({
    mutationFn: (packages: string[]) =>
      api.post<{ run: PatchRun }>("/patching/remove-unused", { packages }),
    onSuccess: async () => {
      setUnusedOpen(false);
      toast.success("Removing unused packages…");
      await invalidate();
    },
    onError: (error) => toast.error(errorMessage(error, "Could not start the cleanup")),
  });

  const openUnused = () => {
    setUnusedOpen(true);
    setUnusedList(null);
    setUnusedSelected(new Set());
    listUnused.mutate();
  };

  const toggleUnused = (name: string, on: boolean) => {
    setUnusedSelected((prev) => {
      const next = new Set(prev);
      if (on) next.add(name);
      else next.delete(name);
      return next;
    });
  };

  const apply = useMutation({
    mutationFn: (packages: string[]) =>
      api.post<{ run: PatchRun }>("/patching/apply", { packages }),
    onSuccess: async () => {
      setConfirmNames(null);
      setSelected(new Set());
      toast.success("Applying package updates…");
      await invalidate();
    },
    onError: (error) => toast.error(errorMessage(error, "Could not start the update")),
  });

  const packages = useMemo(() => settings?.packages ?? [], [settings]);
  const visible = useMemo(() => {
    const needle = search.trim().toLowerCase();
    if (!needle) return packages;
    return packages.filter((p) => p.name.toLowerCase().includes(needle));
  }, [packages, search]);
  const held = settings?.heldBack ?? [];
  const allVisibleSelected =
    visible.length > 0 && visible.every((p) => selected.has(p.name));

  const toggle = (name: string, on: boolean) => {
    setSelected((prev) => {
      const next = new Set(prev);
      if (on) next.add(name);
      else next.delete(name);
      return next;
    });
  };

  const toggleAllVisible = (on: boolean) => {
    setSelected((prev) => {
      const next = new Set(prev);
      for (const p of visible) {
        if (on) next.add(p.name);
        else next.delete(p.name);
      }
      return next;
    });
  };

  const busy = running !== null || check.isPending || saveSettings.isPending;
  const elapsed = running ? Math.max(0, now - new Date(running.startedAt).getTime()) : 0;

  return (
    <div className="space-y-4">
      <Card>
        <CardHeader>
          <div className="flex items-center gap-2">
            <CardTitle>Server patching</CardTitle>
            {settings &&
              (packages.length > 0 ? (
                <span className="text-[11px] text-muted">
                  <span className="mr-1 inline-block h-1.5 w-1.5 rounded-full bg-brand align-middle" />
                  {packages.length} update{packages.length === 1 ? "" : "s"}
                </span>
              ) : (
                <span className="text-[11px] font-medium text-ok">
                  <span className="mr-1 inline-block h-1.5 w-1.5 rounded-full bg-emerald-500 align-middle" />
                  Up to date
                </span>
              ))}
          </div>
          <div className="relative">
            <Button
              variant="primary"
              size="sm"
              disabled={!data}
              onClick={() => setActionsOpen((open) => !open)}
              aria-haspopup="menu"
              aria-expanded={actionsOpen}
            >
              Actions
              <ChevronDown
                className={cn("h-3.5 w-3.5 transition-transform", actionsOpen && "rotate-180")}
              />
            </Button>
            {actionsOpen && (
              <>
                <div className="fixed inset-0 z-10" onClick={() => setActionsOpen(false)} />
                <div
                  role="menu"
                  className="absolute right-0 z-20 mt-1.5 w-60 overflow-hidden rounded-lg border border-line/85 bg-base py-1 shadow-lg"
                >
                  <button
                    type="button"
                    role="menuitem"
                    disabled={busy || noManager}
                    onClick={() => {
                      setActionsOpen(false);
                      check.mutate();
                    }}
                    className="flex w-full items-center gap-2 px-3 py-2 text-left text-[12.5px] text-ink transition-colors hover:bg-recessed disabled:opacity-50"
                  >
                    <RefreshCw
                      className={cn(
                        "h-3.5 w-3.5 text-muted",
                        running?.kind === "check" && "animate-spin",
                      )}
                    />
                    Check for updates
                  </button>
                  <button
                    type="button"
                    role="menuitem"
                    disabled={busy || noManager || data?.removeUnusedSupported !== true}
                    title={
                      data?.removeUnusedSupported
                        ? "Remove auto-installed packages nothing needs"
                        : "Not supported by this package manager"
                    }
                    onClick={() => {
                      setActionsOpen(false);
                      openUnused();
                    }}
                    className="flex w-full items-center gap-2 px-3 py-2 text-left text-[12.5px] text-ink transition-colors hover:bg-recessed disabled:opacity-50"
                  >
                    <Trash2 className="h-3.5 w-3.5 text-muted" />
                    Remove unused packages
                  </button>
                </div>
              </>
            )}
          </div>
        </CardHeader>
        <CardContent className="space-y-3">
          <p className="text-[11.5px] text-muted">
            Last checked: {timeAgo(settings?.lastCheckedAt)}
          </p>

          <div className="grid gap-3 md:grid-cols-3">
            <div>
              <Label htmlFor="patch-frequency">Check frequency</Label>
              <Select
                id="patch-frequency"
                value={settings?.checkFrequency ?? "weekly"}
                disabled={busy || !settings}
                onChange={(event) =>
                  saveSettings.mutate({ checkFrequency: event.target.value })
                }
              >
                <option value="manual">Manual only</option>
                <option value="daily">Daily</option>
                <option value="weekly">Weekly (recommended)</option>
              </Select>
              <p className="mt-1 text-[10.5px] text-faint">When the panel re-checks for updates.</p>
            </div>

            <div>
              <Label>Automatic security updates</Label>
              <div className="flex h-8 items-center justify-between gap-2 rounded-lg border border-line/85 bg-recessed px-2.5">
                <span className="text-[13px] text-ink">
                  {settings?.autoSecurity ? "On" : "Off"}
                </span>
                {settings?.autoSecurity ? (
                  <Button
                    variant="ghost"
                    size="sm"
                    disabled={busy || !settings}
                    onClick={() => saveSettings.mutate({ autoSecurity: false })}
                  >
                    Turn off
                  </Button>
                ) : (
                  <Button
                    variant="primary"
                    size="sm"
                    disabled={busy || !settings || data?.autoSecuritySupported !== true}
                    title={
                      data?.autoSecuritySupported
                        ? "Install security updates in the maintenance window"
                        : "Automatic security updates need an apt or dnf host"
                    }
                    onClick={() => saveSettings.mutate({ autoSecurity: true })}
                  >
                    Turn on
                  </Button>
                )}
              </div>
              <p className="mt-1 text-[10.5px] text-faint">
                {data?.autoSecuritySupported
                  ? "Security fixes install automatically in the window below."
                  : "Available for apt and dnf hosts."}
              </p>
            </div>

            <div>
              <Label htmlFor="patch-window">Maintenance window</Label>
              <Input
                id="patch-window"
                type="time"
                value={windowDraft ?? settings?.maintenanceWindow ?? "03:00"}
                disabled={busy || !settings}
                onFocus={() => setWindowDraft(settings?.maintenanceWindow ?? "03:00")}
                onChange={(event) => setWindowDraft(event.target.value)}
                onBlur={() => {
                  if (
                    windowDraft !== null &&
                    settings &&
                    windowDraft !== settings.maintenanceWindow &&
                    /^\d{2}:\d{2}$/.test(windowDraft)
                  ) {
                    saveSettings.mutate({ maintenanceWindow: windowDraft });
                  } else {
                    setWindowDraft(null);
                  }
                }}
              />
              <p className="mt-1 text-[10.5px] text-faint">Server-local time for automatic updates.</p>
            </div>
          </div>

          <div className="rounded-lg border border-brand/20 bg-brand/8 px-3 py-2.5 text-[11.5px] leading-relaxed text-muted">
            <p className="flex items-center gap-1.5 font-semibold text-brand">
              <Info className="h-3.5 w-3.5" /> Supported package managers
            </p>
            <p className="mt-1">
              Automated discovery supports apk, apt, dnf, pacman and zypper. Automatic security
              updates are available for apt and dnf (Debian, Ubuntu and RHEL family). Detected on
              this host:{" "}
              <span className="font-medium text-ink">{data?.manager || "none found"}</span>.
            </p>
          </div>

          {noManager && (
            <p className="flex items-start gap-1.5 rounded-lg border border-amber-500/25 bg-amber-500/10 px-3 py-2 text-[11.5px] leading-relaxed text-amber-700 dark:text-amber-300">
              <TriangleAlert className="mt-0.5 h-3.5 w-3.5 shrink-0" />
              No supported package manager was found. Patching needs the panel running on the host
              with apt, dnf, apk, pacman or zypper installed — inside a container it cannot see the
              host&apos;s packages.
            </p>
          )}

          {running && (
            <div className="space-y-2 rounded-lg border border-line/70 bg-recessed/45 px-3 py-2.5">
              <p className="flex items-center gap-2 text-[12px] font-medium text-ink">
                <RefreshCw className="h-3.5 w-3.5 animate-spin text-brand" />
                {running.kind === "check"
                  ? "Checking for package updates…"
                  : running.kind === "remove-unused"
                    ? "Removing unused packages…"
                    : `Applying ${running.packages.length} package updates…`}
                <span className="font-mono text-[11px] text-muted">
                  {formatDuration(elapsed)}
                </span>
              </p>
              {running.outputTail && (
                <pre className="max-h-40 overflow-auto rounded-md bg-base p-2 font-mono text-[10.5px] leading-relaxed whitespace-pre-wrap text-muted">
                  {running.outputTail}
                </pre>
              )}
            </div>
          )}

          {data?.lastRun && !running && (
            <p className="text-[11px] text-muted">
              Last{" "}
              {data.lastRun.kind === "check"
                ? "check"
                : data.lastRun.kind === "remove-unused"
                  ? "cleanup"
                  : "update"}
              :{" "}
              <span className={data.lastRun.status === "failed" ? "text-danger" : "text-ink"}>
                {data.lastRun.status}
              </span>{" "}
              · {formatDate(data.lastRun.startedAt)} · {formatDuration(data.lastRun.durationMs)}
              {data.lastRun.kind === "apply" && ` · ${data.lastRun.appliedCount} applied`}
              {data.lastRun.kind === "remove-unused" &&
                ` · ${data.lastRun.appliedCount} removed`}
              {data.lastRun.error && <span className="text-danger"> · {data.lastRun.error}</span>}
            </p>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <div className="flex items-center gap-2">
            <CardTitle>Package updates</CardTitle>
            {settings &&
              (packages.length > 0 ? (
                <span className="text-[11px] text-muted">
                  <span className="mr-1 inline-block h-1.5 w-1.5 rounded-full bg-brand align-middle" />
                  {packages.length} update{packages.length === 1 ? "" : "s"}
                </span>
              ) : (
                <span className="text-[11px] font-medium text-ok">
                  <span className="mr-1 inline-block h-1.5 w-1.5 rounded-full bg-emerald-500 align-middle" />
                  Up to date
                </span>
              ))}
          </div>
          <div className="flex items-center gap-2">
            <div className="relative">
              <Search className="pointer-events-none absolute top-1/2 left-2.5 h-4 w-4 -translate-y-1/2 text-faint" />
              <Input
                value={search}
                onChange={(event) => setSearch(event.target.value)}
                placeholder="Search packages"
                aria-label="Search packages"
                className="w-52 pl-8"
              />
            </div>
            <Button
              variant="primary"
              size="sm"
              disabled={busy || noManager || packages.length === 0}
              onClick={() => setConfirmNames(packages.map((p) => p.name))}
            >
              <Wrench className="h-3.5 w-3.5" /> Update All Packages
            </Button>
          </div>
        </CardHeader>
        <CardContent className="p-0">
          {settings && packages.length === 0 ? (
            <div className="flex flex-col items-center gap-1.5 px-4 py-10 text-center">
              <span className="flex h-9 w-9 items-center justify-center rounded-full border border-line/70 bg-recessed text-muted">
                <CheckCircle2 className="h-4 w-4" />
              </span>
              <p className="text-[13px] font-medium text-ink">Server is up to date</p>
              <p className="text-[11.5px] text-muted">
                No package updates are currently available.
              </p>
            </div>
          ) : (
            <>
              <Table
                head={
                  <>
                    <Th>
                      <input
                        type="checkbox"
                        aria-label="Select all visible packages"
                    checked={allVisibleSelected}
                    disabled={visible.length === 0 || busy}
                    onChange={(event) => toggleAllVisible(event.target.checked)}
                  />
                </Th>
                <Th>Package</Th>
                <Th>New version</Th>
                <Th align="center">Security</Th>
              </>
            }
          >
            {visible.map((pkg) => (
              <Tr key={pkg.name}>
                <Td>
                  <input
                    type="checkbox"
                    aria-label={`Select ${pkg.name}`}
                    checked={selected.has(pkg.name)}
                    disabled={busy}
                    onChange={(event) => toggle(pkg.name, event.target.checked)}
                  />
                </Td>
                <Td className="font-mono text-[12px] text-ink">{pkg.name}</Td>
                <Td>
                  <span className="block font-mono text-[12px] text-ink">{pkg.newVersion}</span>
                  {pkg.currentVersion && (
                    <span className="block text-[10.5px] text-faint">
                      Current: {pkg.currentVersion}
                    </span>
                  )}
                </Td>
                <Td align="center">
                  {pkg.security ? (
                    <span className="rounded-full border border-brand/25 bg-brand/12 px-2 py-0.5 text-[10px] font-medium text-brand">
                      security
                    </span>
                  ) : (
                    <span className="text-faint">–</span>
                  )}
                </Td>
              </Tr>
            ))}
            {visible.length === 0 && (
              <tr>
                <td colSpan={4} className="px-4 py-8 text-center text-[12px] text-muted">
                  {packages.length === 0
                    ? "No package updates waiting. Use Check now to look for some."
                    : "No packages match your search."}
                </td>
              </tr>
            )}
          </Table>
          {selected.size > 0 && (
            <div className="flex items-center justify-between gap-2 border-t border-line/50 px-3.5 py-2.5">
              <span className="text-[11.5px] text-muted">
                {selected.size} selected
              </span>
              <Button
                variant="primary"
                size="sm"
                disabled={busy}
                onClick={() => setConfirmNames([...selected])}
              >
                Update selected
              </Button>
            </div>
          )}
            </>
          )}
        </CardContent>
      </Card>

      {held.length > 0 && (
        <Card>
          <CardHeader>
            <div className="flex items-center gap-2">
              <CardTitle>Held back updates</CardTitle>
              <span className="text-[11px] text-danger">
                <span className="mr-1 inline-block h-1.5 w-1.5 rounded-full bg-danger align-middle" />
                {held.length} held
              </span>
            </div>
          </CardHeader>
          <CardContent className="p-0">
            <Table
              head={
                <>
                  <Th>Package</Th>
                  <Th>New version</Th>
                  <Th align="right">Reason</Th>
                </>
              }
            >
              {held.map((pkg) => (
                <Tr key={pkg.name}>
                  <Td className="font-mono text-[12px] text-ink">{pkg.name}</Td>
                  <Td>
                    <span className="block font-mono text-[12px] text-ink">
                      {pkg.newVersion || "—"}
                    </span>
                    {pkg.currentVersion && (
                      <span className="block text-[10.5px] text-faint">
                        Current: {pkg.currentVersion}
                      </span>
                    )}
                  </Td>
                  <Td align="right">
                    <span className="font-medium text-danger">Held</span>
                    <span className="block text-[10.5px] text-faint">
                      needs a manual upgrade (would remove packages)
                    </span>
                  </Td>
                </Tr>
              ))}
            </Table>
          </CardContent>
        </Card>
      )}

      <Modal
        open={confirmNames !== null}
        onClose={() => setConfirmNames(null)}
        title="Update packages"
        footer={
          <>
            <Button variant="neutral" onClick={() => setConfirmNames(null)} disabled={apply.isPending}>
              Cancel
            </Button>
            <Button loading={apply.isPending}
              variant="primary"
              disabled={apply.isPending || !confirmNames?.length}
              onClick={() => confirmNames && apply.mutate(confirmNames)}
            >
              {apply.isPending ? "Starting…" : "Update now"}
            </Button>
          </>
        }
      >
        <div className="space-y-2 text-[12.5px] leading-relaxed text-muted">
          <p>
            Install updates for{" "}
            <span className="font-medium text-ink">
              {confirmNames?.length ?? 0} package{confirmNames?.length === 1 ? "" : "s"}
            </span>
            ? Services may restart while packages upgrade, and the panel may be briefly busy.
          </p>
          {confirmNames && confirmNames.length > 0 && (
            <p className="font-mono text-[11px] break-all">
              {confirmNames.slice(0, 12).join(", ")}
              {confirmNames.length > 12 && ` +${confirmNames.length - 12} more`}
            </p>
          )}
        </div>
      </Modal>

      <Modal
        open={unusedOpen}
        onClose={() => setUnusedOpen(false)}
        title="Remove unused packages"
        description="Auto-installed packages that nothing else needs."
        footer={
          unusedList && unusedList.length > 0 ? (
            <>
              <Button variant="neutral" onClick={() => setUnusedOpen(false)} disabled={removeUnused.isPending}>
                Cancel
              </Button>
              <Button
                variant="primary"
                disabled={unusedSelected.size === 0 || removeUnused.isPending}
                onClick={() => removeUnused.mutate([...unusedSelected])}
              >
                {removeUnused.isPending
                  ? "Starting…"
                  : `Remove ${unusedSelected.size} package${unusedSelected.size === 1 ? "" : "s"}`}
              </Button>
            </>
          ) : (
            <Button variant="neutral" onClick={() => setUnusedOpen(false)}>
              Close
            </Button>
          )
        }
      >
        {listUnused.isPending && unusedList === null ? (
          <p className="flex items-center gap-2 text-[12.5px] text-muted">
            <RefreshCw className="h-3.5 w-3.5 animate-spin" /> Finding unused packages…
          </p>
        ) : unusedList && unusedList.length > 0 ? (
          <div className="space-y-2">
            <p className="text-[12px] leading-relaxed text-muted">
              These packages were installed automatically as dependencies and are no longer needed.
              Removing them frees disk space and reduces the update surface.
            </p>
            <div className="max-h-56 space-y-1 overflow-y-auto rounded-lg border border-line/70 bg-recessed/45 p-2">
              {unusedList.map((name) => (
                <label
                  key={name}
                  className="flex cursor-pointer items-center gap-2 rounded px-1.5 py-1 text-[12px] text-ink hover:bg-recessed"
                >
                  <input
                    type="checkbox"
                    checked={unusedSelected.has(name)}
                    disabled={removeUnused.isPending}
                    onChange={(event) => toggleUnused(name, event.target.checked)}
                  />
                  <span className="font-mono">{name}</span>
                </label>
              ))}
            </div>
          </div>
        ) : (
          <p className="text-[12.5px] leading-relaxed text-muted">
            No unused packages found — everything auto-installed is still needed.
          </p>
        )}
      </Modal>
    </div>
  );
}
