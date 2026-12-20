import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { HardDrive } from "lucide-react";
import { api } from "@/lib/api";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { StatusBadge } from "@/components/ui/badge";
import { Table, Td, Th, Tr } from "@/components/ui/table";
import type { S3Storage } from "@/lib/types";

/**
 * Object storage at a glance: every deployed S3 engine (SeaweedFS/Garage)
 * with its status, linking to its detail page. The container usage table
 * already shows their live CPU/RAM like any other workload.
 */
export function S3ObjectStorageCard() {
  const storages = useQuery({
    queryKey: ["s3-storages"],
    queryFn: () => api.get<S3Storage[]>("/s3-storages"),
  });
  const list = storages.data ?? [];

  return (
    <Card className="mb-5">
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <HardDrive className="h-4 w-4 text-muted" />
          Object storage (S3)
        </CardTitle>
        <span className="text-[11px] text-faint">
          {list.length === 1 ? "1 storage" : `${list.length} storages`}
        </span>
      </CardHeader>
      <CardContent className="p-0">
        {storages.isLoading ? (
          <p className="px-4 py-6 text-center text-[12px] text-muted">Loading storages…</p>
        ) : list.length === 0 ? (
          <p className="px-4 py-6 text-center text-[12px] text-muted">
            No S3 storage deployed yet — create one from a project (New resource → Object
            storage), choosing SeaweedFS or Garage.
          </p>
        ) : (
          <Table
            head={
              <>
                <Th>Name</Th>
                <Th>Engine</Th>
                <Th>Status</Th>
                <Th>Public endpoint</Th>
              </>
            }
          >
            {list.map((storage) => (
              <Tr key={storage.id}>
                <Td>
                  <Link
                    to="/s3-storages/$storageId"
                    params={{ storageId: storage.id }}
                    className="font-medium text-ink transition-colors hover:text-brand"
                  >
                    {storage.name}
                  </Link>
                </Td>
                <Td className="text-muted">
                  {storage.engine === "garage" ? "Garage" : "SeaweedFS"}
                </Td>
                <Td>
                  <StatusBadge status={storage.status} />
                </Td>
                <Td className="font-mono text-[12px] text-muted">
                  {storage.endpointHost ? `https://${storage.endpointHost}` : "—"}
                </Td>
              </Tr>
            ))}
          </Table>
        )}
      </CardContent>
    </Card>
  );
}
