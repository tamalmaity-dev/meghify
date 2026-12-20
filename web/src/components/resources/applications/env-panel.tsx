import { useEffect, useMemo, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Check, Info, Pencil, Plus, Search, Trash2 } from "lucide-react";
import { toast } from "sonner";
import { api, ApiError } from "@/lib/api";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import { Input, Label, Textarea } from "@/components/ui/input";
import { Dropdown } from "@/components/ui/dropdown";
import { Modal } from "@/components/ui/modal";
import { Table, Td, Th, Tr } from "@/components/ui/table";
import type { EnvVar } from "@/lib/types";

type View = "normal" | "developer";
type Filter = "all" | "build" | "runtime" | "secret";

const KEY_PATTERN = /^[A-Za-z_][A-Za-z0-9_]*$/;

function errorMessage(error: unknown, fallback: string) {
  return error instanceof ApiError ? error.message : fallback;
}

function Tick({ on }: { on: boolean }) {
  return on ? (
    <Check className="mx-auto h-4 w-4 text-ink" aria-label="yes" />
  ) : (
    <span className="text-faint" aria-label="no">–</span>
  );
}

/**
 * Environment variables for one application, in two views.
 *
 * Normal view lists variables with their scope flags and supports search,
 * filter, add, edit and delete. Values stay hidden there.
 *
 * Developer view edits the whole set as raw .env text: paste a block, save,
 * and variables missing from the text are deleted. It is admin-only because
 * values round-trip through it (the API registers it inside RequireAdmin).
 */
export function EnvPanel({ applicationId, vars }: { applicationId: string; vars: EnvVar[] }) {
  const queryClient = useQueryClient();
  const storageKey = `meghify-env-view:${applicationId}`;
  const [view, setViewState] = useState<View>(() => {
    try {
      return window.localStorage.getItem(storageKey) === "developer" ? "developer" : "normal";
    } catch {
      return "normal";
    }
  });
  const setView = (next: View) => {
    setViewState(next);
    try {
      window.localStorage.setItem(storageKey, next);
    } catch {
      // A forgotten preference is harmless.
    }
  };

  const [search, setSearch] = useState("");
  const [filter, setFilter] = useState<Filter>("all");

  // Add/edit form. `editing` locks the key; the value starts blank and blank
  // means "keep the stored value" (keepValue on the API).
  const [formOpen, setFormOpen] = useState(false);
  const [editing, setEditing] = useState<EnvVar | null>(null);
  const [formKey, setFormKey] = useState("");
  const [formValue, setFormValue] = useState("");
  const [formSecret, setFormSecret] = useState(false);
  const [formBuild, setFormBuild] = useState(false);

  const [deleteTarget, setDeleteTarget] = useState<EnvVar | null>(null);

  const invalidate = async () => {
    await queryClient.invalidateQueries({ queryKey: ["env", applicationId] });
    await queryClient.invalidateQueries({ queryKey: ["env-raw", applicationId] });
  };

  const save = useMutation({
    mutationFn: async () => {
      await api.put(`/applications/${applicationId}/env`, {
        key: formKey.trim(),
        value: formValue,
        isSecret: formSecret,
        isBuild: formBuild,
        keepValue: editing !== null && formValue === "",
      });
      // Moving a variable between build and runtime changes its row identity
      // (key + scope), so the old row is removed after the new one lands.
      if (editing && editing.isBuild !== formBuild) {
        await api.delete(`/applications/env/${editing.id}`);
      }
    },
    onSuccess: async () => {
      setFormOpen(false);
      await invalidate();
      toast.success("Variable saved");
    },
    onError: (error) => toast.error(errorMessage(error, "Could not save the variable")),
  });

  const remove = useMutation({
    mutationFn: (variable: EnvVar) => api.delete(`/applications/env/${variable.id}`),
    onSuccess: async () => {
      const key = deleteTarget?.key;
      setDeleteTarget(null);
      await invalidate();
      toast.success(key ? `Deleted ${key}` : "Variable deleted");
    },
    onError: (error) => toast.error(errorMessage(error, "Could not delete the variable")),
  });

  const filtered = useMemo(() => {
    const needle = search.trim().toLowerCase();
    return vars.filter((variable) => {
      if (needle && !variable.key.toLowerCase().includes(needle)) return false;
      if (filter === "build" && !variable.isBuild) return false;
      if (filter === "runtime" && variable.isBuild) return false;
      if (filter === "secret" && !variable.isSecret) return false;
      return true;
    });
  }, [vars, search, filter]);

  const openAdd = () => {
    setEditing(null);
    setFormKey("");
    setFormValue("");
    setFormSecret(false);
    setFormBuild(false);
    setFormOpen(true);
  };

  const openEdit = (variable: EnvVar) => {
    setEditing(variable);
    setFormKey(variable.key);
    setFormValue("");
    setFormSecret(variable.isSecret);
    setFormBuild(variable.isBuild);
    setFormOpen(true);
  };

  const keyInvalid = formKey.trim() !== "" && !KEY_PATTERN.test(formKey.trim());
  const canSave =
    KEY_PATTERN.test(formKey.trim()) && !save.isPending;

  return (
    <>
      <Card>
        <CardHeader>
          <CardTitle>Environment variables</CardTitle>
          <Button variant="neutral" size="sm" onClick={() => setView(view === "normal" ? "developer" : "normal")}>
            {view === "normal" ? "Developer View" : "Normal View"}
          </Button>
        </CardHeader>
        <CardContent className="space-y-3">
          {view === "normal" ? (
            <NormalView
              vars={filtered}
              total={vars.length}
              search={search}
              onSearch={setSearch}
              filter={filter}
              onFilter={setFilter}
              onAdd={openAdd}
              onEdit={openEdit}
              onDelete={setDeleteTarget}
            />
          ) : (
            <DeveloperView applicationId={applicationId} onSaved={invalidate} />
          )}
        </CardContent>
      </Card>

      <Modal
        open={formOpen}
        onClose={() => setFormOpen(false)}
        title={editing ? `Edit ${editing.key}` : "Add environment variable"}
        description={
          editing
            ? "Leave the value blank to keep the current one."
            : "The value is stored encrypted. It is never shown in Normal view."
        }
        footer={
          <>
            <Button variant="neutral" onClick={() => setFormOpen(false)} disabled={save.isPending}>
              Cancel
            </Button>
            <Button loading={save.isPending} variant="primary" onClick={() => save.mutate()} disabled={!canSave}>
              {save.isPending ? "Saving…" : "Save variable"}
            </Button>
          </>
        }
      >
        <div className="space-y-3">
          <div>
            <Label htmlFor="env-key">Key</Label>
            <Input
              id="env-key"
              value={formKey}
              onChange={(event) => setFormKey(event.target.value)}
              disabled={editing !== null}
              placeholder="DATABASE_URL"
              autoComplete="off"
              spellCheck={false}
              className="font-mono text-[12px]"
            />
            {editing && (
              <p className="mt-1 text-[11px] text-muted">
                The key cannot change while editing. Delete the variable and add it again to rename.
              </p>
            )}
            {keyInvalid && (
              <p className="mt-1 text-[11px] text-danger">
                Use letters, digits and underscores, starting with a letter or underscore.
              </p>
            )}
          </div>
          <div>
            <Label htmlFor="env-value">Value</Label>
            <Input
              id="env-value"
              value={formValue}
              onChange={(event) => setFormValue(event.target.value)}
              type={formSecret ? "password" : "text"}
              placeholder={editing ? "Leave blank to keep the current value" : ""}
              autoComplete="off"
              spellCheck={false}
              className="font-mono text-[12px]"
            />
          </div>
          <label className="flex items-start gap-2 text-[12px] text-ink">
            <input
              type="checkbox"
              className="mt-0.5"
              checked={formBuild}
              onChange={(event) => setFormBuild(event.target.checked)}
            />
            <span>
              Available at build time
              <span className="block text-[11px] text-muted">
                Passed as a build argument during deployment instead of a runtime variable.
              </span>
            </span>
          </label>
          <label className="flex items-start gap-2 text-[12px] text-ink">
            <input
              type="checkbox"
              className="mt-0.5"
              checked={formSecret}
              onChange={(event) => setFormSecret(event.target.checked)}
            />
            <span>
              Secret variable
              <span className="block text-[11px] text-muted">
                Flagged as secret in the list. All values are stored encrypted either way.
              </span>
            </span>
          </label>
        </div>
      </Modal>

      <Modal
        open={deleteTarget !== null}
        onClose={() => setDeleteTarget(null)}
        title="Delete variable"
        footer={
          <>
            <Button variant="neutral" onClick={() => setDeleteTarget(null)} disabled={remove.isPending}>
              Cancel
            </Button>
            <Button loading={remove.isPending}
              variant="danger"
              onClick={() => deleteTarget && remove.mutate(deleteTarget)}
              disabled={remove.isPending}
            >
              {remove.isPending ? "Deleting…" : "Delete"}
            </Button>
          </>
        }
      >
        <p className="text-[12.5px] leading-relaxed text-muted">
          Delete{" "}
          <code className="rounded bg-recessed px-1.5 py-0.5 font-mono text-[11.5px] text-ink">
            {deleteTarget?.key}
          </code>
          ? It is removed from this application and disappears on the next deployment.
        </p>
      </Modal>
    </>
  );
}

function NormalView({
  vars,
  total,
  search,
  onSearch,
  filter,
  onFilter,
  onAdd,
  onEdit,
  onDelete,
}: {
  vars: EnvVar[];
  total: number;
  search: string;
  onSearch: (value: string) => void;
  filter: Filter;
  onFilter: (value: Filter) => void;
  onAdd: () => void;
  onEdit: (variable: EnvVar) => void;
  onDelete: (variable: EnvVar) => void;
}) {
  return (
    <div className="space-y-3">
      <div className="space-y-1 rounded-lg border border-line/70 bg-recessed/45 px-3 py-2.5 text-[11.5px] leading-relaxed text-muted">
        <p>
          <span className="font-medium text-ink">Build time</span> variables are passed as build
          arguments during deployment. <span className="font-medium text-ink">Runtime</span>{" "}
          variables are set on the running container. A variable can exist once in each scope.
        </p>
        <p>
          <code className="font-mono text-ink">PORT</code> is added automatically when the
          application does not define it.
        </p>
      </div>

      <div className="flex flex-wrap items-center gap-2">
        <div className="relative min-w-52 flex-1">
          <Search className="pointer-events-none absolute top-1/2 left-2.5 h-4 w-4 -translate-y-1/2 text-faint" />
          <Input
            value={search}
            onChange={(event) => onSearch(event.target.value)}
            placeholder="Search environment variables"
            className="pl-8"
            aria-label="Search environment variables"
          />
        </div>
        <Dropdown
          value={filter}
          onChange={(val) => onFilter(val as Filter)}
          className="w-44"
          ariaLabel="Filter variables"
          options={[
            { value: "all", label: "All variables" },
            { value: "build", label: "Build time only" },
            { value: "runtime", label: "Runtime only" },
            { value: "secret", label: "Secret only" },
          ]}
        />
        <Button variant="primary" onClick={onAdd}>
          <Plus className="h-3.5 w-3.5" /> Add
        </Button>
      </div>

      <p className="text-[11px] text-muted">
        {vars.length === total ? `${total} ${total === 1 ? "variable" : "variables"}` : `${vars.length} of ${total} variables`}
      </p>

      <div className="overflow-hidden rounded-lg border border-line/70">
        <Table
          head={
            <>
              <Th>Name</Th>
              <Th align="center">Secret</Th>
              <Th align="center">Build time</Th>
              <Th align="center">Runtime</Th>
              <Th align="right">Actions</Th>
            </>
          }
        >
          {vars.map((variable) => (
            <Tr key={variable.id}>
              <Td className="font-mono text-[12px] text-ink">{variable.key}</Td>
              <Td align="center"><Tick on={variable.isSecret} /></Td>
              <Td align="center"><Tick on={variable.isBuild} /></Td>
              <Td align="center"><Tick on={!variable.isBuild} /></Td>
              <Td align="right">
                <div className="flex justify-end gap-1">
                  <Button
                    variant="ghost"
                    size="icon"
                    title={`Edit ${variable.key}`}
                    aria-label={`Edit ${variable.key}`}
                    onClick={() => onEdit(variable)}
                  >
                    <Pencil className="h-3.5 w-3.5" />
                  </Button>
                  <Button
                    variant="ghost"
                    size="icon"
                    className="hover:text-danger"
                    title={`Delete ${variable.key}`}
                    aria-label={`Delete ${variable.key}`}
                    onClick={() => onDelete(variable)}
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                  </Button>
                </div>
              </Td>
            </Tr>
          ))}
          {vars.length === 0 && (
            <tr>
              <td colSpan={5} className="px-4 py-8 text-center text-[12px] text-muted">
                {total === 0
                  ? "No environment variables yet. Add one, or switch to Developer View and paste raw .env text."
                  : "No variables match your search and filter."}
              </td>
            </tr>
          )}
        </Table>
      </div>
    </div>
  );
}

function DeveloperView({
  applicationId,
  onSaved,
}: {
  applicationId: string;
  onSaved: () => Promise<void>;
}) {
  const raw = useQuery({
    queryKey: ["env-raw", applicationId],
    queryFn: () => api.get<{ text: string }>(`/applications/${applicationId}/env/raw`),
  });
  const [draft, setDraft] = useState<string | null>(null);
  const [problem, setProblem] = useState<string | null>(null);

  useEffect(() => {
    if (raw.data && draft === null) {
      setDraft(raw.data.text);
    }
  }, [raw.data, draft]);

  const dirty = draft !== null && raw.data !== undefined && draft !== raw.data.text;

  const save = useMutation({
    mutationFn: () =>
      api.put<{ status: string; count: number; text: string }>(
        `/applications/${applicationId}/env/raw`,
        { text: draft ?? "" },
      ),
    onSuccess: async (data) => {
      setDraft(data.text);
      setProblem(null);
      await onSaved();
      toast.success(`Saved ${data.count} ${data.count === 1 ? "variable" : "variables"}`);
    },
    onError: (error) => {
      setProblem(errorMessage(error, "Could not save the variables"));
    },
  });

  return (
    <div className="space-y-3">
      <div className="rounded-lg border border-brand/25 bg-brand/5 px-3 py-2.5 text-[11.5px] leading-relaxed text-muted">
        <p className="flex items-center gap-1.5 font-semibold text-brand">
          <Info className="h-3.5 w-3.5" /> Note
        </p>
        <p className="mt-1">
          Inline comments with a space before # (e.g.{" "}
          <code className="font-mono text-ink">KEY=value #comment</code>) are stripped. To set
          flags, put a line like{" "}
          <code className="font-mono text-ink"># meghify: build=true secret=true</code> directly
          above a variable. Without that line a variable is available at runtime only — use{" "}
          <code className="font-mono text-ink">build=true runtime=false</code> for a build-only
          variable.
        </p>
      </div>

      <div>
        <Label htmlFor="env-raw">Raw .env</Label>
        <Textarea
          id="env-raw"
          value={draft ?? ""}
          onChange={(event) => {
            setDraft(event.target.value);
            setProblem(null);
          }}
          rows={16}
          spellCheck={false}
          disabled={raw.isLoading}
          placeholder={
            "DATABASE_URL=postgres://...\n# meghify: build=true secret=true\nAPI_KEY=..."
          }
          className="leading-relaxed"
        />
        {raw.isLoading && <p className="mt-1 text-[11px] text-muted">Loading variables…</p>}
        {raw.isError && (
          <p className="mt-1 text-[11px] text-danger">
            Could not load the variables: {errorMessage(raw.error, "unknown error")}
          </p>
        )}
      </div>

      {problem && (
        <div className="rounded-lg border border-danger/30 bg-danger/10 px-3 py-2 text-[11.5px] leading-relaxed text-danger">
          {problem} Nothing was saved.
        </div>
      )}

      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="text-[11px] text-muted">
          Saving replaces all variables — lines you remove here are deleted. Values are visible
          only in this admin-only view.
        </p>
        <div className="flex gap-2">
          {dirty && (
            <Button
              variant="neutral"
              onClick={() => {
                setDraft(raw.data?.text ?? "");
                setProblem(null);
              }}
              disabled={save.isPending}
            >
              Revert
            </Button>
          )}
          <Button loading={save.isPending}
            variant="primary"
            onClick={() => save.mutate()}
            disabled={!dirty || save.isPending}
          >
            {save.isPending ? "Saving…" : "Save variables"}
          </Button>
        </div>
      </div>
    </div>
  );
}
