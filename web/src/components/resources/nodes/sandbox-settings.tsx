import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { AlertTriangle, CheckCircle2, Info, Power, RotateCcw, Save } from "lucide-react";
import { toast } from "sonner";
import { api, formatBytes } from "@/lib/api";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { cn } from "@/lib/utils";
import { Table, Td, Th, Tr } from "@/components/ui/table";
import { Tooltip } from "@/components/ui/tooltip";
import type {
  BuildResourceSettings,
  DockerResourceLimits,
  Node,
  NodeMetrics,
} from "@/lib/types";

const errorText = (error: unknown) => (error instanceof Error ? error.message : String(error));

const GIB = 1 << 30;

/** Mirrors the backend's resolveSandboxLimits auto CPU (half the cores, 1–4). */
function autoCPU(cores: number): number | null {
  if (cores <= 0) return null;
  return Math.min(4, Math.max(1, cores / 2));
}

/** Mirrors the backend's auto memory clamp (half the RAM, 1–8 GiB). */
function autoMemory(memTotal: number): number | null {
  if (memTotal <= 0) return null;
  return Math.min(8 * GIB, Math.max(1 * GIB, memTotal / 2));
}

/** Mirrors the backend's autoCacheKeepBytes RAM tiers. */
function autoCache(memTotal: number): number | null {
  if (memTotal <= 0) return null;
  if (memTotal <= 4 * GIB) return 2 * GIB;
  if (memTotal <= 8 * GIB) return 4 * GIB;
  if (memTotal <= 16 * GIB) return 6 * GIB;
  return 8 * GIB;
}

/** Parses "512m", "2g", "1.5gb" or plain bytes into bytes; null if invalid. */
function parseSize(text: string): number | null {
  const match = text
    .trim()
    .toLowerCase()
    .match(/^([0-9]+(?:\.[0-9]+)?)\s*(k|kb|kib|m|mb|mib|g|gb|gib)?$/);
  if (!match) return null;
  const value = parseFloat(match[1]);
  const unit = match[2] ?? "";
  const mult = unit.startsWith("g") ? GIB : unit.startsWith("m") ? 1 << 20 : unit.startsWith("k") ? 1 << 10 : 1;
  return Math.round(value * mult);
}

function formatCPU(cores: number): string {
  return `${cores} core${cores === 1 ? "" : "s"}`;
}

interface Warning {
  tone: "warn" | "info";
  text: string;
}

/**
 * Servers -> Build sandbox: what this node has, what Meghify auto-arranges
 * for it, the operator's overrides (persisted in the DB, effective on the
 * next sandbox start), the resulting effective limits, and plain warnings
 * when a setting squeezes the node. Precedence: these overrides > panel
 * env (BUILD_*_LIMIT / BUILD_CACHE_KEEP) > node-size auto values.
 */
export function SandboxSettingsPanel({ node }: { node: Node }) {
  const queryClient = useQueryClient();
  const [cpuText, setCpuText] = useState("");
  const [memText, setMemText] = useState("");
  const [cacheText, setCacheText] = useState("");
  const [hydrated, setHydrated] = useState(false);

  const settings = useQuery({
    queryKey: ["docker-sandbox-settings"],
    queryFn: () => api.get<BuildResourceSettings>("/docker/sandbox-settings"),
  });
  const limits = useQuery({
    queryKey: ["docker-limits"],
    queryFn: () => api.get<DockerResourceLimits>("/docker/limits"),
    refetchInterval: 30_000,
  });
  const metrics = useQuery({
    queryKey: ["node-metrics", "local"],
    queryFn: () => api.get<NodeMetrics[]>("/nodes/local/metrics?since=1h"),
    refetchInterval: 15_000,
  });

  useEffect(() => {
    if (!settings.data || hydrated) return;
    const s = settings.data;
    setCpuText(s.sandboxCpu > 0 ? String(s.sandboxCpu) : "");
    setMemText(s.sandboxMemoryBytes > 0 ? formatBytes(s.sandboxMemoryBytes) : "");
    setCacheText(s.cacheKeepBytes === -1 ? "0" : s.cacheKeepBytes > 0 ? formatBytes(s.cacheKeepBytes) : "");
    setHydrated(true);
  }, [settings.data, hydrated]);

  const invalidate = () => {
    void queryClient.invalidateQueries({ queryKey: ["docker-sandbox-settings"] });
    void queryClient.invalidateQueries({ queryKey: ["docker-limits"] });
  };

  const parseForm = (): { cpu: number; mem: number; cache: number } | null => {
    const cpu = cpuText.trim() === "" ? 0 : Number(cpuText.replace(",", "."));
    if (Number.isNaN(cpu) || cpu < 0) {
      toast.error("Sandbox CPU must be a number of cores (or empty for auto).");
      return null;
    }
    const mem = memText.trim() === "" ? 0 : parseSize(memText);
    if (mem === null) {
      toast.error("Sandbox RAM must look like 512m, 2g or plain bytes (or empty for auto).");
      return null;
    }
    let cache = 0;
    if (cacheText.trim() !== "") {
      cache = cacheText.trim() === "0" ? -1 : (parseSize(cacheText) ?? -2);
      if (cache === -2) {
        toast.error("Cache ceiling must look like 512m, 4g, 0 (unbounded), or empty (auto).");
        return null;
      }
    }
    return { cpu, mem, cache };
  };

  const save = useMutation({
    mutationFn: (values: { cpu: number; mem: number; cache: number }) =>
      api.put<BuildResourceSettings>("/docker/sandbox-settings", {
        sandboxCpu: values.cpu,
        sandboxMemoryBytes: values.mem,
        cacheKeepBytes: values.cache,
      }),
    onSuccess: () => {
      toast.success("Sandbox settings saved — applied on next sandbox start");
      invalidate();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const stopSandbox = useMutation({
    mutationFn: () => api.post<{ stopped: number }>("/docker/sandbox/stop"),
    onSuccess: (result) => {
      toast.success(
        result.stopped > 0 ? "Build sandbox stopped (RAM released)" : "The build sandbox was not running",
      );
      invalidate();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const latest = metrics.data?.[metrics.data.length - 1];
  const eff = limits.data;
  const autoC = autoCPU(node.cpus);
  const autoM = autoMemory(node.memoryBytes);
  const autoCacheBytes = autoCache(node.memoryBytes);

  const warnings: Warning[] = [];
  if (eff && node.cpus > 0 && eff.sandboxCpu >= node.cpus) {
    warnings.push({
      tone: "warn",
      text: `Sandbox CPU (${formatCPU(eff.sandboxCpu)}) uses every core of this ${node.cpus}-core node — the panel and live apps can stutter during builds.`,
    });
  }
  if (eff && node.memoryBytes > 0 && eff.sandboxMemoryBytes > node.memoryBytes / 2) {
    warnings.push({
      tone: "warn",
      text: `Sandbox RAM cap (${formatBytes(eff.sandboxMemoryBytes)}) is over half of this node's ${formatBytes(node.memoryBytes)} — leave headroom for the panel and apps.`,
    });
  }
  if (eff && eff.sandboxMemoryBytes > 0 && eff.sandboxMemoryBytes < GIB) {
    warnings.push({
      tone: "warn",
      text: `Sandbox RAM cap is under 1 GiB — typical app builds (Next.js, Go) will likely run out of memory.`,
    });
  }
  if (
    eff &&
    eff.buildCacheKeepBytes > 0 &&
    latest &&
    latest.diskTotal > 0 &&
    2 * eff.buildCacheKeepBytes > 0.4 * latest.diskTotal
  ) {
    warnings.push({
      tone: "warn",
      text: `Two cache ceilings at ${formatBytes(eff.buildCacheKeepBytes)} each can claim over 40% of this disk — consider a smaller cacheKeep on small disks.`,
    });
  }
  if (eff && !eff.sandboxExplicit) {
    warnings.push({
      tone: "info",
      text: "Limits are fully auto-sized for this node. Set an override only to trade build speed against headroom.",
    });
  }

  const detected: [string, string][] = [
    ["CPU cores", node.cpus > 0 ? String(node.cpus) : "unknown"],
    ["RAM", node.memoryBytes > 0 ? formatBytes(node.memoryBytes) : "unknown"],
    ["Disk", latest ? `${formatBytes(latest.diskUsed)} used of ${formatBytes(latest.diskTotal)}` : "…"],
    ["Sandbox now", eff ? (eff.sandboxRunning ? "Running" : "Stopped (starts on next deploy)") : "…"],
  ];

  return (
    <div className="space-y-3">
      <div>
        <h2 className="text-[16px] font-semibold tracking-tight text-ink">Build sandbox</h2>
        <p className="mt-0.5 text-[12px] text-muted">
          Auto-sized to this server. Overrides win over panel env values and apply on the next
          sandbox start (the container is recreated with its cache volume kept when CPU/RAM
          change).
        </p>
      </div>

      <div className="grid gap-3 sm:grid-cols-4">
        {detected.map(([label, value]) => (
          <Card key={label}>
            <CardContent className="pt-3">
              <div className="text-[10px] font-semibold uppercase tracking-wide text-faint">
                {label}
              </div>
              <div className="mt-0.5 truncate text-[13px] font-semibold tabular-nums text-ink">
                {value}
              </div>
            </CardContent>
          </Card>
        ))}
      </div>

      {warnings.length > 0 && (
        <div className="space-y-2">
          {warnings.map((warning, index) => (
            <div
              key={index}
              className={cn(
                "flex items-start gap-2 rounded-lg border px-3 py-2 text-[11.5px] leading-relaxed",
                warning.tone === "warn"
                  ? "border-warn/25 bg-warn/10 text-warn"
                  : "border-line/60 bg-recessed text-muted",
              )}
            >
              {warning.tone === "warn" ? (
                <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
              ) : (
                <Info className="mt-0.5 h-3.5 w-3.5 shrink-0" />
              )}
              <span>{warning.text}</span>
            </div>
          ))}
        </div>
      )}

      <Card>
        <CardHeader>
          <CardTitle>Sandbox limits</CardTitle>
          <span className="text-[10.5px] text-faint">
            Precedence: your override → panel env → auto
          </span>
        </CardHeader>
        <CardContent className="p-0">
          <Table
            head={
              <>
                <Th>Setting</Th>
                <Th>
                  <Tooltip label="Computed from this server's cores/RAM right now — the same formulas the panel applies when nothing is pinned.">
                    <span className="cursor-help">Auto-detected</span>
                  </Tooltip>
                </Th>
                <Th>Your override</Th>
                <Th align="right">Effective now</Th>
              </>
            }
          >
            <Tr>
              <Td>
                <div className="font-medium text-ink">Sandbox CPU</div>
                <div className="text-[10.5px] text-faint">cores for builds</div>
              </Td>
              <Td className="tabular-nums text-muted">
                {autoC !== null ? formatCPU(autoC) : "—"}
              </Td>
              <Td>
                <Input
                  aria-label="Sandbox CPU override in cores, empty for auto"
                  value={cpuText}
                  onChange={(event) => setCpuText(event.target.value)}
                  placeholder="auto"
                  className="w-28 font-mono"
                  inputMode="decimal"
                />
              </Td>
              <Td align="right" className="tabular-nums font-medium text-ink">
                {eff ? formatCPU(eff.sandboxCpu) : "…"}
              </Td>
            </Tr>
            <Tr>
              <Td>
                <div className="font-medium text-ink">Sandbox RAM</div>
                <div className="text-[10.5px] text-faint">e.g. 512m, 2g, 3g</div>
              </Td>
              <Td className="tabular-nums text-muted">
                {autoM !== null ? formatBytes(autoM) : "—"}
              </Td>
              <Td>
                <Input
                  aria-label="Sandbox RAM override, empty for auto"
                  value={memText}
                  onChange={(event) => setMemText(event.target.value)}
                  placeholder="auto"
                  className="w-28 font-mono"
                />
              </Td>
              <Td align="right" className="tabular-nums font-medium text-ink">
                {eff ? formatBytes(eff.sandboxMemoryBytes) : "…"}
              </Td>
            </Tr>
            <Tr>
              <Td>
                <div className="font-medium text-ink">Cache ceiling (each)</div>
                <div className="text-[10.5px] text-faint">per build cache · 0 = unbounded</div>
              </Td>
              <Td className="tabular-nums text-muted">
                {autoCacheBytes !== null ? formatBytes(autoCacheBytes) : "—"}
              </Td>
              <Td>
                <Input
                  aria-label="Cache ceiling override, empty for auto, 0 for unbounded"
                  value={cacheText}
                  onChange={(event) => setCacheText(event.target.value)}
                  placeholder="auto"
                  className="w-28 font-mono"
                />
              </Td>
              <Td align="right" className="tabular-nums font-medium text-ink">
                {eff
                  ? eff.buildCacheKeepBytes > 0
                    ? formatBytes(eff.buildCacheKeepBytes)
                    : "Unbounded"
                  : "…"}
              </Td>
            </Tr>
          </Table>
        </CardContent>
      </Card>

      <div className="flex flex-wrap items-center gap-2">
        <Button loading={save.isPending}
          variant="primary"
          size="sm"
          disabled={save.isPending || !hydrated}
          onClick={() => {
            const values = parseForm();
            if (values) save.mutate(values);
          }}
        >
          <Save className="h-3.5 w-3.5" />
          {save.isPending ? "Saving…" : "Save sandbox settings"}
        </Button>
        <Button
          variant="neutral"
          size="sm"
          disabled={save.isPending}
          onClick={() => save.mutate({ cpu: 0, mem: 0, cache: 0 })}
        >
          <RotateCcw className="h-3.5 w-3.5" />
          Reset to auto
        </Button>
        <Button loading={stopSandbox.isPending}
          variant="neutral"
          size="sm"
          disabled={!eff?.sandboxRunning || stopSandbox.isPending}
          onClick={() => stopSandbox.mutate()}
        >
          <Power className="h-3.5 w-3.5" />
          {stopSandbox.isPending ? "Stopping…" : "Stop sandbox now"}
        </Button>
        <span className="inline-flex items-center gap-1.5 text-[11px] text-faint">
          <CheckCircle2 className="h-3.5 w-3.5 text-ok" />
          Empty override = auto. CPU/RAM changes recreate the sandbox at the next deploy (cache
          kept); cache ceiling applies at the next cleanup pass.
        </span>
      </div>
    </div>
  );
}
