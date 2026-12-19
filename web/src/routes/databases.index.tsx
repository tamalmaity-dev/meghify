import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import {
  Database as DatabaseIcon,
  Play,
  RefreshCw,
  Square,
  Trash2,
} from "lucide-react";
import { toast } from "sonner";
import { api, ApiError, formatBytes } from "@/lib/api";
import { PageHeader } from "@/components/app-shell";
import { useSession } from "@/lib/session";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import { Modal } from "@/components/ui/modal";
import { StatusBadge } from "@/components/ui/badge";
import { Table, Td, Th, Tr } from "@/components/ui/table";
import type { Database } from "@/lib/types";
import { createFileRoute } from "@tanstack/react-router";

export function DatabasesPage() {
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { user } = useSession();
  const isAdmin = user?.role === "admin";
  const [deleteTarget, setDeleteTarget] = useState<Database | null>(null);
  const databases = useQuery({
    queryKey: ["databases"],
    queryFn: () => api.get<Database[]>("/databases"),
  });

  const action = useMutation({
    mutationFn: (input: { name: "start" | "stop" | "restart"; id: string }) =>
      api.post(`/databases/${input.id}/${input.name}`),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ["databases"] });
    },
    onError: (error) =>
      toast.error(error instanceof ApiError ? error.message : "Action failed"),
  });

  const remove = useMutation({
    mutationFn: (id: string) => api.delete(`/databases/${id}`),
    onSuccess: async () => {
      setDeleteTarget(null);
      toast.success("Database deleted");
      await queryClient.invalidateQueries({ queryKey: ["databases"] });
    },
    onError: (error) =>
      toast.error(error instanceof ApiError ? error.message : "Could not delete the database"),
  });

  const byKind = (databases.data ?? []).reduce<Record<string, number>>((acc, db) => {
    acc[db.kind] = (acc[db.kind] ?? 0) + 1;
    return acc;
  }, {});

  return (
    <>
      <PageHeader
        title="Databases"
        description="Provisioned database instances with generated credentials. Create them from a project page."
      />

      <div className="mb-4 flex flex-wrap gap-2">
        {Object.entries(byKind).map(([kind, count]) => (
          <span
            key={kind}
            className="inline-flex items-center gap-1.5 rounded-full border border-line/70 bg-base px-3 py-1 text-[11.5px] font-medium text-ink shadow-xs"
          >
            <DatabaseIcon className="h-3.5 w-3.5 text-brand" />
            {count} {kind}
          </span>
        ))}
        {Object.keys(byKind).length === 0 && (
          <span className="text-[12px] text-muted">No databases yet.</span>
        )}
      </div>

      <Card>
        <CardHeader>
          <CardTitle>All databases</CardTitle>
        </CardHeader>
        <CardContent className="p-0">
          <Table
            head={
              <>
                <Th>Name</Th>
                <Th>Kind</Th>
                <Th>Status</Th>
                <Th align="right">Public port</Th>
                <Th align="right">Created</Th>
                <Th align="right">Actions</Th>
              </>
            }
          >
            {(databases.data ?? []).map((database) => (
              <Tr
                key={database.id}
                onClick={() =>
                  navigate({ to: "/databases/$databaseId", params: { databaseId: database.id } })
                }
              >
                <Td>
                  <Link
                    to="/databases/$databaseId"
                    params={{ databaseId: database.id }}
                    className="font-medium text-ink transition-colors hover:text-brand"
                  >
                    {database.name}
                  </Link>
                </Td>
                <Td className="text-muted">
                  {database.kind}
                  {database.version ? ` ${database.version}` : ""}
                </Td>
                <Td>
                  <StatusBadge status={database.status} />
                </Td>
                <Td align="right" className="font-mono text-[12px] text-muted">
                  {database.publicPort || "not published"}
                </Td>
                <Td align="right" className="text-faint">
                  {new Date(database.createdAt).toLocaleDateString()}
                </Td>
                <Td align="right">
                  {isAdmin ? (
                    <div
                      className="flex justify-end gap-1"
                      onClick={(event) => event.stopPropagation()}
                    >
                      {database.status === "running" ? (
                        <>
                          <Button
                            variant="ghost"
                            size="icon"
                            title="Restart database"
                            aria-label="Restart database"
                            disabled={action.isPending}
                            onClick={() => action.mutate({ name: "restart", id: database.id })}
                          >
                            <RefreshCw className="h-3.5 w-3.5" />
                          </Button>
                          <Button
                            variant="ghost"
                            size="icon"
                            title="Stop database"
                            aria-label="Stop database"
                            disabled={action.isPending}
                            onClick={() => action.mutate({ name: "stop", id: database.id })}
                          >
                            <Square className="h-3.5 w-3.5" />
                          </Button>
                        </>
                      ) : (
                        <Button
                          variant="ghost"
                          size="icon"
                          title="Start database"
                          aria-label="Start database"
                          disabled={action.isPending || database.status === "deploying"}
                          onClick={() => action.mutate({ name: "start", id: database.id })}
                        >
                          <Play className="h-3.5 w-3.5" />
                        </Button>
                      )}
                      <Button
                        variant="ghost"
                        size="icon"
                        className="hover:text-danger"
                        title="Delete database"
                        aria-label="Delete database"
                        disabled={remove.isPending}
                        onClick={() => setDeleteTarget(database)}
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                      </Button>
                    </div>
                  ) : (
                    <span className="text-faint">–</span>
                  )}
                </Td>
              </Tr>
            ))}
            {(databases.data ?? []).length === 0 && (
              <tr>
                <td colSpan={6} className="px-4 py-8 text-center text-[12px] text-muted">
                  Provision a database from any project page.
                </td>
              </tr>
            )}
          </Table>
        </CardContent>
      </Card>

      <Card className="mt-4">
        <CardHeader>
          <CardTitle>Storage</CardTitle>
        </CardHeader>
        <CardContent className="text-[12px] leading-relaxed text-muted">
          Every database keeps its data in a named volume on its node, so a database
          can be redeployed without losing data. Total panel data directory:{" "}
          <span className="font-mono text-ink">{formatBytes(undefined)}</span> once populated.
        </CardContent>
      </Card>

      <Modal
        open={deleteTarget !== null}
        onClose={() => setDeleteTarget(null)}
        title="Delete database"
        footer={
          <>
            <Button
              variant="neutral"
              onClick={() => setDeleteTarget(null)}
              disabled={remove.isPending}
            >
              Cancel
            </Button>
            <Button loading={remove.isPending}
              variant="danger"
              disabled={remove.isPending}
              onClick={() => deleteTarget && remove.mutate(deleteTarget.id)}
            >
              {remove.isPending ? "Deleting…" : "Delete database"}
            </Button>
          </>
        }
      >
        <p className="text-[12.5px] leading-relaxed text-muted">
          Delete <span className="font-medium text-ink">{deleteTarget?.name}</span>? The container
          and its data volume are removed permanently.
        </p>
      </Modal>
    </>
  );
}

export const Route = createFileRoute("/databases/")({
  component: DatabasesPage,
});
