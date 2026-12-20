import { Link } from "@tanstack/react-router";
import { Activity, Cpu, Globe, HardDrive } from "lucide-react";
import { Badge, EmptyState, StatusBadge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { MetricTile } from "@/components/ui/stat";
import { Table, Td, Th, Tr } from "@/components/ui/table";
import type { Service } from "@/lib/types";

export function ServiceResourcesTab({
  service,
  label,
  composeProject,
  runningContainers,
  stoppedContainers,
  onOpenMetrics,
}: {
  service: Service;
  label: string;
  composeProject: string;
  runningContainers: number;
  stoppedContainers: number;
  onOpenMetrics: () => void;
}) {
  const containers = service.containers ?? [];

  return (
    <div className="space-y-4">
      <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
        <MetricTile
          icon={<Cpu className="h-4 w-4" />}
          label="Containers"
          value={String(containers.length)}
          detail="in compose stack"
        />
        <MetricTile
          icon={<Activity className="h-4 w-4" />}
          label="Running"
          value={String(runningContainers)}
          detail={stoppedContainers > 0 ? `${stoppedContainers} stopped` : "all healthy"}
        />
        <MetricTile
          icon={<HardDrive className="h-4 w-4" />}
          label="Stack"
          value={label}
          detail={composeProject}
        />
        <MetricTile
          icon={<Globe className="h-4 w-4" />}
          label="Status"
          value={service.status}
          detail={service.environmentName ?? "environment"}
        />
      </div>

      <Card>
        <CardHeader>
          <CardTitle>Runtime &amp; resource limits</CardTitle>
          <Badge>Docker Compose stack</Badge>
        </CardHeader>
        <CardContent className="space-y-2.5 text-[12px] leading-relaxed text-muted">
          <p>
            {label} runs as a multi-container Compose stack (
            <span className="font-mono text-ink">{composeProject}</span>). Live CPU, memory, and
            storage usage across every container is tracked under{" "}
            <Button
              type="button"
              variant="ghost"
              size="sm"
              onClick={onOpenMetrics}
              className="h-auto px-0 text-[12px] font-medium text-brand hover:bg-transparent hover:text-brand hover:underline"
            >
              Metrics
            </Button>
            .
          </p>
          <p className="text-[11.5px] text-faint">
            To protect small servers, Meghify&apos;s Resource Guard monitors every container in this
            stack automatically. Configure global CPU/RAM protection thresholds in{" "}
            <Link to="/resources" className="font-medium text-brand hover:underline">
              Resources
            </Link>
            .
          </p>
        </CardContent>
      </Card>

      <Card className="overflow-hidden">
        <CardHeader>
          <CardTitle>Stack containers</CardTitle>
          <Link to="/resources" className="text-[11.5px] font-medium text-brand hover:underline">
            Host resources →
          </Link>
        </CardHeader>
        <CardContent className="p-0">
          {containers.length === 0 ? (
            <EmptyState
              compact
              title="No containers deployed yet"
              description="Deploy this service to start its compose stack containers."
              icon={<Cpu className="h-4 w-4" />}
            />
          ) : (
            <Table
              head={
                <>
                  <Th>Service</Th>
                  <Th>Container</Th>
                  <Th>Image</Th>
                  <Th align="right">State</Th>
                </>
              }
            >
              {containers.map((container) => (
                <Tr key={container.name}>
                  <Td className="font-medium text-ink">{container.service}</Td>
                  <Td className="font-mono text-[12px] text-muted">{container.name}</Td>
                  <Td className="max-w-xs truncate font-mono text-[11.5px] text-faint">
                    {container.image}
                  </Td>
                  <Td align="right">
                    <StatusBadge status={container.state} />
                  </Td>
                </Tr>
              ))}
            </Table>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
