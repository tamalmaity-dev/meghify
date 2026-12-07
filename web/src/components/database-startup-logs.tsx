import { useEffect, useRef } from "react";
import { useQuery } from "@tanstack/react-query";
import { api } from "@/lib/api";
import { Button } from "@/components/ui/button";
import { Modal } from "@/components/ui/modal";
import { cn } from "@/lib/utils";
import type { DatabaseOperation } from "@/lib/types";

const ACTION_LABELS: Record<string, string> = {
  create: "Create",
  start: "Start",
  stop: "Stop",
  restart: "Restart",
  recreate: "Recreate",
};

/**
 * Live startup logs for a database operation (image pull progress, container
 * lifecycle lines). Polls the latest operation while it runs and
 * auto-scrolls to the newest output. Pass databaseId=null during creation,
 * when the new database's ID is not known yet — the globally latest
 * operation is shown instead.
 */
export function DatabaseStartupLogsModal({
  databaseId,
  open,
  onClose,
}: {
  databaseId: string | null;
  open: boolean;
  onClose: () => void;
}) {
  const preRef = useRef<HTMLPreElement>(null);
  const operation = useQuery({
    queryKey: ["database-operation-latest", databaseId ?? "any"],
    queryFn: () =>
      api.get<DatabaseOperation>(
        databaseId
          ? `/databases/${databaseId}/operations/latest`
          : "/databases/operations/latest",
      ),
    enabled: open,
    retry: false,
    refetchInterval: (query) =>
      query.state.data?.status === "running" ||
      (query.state.data === undefined && !query.state.error)
        ? 1500
        : false,
  });

  const op = operation.data;
  const tail = op?.outputTail ?? "";

  useEffect(() => {
    const el = preRef.current;
    if (el) el.scrollTop = el.scrollHeight;
  }, [tail]);

  return (
    <Modal
      open={open}
      onClose={onClose}
      title="Database Startup Logs"
      footer={
        <Button variant="neutral" onClick={onClose}>
          Close
        </Button>
      }
    >
      <div className="space-y-2">
        <p className="flex items-center gap-2 text-[12px] text-muted">
          <span
            className={cn(
              "h-2 w-2 rounded-full",
              op?.status === "running" && "animate-pulse bg-amber-500",
              op?.status === "completed" && "bg-emerald-500",
              op?.status === "failed" && "bg-danger",
              !op && "bg-faint",
            )}
          />
          {op
            ? `${ACTION_LABELS[op.action] ?? op.action} · ${op.status}`
            : operation.isError
              ? "No operations recorded yet."
              : "Waiting for the operation to start…"}
        </p>
        {op?.error && (
          <p className="rounded-lg border border-danger/30 bg-danger/10 px-2.5 py-1.5 text-[11px] text-danger">
            {op.error}
          </p>
        )}
        {op &&
          !op.error &&
          (tail.includes("Image is up to date") ||
            (tail.includes(" Pulled") && !tail.includes("Downloading"))) && (
          <p className="rounded-lg border border-line/70 bg-recessed/60 px-2.5 py-1.5 text-[11px] leading-relaxed text-muted">
            This image was already downloaded on the server, so Docker verified
            it instead of downloading layers — that's why there are no
            Downloading lines. On a fresh server the layer-by-layer download
            appears here.
          </p>
        )}
        <pre
          ref={preRef}
          className="max-h-[50vh] overflow-auto rounded-lg border border-line/70 bg-recessed p-3 font-mono text-[11px] leading-relaxed whitespace-pre-wrap text-ink"
        >
          {tail || "No output yet."}
        </pre>
      </div>
    </Modal>
  );
}
