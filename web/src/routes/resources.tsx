import { useState } from "react";
import { createFileRoute } from "@tanstack/react-router";
import { Clock3 } from "lucide-react";
import { useSession } from "@/lib/session";
import { METRICS_RANGES, type MetricsRangeValue } from "@/lib/metrics";
import { PageHeader } from "@/components/app-shell";
import { SystemMetrics } from "@/components/resources/nodes/system-metrics";
import { DockerDiskUsage } from "@/components/resources/docker/disk-card";
import { Card, CardContent } from "@/components/ui/card";
import { Dropdown } from "@/components/ui/dropdown";
import { S3ObjectStorageCard } from "@/components/resources/s3-storage-card";
import { DiskHistoryChart } from "@/components/resources/disk-history-chart";
import { ContainerUsageTable } from "@/components/resources/container-usage-table";
import { OptimizationPanel } from "@/components/resources/optimization-panel";
import { cn } from "@/lib/utils";

const RANGE_OPTIONS = METRICS_RANGES.map((range) => ({
  value: range.value,
  label: range.label,
}));

const QUICK_RANGES: readonly MetricsRangeValue[] = ["1h", "6h", "24h", "7d"];

/**
 * Resources: the machine-wide view the dashboard only summarizes — live
 * per-container usage, a disk history chart, Docker storage breakdown, and
 * the optimization panel (effective sandbox/cache limits with one-click
 * sandbox stop and cleanup). Admin-only, like the dashboard's machine cards.
 */
export function ResourcesPage() {
  const { user } = useSession();
  const isAdmin = user?.role === "admin";
  const [range, setRange] = useState<MetricsRangeValue>("24h");

  return (
    <>
      <PageHeader
        title="Resources"
        description="Live RAM, CPU and disk usage for this server — with the limits and cleanup actions that keep small nodes healthy."
        actions={
          isAdmin ? (
            <div className="flex flex-wrap items-center gap-2">
              <div className="hidden items-center gap-0.5 rounded-lg border border-line/75 bg-recessed p-0.5 sm:inline-flex">
                {QUICK_RANGES.map((value) => (
                  <button
                    key={value}
                    type="button"
                    onClick={() => setRange(value)}
                    className={cn(
                      "cursor-pointer rounded-md px-2.5 py-1 font-mono text-[11px] font-medium transition-all",
                      range === value
                        ? "bg-base text-ink shadow-xs"
                        : "text-muted hover:text-ink",
                    )}
                  >
                    {value}
                  </button>
                ))}
              </div>
              <Dropdown
                value={range}
                options={RANGE_OPTIONS}
                onChange={setRange}
                ariaLabel="Metrics range"
                icon={<Clock3 className="h-3.5 w-3.5" />}
                className="w-44"
              />
            </div>
          ) : undefined
        }
      />
      {!isAdmin ? (
        <Card>
          <CardContent className="py-8 text-center text-[12.5px] text-muted">
            Resource usage is visible to administrators only.
          </CardContent>
        </Card>
      ) : (
        <>
          <SystemMetrics range={range} />
          <DiskHistoryChart range={range} />
          <ContainerUsageTable />
          <S3ObjectStorageCard />
          <DockerDiskUsage />
          <OptimizationPanel />
        </>
      )}
    </>
  );
}

export const Route = createFileRoute("/resources")({
  component: ResourcesPage,
});
