import { useEffect, useMemo, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";
import { formatDistanceToNow } from "date-fns";
import {
  Archive,
  Check,
  Clock,
  Copy,
  Database,
  Download,
  HardDrive,
  Minus,
  Plus,
  ShieldAlert,
  Trash2,
} from "lucide-react";
import { toast } from "sonner";
import { api, formatBytes } from "@/lib/api";
import { Badge, EmptyState, LiveIndicator } from "@/components/ui/badge";
import { Link } from "@/components/ui/link";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input, Label } from "@/components/ui/input";
import { ConfirmDialog } from "@/components/ui/modal";
import { Table, Td, Th, Tr } from "@/components/ui/table";
import { cn, copyToClipboard } from "@/lib/utils";
import type { PanelBackup, PanelBackupList, PanelBackupSettings } from "@/lib/types";

const errorText = (error: unknown) => (error instanceof Error ? error.message : String(error));

const SCHEDULE_PRESETS = [
  { label: "Every 6 hours", value: "0 */6 * * *" },
  { label: "Daily", value: "0 3 * * *" },
  { label: "Weekly", value: "0 3 * * 0" },
] as const;

function relativeAge(iso: string): string {
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return "";
  return formatDistanceToNow(date, { addSuffix: true });
}

function utcTimestamp(iso: string): string {
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return iso;
  return date.toISOString().replace("T", " ").slice(0, 19) + " UTC";
}

/**
 * Backups of the panel's own control-plane database, organized into Instance
 * database, Backup schedule, Retention, and Executions cards.
 */
export function BackupsPage() {
  const queryClient = useQueryClient();
  const [deleteTarget, setDeleteTarget] = useState<string | null>(null);
  const [confirmAll, setConfirmAll] = useState(false);
  const [copiedName, setCopiedName] = useState<string | null>(null);

  const list = useQuery({
    queryKey: ["panel-backups"],
    queryFn: () => api.get<PanelBackupList>("/panel-backups"),
  });

  const settingsQuery = useQuery({
    queryKey: ["panel-backup-settings"],
    queryFn: () => api.get<PanelBackupSettings>("/panel-backups/settings"),
  });

  const [form, setForm] = useState<PanelBackupSettings | null>(null);
  useEffect(() => {
    if (settingsQuery.data && form === null) setForm(settingsQuery.data);
  }, [settingsQuery.data, form]);

  const patch = (partial: Partial<PanelBackupSettings>) =>
    setForm((prev) => (prev ? { ...prev, ...partial } : prev));

  const isDirty = Boolean(
    form && settingsQuery.data && JSON.stringify(form) !== JSON.stringify(settingsQuery.data),
  );

  const saveSettings = useMutation({
    mutationFn: (body: PanelBackupSettings) =>
      api.put<PanelBackupSettings>("/panel-backups/settings", body),
    onSuccess: async (saved) => {
      setForm(saved);
      await queryClient.invalidateQueries({ queryKey: ["panel-backup-settings"] });
      toast.success("Backup settings saved");
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const create = useMutation({
    mutationFn: () => api.post<PanelBackup>("/panel-backups"),
    onSuccess: async (backup) => {
      toast.success(`Backup ${backup.name} created`);
      await queryClient.invalidateQueries({ queryKey: ["panel-backups"] });
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const remove = useMutation({
    mutationFn: (name: string) => api.delete(`/panel-backups/${encodeURIComponent(name)}`),
    onSuccess: async () => {
      setDeleteTarget(null);
      toast.success("Backup deleted");
      await queryClient.invalidateQueries({ queryKey: ["panel-backups"] });
    },
    onError: (error) => {
      setDeleteTarget(null);
      toast.error(errorText(error));
    },
  });

  const removeAll = useMutation({
    mutationFn: () => api.delete<{ removed: number }>("/panel-backups"),
    onSuccess: async (result) => {
      setConfirmAll(false);
      toast.success(
        result.removed === 1 ? "1 backup deleted" : `${result.removed} backups deleted`,
      );
      await queryClient.invalidateQueries({ queryKey: ["panel-backups"] });
    },
    onError: (error) => {
      setConfirmAll(false);
      toast.error(errorText(error));
    },
  });

  const copyArchiveName = async (name: string) => {
    if (await copyToClipboard(name)) {
      setCopiedName(name);
      window.setTimeout(() => setCopiedName(null), 1500);
      toast.success("Archive name copied");
    } else {
      toast.error("Could not access clipboard");
    }
  };

  const driver = list.data?.driver ?? "";
  const backups = list.data?.backups ?? [];
  const driverLabel =
    driver === "postgres" ? "PostgreSQL" : driver === "sqlite" ? "SQLite" : driver || "Database";
  const totalBytes = useMemo(
    () => backups.reduce((sum, item) => sum + item.sizeBytes, 0),
    [backups],
  );
  const stepRetention = (delta: number) => {
    if (!form) return;
    const next = Math.min(365, Math.max(0, form.retentionDays + delta));
    patch({ retentionDays: next });
  };

  return (
    <div className="space-y-4">
      {/* Instance database card */}
      <Card>
        <CardHeader>
          <CardTitle>
            <span className="inline-flex items-center gap-2">
              <Database className="h-4 w-4 text-brand" />
              Instance database
            </span>
          </CardTitle>
          {driver && <Badge>{driverLabel}</Badge>}
        </CardHeader>
        <CardContent>
          <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
            <div>
              <Label>Name</Label>
              <div className="rounded-lg border border-line/70 bg-recessed px-3 py-1.5 font-mono text-[12px] text-ink">
                meghify-db
              </div>
            </div>
            <div>
              <Label>Description</Label>
              <div className="rounded-lg border border-line/70 bg-recessed px-3 py-1.5 text-[12px] text-muted">
                Panel control-plane database
              </div>
            </div>
            <div>
              <Label>Storage path</Label>
              <div className="truncate rounded-lg border border-line/70 bg-recessed px-3 py-1.5 font-mono text-[12px] text-muted">
                DATA_DIR/backups/panel
              </div>
            </div>
            <div>
              <Label>Stored archives</Label>
              <div className="flex items-center justify-between rounded-lg border border-line/70 bg-recessed px-3 py-1.5 font-mono text-[12px] tabular-nums text-ink">
                <span>
                  {backups.length} file{backups.length === 1 ? "" : "s"}
                </span>
                <span className="text-[11px] text-faint">{formatBytes(totalBytes)}</span>
              </div>
            </div>
          </div>
        </CardContent>
      </Card>

      {/* Backup schedule card */}
      <Card>
        <CardHeader className="flex-wrap gap-y-2">
          <div className="flex items-center gap-2.5">
            <CardTitle>Backup schedule</CardTitle>
            {form?.enabled ? (
              <LiveIndicator label="Enabled" />
            ) : (
              <Badge>Manual only</Badge>
            )}
          </div>
          <div className="flex items-center gap-2">
            {form && (
              <Button
                variant={form.enabled ? "neutral" : "primary"}
                size="sm"
                onClick={() => patch({ enabled: !form.enabled })}
              >
                {form.enabled ? "Disable Backup" : "Enable Backup"}
              </Button>
            )}
            <Button loading={create.isPending}
              variant="primary"
              size="sm"
              onClick={() => create.mutate()}
              disabled={create.isPending}
            >
              <Archive className="h-3.5 w-3.5" />
              {create.isPending ? "Backing Up…" : "Back Up Now"}
            </Button>
          </div>
        </CardHeader>
        <CardContent className="space-y-4">
          {form ? (
            <>
              <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
                <div className="sm:col-span-2 lg:col-span-1">
                  <Label htmlFor="backup-schedule">
                    Frequency <span className="text-danger">*</span>
                  </Label>
                  <Input
                    id="backup-schedule"
                    value={form.schedule}
                    onChange={(event) => patch({ schedule: event.target.value })}
                    placeholder="0 3 * * *"
                    className="font-mono"
                    spellCheck={false}
                    autoComplete="off"
                  />
                  <div className="mt-2 flex flex-wrap gap-1">
                    {SCHEDULE_PRESETS.map((preset) => (
                      <button
                        key={preset.value}
                        type="button"
                        onClick={() => patch({ schedule: preset.value })}
                        className={cn(
                          "cursor-pointer rounded-full border px-2 py-0.5 text-[10.5px] font-medium transition-colors",
                          form.schedule.trim() === preset.value
                            ? "border-brand/40 bg-brand/12 text-brand"
                            : "border-line/70 bg-recessed text-muted hover:border-line hover:text-ink",
                        )}
                      >
                        {preset.label}
                      </button>
                    ))}
                  </div>
                </div>

                <div>
                  <Label>Timezone</Label>
                  <div className="flex h-8 items-center rounded-lg border border-line/70 bg-recessed px-2.5 text-[12.5px] text-muted">
                    Server local timezone
                  </div>
                  <p className="mt-1.5 text-[11px] text-faint">
                    Five-field cron expression evaluated every minute.
                  </p>
                </div>

                <div>
                  <Label>Execution mode</Label>
                  <div className="flex h-8 items-center gap-2 rounded-lg border border-line/70 bg-recessed px-2.5 text-[12.5px] text-ink">
                    <span className="h-1.5 w-1.5 rounded-full bg-ok" />
                    {driver === "postgres" ? "pg_dump snapshot" : "SQLite VACUUM INTO"}
                  </div>
                  <p className="mt-1.5 text-[11px] text-faint">
                    Consistent hot snapshot; no panel restart required.
                  </p>
                </div>
              </div>

              <div className="flex flex-wrap items-center justify-between gap-2 border-t border-line/50 pt-3">
                <span className="flex items-center gap-1.5 text-[11.5px] text-faint">
                  <Clock className="h-3.5 w-3.5" />
                  {isDirty
                    ? "You have unsaved schedule changes."
                    : "Schedule is evaluated every minute with no restart needed."}
                </span>
                <Button loading={saveSettings.isPending}
                  variant="primary"
                  size="sm"
                  disabled={!isDirty || saveSettings.isPending}
                  onClick={() => saveSettings.mutate(form)}
                >
                  {saveSettings.isPending ? "Saving…" : "Save changes"}
                </Button>
              </div>
            </>
          ) : (
            <EmptyState compact title="Loading backup schedule…" />
          )}
        </CardContent>
      </Card>

      {/* Retention card */}
      <Card>
        <CardHeader>
          <CardTitle>Retention</CardTitle>
          <span className="text-[11px] text-faint">Local backups</span>
        </CardHeader>
        <CardContent className="space-y-4">
          <div className="grid gap-4 sm:grid-cols-2">
            <div>
              <Label htmlFor="backup-retention">
                Days to keep <span className="text-danger">*</span>
              </Label>
              <div className="flex h-8 items-stretch overflow-hidden rounded-lg border border-line/85 bg-recessed focus-within:border-brand focus-within:ring-2 focus-within:ring-brand/25">
                <input
                  id="backup-retention"
                  type="number"
                  min={0}
                  max={365}
                  value={form?.retentionDays ?? 0}
                  onChange={(event) =>
                    patch({
                      retentionDays: Math.min(365, Math.max(0, Number(event.target.value) || 0)),
                    })
                  }
                  className="min-w-0 flex-1 bg-transparent px-2.5 font-mono text-[13px] tabular-nums text-ink outline-none"
                />
                <button
                  type="button"
                  onClick={() => stepRetention(-1)}
                  disabled={!form || form.retentionDays <= 0}
                  aria-label="Decrease retention days"
                  className="flex w-8 cursor-pointer items-center justify-center border-l border-line/70 text-muted transition hover:bg-subtle hover:text-ink disabled:opacity-35"
                >
                  <Minus className="h-3.5 w-3.5" />
                </button>
                <button
                  type="button"
                  onClick={() => stepRetention(1)}
                  disabled={!form || form.retentionDays >= 365}
                  aria-label="Increase retention days"
                  className="flex w-8 cursor-pointer items-center justify-center border-l border-line/70 text-muted transition hover:bg-subtle hover:text-ink disabled:opacity-35"
                >
                  <Plus className="h-3.5 w-3.5" />
                </button>
              </div>
              <p className="mt-1.5 text-[11px] leading-relaxed text-faint">
                Set to <span className="font-mono text-muted">0</span> to keep everything (up to 100
                files). Example: <span className="font-mono text-muted">3</span> keeps the last 3
                days.
              </p>
            </div>

            <div>
              <Label>Storage destination</Label>
              <div className="flex items-start gap-2.5 rounded-lg border border-dashed border-line/80 bg-recessed/40 px-3 py-2 text-[11.5px] leading-relaxed text-muted">
                <HardDrive className="mt-0.5 h-4 w-4 shrink-0 text-faint" />
                <span>
                  Backups are stored locally on this server. Download archives regularly to keep an
                  off-site copy.
                </span>
              </div>
            </div>
          </div>

          <div className="flex items-start gap-2.5 rounded-xl border border-warn/30 bg-warn/10 px-3.5 py-2.5 text-[11.5px] leading-relaxed text-warn">
            <ShieldAlert className="mt-0.5 h-4 w-4 shrink-0" />
            <span>
              Sealed secrets inside a backup (environment variables, SSH keys, TOTP seeds) require
              the same <span className="font-mono font-semibold">AUTH_SECRET</span>. Store a copy
              of <span className="font-mono font-semibold">AUTH_SECRET</span> and{" "}
              <span className="font-mono font-semibold">DATA_DIR/database.json</span> with your
              backups.
            </span>
          </div>
        </CardContent>
      </Card>

      {/* Executions card */}
      <Card className="overflow-hidden">
        <CardHeader className="flex-wrap gap-y-2">
          <div className="flex items-center gap-2.5">
            <CardTitle>Executions</CardTitle>
            <Badge>{backups.length} total</Badge>
          </div>
          <Button
            variant="danger"
            size="sm"
            disabled={backups.length === 0 || removeAll.isPending}
            onClick={() => setConfirmAll(true)}
          >
            <Trash2 className="h-3.5 w-3.5" />
            Delete all backups
          </Button>
        </CardHeader>
        <CardContent className="p-0">
          {list.isLoading ? (
            <EmptyState
              compact
              title="Loading backups…"
              icon={<Archive className="h-4 w-4 animate-pulse" />}
            />
          ) : list.isError ? (
            <EmptyState
              compact
              title="Could not load backups"
              description={`Only administrators can manage them. ${errorText(list.error)}`}
              icon={<ShieldAlert className="h-4 w-4 text-danger" />}
            />
          ) : (
            <Table
              head={
                <>
                  <Th>Status</Th>
                  <Th>Database</Th>
                  <Th>Archive</Th>
                  <Th>Time</Th>
                  <Th align="right">Size</Th>
                  <Th>Availability</Th>
                  <Th align="right">Actions</Th>
                </>
              }
            >
              {backups.map((backup) => (
                <Tr key={backup.name}>
                  <Td className="whitespace-nowrap">
                    <span className="inline-flex items-center gap-1.5 text-[12px] font-medium text-ok">
                      <span className="h-1.5 w-1.5 rounded-full bg-ok" />
                      Success
                    </span>
                  </Td>
                  <Td className="whitespace-nowrap">
                    <Badge>{backup.kind === "sqlite" ? "SQLite" : "PostgreSQL"}</Badge>
                  </Td>
                  <Td>
                    <div className="flex max-w-xs items-center gap-1.5">
                      <span className="truncate font-mono text-[12px] text-ink" title={backup.name}>
                        {backup.name}
                      </span>
                      <button
                        type="button"
                        onClick={() => void copyArchiveName(backup.name)}
                        title="Copy archive filename"
                        aria-label={`Copy ${backup.name}`}
                        className="shrink-0 cursor-pointer rounded p-1 text-faint transition hover:bg-subtle hover:text-ink"
                      >
                        {copiedName === backup.name ? (
                          <Check className="h-3 w-3 text-ok" />
                        ) : (
                          <Copy className="h-3 w-3" />
                        )}
                      </button>
                    </div>
                  </Td>
                  <Td className="whitespace-nowrap">
                    <div className="font-mono text-[11.5px] text-ink">
                      {utcTimestamp(backup.createdAt)}
                    </div>
                    <div className="text-[10.5px] text-faint">{relativeAge(backup.createdAt)}</div>
                  </Td>
                  <Td align="right" className="whitespace-nowrap font-mono text-[12px] tabular-nums text-muted">
                    {formatBytes(backup.sizeBytes)}
                  </Td>
                  <Td className="whitespace-nowrap">
                    <span className="inline-flex items-center gap-1.5 rounded-full border border-ok/25 bg-ok/10 px-2 py-0.5 text-[11px] font-medium text-ok">
                      <span className="h-1.5 w-1.5 rounded-full bg-ok" />
                      Local
                    </span>
                  </Td>
                  <Td align="right">
                    <span className="inline-flex items-center gap-1">
                      <Link
                        href={`/api/panel-backups/${encodeURIComponent(backup.name)}`}
                        download
                        title="Download backup"
                        aria-label={`Download ${backup.name}`}
                        className="inline-flex h-7 w-7 items-center justify-center rounded-lg border border-line/70 bg-base text-muted transition-colors hover:border-brand/40 hover:text-ink"
                      >
                        <Download className="h-3.5 w-3.5" />
                      </Link>
                      <Button
                        variant="ghost"
                        size="icon"
                        className="h-7 w-7 hover:bg-danger/10 hover:text-danger"
                        title="Delete backup"
                        aria-label={`Delete ${backup.name}`}
                        onClick={() => setDeleteTarget(backup.name)}
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                      </Button>
                    </span>
                  </Td>
                </Tr>
              ))}
              {backups.length === 0 && (
                <tr>
                  <td colSpan={7}>
                    <EmptyState
                      compact
                      title="No backup executions yet"
                      description="Click Back Up Now above to create your first snapshot."
                      icon={<Archive className="h-4 w-4" />}
                    />
                  </td>
                </tr>
              )}
            </Table>
          )}
        </CardContent>
        <div className="border-t border-line/50 bg-recessed/35 px-4 py-3 text-[11.5px] leading-relaxed text-faint">
          <span className="font-medium text-muted">Restoring: </span>
          {driver === "postgres" ? (
            <>
              Stop Meghify, then load the dump into an empty database with{" "}
              <code className="rounded bg-subtle px-1.5 py-0.5 text-[11px] text-ink">
                psql &quot;postgres://…&quot; &lt; panel-….sql
              </code>
              . Keep the panel stopped while restoring and start it afterwards.
            </>
          ) : (
            <>
              Stop Meghify, replace{" "}
              <code className="rounded bg-subtle px-1.5 py-0.5 text-[11px] text-ink">
                DATA_DIR/meghify.db
              </code>{" "}
              with the downloaded file, then start it again.
            </>
          )}
        </div>
      </Card>

      <ConfirmDialog
        open={deleteTarget !== null}
        onClose={() => setDeleteTarget(null)}
        onConfirm={() => deleteTarget && remove.mutate(deleteTarget)}
        title="Delete backup?"
        description={
          deleteTarget
            ? `Permanently delete "${deleteTarget}" from local storage. This cannot be undone.`
            : undefined
        }
        confirmLabel={remove.isPending ? "Deleting…" : "Delete backup"}
        requirePassword
        loading={remove.isPending}
      />

      <ConfirmDialog
        open={confirmAll}
        onClose={() => setConfirmAll(false)}
        onConfirm={() => removeAll.mutate()}
        title="Delete all backups?"
        description={`This permanently deletes all ${backups.length} backup archive${
          backups.length === 1 ? "" : "s"
        } from local storage. This cannot be undone.`}
        confirmLabel={removeAll.isPending ? "Deleting…" : "Delete all"}
        requirePassword
        loading={removeAll.isPending}
      />
    </div>
  );
}

export const Route = createFileRoute("/settings/backups")({
  component: BackupsPage,
});
