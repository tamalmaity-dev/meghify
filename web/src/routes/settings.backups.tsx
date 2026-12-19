import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";
import { Archive, Clock, Download, Trash2 } from "lucide-react";
import { toast } from "sonner";
import { api, formatBytes, formatDate } from "@/lib/api";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input, Label, Switch } from "@/components/ui/input";
import { Table, Td, Th, Tr } from "@/components/ui/table";
import type { PanelBackup, PanelBackupList, PanelBackupSettings } from "@/lib/types";

const errorText = (error: unknown) => (error instanceof Error ? error.message : String(error));

const SCHEDULE_PRESETS = [
  { label: "Every 6 hours", value: "0 */6 * * *" },
  { label: "Daily", value: "0 3 * * *" },
  { label: "Weekly", value: "0 3 * * 0" },
] as const;

/**
 * Backups of the panel's own database. The artifacts are plain files under
 * DATA_DIR/backups/panel (SQLite snapshot or pg_dump), so they survive losing
 * the database they came from and can be downloaded straight from here.
 */
export function BackupsPage() {
  const queryClient = useQueryClient();
  const [confirming, setConfirming] = useState<string | null>(null);
  const [confirmAll, setConfirmAll] = useState(false);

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
      toast.success("Backup schedule saved");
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
      setConfirming(null);
      toast.success("Backup deleted");
      await queryClient.invalidateQueries({ queryKey: ["panel-backups"] });
    },
    onError: (error) => {
      setConfirming(null);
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

  const driver = list.data?.driver ?? "";
  const backups = list.data?.backups ?? [];
  const driverLabel =
    driver === "postgres" ? "PostgreSQL" : driver === "sqlite" ? "SQLite" : driver || "database";

  return (
    <>
      <Card className="mb-4">
        <CardHeader>
          <CardTitle>Scheduled backups</CardTitle>
          <span className="text-[11px] text-faint">
            {form?.enabled ? "Automatic" : "Manual only"}
          </span>
        </CardHeader>
        <CardContent className="space-y-4">
          <div className="flex items-start justify-between gap-4">
            <div>
              <p className="text-[13px] font-medium text-ink">Back up this database automatically</p>
              <p className="mt-0.5 text-[11.5px] leading-relaxed text-muted">
                Runs on the schedule below. Manual backups are always available from the list.
              </p>
            </div>
            <Switch
              checked={form?.enabled ?? false}
              onChange={() => patch({ enabled: !form?.enabled })}
              aria-label="Enable scheduled backups"
            />
          </div>

          {form && (
            <>
              <div className="grid gap-3 sm:grid-cols-2">
                <div>
                  <Label htmlFor="backup-schedule">Frequency (cron)</Label>
                  <Input
                    id="backup-schedule"
                    value={form.schedule}
                    onChange={(event) => patch({ schedule: event.target.value })}
                    placeholder="0 3 * * *"
                    className="font-mono"
                    spellCheck={false}
                    autoComplete="off"
                  />
                  <div className="mt-1.5 flex flex-wrap gap-1">
                    {SCHEDULE_PRESETS.map((preset) => (
                      <button
                        key={preset.value}
                        type="button"
                        onClick={() => patch({ schedule: preset.value })}
                        className="rounded-full border border-line/70 bg-base px-2 py-0.5 text-[10.5px] text-muted transition-colors hover:border-brand/40 hover:text-ink"
                      >
                        {preset.label}
                      </button>
                    ))}
                  </div>
                  <p className="mt-1 text-[11px] text-faint">
                    Five-field cron in the server&apos;s timezone.
                  </p>
                </div>
                <div>
                  <Label htmlFor="backup-retention">Keep backups for (days)</Label>
                  <Input
                    id="backup-retention"
                    type="number"
                    min={0}
                    max={365}
                    value={form.retentionDays}
                    onChange={(event) =>
                      patch({ retentionDays: Number(event.target.value) || 0 })
                    }
                  />
                  <p className="mt-1 text-[11px] leading-relaxed text-faint">
                    Older backups are deleted automatically - set 3 to keep only the last
                    three days. 0 keeps everything (up to 100 files).
                  </p>
                </div>
              </div>
              <div className="flex items-center justify-between gap-2 border-t border-line/50 pt-3">
                <span className="flex items-center gap-1.5 text-[11px] text-faint">
                  <Clock className="h-3.5 w-3.5" />
                  The schedule is checked every minute; no restart is needed.
                </span>
                <Button
                  variant="primary"
                  size="sm"
                  disabled={!isDirty || saveSettings.isPending}
                  onClick={() => form && saveSettings.mutate(form)}
                >
                  {saveSettings.isPending ? "Saving…" : "Save schedule"}
                </Button>
              </div>
            </>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>Panel database backups</CardTitle>
          {driver && <Badge>{driverLabel}</Badge>}
        </CardHeader>
        <CardContent className="space-y-4">
          <p className="text-[12px] leading-relaxed text-muted">
            A backup captures the panel's own control-plane database: accounts, projects,
            applications, databases, object storage, managed services and settings. It does not
            include other files in DATA_DIR (build logs, workspaces, deployments).
          </p>

          <div className="rounded-lg border border-warn/25 bg-warn/10 px-3 py-2 text-[11px] leading-relaxed text-warn">
            Sealed secrets inside a backup (environment variables, SSH keys, TOTP seeds) can only
            be read with the same AUTH_SECRET. Keep a copy of AUTH_SECRET and
            DATA_DIR/database.json together with your backups.
          </div>

          <div className="flex flex-wrap items-center justify-between gap-2 border-y border-line/50 py-3">
            <span className="text-[11.5px] text-faint">
              Stored in DATA_DIR/backups/panel
              {form && form.retentionDays > 0
                ? ` · kept ${form.retentionDays} day${form.retentionDays === 1 ? "" : "s"}`
                : " · kept until deleted (max 100)"}
            </span>
            <span className="flex items-center gap-1.5">
              {confirmAll ? (
                <>
                  <Button
                    variant="danger"
                    size="sm"
                    disabled={removeAll.isPending}
                    onClick={() => removeAll.mutate()}
                  >
                    {removeAll.isPending ? "Deleting…" : "Confirm delete all"}
                  </Button>
                  <Button variant="ghost" size="sm" onClick={() => setConfirmAll(false)}>
                    Cancel
                  </Button>
                </>
              ) : (
                <Button
                  variant="danger"
                  size="sm"
                  disabled={backups.length === 0}
                  onClick={() => setConfirmAll(true)}
                >
                  <Trash2 className="h-3.5 w-3.5" />
                  Delete all
                </Button>
              )}
              <Button
                variant="primary"
                size="sm"
                onClick={() => create.mutate()}
                disabled={create.isPending}
              >
                <Archive className="h-3.5 w-3.5" />
                {create.isPending ? "Creating backup…" : "Create backup"}
              </Button>
            </span>
          </div>

          {list.isLoading ? (
            <p className="py-6 text-center text-[12px] text-muted">Loading backups…</p>
          ) : list.isError ? (
            <p className="py-6 text-center text-[12px] text-danger">
              Could not load backups - only administrators can manage them. {errorText(list.error)}
            </p>
          ) : (
            <Table
              head={
                <>
                  <Th>Backup</Th>
                  <Th>Type</Th>
                  <Th>Created</Th>
                  <Th align="right">Size</Th>
                  <Th align="right">Actions</Th>
                </>
              }
            >
              {backups.map((backup) => (
                <Tr key={backup.name}>
                  <Td>
                    <span className="font-mono text-[12px] text-ink">{backup.name}</span>
                  </Td>
                  <Td>
                    <Badge>{backup.kind === "sqlite" ? "SQLite" : "PostgreSQL"}</Badge>
                  </Td>
                  <Td className="whitespace-nowrap text-muted">{formatDate(backup.createdAt)}</Td>
                  <Td align="right" className="whitespace-nowrap tabular-nums text-muted">
                    {formatBytes(backup.sizeBytes)}
                  </Td>
                  <Td align="right">
                    <span className="inline-flex items-center gap-1">
                      <a
                        href={`/api/panel-backups/${encodeURIComponent(backup.name)}`}
                        download
                        className="inline-flex h-7 items-center gap-1 rounded-md border border-line/70 bg-base px-2 text-[11px] text-muted transition-colors hover:border-brand/40 hover:text-ink"
                      >
                        <Download className="h-3 w-3" />
                        Download
                      </a>
                      {confirming === backup.name ? (
                        <Button
                          variant="danger"
                          size="sm"
                          className="h-7 px-2 text-[11px]"
                          disabled={remove.isPending}
                          onClick={() => remove.mutate(backup.name)}
                        >
                          {remove.isPending ? "Deleting…" : "Confirm delete"}
                        </Button>
                      ) : (
                        <Button
                          variant="ghost"
                          size="icon"
                          className="h-7 w-7"
                          title="Delete backup"
                          aria-label={`Delete ${backup.name}`}
                          onClick={() => setConfirming(backup.name)}
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                        </Button>
                      )}
                    </span>
                  </Td>
                </Tr>
              ))}
              {backups.length === 0 && (
                <tr>
                  <td colSpan={5} className="px-4 py-8 text-center text-[12px] text-muted">
                    No backups yet - create one above.
                  </td>
                </tr>
              )}
            </Table>
          )}

          <div className="space-y-1.5 text-[11px] leading-relaxed text-faint">
            <p className="font-medium text-muted">Restoring</p>
            {driver === "postgres" ? (
              <p>
                Stop Meghify, then load the dump into an empty database:{" "}
                <span className="font-mono text-muted">psql "postgres://…" &lt; panel-….sql</span>.
                Keep the panel stopped while restoring and start it afterwards.
              </p>
            ) : (
              <p>
                Stop Meghify, replace{" "}
                <span className="font-mono text-muted">DATA_DIR/meghify.db</span> with the
                downloaded file, then start it again.
              </p>
            )}
          </div>
        </CardContent>
      </Card>
    </>
  );
}

export const Route = createFileRoute("/settings/backups")({
  component: BackupsPage,
});
