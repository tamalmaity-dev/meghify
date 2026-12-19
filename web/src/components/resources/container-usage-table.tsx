import { useQuery } from "@tanstack/react-query";
import { Cpu } from "lucide-react";
import { api, formatBytes } from "@/lib/api";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Table, Td, Th, Tr } from "@/components/ui/table";
import { ProgressBar, usageTone } from "@/components/ui/stat";
import type { DockerContainerUsage } from "@/lib/types";

const errorText = (error: unknown) => (error instanceof Error ? error.message : String(error));

export function ContainerUsageTable() {
  // The server serves this table from the resource guard's latest sample
  // (cached for up to a minute), so polling no longer re-reads every
  // container's cgroup stats on each tick. 30s keeps the table feeling live.
  const usage = useQuery({
    queryKey: ["docker-container-usage"],
    queryFn: () => api.get<DockerContainerUsage[]>("/docker/containers/usage"),
    refetchInterval: 30_000,
  });
  const rows = usage.data ?? [];

  return (
    <Card className="mb-5">
      <CardHeader>
        <CardTitle>
          <span className="inline-flex items-center gap-2">
            <Cpu className="h-4 w-4 text-muted" />
            Containers right now
          </span>
        </CardTitle>
        <Badge>refreshes every 30s</Badge>
      </CardHeader>
      <CardContent className="p-0">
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
          {rows.map((row) => {
            const limitSane = row.memoryLimitBytes > 0 && row.memoryLimitBytes < 2 ** 60;
            const memPercent = limitSane ? (row.memoryBytes / row.memoryLimitBytes) * 100 : 0;
            return (
              <Tr key={row.id}>
                <Td>
                  <div className="font-mono text-[12px] font-medium text-ink">{row.name}</div>
                  <div className="max-w-56 truncate font-mono text-[10.5px] text-faint">
                    {row.image}
                  </div>
                </Td>
                <Td className="min-w-28">
                  <span className="tabular-nums text-[12px] text-ink">
                    {row.cpuPercent.toFixed(1)}%
                  </span>
                  <ProgressBar
                    percent={row.cpuPercent}
                    tone={usageTone(row.cpuPercent)}
                    className="mt-1 min-w-16"
                  />
                </Td>
                <Td className="min-w-36">
                  <span className="tabular-nums text-[12px] text-ink">
                    {formatBytes(row.memoryBytes)}
                  </span>
                  {limitSane && (
                    <>
                      <span className="tabular-nums text-[10.5px] text-faint">
                        {" "}
                        of {formatBytes(row.memoryLimitBytes)} · {memPercent.toFixed(0)}%
                      </span>
                      <ProgressBar
                        percent={memPercent}
                        tone={usageTone(memPercent)}
                        className="mt-1 min-w-16"
                      />
                    </>
                  )}
                </Td>
                <Td align="right" className="text-faint">
                  {row.state}
                </Td>
              </Tr>
            );
          })}
          {!usage.isFetching && rows.length === 0 && (
            <tr>
              <td colSpan={4} className="px-4 py-8 text-center text-[12px] text-muted">
                {usage.isError
                  ? `Container usage is unavailable right now — ${errorText(usage.error)}`
                  : "No running containers to sample."}
              </td>
            </tr>
          )}
          {usage.isFetching && rows.length === 0 && (
            <tr>
              <td colSpan={4} className="px-4 py-8 text-center text-[12px] text-muted">
                Sampling containers…
              </td>
            </tr>
          )}
        </Table>
      </CardContent>
    </Card>
  );
}
