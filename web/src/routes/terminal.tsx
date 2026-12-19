import { useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";
import {
  ArrowUpRight,
  Box,
  ChevronLeft,
  Container as ContainerIcon,
  RefreshCw,
  Search,
  Server,
  TerminalSquare,
  X,
} from "lucide-react";
import { api } from "@/lib/api";
import { PageHeader } from "@/components/app-shell";
import { XTerminal } from "@/components/terminal";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Badge, EmptyState, LiveIndicator, StatusBadge } from "@/components/ui/badge";
import { cn } from "@/lib/utils";
import type { ContainerInfo, Node } from "@/lib/types";

const errorText = (error: unknown) => (error instanceof Error ? error.message : String(error));

interface NodeTargets {
  node: Node;
  containers: ContainerInfo[];
  error?: string;
}

type SelectedTarget =
  | { kind: "server"; node: Node }
  | { kind: "container"; node: Node; container: ContainerInfo };

type FilterTab = "all" | "servers" | "containers";

function terminalWebSocketUrl(path: string): string {
  const protocol = window.location.protocol === "https:" ? "wss" : "ws";
  return `${protocol}://${window.location.host}${path}`;
}

export function TerminalPage() {
  const [query, setQuery] = useState("");
  const [tab, setTab] = useState<FilterTab>("all");
  const [selected, setSelected] = useState<SelectedTarget | null>(null);

  const targets = useQuery({
    queryKey: ["terminal", "targets"],
    queryFn: async (): Promise<NodeTargets[]> => {
      const nodes = await api.get<Node[]>("/nodes");
      return Promise.all(
        nodes.map(async (node) => {
          try {
            const containers = await api.get<ContainerInfo[]>(
              `/nodes/${node.id}/containers?all=1`,
            );
            return { node, containers };
          } catch (error) {
            return { node, containers: [], error: errorText(error) };
          }
        }),
      );
    },
    refetchOnWindowFocus: true,
  });

  const filtered = useMemo(() => {
    const term = query.trim().toLowerCase();
    const servers = (targets.data ?? []).filter(
      ({ node }) =>
        !term ||
        node.name.toLowerCase().includes(term) ||
        node.address.toLowerCase().includes(term),
    );
    const containers = (targets.data ?? []).flatMap(({ node, containers }) =>
      containers
        .filter((container) => container.state === "running")
        .filter(
          (container) =>
            !term ||
            container.name.toLowerCase().includes(term) ||
            container.image.toLowerCase().includes(term) ||
            node.name.toLowerCase().includes(term),
        )
        .map((container) => ({ node, container })),
    );
    containers.sort((a, b) => a.container.name.localeCompare(b.container.name));
    return { servers, containers };
  }, [targets.data, query]);

  if (selected) {
    const path =
      selected.kind === "server"
        ? `/api/nodes/${selected.node.id}/terminal`
        : `/api/nodes/${selected.node.id}/containers/${selected.container.id}/terminal`;
    const title = selected.kind === "server" ? selected.node.name : selected.container.name;
    const subtitle =
      selected.kind === "server"
        ? selected.node.id === "local"
          ? "local server shell"
          : `${selected.node.sshUser}@${selected.node.address}`
        : `${selected.node.name} · ${selected.container.image}`;
    return (
      <>
        <button
          type="button"
          onClick={() => setSelected(null)}
          className="mb-2.5 inline-flex cursor-pointer items-center gap-1 text-[12px] font-medium text-muted transition-colors hover:text-ink"
        >
          <ChevronLeft className="h-3.5 w-3.5" />
          All terminal targets
        </button>
        <PageHeader
          title={selected.kind === "server" ? "Server terminal" : "Container terminal"}
          description={subtitle}
          actions={
            <div className="flex items-center gap-2">
              <LiveIndicator label={selected.kind === "server" ? "SSH / Shell" : "Exec shell"} />
              <Button variant="neutral" size="sm" onClick={() => setSelected(null)}>
                Switch target
              </Button>
            </div>
          }
        />
        <Card className="overflow-hidden border-line/90">
          <CardContent className="p-0">
            <div className="h-[calc(100vh-12.5rem)] min-h-[28rem]">
              <XTerminal
                key={`${selected.kind}:${selected.node.id}:${
                  selected.kind === "container" ? selected.container.id : "server"
                }`}
                url={terminalWebSocketUrl(path)}
                className="h-full"
                title={title}
                subtitle={subtitle}
                banner={
                  selected.kind === "server"
                    ? `\r\n\x1b[36mOpening a shell on ${selected.node.name}…\x1b[0m\r\n`
                    : `\r\n\x1b[36mOpening a shell in ${selected.container.name}…\x1b[0m\r\n`
                }
              />
            </div>
          </CardContent>
        </Card>
      </>
    );
  }

  const showServers = tab === "all" || tab === "servers";
  const showContainers = tab === "all" || tab === "containers";

  return (
    <>
      <PageHeader
        title="Terminal"
        description="Open an interactive shell on any server or inside any running container."
        actions={
          <Button
            variant="neutral"
            size="sm"
            onClick={() => targets.refetch()}
            disabled={targets.isFetching}
          >
            <RefreshCw
              className={cn("h-3.5 w-3.5", targets.isFetching && "animate-spin")}
            />
            Refresh
          </Button>
        }
      />

      <div className="mb-4 flex flex-wrap items-center justify-between gap-2.5">
        <div className="relative w-full max-w-sm flex-1">
          <Search className="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2 text-faint" />
          <Input
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            placeholder="Filter servers and containers…"
            className="pl-8 pr-8"
          />
          {query && (
            <button
              type="button"
              onClick={() => setQuery("")}
              aria-label="Clear filter"
              className="absolute top-1/2 right-2 -translate-y-1/2 cursor-pointer rounded p-0.5 text-faint transition hover:bg-subtle hover:text-ink"
            >
              <X className="h-3.5 w-3.5" />
            </button>
          )}
        </div>

        <div className="inline-flex items-center gap-0.5 rounded-lg border border-line/75 bg-recessed p-0.5">
          {(
            [
              ["all", `All (${filtered.servers.length + filtered.containers.length})`],
              ["servers", `Servers (${filtered.servers.length})`],
              ["containers", `Containers (${filtered.containers.length})`],
            ] as const
          ).map(([key, label]) => (
            <button
              key={key}
              type="button"
              onClick={() => setTab(key)}
              className={cn(
                "cursor-pointer rounded-md px-2.5 py-1 text-[11.5px] font-medium transition-all",
                tab === key
                  ? "bg-base text-ink shadow-xs"
                  : "text-muted hover:text-ink",
              )}
            >
              {label}
            </button>
          ))}
        </div>
      </div>

      {targets.isError && (
        <Card className="mb-3 border-danger/30 bg-danger/5">
          <CardContent className="py-3.5 text-[12px] text-danger">
            {errorText(targets.error)}
          </CardContent>
        </Card>
      )}

      <div className="space-y-4">
        {showServers && (
          <Card className="overflow-hidden">
            <CardHeader>
              <CardTitle>
                <span className="inline-flex items-center gap-2">
                  <Server className="h-4 w-4 text-muted" />
                  Servers
                </span>
              </CardTitle>
              <Badge>{filtered.servers.length} total</Badge>
            </CardHeader>
            <CardContent className="p-0">
              {targets.isLoading ? (
                <EmptyState compact title="Discovering servers…" icon={<Server className="h-4 w-4 animate-pulse" />} />
              ) : !filtered.servers.length ? (
                <EmptyState
                  compact
                  title="No servers match this filter"
                  description={query ? "Try clearing the search query to see all servers." : undefined}
                  icon={<Server className="h-4 w-4" />}
                />
              ) : (
                <ul className="divide-y divide-line/45">
                  {filtered.servers.map(({ node, containers, error }) => {
                    const runningCount = containers.filter((item) => item.state === "running").length;
                    return (
                      <li key={node.id}>
                        <button
                          type="button"
                          onClick={() => setSelected({ kind: "server", node })}
                          className="group flex w-full cursor-pointer items-center gap-3 px-4 py-3 text-left transition-colors hover:bg-recessed/70"
                        >
                          <span className="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg border border-line/65 bg-recessed text-muted transition-colors group-hover:border-brand/35 group-hover:text-brand">
                            <TerminalSquare className="h-4 w-4" />
                          </span>
                          <span className="min-w-0 flex-1">
                            <span className="flex items-center gap-2">
                              <span className="truncate text-[13.5px] font-medium text-ink">
                                {node.name}
                              </span>
                              {node.id === "local" && (
                                <span className="rounded-full border border-brand/25 bg-brand/10 px-1.5 py-0.5 text-[9.5px] font-semibold uppercase tracking-wide text-brand">
                                  local
                                </span>
                              )}
                            </span>
                            <span className="mt-0.5 block truncate font-mono text-[11px] text-muted">
                              {node.id === "local"
                                ? "This machine — shell with Docker CLI"
                                : `${node.sshUser}@${node.address}:${node.sshPort}`}
                              {containers.length > 0 && ` · ${runningCount} running`}
                              {error && " · container list unavailable"}
                            </span>
                          </span>
                          <StatusBadge status={node.status} />
                          <span className="hidden items-center gap-1 rounded-md border border-transparent px-2 py-1 text-[11.5px] font-medium text-faint transition-all group-hover:border-line/70 group-hover:bg-base group-hover:text-ink sm:flex">
                            Connect
                            <ArrowUpRight className="h-3.5 w-3.5" />
                          </span>
                        </button>
                      </li>
                    );
                  })}
                </ul>
              )}
            </CardContent>
          </Card>
        )}

        {showContainers && (
          <Card className="overflow-hidden">
            <CardHeader>
              <CardTitle>
                <span className="inline-flex items-center gap-2">
                  <ContainerIcon className="h-4 w-4 text-muted" />
                  Containers
                </span>
              </CardTitle>
              <Badge>{filtered.containers.length} running</Badge>
            </CardHeader>
            <CardContent className="p-0">
              {targets.isLoading ? (
                <EmptyState
                  compact
                  title="Discovering containers…"
                  icon={<ContainerIcon className="h-4 w-4 animate-pulse" />}
                />
              ) : !filtered.containers.length ? (
                <EmptyState
                  compact
                  title="No running containers match this filter"
                  description={query ? "Try a different container name, image, or server." : undefined}
                  icon={<ContainerIcon className="h-4 w-4" />}
                />
              ) : (
                <ul className="divide-y divide-line/45">
                  {filtered.containers.map(({ node, container }) => (
                    <li key={`${node.id}:${container.id}`}>
                      <button
                        type="button"
                        onClick={() => setSelected({ kind: "container", node, container })}
                        className="group flex w-full cursor-pointer items-center gap-3 px-4 py-3 text-left transition-colors hover:bg-recessed/70"
                      >
                        <span className="relative flex h-9 w-9 shrink-0 items-center justify-center rounded-lg border border-line/65 bg-recessed text-muted transition-colors group-hover:border-brand/35 group-hover:text-brand">
                          <ContainerIcon className="h-4 w-4" />
                          <span className="absolute -right-0.5 -bottom-0.5 h-2.5 w-2.5 rounded-full border-2 border-base bg-ok" />
                        </span>
                        <span className="min-w-0 flex-1">
                          <span className="block truncate font-mono text-[13px] font-medium text-ink">
                            {container.name}
                          </span>
                          <span className="mt-0.5 flex min-w-0 items-center gap-1.5 text-[11px] text-muted">
                            <Box className="h-3 w-3 shrink-0 text-faint" />
                            <span className="truncate font-mono">{container.image}</span>
                          </span>
                        </span>
                        <Badge className="hidden shrink-0 sm:inline-flex">{node.name}</Badge>
                        <span className="hidden items-center gap-1 rounded-md border border-transparent px-2 py-1 text-[11.5px] font-medium text-faint transition-all group-hover:border-line/70 group-hover:bg-base group-hover:text-ink sm:flex">
                          Attach
                          <ArrowUpRight className="h-3.5 w-3.5" />
                        </span>
                      </button>
                    </li>
                  ))}
                </ul>
              )}
            </CardContent>
          </Card>
        )}
      </div>
    </>
  );
}

export const Route = createFileRoute("/terminal")({
  component: TerminalPage,
});
