import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ChevronLeft, FileText, Folder, FolderOpen, RefreshCw, Save } from "lucide-react";
import { toast } from "sonner";
import { api, formatBytes } from "@/lib/api";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Textarea } from "@/components/ui/input";
import { cn } from "@/lib/utils";

const errorText = (error: unknown) => (error instanceof Error ? error.message : String(error));

interface FileEntry {
  name: string;
  dir: boolean;
  size: number;
  modifiedAt: number;
}

interface ListResponse {
  path: string;
  entries: FileEntry[];
}

interface ReadResponse {
  path: string;
  content: string;
  size: number;
}

/**
 * Files section for a workload page (application or database): browse the
 * live container's filesystem one directory at a time (tar-stream listing
 * server-side), open text files in an editor and save them back into the
 * container. Writes are admin-only server-side; readOnly hides editing.
 */
export function ContainerFiles({
  basePath,
  readOnly = false,
}: {
  basePath: string;
  readOnly?: boolean;
}) {
  const queryClient = useQueryClient();
  const [dir, setDir] = useState("/");
  const [editing, setEditing] = useState<{ path: string; content: string } | null>(null);
  const [draft, setDraft] = useState("");

  const listing = useQuery({
    queryKey: ["container-files", basePath, dir],
    queryFn: () =>
      api.get<ListResponse>(`${basePath}/files?path=${encodeURIComponent(dir)}`),
    retry: false,
  });

  const openFile = async (entry: FileEntry) => {
    const target = dir === "/" ? `/${entry.name}` : `${dir}/${entry.name}`;
    if (entry.dir) {
      setEditing(null);
      setDir(target);
      return;
    }
    try {
      const file = await api.get<ReadResponse>(
        `${basePath}/files/read?path=${encodeURIComponent(target)}`,
      );
      setEditing({ path: file.path, content: file.content });
      setDraft(file.content);
    } catch (error) {
      toast.error(errorText(error));
    }
  };

  const save = useMutation({
    mutationFn: () =>
      api.put(`${basePath}/files?path=${encodeURIComponent(editing?.path ?? "")}`, {
        content: draft,
      }),
    onSuccess: () => {
      toast.success("File saved in the container");
      setEditing((current) => (current ? { ...current, content: draft } : current));
      void queryClient.invalidateQueries({ queryKey: ["container-files", basePath, dir] });
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const segments = dir.split("/").filter(Boolean);
  const dirty = editing !== null && draft !== editing.content;

  return (
    <Card>
      <CardHeader>
        <CardTitle className="inline-flex items-center gap-2">
          <FolderOpen className="h-4 w-4 text-muted" />
          Files
        </CardTitle>
        <Button
          variant="ghost"
          size="icon"
          title="Refresh listing"
          disabled={listing.isFetching}
          onClick={() => void listing.refetch()}
        >
          <RefreshCw className={cn("h-3.5 w-3.5", listing.isFetching && "animate-spin")} />
        </Button>
      </CardHeader>
      <CardContent className="space-y-3">
        {editing ? (
          <>
            <div className="flex flex-wrap items-center gap-2">
              <Button
                variant="neutral"
                size="sm"
                onClick={() => {
                  setEditing(null);
                  setDraft("");
                }}
              >
                <ChevronLeft className="h-3.5 w-3.5" />
                All files
              </Button>
              <span className="min-w-0 flex-1 truncate font-mono text-[12px] text-ink" title={editing.path}>
                {editing.path}
              </span>
              <span className="text-[11px] tabular-nums text-faint">
                {formatBytes(new Blob([draft]).size)}
              </span>
              {!readOnly && (
                <Button
                  variant="primary"
                  size="sm"
                  disabled={!dirty || save.isPending}
                  onClick={() => save.mutate()}
                >
                  <Save className="h-3.5 w-3.5" />
                  {save.isPending ? "Saving…" : dirty ? "Save changes" : "Saved"}
                </Button>
              )}
            </div>
            <Textarea
              value={draft}
              readOnly={readOnly}
              onChange={(event) => setDraft(event.target.value)}
              rows={18}
              spellCheck={false}
              className="font-mono text-[12px] leading-relaxed"
              aria-label={`Edit ${editing.path}`}
            />
            {readOnly && <p className="text-[11px] text-faint">Read-only — administrators can edit files.</p>}
          </>
        ) : (
          <>
            <div className="flex flex-wrap items-center gap-1 text-[12px]">
              <button
                type="button"
                className="rounded px-1.5 py-0.5 font-mono text-muted transition-colors hover:bg-recessed hover:text-ink"
                onClick={() => setDir("/")}
              >
                /
              </button>
              {segments.map((segment, index) => {
                const target = "/" + segments.slice(0, index + 1).join("/");
                return (
                  <span key={target} className="inline-flex items-center gap-1">
                    <span className="text-faint">/</span>
                    <button
                      type="button"
                      className="rounded px-1.5 py-0.5 font-mono text-muted transition-colors hover:bg-recessed hover:text-ink"
                      onClick={() => setDir(target)}
                    >
                      {segment}
                    </button>
                  </span>
                );
              })}
            </div>

            {listing.isError ? (
              <p className="rounded-lg border border-danger/25 bg-danger/10 px-3 py-6 text-center text-[12px] text-danger">
                {errorText(listing.error)}
              </p>
            ) : listing.isLoading ? (
              <p className="py-6 text-center text-[12px] text-muted">Loading files…</p>
            ) : (listing.data?.entries ?? []).length === 0 ? (
              <p className="py-6 text-center text-[12px] text-muted">This directory is empty.</p>
            ) : (
              <ul className="divide-y divide-line/45">
                {(listing.data?.entries ?? []).map((entry) => (
                  <li key={entry.name}>
                    <button
                      type="button"
                      onClick={() => void openFile(entry)}
                      className="flex w-full items-center gap-2.5 rounded-md px-2 py-2 text-left transition-colors hover:bg-recessed"
                    >
                      {entry.dir ? (
                        <Folder className="h-4 w-4 shrink-0 text-brand" />
                      ) : (
                        <FileText className="h-4 w-4 shrink-0 text-faint" />
                      )}
                      <span className="min-w-0 flex-1 truncate font-mono text-[12.5px] text-ink">
                        {entry.name}
                      </span>
                      <span className="tabular-nums text-[11px] text-faint">
                        {entry.dir ? "—" : formatBytes(entry.size)}
                      </span>
                      <span className="tabular-nums text-[11px] text-faint">
                        {entry.modifiedAt > 0
                          ? new Date(entry.modifiedAt * 1000).toLocaleString()
                          : ""}
                      </span>
                    </button>
                  </li>
                ))}
              </ul>
            )}
          </>
        )}
      </CardContent>
    </Card>
  );
}
