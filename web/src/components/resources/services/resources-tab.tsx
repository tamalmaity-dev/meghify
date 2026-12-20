import { useMemo, useState } from "react";
import { Link } from "@tanstack/react-router";
import { Activity, Cpu, Globe, HardDrive, LayoutGrid, Settings2 } from "lucide-react";
import { Badge, EmptyState } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { MetricTile } from "@/components/ui/stat";
import { Table, Td, Th, Tr } from "@/components/ui/table";
import { cn } from "@/lib/utils";
import type { Service } from "@/lib/types";
import {
  humanizeServiceName,
  parseComposeServices,
  type ComposeServiceDef,
} from "./compose";
import { ContainerSettingsDialog } from "./container-settings-dialog";

interface ServiceGroup {
  service: string;
  containers: NonNullable<Service["containers"]>;
  image: string;
  restart: string;
}

function stateDotClass(state: string): string {
  switch (state) {
    case "running":
      return "bg-ok";
    case "exited":
      return "bg-faint";
    case "created":
      return "bg-warn";
    default:
      return "bg-danger";
  }
}

/**
 * Resources tab: stack tiles plus the compose resources table. Rows are
 * compose services (grouped across replicas); clicking a row or its gear
 * opens the per-service settings dialog (image, restart policy, public
 * access, logs/terminal shortcuts).
 */
export function ServiceResourcesTab({
  service,
  label,
  composeProject,
  compose,
  isAdmin,
  runningContainers,
  stoppedContainers,
  onOpenMetrics,
  onOpenLogs,
  onOpenTerminal,
  onOpenDomains,
  onSaveComposeService,
  onSaveGzip,
}: {
  service: Service;
  label: string;
  composeProject: string;
  compose: string;
  isAdmin: boolean;
  runningContainers: number;
  stoppedContainers: number;
  onOpenMetrics: () => void;
  onOpenLogs: (containerName: string) => void;
  onOpenTerminal: (containerName: string) => void;
  onOpenDomains: () => void;
  onSaveComposeService: (
    serviceName: string,
    settings: { image: string; restart: string },
  ) => Promise<boolean>;
  onSaveGzip?: (enabled: boolean) => Promise<boolean>;
}) {
  const containers = service.containers ?? [];
  const [selected, setSelected] = useState<string | null>(null);

  const definitions = useMemo(() => {
    const byName = new Map<string, ComposeServiceDef>();
    for (const def of parseComposeServices(compose)) {
      byName.set(def.name, def);
    }
    return byName;
  }, [compose]);

  const groups = useMemo<ServiceGroup[]>(() => {
    const byService = new Map<string, ServiceGroup>();
    for (const container of containers) {
      const group = byService.get(container.service) ?? {
        service: container.service,
        containers: [],
        image: definitions.get(container.service)?.image || container.image,
        restart: definitions.get(container.service)?.restart ?? "",
      };
      group.containers.push(container);
      byService.set(container.service, group);
    }
    // Compose services without a running container still list (from the
    // definition) so their settings stay reachable before first deploy.
    for (const [name, def] of definitions) {
      if (!byService.has(name)) {
        byService.set(name, { service: name, containers: [], image: def.image, restart: def.restart });
      }
    }
    return [...byService.values()];
  }, [containers, definitions]);

  const selectedGroup = groups.find((g) => g.service === selected) ?? null;
  const exposed = new Set((service.exposedServices ?? []).map((route) => route.service));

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
          <CardTitle>Compose resources</CardTitle>
          <Link to="/resources" className="text-[11.5px] font-medium text-brand hover:underline">
            Host resources →
          </Link>
        </CardHeader>
        <CardContent className="p-0">
          {groups.length === 0 ? (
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
                  <Th>Resource</Th>
                  <Th>Image</Th>
                  <Th>Status</Th>
                  <Th align="right">Actions</Th>
                </>
              }
            >
              {groups.map((group) => {
                const representative = group.containers[0];
                return (
                  <Tr key={group.service} onClick={() => setSelected(group.service)}>
                    <Td>
                      <span className="flex items-center gap-2.5">
                        <span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-lg bg-subtle/80 text-muted">
                          <LayoutGrid className="h-3.5 w-3.5" />
                        </span>
                        <span className="min-w-0">
                          <span className="block text-[12.5px] font-medium text-ink">
                            {humanizeServiceName(group.service)}
                            {group.containers.length > 1 && (
                              <span className="ml-1.5 text-[10.5px] font-normal text-faint">
                                ×{group.containers.length}
                              </span>
                            )}
                          </span>
                          <span className="block max-w-64 truncate font-mono text-[10.5px] text-faint">
                            {representative?.name ?? group.service}
                          </span>
                        </span>
                      </span>
                    </Td>
                    <Td className="max-w-xs truncate font-mono text-[11.5px] text-muted">
                      {group.image || representative?.image || "—"}
                    </Td>
                    <Td>
                      {representative ? (
                        <span className="inline-flex items-center gap-1.5 text-[12px] text-ink">
                          <span className={cn("h-1.5 w-1.5 rounded-full", stateDotClass(representative.state))} />
                          {representative.state === "running"
                            ? "Running"
                            : representative.state.charAt(0).toUpperCase() + representative.state.slice(1)}
                        </span>
                      ) : (
                        <span className="text-[12px] text-faint">Not deployed</span>
                      )}
                    </Td>
                    <Td align="right">
                      <Button
                        variant="ghost"
                        size="icon"
                        className="h-7 w-7"
                        title="Service settings"
                        aria-label={`Settings for ${group.service}`}
                        onClick={() => setSelected(group.service)}
                      >
                        <Settings2 className="h-3.5 w-3.5" />
                      </Button>
                    </Td>
                  </Tr>
                );
              })}
            </Table>
          )}
        </CardContent>
      </Card>

      {selectedGroup && (
        <ContainerSettingsDialog
          open={selected !== null}
          onClose={() => setSelected(null)}
          serviceName={selectedGroup.service}
          definition={definitions.get(selectedGroup.service)}
          container={selectedGroup.containers[0]}
          exposed={exposed.has(selectedGroup.service)}
          endpointHost={service.endpointHost}
          gzipEnabled={service.gzipEnabled ?? true}
          isAdmin={isAdmin}
          onSave={onSaveComposeService}
          onSaveGzip={onSaveGzip}
          onOpenTerminal={(name) => {
            setSelected(null);
            onOpenTerminal(name);
          }}
          onOpenLogs={(name) => {
            setSelected(null);
            onOpenLogs(name);
          }}
          onOpenDomains={() => {
            setSelected(null);
            onOpenDomains();
          }}
        />
      )}
    </div>
  );
}
