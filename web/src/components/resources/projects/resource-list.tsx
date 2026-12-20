import type { ReactNode } from "react";
import { Link, useNavigate } from "@tanstack/react-router";
import { Boxes, ChevronRight, Database as DatabaseIcon, HardDrive, Plus } from "lucide-react";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { EmptyState, StatusBadge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import type { Application, Database, Node, S3Storage, Service } from "@/lib/types";
import { cn } from "@/lib/utils";

type ResourceType = "Application" | "Database" | "Object storage" | "Managed service";

type ResourceTarget =
  | { kind: "application"; id: string }
  | { kind: "database"; id: string }
  | { kind: "storage"; id: string }
  | { kind: "service"; id: string };

interface ResourceRow {
  key: string;
  name: string;
  subtitle: string;
  type: ResourceType;
  status: string;
  domain: string;
  nodeId?: string;
  icon: ReactNode;
  iconClass: string;
  typeClass: string;
  target: ResourceTarget;
}

const TYPE_ORDER: Record<ResourceType, number> = {
  Application: 0,
  Database: 1,
  "Object storage": 2,
  "Managed service": 3,
};

const SERVICE_BADGES: Record<string, { monogram: string; className: string }> = {
  appwrite: { monogram: "Aw", className: "bg-pink-500/15 text-pink-600 dark:text-pink-300" },
  supabase: { monogram: "Sb", className: "bg-emerald-500/15 text-emerald-600 dark:text-emerald-300" },
  directus: { monogram: "Di", className: "bg-violet-500/15 text-violet-600 dark:text-violet-300" },
  pocketbase: { monogram: "Pb", className: "bg-amber-500/15 text-amber-600 dark:text-amber-300" },
};

const initials = (name: string) => name.trim().slice(0, 2).toUpperCase() || "AP";

function ResourceTargetLink({
  target,
  className,
  title,
  children,
}: {
  target: ResourceTarget;
  className?: string;
  title?: string;
  children: ReactNode;
}) {
  switch (target.kind) {
    case "application":
      return (
        <Link
          to="/applications/$applicationId"
          params={{ applicationId: target.id }}
          className={className}
          title={title}
        >
          {children}
        </Link>
      );
    case "database":
      return (
        <Link
          to="/databases/$databaseId"
          params={{ databaseId: target.id }}
          className={className}
          title={title}
        >
          {children}
        </Link>
      );
    case "storage":
      return (
        <Link
          to="/s3-storages/$storageId"
          params={{ storageId: target.id }}
          className={className}
          title={title}
        >
          {children}
        </Link>
      );
    case "service":
      return (
        <Link
          to="/services/$serviceId"
          params={{ serviceId: target.id }}
          className={className}
          title={title}
        >
          {children}
        </Link>
      );
  }
}

function serviceLabel(kind: string): string {
  if (!kind) return "Managed service";
  return kind.charAt(0).toUpperCase() + kind.slice(1);
}

/**
 * One table for every resource in an environment. Applications, databases,
 * object storage and managed services used to be four separate cards; the
 * unified list keeps their structure identical and makes the Type column the
 * only difference, mirroring how Coolify presents an environment.
 */
export function ProjectResources({
  applications,
  databases,
  storages,
  services,
  nodes,
  showServer,
  canManage,
  onAdd,
}: {
  applications: Application[];
  databases: Database[];
  storages: S3Storage[];
  services: Service[];
  nodes?: Node[];
  showServer: boolean;
  canManage: boolean;
  onAdd: () => void;
}) {
  const rows: ResourceRow[] = [
    ...applications.map((app) => ({
      key: `application-${app.id}`,
      name: app.name,
      subtitle: `${app.gitRepository || "no repository"}${
        app.gitBranch && app.buildPack !== "image" ? ` @ ${app.gitBranch}` : ""
      }`,
      type: "Application" as const,
      status: app.status,
      domain: app.fqdn || "-",
      nodeId: app.nodeId,
      icon: initials(app.name),
      iconClass: "bg-brand/12 text-brand",
      typeClass: "border-brand/25 bg-brand/10 text-brand",
      target: { kind: "application" as const, id: app.id },
    })),
    ...databases.map((database) => ({
      key: `database-${database.id}`,
      name: database.name,
      subtitle: database.image || `${database.kind} ${database.version}`.trim(),
      type: "Database" as const,
      status: database.status,
      domain: database.publicPort ? `port ${database.publicPort}` : "-",
      nodeId: database.nodeId,
      icon: <DatabaseIcon className="h-4 w-4" />,
      iconClass: "bg-ok/12 text-ok",
      typeClass: "border-ok/25 bg-ok/10 text-ok",
      target: { kind: "database" as const, id: database.id },
    })),
    ...storages.map((storage) => ({
      key: `storage-${storage.id}`,
      name: storage.name,
      subtitle: `${storage.engine === "garage" ? "Garage" : "SeaweedFS"} · S3 object storage`,
      type: "Object storage" as const,
      status: storage.status,
      domain: storage.endpointHost || "-",
      nodeId: storage.nodeId,
      icon: <HardDrive className="h-4 w-4" />,
      iconClass: "bg-emerald-500/15 text-emerald-600 dark:text-emerald-300",
      typeClass:
        "border-emerald-500/25 bg-emerald-500/10 text-emerald-600 dark:text-emerald-300",
      target: { kind: "storage" as const, id: storage.id },
    })),
    ...services.map((service) => {
      const badge = SERVICE_BADGES[service.kind];
      return {
        key: `service-${service.id}`,
        name: service.name,
        subtitle: `${serviceLabel(service.kind)} · managed service`,
        type: "Managed service" as const,
        status: service.status,
        domain: service.endpointHost || "-",
        nodeId: service.nodeId,
        icon: badge?.monogram ?? <Boxes className="h-4 w-4" />,
        iconClass: badge?.className ?? "bg-brand/12 text-brand",
        typeClass: "border-sky-500/25 bg-sky-500/10 text-sky-600 dark:text-sky-300",
        target: { kind: "service" as const, id: service.id },
      };
    }),
  ];

  rows.sort(
    (a, b) => TYPE_ORDER[a.type] - TYPE_ORDER[b.type] || a.name.localeCompare(b.name),
  );

  // The whole row opens the resource; the name stays a real link for keyboard
  // and middle-click users, so the row handler ignores clicks on links.
  const navigate = useNavigate();
  const openResource = (target: ResourceTarget) => {
    switch (target.kind) {
      case "application":
        void navigate({ to: "/applications/$applicationId", params: { applicationId: target.id } });
        break;
      case "database":
        void navigate({ to: "/databases/$databaseId", params: { databaseId: target.id } });
        break;
      case "storage":
        void navigate({ to: "/s3-storages/$storageId", params: { storageId: target.id } });
        break;
      case "service":
        void navigate({ to: "/services/$serviceId", params: { serviceId: target.id } });
        break;
    }
  };

  const nodeName = (nodeId?: string) => {
    if (!nodes) return "-";
    const id = nodeId || "local";
    const match = nodes.find((node) => node.id === id);
    if (match) return match.name;
    return nodeId ? nodeId : "This server";
  };

  return (
    <Card>
      <CardHeader>
        <CardTitle>Resources</CardTitle>
        <span className="text-[11px] text-faint">
          {rows.length === 1 ? "1 resource" : `${rows.length} resources`}
        </span>
      </CardHeader>
      <CardContent className="p-0">
        {rows.length === 0 ? (
          <EmptyState
            icon={<Boxes className="h-4 w-4" />}
            title="No resources yet"
            description={
              canManage
                ? "Add an application, database, object storage or managed service to this environment."
                : "An administrator can add resources to this environment."
            }
            action={
              canManage ? (
                <Button variant="primary" size="sm" onClick={onAdd}>
                  <Plus className="h-3.5 w-3.5" />
                  New resource
                </Button>
              ) : undefined
            }
          />
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full min-w-[560px] table-fixed border-collapse text-left">
              <thead>
                <tr className="border-b border-line/60 text-[10px] uppercase tracking-wider text-faint">
                  <th className="px-4 py-2.5 font-medium">Resource</th>
                  <th className="w-36 px-4 py-2.5 font-medium">Type</th>
                  <th className="w-28 px-4 py-2.5 font-medium">Status</th>
                  <th className="hidden w-52 px-4 py-2.5 font-medium md:table-cell">Domain</th>
                  {showServer && (
                    <th className="hidden w-36 px-4 py-2.5 font-medium lg:table-cell">Server</th>
                  )}
                  <th className="w-9" />
                </tr>
              </thead>
              <tbody>
                {rows.map((row) => (
                  <tr
                    key={row.key}
                    onClick={(event) => {
                      if ((event.target as HTMLElement).closest("a, button")) return;
                      openResource(row.target);
                    }}
                    className="group cursor-pointer border-b border-line/40 transition-colors last:border-0 hover:bg-recessed/40"
                  >
                    <td className="px-4 py-3">
                      <div className="flex items-center gap-3">
                        <span
                          className={cn(
                            "flex h-8 w-8 shrink-0 items-center justify-center rounded-lg text-[10px] font-semibold uppercase",
                            row.iconClass,
                          )}
                        >
                          {row.icon}
                        </span>
                        <div className="min-w-0">
                          <ResourceTargetLink
                            target={row.target}
                            title={row.name}
                            className="block truncate text-[13px] font-semibold text-ink transition-colors group-hover:text-brand"
                          >
                            {row.name}
                          </ResourceTargetLink>
                          <div className="mt-0.5 truncate font-mono text-[10.5px] text-muted">
                            {row.subtitle}
                          </div>
                        </div>
                      </div>
                    </td>
                    <td className="whitespace-nowrap px-4 py-3">
                      <span
                        className={cn(
                          "inline-flex items-center rounded-full border px-2 py-0.5 text-[10.5px] font-medium",
                          row.typeClass,
                        )}
                      >
                        {row.type}
                      </span>
                    </td>
                    <td className="whitespace-nowrap px-4 py-3">
                      <StatusBadge status={row.status} />
                    </td>
                    <td className="hidden truncate px-4 py-3 font-mono text-[11px] text-muted md:table-cell">
                      {row.domain}
                    </td>
                    {showServer && (
                      <td className="hidden whitespace-nowrap px-4 py-3 text-[11.5px] text-muted lg:table-cell">
                        {nodeName(row.nodeId)}
                      </td>
                    )}
                    <td className="pr-3 text-right">
                      <ChevronRight className="ml-auto h-4 w-4 text-faint transition-transform group-hover:translate-x-0.5 group-hover:text-ink" />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </CardContent>
    </Card>
  );
}
