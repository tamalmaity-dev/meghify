import { useMemo, useState } from "react";
import { Copy, Eye, EyeOff, FileCode2, Search, Variable } from "lucide-react";
import { toast } from "sonner";
import { Badge, EmptyState } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Table, Td, Th, Tr } from "@/components/ui/table";
import { cn } from "@/lib/utils";
import type { Service } from "@/lib/types";
import {
  applyEnvEntriesToCompose,
  parseDeveloperEnv,
  type ParsedEnvEntry,
} from "./compose";
import { copyText } from "./helpers";

export function ServiceEnvTab({
  service,
  isAdmin,
  compose,
  composeLoading,
  envEntries,
  onOpenCompose,
  onSaveCompose,
}: {
  service: Service;
  isAdmin: boolean;
  compose: string;
  composeLoading: boolean;
  envEntries: ParsedEnvEntry[];
  onOpenCompose: () => void;
  onSaveCompose: (nextCompose: string) => Promise<boolean>;
}) {
  const [envSearch, setEnvSearch] = useState("");
  const [envView, setEnvView] = useState<"normal" | "developer">("normal");
  const [envDraft, setEnvDraft] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [revealedEnvKeys, setRevealedEnvKeys] = useState<Record<string, boolean>>({});

  const filteredEnv = useMemo(() => {
    const q = envSearch.trim().toLowerCase();
    if (!q) return envEntries;
    return envEntries.filter(
      (item) =>
        item.key.toLowerCase().includes(q) ||
        item.service.toLowerCase().includes(q) ||
        item.value.toLowerCase().includes(q),
    );
  }, [envEntries, envSearch]);

  // The editable Developer View always covers every variable (never the
  // search-filtered subset), because saving rewrites compose env blocks.
  const developerEnvText = useMemo(() => {
    const groups = new Map<string, ParsedEnvEntry[]>();
    for (const entry of envEntries) {
      const list = groups.get(entry.service) ?? [];
      list.push(entry);
      groups.set(entry.service, list);
    }
    const blocks: string[] = [];
    for (const [svcName, items] of groups) {
      const lines = items.map((item) => `${item.key}=${item.value}`);
      blocks.push(`# ${svcName}\n${lines.join("\n")}`);
    }
    return blocks.join("\n\n");
  }, [envEntries]);

  const envDraftText = envDraft ?? developerEnvText;
  const envDirty = envDraft !== null && envDraft !== developerEnvText;

  const saveDeveloperEnv = async () => {
    if (!compose || !envDirty) return;
    const next = applyEnvEntriesToCompose(compose, parseDeveloperEnv(envDraftText));
    if (next === compose) {
      toast.info("No environment changes detected");
      return;
    }
    setSaving(true);
    const ok = await onSaveCompose(next);
    setSaving(false);
    if (ok) {
      toast.success("Environment saved — redeploy to apply");
      setEnvDraft(null);
    }
  };

  return (
    <Card className="overflow-hidden">
      <CardHeader className="flex-wrap gap-y-2">
        <CardTitle>
          <span className="inline-flex items-center gap-2">
            <Variable className="h-4 w-4 text-muted" />
            Environment variables
          </span>
        </CardTitle>
        <div className="flex flex-wrap items-center gap-2">
          <Badge>{filteredEnv.length} vars</Badge>
          {service.pendingRedeploy && (
            <span title="Saved changes apply on the next deploy">
              <Badge className="border-warn/25 bg-warn/12 text-warn">Pending redeploy</Badge>
            </span>
          )}
          {isAdmin && (
            <>
              <Button
                variant="neutral"
                size="sm"
                onClick={() => {
                  if (envView === "normal" && envDraft === null) {
                    setEnvDraft(developerEnvText);
                  }
                  setEnvView(envView === "normal" ? "developer" : "normal");
                }}
              >
                {envView === "normal" ? "Developer View" : "Normal View"}
              </Button>
              <Button variant="neutral" size="sm" onClick={onOpenCompose}>
                <FileCode2 className="h-3.5 w-3.5" />
                Docker Compose
              </Button>
            </>
          )}
        </div>
      </CardHeader>
      {envView === "normal" && (
        <CardContent className="space-y-3 p-4 pb-0">
          <div className="relative max-w-sm">
            <Search className="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2 text-faint" />
            <Input
              value={envSearch}
              onChange={(event) => setEnvSearch(event.target.value)}
              placeholder="Filter by key, service, or value…"
              className="pl-8"
            />
          </div>
        </CardContent>
      )}
      <CardContent className="mt-3 p-0">
        {!isAdmin ? (
          <EmptyState
            compact
            title="Environment variables are admin-only"
            icon={<Variable className="h-4 w-4" />}
          />
        ) : composeLoading ? (
          <EmptyState
            compact
            title="Reading compose environment…"
            icon={<Variable className="h-4 w-4 animate-pulse" />}
          />
        ) : filteredEnv.length === 0 ? (
          <EmptyState
            compact
            title={envSearch ? "No variables match your search" : "No environment variables found"}
            icon={<Variable className="h-4 w-4" />}
          />
        ) : envView === "developer" ? (
          <div className="space-y-2.5 p-4 pt-1">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <p className="text-[11.5px] text-muted">
                Editable <span className="font-mono">.env</span> view of the service Compose stack,
                grouped by service. Saving rewrites the matching environment blocks; running
                containers keep the old values until you redeploy.
              </p>
              <div className="flex items-center gap-2">
                {envDirty && (
                  <Button
                    variant="ghost"
                    size="sm"
                    disabled={saving}
                    onClick={() => setEnvDraft(developerEnvText)}
                  >
                    Reset
                  </Button>
                )}
                <Button
                  variant="neutral"
                  size="sm"
                  onClick={() => void copyText("Environment variables", envDraftText)}
                >
                  <Copy className="h-3.5 w-3.5" />
                  Copy all
                </Button>
                <Button
                  variant="primary"
                  size="sm"
                  loading={saving}
                  disabled={!envDirty}
                  onClick={() => void saveDeveloperEnv()}
                >
                  {saving ? "Saving…" : "Save environment"}
                </Button>
              </div>
            </div>
            <textarea
              value={envDraftText}
              onChange={(event) => setEnvDraft(event.target.value)}
              spellCheck={false}
              aria-label="Environment variables (.env)"
              className="max-h-[520px] min-h-[280px] w-full resize-y overflow-auto rounded-[var(--radius-sm)] border border-line bg-recessed p-3.5 font-mono text-[12px] leading-relaxed text-ink outline-none focus:border-brand/60"
            />
            <p className="text-[11px] text-faint">
              One <span className="font-mono">KEY=value</span> per line under a{" "}
              <span className="font-mono"># service</span> header. Add lines to create variables,
              delete lines to remove them.
            </p>
          </div>
        ) : (
          <Table
            head={
              <>
                <Th>Service</Th>
                <Th>Key</Th>
                <Th>Value</Th>
                <Th align="right">Actions</Th>
              </>
            }
          >
            {filteredEnv.map((entry, idx) => {
              const rowId = `${entry.service}:${entry.key}:${idx}`;
              const isShown = !entry.sensitive || Boolean(revealedEnvKeys[rowId]);
              return (
                <Tr key={rowId}>
                  <Td className="whitespace-nowrap">
                    <Badge>{entry.service}</Badge>
                  </Td>
                  <Td className="font-mono text-[12px] font-medium whitespace-nowrap text-ink">
                    {entry.key}
                  </Td>
                  <Td className="max-w-xs">
                    <span
                      className={cn(
                        "block truncate font-mono text-[11.5px]",
                        isShown ? "text-muted" : "tracking-wider text-faint",
                      )}
                      title={isShown ? entry.value : "Hidden secret"}
                    >
                      {isShown ? entry.value || "—" : "••••••••••••"}
                    </span>
                  </Td>
                  <Td align="right" className="whitespace-nowrap">
                    <span className="inline-flex items-center gap-1">
                      {entry.sensitive && (
                        <Button
                          variant="ghost"
                          size="icon"
                          className="h-7 w-7"
                          title={isShown ? "Hide value" : "Reveal value"}
                          onClick={() =>
                            setRevealedEnvKeys((prev) => ({
                              ...prev,
                              [rowId]: !prev[rowId],
                            }))
                          }
                        >
                          {isShown ? (
                            <EyeOff className="h-3.5 w-3.5" />
                          ) : (
                            <Eye className="h-3.5 w-3.5" />
                          )}
                        </Button>
                      )}
                      <Button
                        variant="ghost"
                        size="icon"
                        className="h-7 w-7"
                        title="Copy value"
                        onClick={() => void copyText(entry.key, entry.value)}
                      >
                        <Copy className="h-3.5 w-3.5" />
                      </Button>
                    </span>
                  </Td>
                </Tr>
              );
            })}
          </Table>
        )}
      </CardContent>
    </Card>
  );
}
