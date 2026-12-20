import { useMemo } from "react";
import { Link } from "@tanstack/react-router";
import { Activity, Cpu, HardDrive, MemoryStick } from "lucide-react";
import { formatBytes } from "@/lib/api";
import { useDockerDiskUsage } from "@/lib/docker-usage";
import { EmptyState, LiveIndicator, StatusBadge } from "@/components/ui/badge";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { MetricTile, ProgressBar, usageTone } from "@/components/ui/stat";
import { Table, Td, Th, Tr } from "@/components/ui/table";
import { ContainerMetrics } from "@/components/resources/shared/container-metrics";
import type { DockerContainerUsage, Service } from "@/lib/types";

export function ServiceMetricsTab({
  service,
  isAdmin,
  running,
  runningContainers,
  usageLoading,
  serviceUsage,
  usageTotals,
}: {
  service: Service;
  isAdmin: boolean;
  running: boolean;
  runningContainers: number;
  usageLoading: boolean;
  serviceUsage: DockerContainerUsage[];
  usageTotals: { cpu: number; memory: number };
}) {
  const containers = service.containers ?? [];
  const diskQuery = useDockerDiskUsage(isAdmin);

  // Match Docker disk usage items (volumes & container writable layers) that
  // belong to this managed service's Compose project prefix or containers.
  const storageSummary = useMemo(() => {
    const projectPrefix = `meghify-svc-${service.id}`.toLowerCase();
    const shortPrefix = `meghify-svc-${service.id.slice(0, 8)}`.toLowerCase();
    const containerNames = new Set(containers.map((c) => c.name.replace(/^\//, "").toLowerCase()));
    const items = (diskQuery.data?.top ?? []).filter((item) => {
      if (item.kind === "image") return false;
      const lower = item.name.replace(/^\//, "").toLowerCase();
      return (
        lower.startsWith(projectPrefix) ||
        lower.startsWith(shortPrefix) ||
        containerNames.has(lower)
      );
    });
    const totalBytes = items.reduce((sum, item) => sum + item.bytes, 0);
    const maxBytes = items.reduce((max, item) => Math.max(max, item.bytes), 0);
    return { items: [...items].sort((a, b) => b.bytes - a.bytes), totalBytes, maxBytes };
  }, [containers, diskQuery.data?.top, service.id]);

  return (
    <div className="space-y-4">
      <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
        <MetricTile
          icon={<Cpu className="h-4 w-4" />}
          label="Stack CPU"
          value={`${usageTotals.cpu.toFixed(1)}%`}
          detail={`across ${serviceUsage.length} sampled container${serviceUsage.length === 1 ? "" : "s"}`}
          percent={Math.min(100, usageTotals.cpu)}
          tone={usageTone(usageTotals.cpu)}
        />
        <MetricTile
          icon={<MemoryStick className="h-4 w-4" />}
          label="Stack memory"
          value={formatBytes(usageTotals.memory)}
          detail="combined live container RAM"
        />
        <MetricTile
          icon={<HardDrive className="h-4 w-4" />}
          label="Stack storage"
          value={storageSummary.totalBytes > 0 ? formatBytes(storageSummary.totalBytes) : "—"}
          detail={
            storageSummary.items.length > 0
              ? `${storageSummary.items.length} volume/layer item${storageSummary.items.length === 1 ? "" : "s"}`
              : "sampled with Docker disk scan"
          }
        />
        <MetricTile
          icon={<Activity className="h-4 w-4" />}
          label="Containers"
          value={`${runningContainers}/${containers.length}`}
          detail="running in stack"
        />
      </div>

      {/* Combined CPU & RAM trend graphs */}
      {isAdmin && <ContainerMetrics endpoint={`/services/${service.id}/metrics`} />}

      {/* Combined Storage breakdown graph */}
      {isAdmin && (
        <Card className="overflow-hidden">
          <CardHeader>
            <CardTitle className="inline-flex items-center gap-2">
              <HardDrive className="h-4 w-4 text-muted" />
              Combined storage usage
            </CardTitle>
            <span className="font-mono text-[12px] font-medium text-ink">
              {storageSummary.totalBytes > 0 ? formatBytes(storageSummary.totalBytes) : "0 B"}
            </span>
          </CardHeader>
          <CardContent className="space-y-3">
            {diskQuery.isLoading ? (
              <p className="py-4 text-center text-[12px] text-muted">
                Scanning Docker volumes and container layers…
              </p>
            ) : storageSummary.items.length === 0 ? (
              <p className="py-4 text-center text-[12px] text-muted">
                No top-level volume or container storage entries matched this service yet. Open{" "}
                <Link to="/resources" className="font-medium text-brand hover:underline">
                  Resources
                </Link>{" "}
                to refresh Docker disk usage.
              </p>
            ) : (
              <div className="space-y-2.5">
                {storageSummary.items.map((item) => {
                  const pct =
                    storageSummary.totalBytes > 0
                      ? (item.bytes / storageSummary.totalBytes) * 100
                      : 0;
                  const barPct =
                    storageSummary.maxBytes > 0 ? (item.bytes / storageSummary.maxBytes) * 100 : 0;
                  return (
                    <div key={`${item.kind}:${item.name}`} className="space-y-1">
                      <div className="flex items-center justify-between gap-2 text-[12px]">
                        <span className="min-w-0 truncate font-mono text-ink" title={item.name}>
                          {item.name}
                        </span>
                        <span className="shrink-0 font-mono text-[11.5px] text-muted tabular-nums">
                          {formatBytes(item.bytes)} · {pct.toFixed(0)}% ·{" "}
                          <span className="uppercase">{item.kind}</span>
                        </span>
                      </div>
                      <ProgressBar percent={barPct} tone="bg-brand-solid" />
                    </div>
                  );
                })}
              </div>
            )}
          </CardContent>
        </Card>
      )}

      <Card className="overflow-hidden">
        <CardHeader>
          <CardTitle>Per-container usage</CardTitle>
          <div className="flex items-center gap-2">
            <LiveIndicator label="15s" />
            <Link to="/resources" className="text-[11.5px] font-medium text-brand hover:underline">
              Full history →
            </Link>
          </div>
        </CardHeader>
        <CardContent className="p-0">
          {!isAdmin ? (
            <EmptyState
              compact
              title="Metrics are admin-only"
              icon={<Activity className="h-4 w-4" />}
            />
          ) : usageLoading ? (
            <EmptyState
              compact
              title="Sampling stack containers…"
              icon={<Activity className="h-4 w-4 animate-pulse" />}
            />
          ) : serviceUsage.length === 0 ? (
            <EmptyState
              compact
              title="No live samples for this service"
              description={
                running
                  ? "The resource guard updates container stats every ~15–30 seconds."
                  : "Start/deploy this service to begin collecting live container metrics."
              }
              icon={<Activity className="h-4 w-4" />}
            />
          ) : (
            <Table
              head={
                <>
                  <Th>Container</Th>
                  <Th>CPU</Th>
                  <Th>Memory</Th>
                  <Th align="right">State</Th>
                </>
              }
            >
              {serviceUsage.map((row) => {
                const limitSane = row.memoryLimitBytes > 0 && row.memoryLimitBytes < 2 ** 60;
                const memPct = limitSane ? (row.memoryBytes / row.memoryLimitBytes) * 100 : 0;
                return (
                  <Tr key={row.id}>
                    <Td>
                      <div className="font-mono text-[12px] font-medium text-ink">{row.name}</div>
                      <div className="max-w-xs truncate font-mono text-[10.5px] text-faint">
                        {row.image}
                      </div>
                    </Td>
                    <Td className="min-w-28">
                      <span className="font-mono text-[12px] text-ink tabular-nums">
                        {row.cpuPercent.toFixed(1)}%
                      </span>
                      <ProgressBar
                        percent={row.cpuPercent}
                        tone={usageTone(row.cpuPercent)}
                        className="mt-1"
                      />
                    </Td>
                    <Td className="min-w-36">
                      <span className="font-mono text-[12px] text-ink tabular-nums">
                        {formatBytes(row.memoryBytes)}
                      </span>
                      {limitSane && (
                        <>
                          <span className="text-[10.5px] text-faint tabular-nums">
                            {" "}
                            of {formatBytes(row.memoryLimitBytes)} · {memPct.toFixed(0)}%
                          </span>
                          <ProgressBar
                            percent={memPct}
                            tone={usageTone(memPct)}
                            className="mt-1"
                          />
                        </>
                      )}
                    </Td>
                    <Td align="right">
                      <StatusBadge status={row.state} />
                    </Td>
                  </Tr>
                );
              })}
            </Table>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
