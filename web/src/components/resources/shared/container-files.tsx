import { useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ChevronDown,
  ChevronLeft,
  Download,
  FilePlus2,
  FileText,
  Folder,
  FolderOpen,
  FolderPlus,
  MoreHorizontal,
  RefreshCw,
  Save,
  Trash2,
  Upload,
} from "lucide-react";
import { toast } from "sonner";
import { API_BASE, api, formatBytes } from "@/lib/api";
import { Button } from "@/components/ui/button";
import { Link } from "@/components/ui/link";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input, Label, Textarea } from "@/components/ui/input";
import { Modal } from "@/components/ui/modal";
import { Table, Td, Th, Tr } from "@/components/ui/table";
import { cn } from "@/lib/utils";

const errorText = (error: unknown) => (error instanceof Error ? error.message : String(error));

interface FileEntry {
  name: string;
  dir: boolean;
  size: number;
  modifiedAt: number;
  perms: string;
  owner: string;
  group: string;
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

function joinPath(dir: string, name: string): string {
  return dir === "/" ? `/${name}` : `${dir}/${name}`;
}

/**
 * Files section for a workload page (application or database): browse the
 * live container's filesystem (breadcrumb + listing with perms/owner/group),
 * open text files in an editor, create files/folders, upload, download and
 * delete entries, and save edits back into the container. Writes are
 * admin-only server-side; readOnly hides every write control.
 */
export function ContainerFiles({
  basePath,
  readOnly = false,
  initialDir = "/",
}: {
  basePath: string;
  readOnly?: boolean;
  initialDir?: string;
}) {
  const queryClient = useQueryClient();
  const [dir, setDir] = useState(initialDir);
  const [editing, setEditing] = useState<{ path: string; content: string } | null>(null);
  const [draft, setDraft] = useState("");
  const [menuOpen, setMenuOpen] = useState(false);
  const [creating, setCreating] = useState<"file" | "folder" | null>(null);
  const [newName, setNewName] = useState("");
  const [rowMenu, setRowMenu] = useState<string | null>(null);
  const uploadRef = useRef<HTMLInputElement>(null);

  const listing = useQuery({
    queryKey: ["container-files", basePath, dir],
    queryFn: () =>
      api.get<ListResponse>(`${basePath}/files?path=${encodeURIComponent(dir)}`),
    retry: false,
  });

  const invalidate = () =>
    void queryClient.invalidateQueries({ queryKey: ["container-files", basePath, dir] });

  const openFile = async (entry: FileEntry) => {
    const target = joinPath(dir, entry.name);
    if (entry.dir) {
      setEditing(null);
      setDir(target);
      return;
    }
    if (readOnly) {
      toast.error("Reading file contents requires an administrator.");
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
      invalidate();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const createEntry = useMutation({
    mutationFn: async () => {
      const target = joinPath(dir, newName.trim());
      if (creating === "folder") {
        await api.post(`${basePath}/files/mkdir?path=${encodeURIComponent(target)}`);
      } else {
        await api.put(`${basePath}/files?path=${encodeURIComponent(target)}&create=1`, {
          content: "",
        });
      }
      return target;
    },
    onSuccess: (target) => {
      toast.success(creating === "folder" ? "Folder created" : "File created");
      setCreating(null);
      setNewName("");
      invalidate();
      if (target && creating === "file") {
        setEditing({ path: target, content: "" });
        setDraft("");
      }
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const removeEntry = useMutation({
    mutationFn: (target: string) =>
      api.delete(`${basePath}/files?path=${encodeURIComponent(target)}`),
    onSuccess: (_result, target) => {
      toast.success(`Deleted ${target}`);
      if (editing?.path === target) {
        setEditing(null);
        setDraft("");
      }
      invalidate();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const onUpload = async (file: File) => {
    const form = new FormData();
    form.append("file", file);
    try {
      const response = await fetch(
        `${API_BASE}${basePath}/files/upload?path=${encodeURIComponent(dir)}`,
        { method: "POST", credentials: "same-origin", body: form },
      );
      if (!response.ok) {
        let message = `Upload failed (${response.status})`;
        try {
          const body = (await response.json()) as { error?: string };
          if (body.error) message = body.error;
        } catch {
          // Non-JSON error body: keep the generic message.
        }
        throw new Error(message);
      }
      toast.success(`Uploaded ${file.name}`);
      invalidate();
    } catch (error) {
      toast.error(errorText(error));
    }
  };

  const segments = dir.split("/").filter(Boolean);
  const entries = listing.data?.entries ?? [];
  const dirty = editing !== null && draft !== editing.content;

  const submitCreate = () => {
    const name = newName.trim();
    if (!name || name.includes("/") || name === "." || name === "..") {
      toast.error("Name must be a single file or folder name (no slashes).");
      return;
    }
    createEntry.mutate();
  };

  return (
    <Card>
      <CardHeader>
        <CardTitle className="inline-flex items-center gap-2">
          <FolderOpen className="h-4 w-4 text-muted" />
          Files
        </CardTitle>
        <div className="flex items-center gap-2">
          {!readOnly && (
            <>
              <input
                ref={uploadRef}
                type="file"
                className="hidden"
                onChange={(event) => {
                  const file = event.target.files?.[0];
                  event.target.value = "";
                  if (file) void onUpload(file);
                }}
              />
              <Button variant="primary" size="sm" onClick={() => uploadRef.current?.click()}>
                <Upload className="h-3.5 w-3.5" />
                Upload
              </Button>
              <span className="relative inline-flex">
                <Button
                  variant="neutral"
                  size="sm"
                  onClick={() => setMenuOpen((open) => !open)}
                  aria-haspopup="menu"
                  aria-expanded={menuOpen}
                >
                  New
                  <ChevronDown className="h-3.5 w-3.5" />
                </Button>
                {menuOpen && (
                  <>
                    <span className="fixed inset-0 z-10" onClick={() => setMenuOpen(false)} />
                    <span className="absolute right-0 top-full z-20 mt-1 w-44 rounded-lg border border-line bg-recessed p-1 shadow-lg">
                      <button
                        type="button"
                        className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-[12px] text-ink transition-colors hover:bg-subtle"
                        onClick={() => {
                          setMenuOpen(false);
                          setCreating("file");
                          setNewName("");
                        }}
                      >
                        <FilePlus2 className="h-3.5 w-3.5 text-muted" />
                        New file
                      </button>
                      <button
                        type="button"
                        className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-[12px] text-ink transition-colors hover:bg-subtle"
                        onClick={() => {
                          setMenuOpen(false);
                          setCreating("folder");
                          setNewName("");
                        }}
                      >
                        <FolderPlus className="h-3.5 w-3.5 text-muted" />
                        New folder
                      </button>
                    </span>
                  </>
                )}
              </span>
            </>
          )}
          <Button
            variant="ghost"
            size="icon"
            title="Refresh listing"
            disabled={listing.isFetching}
            onClick={() => void listing.refetch()}
          >
            <RefreshCw className={cn("h-3.5 w-3.5", listing.isFetching && "animate-spin")} />
          </Button>
        </div>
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
              <span className="tabular-nums text-[11px] text-faint">
                {formatBytes(new Blob([draft]).size)}
              </span>
              {!readOnly && (
                <Button loading={save.isPending}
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
            {readOnly && <p className="text-[11px] text-faint">Read-only — administrators can read and edit files.</p>}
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
            ) : entries.length === 0 ? (
              <p className="py-6 text-center text-[12px] text-muted">This directory is empty.</p>
            ) : (
              <Table
                head={
                  <>
                    <Th>Name</Th>
                    <Th>Perms</Th>
                    <Th>Owner</Th>
                    <Th>Group</Th>
                    <Th>Size</Th>
                    <Th>Modified</Th>
                    <Th align="right">Actions</Th>
                  </>
                }
              >
                {entries.map((entry) => {
                  const target = joinPath(dir, entry.name);
                  return (
                    <Tr key={entry.name}>
                      <Td>
                        <button
                          type="button"
                          onClick={() => void openFile(entry)}
                          className="flex min-w-0 items-center gap-2 text-left"
                        >
                          {entry.dir ? (
                            <Folder className="h-4 w-4 shrink-0 text-brand" />
                          ) : (
                            <FileText className="h-4 w-4 shrink-0 text-faint" />
                          )}
                          <span className="truncate font-mono text-[12.5px] text-ink">
                            {entry.name}
                          </span>
                        </button>
                      </Td>
                      <Td className="whitespace-nowrap font-mono text-[11px] text-muted">
                        {entry.perms || "-"}
                      </Td>
                      <Td className="whitespace-nowrap font-mono text-[11px] text-muted">
                        {entry.owner || "-"}
                      </Td>
                      <Td className="whitespace-nowrap font-mono text-[11px] text-muted">
                        {entry.group || "-"}
                      </Td>
                      <Td className="tabular-nums text-muted">
                        {entry.dir ? "—" : formatBytes(entry.size)}
                      </Td>
                      <Td className="tabular-nums whitespace-nowrap text-muted">
                        {entry.modifiedAt > 0
                          ? new Date(entry.modifiedAt * 1000).toLocaleString()
                          : "-"}
                      </Td>
                      <Td align="right">
                        <span className="relative inline-flex">
                          <Button
                            variant="ghost"
                            size="icon"
                            aria-label={`Actions for ${entry.name}`}
                            aria-haspopup="menu"
                            aria-expanded={rowMenu === entry.name}
                            onClick={() =>
                              setRowMenu((current) => (current === entry.name ? null : entry.name))
                            }
                          >
                            <MoreHorizontal className="h-3.5 w-3.5" />
                          </Button>
                          {rowMenu === entry.name && (
                            <>
                              <span
                                className="fixed inset-0 z-10"
                                onClick={() => setRowMenu(null)}
                              />
                              <span className="absolute right-0 top-full z-20 mt-1 w-44 rounded-lg border border-line bg-recessed p-1 shadow-lg">
                                <button
                                  type="button"
                                  className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-[12px] text-ink transition-colors hover:bg-subtle"
                                  onClick={() => {
                                    setRowMenu(null);
                                    void openFile(entry);
                                  }}
                                >
                                  {entry.dir ? (
                                    <Folder className="h-3.5 w-3.5 text-muted" />
                                  ) : (
                                    <FileText className="h-3.5 w-3.5 text-muted" />
                                  )}
                                  Open
                                </button>
                                {!entry.dir && !readOnly && (
                                  <Link
                                    href={`${API_BASE}${basePath}/files/download?path=${encodeURIComponent(target)}`}
                                    download={entry.name}
                                    onClick={() => setRowMenu(null)}
                                    className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-[12px] text-ink transition-colors hover:bg-subtle"
                                  >
                                    <Download className="h-3.5 w-3.5 text-muted" />
                                    Download
                                  </Link>
                                )}
                                {!readOnly && (
                                  <button
                                    type="button"
                                    className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-[12px] text-danger transition-colors hover:bg-danger/10"
                                    onClick={() => {
                                      setRowMenu(null);
                                      if (
                                        window.confirm(
                                          `Delete ${target}? This cannot be undone.`,
                                        )
                                      ) {
                                        removeEntry.mutate(target);
                                      }
                                    }}
                                  >
                                    <Trash2 className="h-3.5 w-3.5" />
                                    Delete
                                  </button>
                                )}
                              </span>
                            </>
                          )}
                        </span>
                      </Td>
                    </Tr>
                  );
                })}
              </Table>
            )}
          </>
        )}
      </CardContent>

      <Modal
        open={creating !== null}
        onClose={() => setCreating(null)}
        title={creating === "folder" ? "New folder" : "New file"}
        footer={
          <>
            <Button variant="neutral" onClick={() => setCreating(null)} disabled={createEntry.isPending}>
              Cancel
            </Button>
            <Button
              variant="primary"
              onClick={submitCreate}
              disabled={createEntry.isPending || newName.trim() === ""}
            >
              {createEntry.isPending
                ? "Creating…"
                : creating === "folder"
                  ? "Create folder"
                  : "Create file"}
            </Button>
          </>
        }
      >
        <div className="space-y-2">
          <Label htmlFor="files-new-name">Name (inside {dir})</Label>
          <Input
            id="files-new-name"
            value={newName}
            onChange={(event) => setNewName(event.target.value)}
            onKeyDown={(event) => {
              if (event.key === "Enter") submitCreate();
            }}
            placeholder={creating === "folder" ? "my-folder" : "notes.txt"}
            className="font-mono"
            autoFocus
            spellCheck={false}
          />
          <p className="text-[11px] text-faint">
            {creating === "folder"
              ? "Creates this folder in the current directory."
              : "Creates an empty file and opens it for editing. Existing files are not overwritten."}
          </p>
        </div>
      </Modal>
    </Card>
  );
}
