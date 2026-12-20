import { HardDrive } from "lucide-react";
import { Badge, EmptyState } from "@/components/ui/badge";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Table, Td, Th, Tr } from "@/components/ui/table";
import type { ParsedVolumeMount } from "./compose";

export function ServiceStorageTab({
  isAdmin,
  isLoading,
  volumeMounts,
}: {
  isAdmin: boolean;
  isLoading: boolean;
  volumeMounts: ParsedVolumeMount[];
}) {
  return (
    <Card className="overflow-hidden">
      <CardHeader>
        <CardTitle>
          <span className="inline-flex items-center gap-2">
            <HardDrive className="h-4 w-4 text-muted" />
            Persistent storage
          </span>
        </CardTitle>
        <Badge>
          {volumeMounts.length} mount{volumeMounts.length === 1 ? "" : "s"}
        </Badge>
      </CardHeader>
      <CardContent className="p-0">
        {!isAdmin ? (
          <EmptyState
            compact
            title="Storage details are admin-only"
            icon={<HardDrive className="h-4 w-4" />}
          />
        ) : isLoading ? (
          <EmptyState
            compact
            title="Reading compose volume definitions…"
            icon={<HardDrive className="h-4 w-4 animate-pulse" />}
          />
        ) : volumeMounts.length === 0 ? (
          <EmptyState
            compact
            title="No volume mounts found"
            description="Deploy this service or view its compose definition to see attached volumes."
            icon={<HardDrive className="h-4 w-4" />}
          />
        ) : (
          <Table
            head={
              <>
                <Th>Service</Th>
                <Th>Volume / Source</Th>
                <Th>Mount path</Th>
                <Th align="right">Type</Th>
              </>
            }
          >
            {volumeMounts.map((mount, idx) => (
              <Tr key={`${mount.service}:${mount.source}:${mount.target}:${idx}`}>
                <Td className="font-medium text-ink">{mount.service}</Td>
                <Td className="font-mono text-[12px] text-ink">{mount.source}</Td>
                <Td className="font-mono text-[12px] text-muted">{mount.target}</Td>
                <Td align="right">
                  <Badge>{mount.kind}</Badge>
                </Td>
              </Tr>
            ))}
          </Table>
        )}
      </CardContent>
      <div className="border-t border-line/50 bg-recessed/35 px-4 py-2.5 text-[11.5px] text-faint">
        Named volumes are retained across restarts and redeploys, and are only deleted if you
        permanently remove this managed service from the Danger zone.
      </div>
    </Card>
  );
}
