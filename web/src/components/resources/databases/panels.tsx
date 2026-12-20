import { useEffect, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  Camera,
  Download,
  FolderOpen,
  HardDrive,
  History,
  MoreHorizontal,
  RefreshCw,
} from "lucide-react";
import { toast } from "sonner";
import { api, ApiError, formatBytes } from "@/lib/api";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Select } from "@/components/ui/input";
import { Table, Td, Th, Tr } from "@/components/ui/table";
import { cn } from "@/lib/utils";
import type { DatabaseOperation } from "@/lib/types";

const errorText = (error: unknown) => (error instanceof Error ? error.message : String(error));

const ACTION_LABELS: Record<string, string> = {
  create: "Create",
  start: "Start",
  stop: "Stop",
  restart: "Restart",
  recreate: "Recreate",
};

/**
 * Deployment logs for a database: the recorded lifecycle operations
 * (create/start/stop/restart — image pulls and container lifecycle, the
 * same stream the Startup logs modal shows live). Pick any past operation
 * from the dropdown; the latest one polls while it runs. Admin-only
 * server-side (operations carry pull/lifecycle detail), like the modal.
 */
export function DatabaseDeploymentLogs({ databaseId }: { databaseId: string }) {
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const preRef = useRef<HTMLPreElement>(null);

  const operations = useQuery({
    queryKey: ["database-operations", databaseId],
    queryFn: () => api.get<DatabaseOperation[]>(`/databases/${databaseId}/operations?limit=20`),
    retry: false,
    refetchInterval: (query) =>
      query.state.data?.[0]?.status === "running" ? 1500 : false,
  });

  const ops = operations.data ?? [];
  const selected = ops.find((op) => op.id === selectedId) ?? ops[0];
  const tail = selected?.outputTail ?? "";

  useEffect(() => {
    const el = preRef.current;
    if (el) el.scrollTop = el.scrollHeight;
  }, [tail]);

  const download = () => {
    if (!selected) return;
    const blob = new Blob([selected.outputTail ?? ""], { type: "text/plain;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    const anchor = document.createElement("a");
    anchor.href = url;
    anchor.download = `database-${selected.action}-${selected.id.slice(0, 8)}.log`;
    anchor.click();
    URL.revokeObjectURL(url);
  };

  const isForbidden =
    operations.error instanceof ApiError && operations.error.status === 403;

  return (
    <Card className="overflow-hidden">
      <CardHeader>
        <CardTitle className="inline-flex items-center gap-2">
          <History className="h-4 w-4 text-muted" />
          Deployment logs
        </CardTitle>
        <div className="flex items-center gap-2">
          <Select
            value={selected?.id ?? ""}
            onChange={(event) => setSelectedId(event.target.value || null)}
            disabled={ops.length === 0}
            className="w-64"
            aria-label="Operation"
          >
            {ops.map((op) => (
              <option key={op.id} value={op.id}>
                {ACTION_LABELS[op.action] ?? op.action} · {op.status} ·{" "}
                {new Date(op.startedAt).toLocaleString()}
              </option>
            ))}
          </Select>
          <Button
            variant="ghost"
            size="icon"
            title="Refresh operations"
            disabled={operations.isFetching}
            onClick={() => void operations.refetch()}
          >
            <RefreshCw className={cn("h-3.5 w-3.5", operations.isFetching && "animate-spin")} />
          </Button>
          <Button
            variant="ghost"
            size="icon"
            title="Download the selected operation's log"
            disabled={!selected || tail === ""}
            onClick={download}
          >
            <Download className="h-3.5 w-3.5" />
          </Button>
        </div>
      </CardHeader>
      <CardContent className="space-y-2 p-0 px-0">
        <div className="px-4">
          {operations.isError ? (
            <p className="rounded-lg border border-danger/25 bg-danger/10 px-3 py-6 text-center text-[12px] text-danger">
              {errorText(operations.error)}
              {isForbidden && " Deployment logs are available to administrators."}
            </p>
          ) : operations.isLoading ? (
            <p className="py-6 text-center text-[12px] text-muted">Loading operations…</p>
          ) : !selected ? (
            <p className="py-6 text-center text-[12px] text-muted">
              No operations recorded yet — start, stop or restart the database and its log appears here.
            </p>
          ) : (
            <p className="flex flex-wrap items-center gap-2 text-[12px] text-muted">
              <span
                className={cn(
                  "h-2 w-2 rounded-full",
                  selected.status === "running" && "animate-pulse bg-amber-500",
                  selected.status === "completed" && "bg-emerald-500",
                  selected.status === "failed" && "bg-danger",
                )}
              />
              {ACTION_LABELS[selected.action] ?? selected.action} · {selected.status}
              {selected.finishedAt && selected.durationMs > 0 && (
                <span className="text-faint">
                  · {(selected.durationMs / 1000).toFixed(1)}s
                </span>
              )}
            </p>
          )}
          {selected?.error && (
            <p className="rounded-lg border border-danger/30 bg-danger/10 px-2.5 py-1.5 text-[11px] text-danger">
              {selected.error}
            </p>
          )}
        </div>
        <pre
          ref={preRef}
          className="max-h-[26rem] overflow-auto bg-[#0f1117] p-3.5 font-mono text-[11px] leading-relaxed whitespace-pre-wrap text-zinc-200"
        >
          {tail || "No output recorded for this operation."}
        </pre>
      </CardContent>
    </Card>
  );
}

interface DatabaseStorageInfo {
  name: string;
  destination: string;
  exists: boolean;
  mountpoint?: string;
  sizeBytes: number | null;
  backupCount: number;
  lastBackup?: { status: string; at: string; sizeBytes: number };
}

interface DatabaseBackup {
  id: string;
  status: string;
  sizeBytes: number;
  error?: string;
  createdAt: string;
  lastRunAt?: string;
}

/**
 * Persistent storage for a database (Coolify-style): the Docker volume that
 * holds the data, its in-container destination path, on-disk size while the
 * container runs, and the backup rollup. The volume is panel-managed — it
 * survives restarts/recreates and is removed only with the database itself,
 * so there is deliberately no "delete volume" action here (the Danger zone
 * delete removes record + volume together). Creating a backup and browsing
 * the data files are the row actions.
 */
export function DatabasePersistentStorage({
  databaseId,
  readOnly = false,
  onBrowseFiles,
}: {
  databaseId: string;
  readOnly?: boolean;
  onBrowseFiles?: (destination: string) => void;
}) {
  const queryClient = useQueryClient();
  const [menuOpen, setMenuOpen] = useState(false);
  const [showBackups, setShowBackups] = useState(false);

  const storage = useQuery({
    queryKey: ["database-storage", databaseId],
    queryFn: () => api.get<DatabaseStorageInfo>(`/databases/${databaseId}/storage`),
    retry: false,
  });

  const backups = useQuery({
    queryKey: ["database-backups", databaseId],
    queryFn: () => api.get<DatabaseBackup[]>(`/databases/${databaseId}/backups`),
    enabled: showBackups,
    retry: false,
  });

  const createBackup = useMutation({
    mutationFn: () => api.post(`/databases/${databaseId}/backups`, {}),
    onSuccess: () => {
      toast.success("Backup started — it will appear in the backups list");
      void queryClient.invalidateQueries({ queryKey: ["database-storage", databaseId] });
      void queryClient.invalidateQueries({ queryKey: ["database-backups", databaseId] });
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const info = storage.data;

  return (
    <Card>
      <CardHeader>
        <CardTitle className="inline-flex items-center gap-2">
          <HardDrive className="h-4 w-4 text-muted" />
          Persistent storage
        </CardTitle>
        <span className="rounded-md bg-recessed px-2 py-1 text-[11px] font-medium text-muted">
          Volumes ({info?.exists ? 1 : 0})
        </span>
      </CardHeader>
      <CardContent className="space-y-3">
        {storage.isError ? (
          <p className="rounded-lg border border-danger/25 bg-danger/10 px-3 py-6 text-center text-[12px] text-danger">
            {errorText(storage.error)}
          </p>
        ) : storage.isLoading || !info ? (
          <p className="py-6 text-center text-[12px] text-muted">Loading storage…</p>
        ) : (
          <>
            <Table
              head={
                <>
                  <Th>Storage name</Th>
                  <Th>Destination path</Th>
                  <Th>Size</Th>
                  <Th>Backup</Th>
                  <Th align="right">Actions</Th>
                </>
              }
            >
              <Tr>
                <Td className="font-mono text-[12px]">
                  <span title={info.mountpoint ?? info.name}>{info.name}</span>
                </Td>
                <Td className="font-mono text-[12px]">{info.destination}</Td>
                <Td className="tabular-nums text-muted">
                  {info.sizeBytes != null ? (
                    formatBytes(info.sizeBytes)
                  ) : (
                    <span title="Start the database to measure the on-disk size">—</span>
                  )}
                </Td>
                <Td className="text-muted">
                  {info.lastBackup ? (
                    <span>
                      {new Date(info.lastBackup.at).toLocaleDateString()}{" "}
                      <span className="text-faint">· {info.lastBackup.status}</span>
                    </span>
                  ) : (
                    "—"
                  )}
                </Td>
                <Td align="right">
                  <span className="relative inline-flex">
                    <Button
                      variant="ghost"
                      size="icon"
                      aria-label="Storage actions"
                      aria-haspopup="menu"
                      aria-expanded={menuOpen}
                      onClick={() => setMenuOpen((open) => !open)}
                    >
                      <MoreHorizontal className="h-3.5 w-3.5" />
                    </Button>
                    {menuOpen && (
                      <>
                        <span className="fixed inset-0 z-10" onClick={() => setMenuOpen(false)} />
                        <span className="absolute right-0 top-full z-20 mt-1 w-52 rounded-lg border border-line bg-recessed p-1 shadow-lg">
                          {!readOnly && (
                            <button
                              type="button"
                              className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-[12px] text-ink transition-colors hover:bg-subtle disabled:opacity-50"
                              disabled={createBackup.isPending}
                              onClick={() => {
                                setMenuOpen(false);
                                createBackup.mutate();
                              }}
                            >
                              <Camera className="h-3.5 w-3.5 text-muted" />
                              {createBackup.isPending ? "Starting backup…" : "Create backup"}
                            </button>
                          )}
                          <button
                            type="button"
                            className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-[12px] text-ink transition-colors hover:bg-subtle"
                            onClick={() => {
                              setMenuOpen(false);
                              setShowBackups((show) => !show);
                            }}
                          >
                            <History className="h-3.5 w-3.5 text-muted" />
                            {showBackups ? "Hide backups" : `View backups (${info.backupCount})`}
                          </button>
                          <button
                            type="button"
                            className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-[12px] text-ink transition-colors hover:bg-subtle"
                            onClick={() => {
                              setMenuOpen(false);
                              onBrowseFiles?.(info.destination);
                            }}
                          >
                            <FolderOpen className="h-3.5 w-3.5 text-muted" />
                            Browse data files
                          </button>
                        </span>
                      </>
                    )}
                  </span>
                </Td>
              </Tr>
            </Table>

            <p className="text-[11px] leading-relaxed text-faint">
              This volume holds the database data at{" "}
              <span className="font-mono">{info.destination}</span>. It is kept across restarts
              and image recreates, and is removed only when the database itself is deleted
              (Danger zone) — so there is no separate delete here.
            </p>

            {showBackups &&
              (backups.isLoading ? (
                <p className="py-4 text-center text-[12px] text-muted">Loading backups…</p>
              ) : backups.isError ? (
                <p className="rounded-lg border border-danger/25 bg-danger/10 px-3 py-4 text-center text-[12px] text-danger">
                  {errorText(backups.error)}
                </p>
              ) : (backups.data ?? []).length === 0 ? (
                <p className="py-4 text-center text-[12px] text-muted">
                  No backups yet — use “Create backup” in the actions menu.
                </p>
              ) : (
                <Table
                  head={
                    <>
                      <Th>Created</Th>
                      <Th>Status</Th>
                      <Th>Size</Th>
                      <Th>Error</Th>
                    </>
                  }
                >
                  {(backups.data ?? []).map((backup) => (
                    <Tr key={backup.id}>
                      <Td className="whitespace-nowrap tabular-nums text-muted">
                        {new Date(backup.lastRunAt ?? backup.createdAt).toLocaleString()}
                      </Td>
                      <Td>
                        <span
                          className={cn(
                            "rounded-full px-2 py-0.5 text-[11px] font-medium",
                            backup.status === "completed" && "bg-ok/15 text-ok",
                            backup.status === "failed" && "bg-danger/12 text-danger",
                            backup.status !== "completed" &&
                              backup.status !== "failed" &&
                              "bg-recessed text-muted",
                          )}
                        >
                          {backup.status}
                        </span>
                      </Td>
                      <Td className="tabular-nums text-muted">
                        {backup.sizeBytes > 0 ? formatBytes(backup.sizeBytes) : "—"}
                      </Td>
                      <Td className="max-w-56 truncate text-danger">
                        <span title={backup.error ?? ""}>{backup.error ?? "—"}</span>
                      </Td>
                    </Tr>
                  ))}
                </Table>
              ))}
          </>
        )}
      </CardContent>
    </Card>
  );
}
