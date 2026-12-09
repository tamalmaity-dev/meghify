import { useEffect, useMemo, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";
import { Eraser, RefreshCw, Search, Trash2 } from "lucide-react";
import { toast } from "sonner";
import { api, formatBytes } from "@/lib/api";
import { useSession } from "@/lib/session";
import { PageHeader } from "@/components/app-shell";
import { DockerCleanupPanel } from "@/components/docker-cleanup";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input, Label } from "@/components/ui/input";
import { Table, Td, Th, Tr } from "@/components/ui/table";
import { cn } from "@/lib/utils";
import type {
  DockerImageInventoryRow,
  DockerImageRemoveResult,
  DockerResourceLimits,
} from "@/lib/types";

const errorText = (error: unknown) => (error instanceof Error ? error.message : String(error));

/** Repository part of an image reference (mirrors the backend's repoOf). */
function repoOf(tag: string): string {
  const colon = tag.lastIndexOf(":");
  return colon > tag.lastIndexOf("/") ? tag.slice(0, colon) : tag;
}

function shortId(id: string): string {
  return id.replace(/^sha256:/, "").slice(0, 12);
}

/**
 * Cleanup: every image on the engine, split into active (a running
 * container was created from it — protected, never selectable) and unused
 * (selectable). Bulk-select by retention ("keep newest N per repository",
 * defaulting to the panel's IMAGE_KEEP) or hand-pick, then delete the
 * selection in one call. The server re-checks running usage before every
 * removal, so a stale page cannot delete a live image.
 */
export function CleanupPage() {
  const { user } = useSession();
  const isAdmin = user?.role === "admin";
  const queryClient = useQueryClient();

  const [selected, setSelected] = useState<ReadonlySet<string>>(new Set());
  const [filter, setFilter] = useState("");
  // Default to showing everything: with the panel-built filter on, a server
  // whose unused images are all foreign (base images, stopped-referenced
  // helpers) renders a misleadingly empty Unused table.
  const [managedOnly, setManagedOnly] = useState(false);
  const [keepN, setKeepN] = useState("1");
  const [confirmDelete, setConfirmDelete] = useState(false);

  const inventory = useQuery({
    queryKey: ["docker-image-inventory"],
    queryFn: () => api.get<DockerImageInventoryRow[]>("/docker/images"),
    refetchInterval: 30_000,
  });
  const limits = useQuery({
    queryKey: ["docker-limits"],
    queryFn: () => api.get<DockerResourceLimits>("/docker/limits"),
  });

  // Default the retention input to the panel's configured IMAGE_KEEP.
  useEffect(() => {
    if (limits.data) {
      setKeepN(String(Math.max(0, limits.data.imageKeep || 1)));
    }
  }, [limits.data]);

  const rows = useMemo(() => inventory.data ?? [], [inventory.data]);
  const visible = useMemo(() => {
    const needle = filter.trim().toLowerCase();
    return rows.filter((row) => {
      if (managedOnly && !row.managed) return false;
      if (!needle) return true;
      return (
        row.tags.some((tag) => tag.toLowerCase().includes(needle)) ||
        row.id.toLowerCase().includes(needle)
      );
    });
  }, [rows, filter, managedOnly]);

  const activeRows = visible.filter((row) => row.active);
  const unusedRows = visible.filter((row) => !row.active);
  const unusedAll = rows.filter((row) => !row.active);
  const unusedHidden = unusedAll.length - unusedRows.length;
  const maxSize = Math.max(1, ...rows.map((row) => row.sizeBytes));

  const selectedRows = useMemo(
    () => rows.filter((row) => selected.has(row.id) && !row.active),
    [rows, selected],
  );
  const selectedBytes = selectedRows.reduce((sum, row) => sum + row.sizeBytes, 0);

  const toggle = (id: string) => {
    setConfirmDelete(false);
    setSelected((current) => {
      const next = new Set(current);
      if (next.has(id)) {
        next.delete(id);
      } else {
        next.add(id);
      }
      return next;
    });
  };

  const selectBeyondKeep = () => {
    const keep = Math.max(0, Math.floor(Number(keepN) || 0));
    const scope = managedOnly ? rows.filter((row) => row.managed) : rows;
    const perRepo = new Map<string, DockerImageInventoryRow[]>();
    for (const row of scope) {
      const key = row.tags.length > 0 ? repoOf(row.tags[0]) : row.id;
      const group = perRepo.get(key) ?? [];
      group.push(row);
      perRepo.set(key, group);
    }
    const victims = new Set<string>();
    for (const group of perRepo.values()) {
      group.sort((a, b) => b.createdAt - a.createdAt);
      for (const [index, row] of group.entries()) {
        if (index >= keep && !row.active) {
          victims.add(row.id);
        }
      }
    }
    setSelected(victims);
    setConfirmDelete(false);
    toast.success(
      victims.size === 0
        ? `Nothing unused beyond the newest ${keep} per repository`
        : `Selected ${victims.size} unused image${victims.size === 1 ? "" : "s"} beyond the newest ${keep} per repository`,
    );
  };

  const remove = useMutation({
    mutationFn: () =>
      api.post<DockerImageRemoveResult>("/docker/images/remove", {
        images: selectedRows.map((row) => ({ id: row.id, tags: row.tags })),
      }),
    onSuccess: (result) => {
      setSelected(new Set());
      setConfirmDelete(false);
      void queryClient.invalidateQueries({ queryKey: ["docker-image-inventory"] });
      void queryClient.invalidateQueries({ queryKey: ["docker-df"] });
      void queryClient.invalidateQueries({ queryKey: ["docker-df-resources"] });
      void queryClient.invalidateQueries({ queryKey: ["docker-container-usage"] });
      const notes = [
        `${result.removed} image${result.removed === 1 ? "" : "s"} removed (~${formatBytes(result.reclaimedBytes)} reclaimed)`,
        result.skipped.length > 0
          ? `${result.skipped.length} skipped (in use by a running container)`
          : null,
        result.failed.length > 0
          ? `${result.failed.length} could not be removed (still referenced)`
          : null,
      ].filter(Boolean);
      if (result.removed > 0) {
        toast.success(notes.join(" · "));
      } else {
        toast.error(notes.join(" · "));
      }
    },
    onError: (error) => toast.error(errorText(error)),
  });

  if (!isAdmin) {
    return (
      <>
        <PageHeader title="Cleanup" description="Review and remove unused Docker images." />
        <Card>
          <CardContent className="py-8 text-center text-[12.5px] text-muted">
            Image cleanup is available to administrators only.
          </CardContent>
        </Card>
      </>
    );
  }

  return (
    <>
      <PageHeader
        title="Cleanup"
        description="Every image on this server, split into active (protected) and unused. Select unused images — by hand, or beyond a keep-newest-N retention — and remove them."
      />

      <div className="mb-4 grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
        <Tile
          label="Images"
          value={String(rows.length)}
          hint={rows.length ? formatBytes(rows.reduce((s, r) => s + r.sizeBytes, 0)) : "-"}
        />
        <Tile
          label="Active"
          value={String(rows.filter((r) => r.active).length)}
          hint="in use by a running container"
        />
        <Tile
          label="Unused"
          value={String(unusedAll.length)}
          hint={
            unusedAll.length
              ? `~${formatBytes(unusedAll.reduce((s, r) => s + r.sizeBytes, 0))} reclaimable`
              : "nothing to reclaim"
          }
        />
        <Tile
          label="Selected"
          value={String(selectedRows.length)}
          hint={selectedRows.length ? `~${formatBytes(selectedBytes)}` : "nothing picked yet"}
        />
      </div>

      <div className="mb-5">
        <DockerCleanupPanel />
      </div>

      <Card className="mb-4">
        <CardContent className="flex flex-wrap items-end gap-3 pt-4">
          <div className="min-w-52 flex-1">
            <Label htmlFor="cleanup-filter">Filter images</Label>
            <div className="relative">
              <Search className="pointer-events-none absolute left-2.5 top-2.5 h-3.5 w-3.5 text-faint" />
              <Input
                id="cleanup-filter"
                value={filter}
                onChange={(event) => setFilter(event.target.value)}
                placeholder="orchid-oaks, postgres, sha256:…"
                className="pl-8"
                autoComplete="off"
                spellCheck={false}
              />
            </div>
          </div>
          <label className="flex items-center gap-2 pb-2 text-[12px] text-muted">
            <input
              type="checkbox"
              className="h-3.5 w-3.5"
              checked={managedOnly}
              onChange={(event) => setManagedOnly(event.target.checked)}
            />
            Panel-built images only
          </label>
          <div className="w-36">
            <Label htmlFor="cleanup-keep">Keep newest per repo</Label>
            <Input
              id="cleanup-keep"
              type="number"
              min={0}
              step={1}
              value={keepN}
              onChange={(event) => setKeepN(event.target.value)}
              className="font-mono"
            />
          </div>
          <Button variant="neutral" size="sm" onClick={selectBeyondKeep}>
            <Eraser className="h-3.5 w-3.5" />
            Select unused beyond keep
          </Button>
          <Button
            variant="neutral"
            size="sm"
            onClick={() => {
              setSelected(new Set(unusedRows.map((row) => row.id)));
              setConfirmDelete(false);
            }}
          >
            Select all unused shown
          </Button>
          <Button
            variant="neutral"
            size="sm"
            disabled={selectedRows.length === 0}
            onClick={() => {
              setSelected(new Set());
              setConfirmDelete(false);
            }}
          >
            Clear
          </Button>
          <Button
            variant="neutral"
            size="sm"
            disabled={inventory.isFetching}
            onClick={() => void inventory.refetch()}
          >
            <RefreshCw className={cn("h-3.5 w-3.5", inventory.isFetching && "animate-spin")} />
            Refresh
          </Button>
        </CardContent>
      </Card>

      {inventory.data && rows.length > 0 && visible.length === 0 && (
        <div className="mb-4 flex items-start gap-2 rounded-lg border border-warn/25 bg-warn/10 px-3 py-2 text-[11.5px] leading-relaxed text-warn">
          <span>
            {rows.length} image{rows.length === 1 ? "" : "s"} exist but are hidden by the
            current filter — turn off “Panel-built images only” or clear the search to see
            them.
          </span>
        </div>
      )}

      <ImageTable
        title="Active — protected while a container is running"
        rows={activeRows}
        selected={selected}
        onToggle={toggle}
        maxSize={maxSize}
        emptyText={
          inventory.isError
            ? `Image inventory unavailable — ${errorText(inventory.error)}`
            : "No active images match."
        }
      />
      <ImageTable
        title="Unused — selectable for removal"
        rows={unusedRows}
        selected={selected}
        onToggle={toggle}
        maxSize={maxSize}
        emptyText={
          inventory.isLoading
            ? "Loading images…"
            : unusedHidden > 0
              ? `No unused images match the current filter — ${unusedHidden} unused hidden (turn off “Panel-built images only” or clear the search).`
              : "No unused images — everything on this server is in use."
        }
      />

      <Card className="mb-4">
        <CardContent className="flex flex-wrap items-center justify-between gap-3 pt-4">
          <p className="text-[12px] leading-relaxed text-muted">
            Deleting an image removes all of its tags shown here. Images a
            running container was created from are refused by the server
            even if selected from a stale view; images only referenced by
            stopped containers may be refused by the engine until those
            containers go. Automatic retention still applies after every
            deploy (<span className="font-mono">IMAGE_KEEP</span>, default 1)
            and in scheduled cleanup.
          </p>
          <div className="flex items-center gap-2">
            {selectedRows.length > 0 && (
              <span className="text-[12px] tabular-nums text-muted">
                {selectedRows.length} selected · ~{formatBytes(selectedBytes)}
              </span>
            )}
            <Button
              variant="danger"
              size="sm"
              disabled={selectedRows.length === 0 || remove.isPending}
              onClick={() => {
                if (!confirmDelete) {
                  setConfirmDelete(true);
                  return;
                }
                remove.mutate();
              }}
            >
              <Trash2 className="h-3.5 w-3.5" />
              {remove.isPending
                ? "Removing…"
                : confirmDelete
                  ? `Confirm delete ${selectedRows.length} image${selectedRows.length === 1 ? "" : "s"}`
                  : "Delete selected"}
            </Button>
            {confirmDelete && (
              <Button variant="neutral" size="sm" onClick={() => setConfirmDelete(false)}>
                Cancel
              </Button>
            )}
          </div>
        </CardContent>
      </Card>
    </>
  );
}

function Tile({ label, value, hint }: { label: string; value: string; hint: string }) {
  return (
    <Card>
      <CardContent className="pt-4">
        <div className="text-[22px] font-semibold tabular-nums text-ink">{value}</div>
        <div className="text-[11px] font-medium text-muted">{label}</div>
        <div className="mt-0.5 text-[11px] tabular-nums text-faint">{hint}</div>
      </CardContent>
    </Card>
  );
}

function ImageTable({
  title,
  rows,
  selected,
  onToggle,
  maxSize,
  emptyText,
}: {
  title: string;
  rows: DockerImageInventoryRow[];
  selected: ReadonlySet<string>;
  onToggle: (id: string) => void;
  maxSize: number;
  emptyText: string;
}) {
  return (
    <Card className="mb-4">
      <CardHeader>
        <CardTitle>{title}</CardTitle>
      </CardHeader>
      <CardContent className="p-0">
        <Table
          head={
            <>
              <Th className="w-10" />
              <Th>Image</Th>
              <Th>Size</Th>
              <Th>Created</Th>
              <Th align="right">Status</Th>
            </>
          }
        >
          {rows.map((row) => (
            <Tr key={row.id}>
              <Td>
                <input
                  type="checkbox"
                  className="h-3.5 w-3.5"
                  checked={!row.active && selected.has(row.id)}
                  disabled={row.active}
                  onChange={() => onToggle(row.id)}
                  aria-label={`Select ${row.tags[0] ?? shortId(row.id)}`}
                />
              </Td>
              <Td>
                <div className="font-mono text-[12px] font-medium text-ink" title={row.tags.join(", ")}>
                  {row.tags[0] ?? `sha256:${shortId(row.id)}`}
                  {row.tags.length > 1 && (
                    <span className="text-faint"> +{row.tags.length - 1} more</span>
                  )}
                </div>
                <div className="font-mono text-[10.5px] text-faint">sha256:{shortId(row.id)}</div>
              </Td>
              <Td className="min-w-28">
                <span className="tabular-nums text-[12px] text-ink">{formatBytes(row.sizeBytes)}</span>
                <div className="mt-1 h-1.5 w-full overflow-hidden rounded-full bg-subtle">
                  <div
                    className={cn(
                      "h-full rounded-full transition-[width] duration-500",
                      row.active ? "bg-brand-solid" : "bg-warn",
                    )}
                    style={{ width: `${Math.max(2, Math.round((row.sizeBytes / maxSize) * 100))}%` }}
                  />
                </div>
              </Td>
              <Td className="tabular-nums text-muted">
                {row.createdAt > 0
                  ? new Date(row.createdAt * 1000).toLocaleDateString()
                  : "-"}
              </Td>
              <Td align="right">
                <div className="flex flex-wrap justify-end gap-1">
                  {row.active ? (
                    <span className="rounded-full bg-ok/10 px-2 py-0.5 text-[10.5px] font-medium text-ok">
                      Active
                    </span>
                  ) : (
                    <span className="rounded-full bg-subtle px-2 py-0.5 text-[10.5px] font-medium text-muted">
                      Unused
                    </span>
                  )}
                  {row.stoppedRef && (
                    <span
                      className="rounded-full bg-warn/10 px-2 py-0.5 text-[10.5px] font-medium text-warn"
                      title="Only stopped containers reference this image; the engine may refuse deletion until they are removed"
                    >
                      Stopped container
                    </span>
                  )}
                  {row.managed && (
                    <span className="rounded-full bg-subtle px-2 py-0.5 text-[10.5px] font-medium text-faint">
                      Panel-built
                    </span>
                  )}
                </div>
              </Td>
            </Tr>
          ))}
          {rows.length === 0 && (
            <tr>
              <td colSpan={5} className="px-4 py-8 text-center text-[12px] text-muted">
                {emptyText}
              </td>
            </tr>
          )}
        </Table>
      </CardContent>
    </Card>
  );
}

export const Route = createFileRoute("/cleanup")({
  component: CleanupPage,
});
