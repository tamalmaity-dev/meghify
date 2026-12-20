import { useEffect, useRef, useState } from "react";
import { ExternalLink, Save } from "lucide-react";
import { toast } from "sonner";
import { formatBytes } from "@/lib/api";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input, Label } from "@/components/ui/input";
import { Tooltip } from "@/components/ui/tooltip";

export interface ResourceLimitValues {
  cpuLimit: number;
  memoryLimitBytes: number;
  cpuShares: number;
  cpusetCpus: string;
  memoryReservationBytes: number;
  memorySwapBytes: number;
  /** -1 = engine default (unset). */
  swappiness: number;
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
  const mult =
    unit.startsWith("g") ? 1 << 30 : unit.startsWith("m") ? 1 << 20 : unit.startsWith("k") ? 1 << 10 : 1;
  return Math.round(value * mult);
}

function sizeText(bytes: number): string {
  return bytes > 0 ? formatBytes(bytes) : "";
}

/**
 * Coolify-style Resource limits editor (Docker CPU/memory constraints):
 * CPU shares/set, memory reservation, memory+swap and swappiness, plus —
 * for databases, which have no separate runtime card — the primary CPU and
 * memory limits. Controlled text state syncs from `initial` only when the
 * server record actually changes underneath (never clobbers typing).
 */
export function ResourceLimitsEditor({
  initial,
  includePrimaryLimits = false,
  note,
  onSave,
}: {
  initial: ResourceLimitValues;
  includePrimaryLimits?: boolean;
  note?: string;
  onSave: (values: ResourceLimitValues) => Promise<unknown>;
}) {
  const [cpu, setCpu] = useState("");
  const [memory, setMemory] = useState("");
  const [shares, setShares] = useState("");
  const [cpuset, setCpuset] = useState("");
  const [reservation, setReservation] = useState("");
  const [swap, setSwap] = useState("");
  const [swappiness, setSwappiness] = useState("");
  const [saving, setSaving] = useState(false);
  const lastInitial = useRef("");

  useEffect(() => {
    const signature = JSON.stringify(initial);
    if (signature === lastInitial.current) return;
    lastInitial.current = signature;
    setCpu(initial.cpuLimit > 0 ? String(initial.cpuLimit) : "");
    setMemory(sizeText(initial.memoryLimitBytes));
    setShares(initial.cpuShares > 0 ? String(initial.cpuShares) : "");
    setCpuset(initial.cpusetCpus);
    setReservation(sizeText(initial.memoryReservationBytes));
    setSwap(sizeText(initial.memorySwapBytes));
    setSwappiness(initial.swappiness >= 0 ? String(initial.swappiness) : "");
  }, [initial]);

  const save = async () => {
    const cpuNum = cpu.trim() === "" ? 0 : Number(cpu.replace(",", "."));
    if (Number.isNaN(cpuNum) || cpuNum < 0) {
      toast.error("CPU limit must be a number of cores (or empty for unlimited).");
      return;
    }
    const memBytes = memory.trim() === "" ? 0 : parseSize(memory);
    if (memBytes === null) {
      toast.error("Memory limit must look like 512m, 2g or plain bytes.");
      return;
    }
    const resBytes = reservation.trim() === "" ? 0 : parseSize(reservation);
    if (resBytes === null) {
      toast.error("Memory reservation must look like 256m or 1g.");
      return;
    }
    const swapBytes = swap.trim() === "" ? 0 : parseSize(swap);
    if (swapBytes === null) {
      toast.error("Memory + swap limit must look like 512m or 2g.");
      return;
    }
    const sharesNum = shares.trim() === "" ? 0 : Math.floor(Number(shares));
    if (Number.isNaN(sharesNum) || sharesNum < 0) {
      toast.error("CPU shares must be a whole number (or empty for auto).");
      return;
    }
    const swapinessNum = swappiness.trim() === "" ? -1 : Math.floor(Number(swappiness));
    if (Number.isNaN(swapinessNum) || swapinessNum < -1 || swapinessNum > 100) {
      toast.error("Swappiness must be empty (auto) or between 0 and 100.");
      return;
    }
    setSaving(true);
    try {
      await onSave({
        cpuLimit: cpuNum,
        memoryLimitBytes: memBytes,
        cpuShares: sharesNum,
        cpusetCpus: cpuset.trim(),
        memoryReservationBytes: resBytes,
        memorySwapBytes: swapBytes,
        swappiness: swapinessNum,
      });
    } finally {
      setSaving(false);
    }
  };

  return (
    <Card>
      <CardHeader>
        <CardTitle>Resource limits</CardTitle>
        <a
          href="https://docs.docker.com/engine/containers/resource_constraints/#cpu"
          target="_blank"
          rel="noreferrer"
          className="inline-flex items-center gap-1 text-[11px] font-medium text-brand hover:underline"
        >
          Docker CPU constraints
          <ExternalLink className="h-3 w-3" />
        </a>
      </CardHeader>
      <CardContent className="space-y-3">
        <div className="grid gap-3 sm:grid-cols-2">
          {includePrimaryLimits && (
            <>
              <div>
                <Label htmlFor="rl-cpu">CPU limit</Label>
                <Input
                  id="rl-cpu"
                  value={cpu}
                  onChange={(event) => setCpu(event.target.value)}
                  placeholder="unlimited"
                  className="font-mono"
                />
                <p className="mt-1 text-[10.5px] text-faint">
                  Fraction of one core, e.g. 1.5. Empty keeps the engine default.
                </p>
              </div>
              <div>
                <Label htmlFor="rl-memory">Memory limit</Label>
                <Input
                  id="rl-memory"
                  value={memory}
                  onChange={(event) => setMemory(event.target.value)}
                  placeholder="512m · 2g · bytes"
                  className="font-mono"
                />
                <p className="mt-1 text-[10.5px] text-faint">
                  Hard memory ceiling. Empty keeps the engine default.
                </p>
              </div>
            </>
          )}
          <div>
            <Tooltip label="Relative weight vs other containers (2–262144; Docker default 1024). Higher shares get more CPU under contention — this is a weight, not a cap.">
              <Label htmlFor="rl-shares" className="cursor-help">
                CPU weight (shares)
              </Label>
            </Tooltip>
            <Input
              id="rl-shares"
              value={shares}
              onChange={(event) => setShares(event.target.value)}
              placeholder="1024 (auto)"
              className="font-mono"
              inputMode="numeric"
            />
          </div>
          <div>
            <Tooltip label="Only these host CPUs may be used, e.g. 0-2 or 0,2,4. Empty means all cores.">
              <Label htmlFor="rl-cpuset" className="cursor-help">
                CPU set
              </Label>
            </Tooltip>
            <Input
              id="rl-cpuset"
              value={cpuset}
              onChange={(event) => setCpuset(event.target.value)}
              placeholder="0-2"
              className="font-mono"
            />
          </div>
          <div>
            <Tooltip label="Soft memory limit: guarantees this much memory before the kernel pressure-rises. Still subject to the hard memory limit.">
              <Label htmlFor="rl-reservation" className="cursor-help">
                Memory reservation
              </Label>
            </Tooltip>
            <Input
              id="rl-reservation"
              value={reservation}
              onChange={(event) => setReservation(event.target.value)}
              placeholder="256m · 1g"
              className="font-mono"
            />
          </div>
          <div>
            <Tooltip label="Memory + swap combined ceiling. Must be at least the memory limit when both are set. Empty = Docker default (2× the memory limit).">
              <Label htmlFor="rl-swap" className="cursor-help">
                Memory + swap limit
              </Label>
            </Tooltip>
            <Input
              id="rl-swap"
              value={swap}
              onChange={(event) => setSwap(event.target.value)}
              placeholder="2g"
              className="font-mono"
            />
          </div>
          <div>
            <Tooltip label="0–100 kernel swappiness preference: higher swaps sooner under memory pressure. Empty = engine default.">
              <Label htmlFor="rl-swappiness" className="cursor-help">
                Swappiness
              </Label>
            </Tooltip>
            <Input
              id="rl-swappiness"
              value={swappiness}
              onChange={(event) => setSwappiness(event.target.value)}
              placeholder="auto"
              className="font-mono"
              inputMode="numeric"
            />
          </div>
        </div>
        <div className="flex flex-wrap items-center justify-between gap-2 border-t border-line/60 pt-3">
          <p className="text-[10.5px] text-faint">
            {note ??
              "Saved values apply from the next container creation. Empty means the engine default."}
          </p>
          <Button variant="primary" size="sm" disabled={saving} onClick={() => void save()}>
            <Save className="h-3.5 w-3.5" />
            {saving ? "Saving…" : "Save resource limits"}
          </Button>
        </div>
      </CardContent>
    </Card>
  );
}
