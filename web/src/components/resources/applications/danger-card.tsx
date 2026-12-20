import { useState } from "react";
import { useNavigate } from "@tanstack/react-router";
import { Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { DestructiveDeleteDialog, resourceCleanupOptions } from "@/components/ui/modal";
import { useApiMutation } from "@/shared/api/use-api-mutation";
import { api } from "@/lib/api";
import type { Application } from "@/lib/types";
import { applicationKeys } from "./api";

/** Coolify-style Danger zone: a multi-step password-confirmed delete with cleanup options. */
export function DangerCard({ app, applicationId }: { app: Application; applicationId: string }) {
  const [deleteOpen, setDeleteOpen] = useState(false);

  return (
    <Card className="border-danger/25">
      <CardHeader>
        <CardTitle>Danger zone</CardTitle>
      </CardHeader>
      <CardContent>
        <div className="flex flex-wrap items-center justify-between gap-3 rounded-md border border-danger/25 bg-danger/5 p-3">
          <div className="min-w-0">
            <div className="flex items-center gap-2 text-[12.5px] font-medium">
              Delete application
              <span className="rounded-full bg-danger/15 px-1.5 py-0.5 text-[10px] font-medium text-danger">
                Permanent
              </span>
            </div>
            <p className="mt-1 max-w-xl text-[11px] leading-relaxed text-muted">
              Permanently delete {app.name}, stop its containers, and remove the selected Docker
              resources and configuration. Active deployments stop, and the application cannot be
              restored.
            </p>
          </div>
          <Button variant="danger" onClick={() => setDeleteOpen(true)}>
            <Trash2 className="h-4 w-4" />
            Delete application
          </Button>
        </div>
      </CardContent>

      <DeleteApplicationDialog
        app={app}
        applicationId={applicationId}
        open={deleteOpen}
        onClose={() => setDeleteOpen(false)}
      />
    </Card>
  );
}

function DeleteApplicationDialog({
  app,
  applicationId,
  open,
  onClose,
}: {
  app: Application;
  applicationId: string;
  open: boolean;
  onClose: () => void;
}) {
  const navigate = useNavigate();
  const remove = useApiMutation<Record<string, boolean>>({
    mutationFn: (options) =>
      api.delete(
        `/applications/${applicationId}?volumes=${options.volumes ? 1 : 0}&networks=${
          options.networks ? 1 : 0
        }&config=${options.config ? 1 : 0}&cleanup=${options.cleanup ? 1 : 0}`,
      ),
    invalidates: [applicationKeys.all],
    success: `${app.name} deleted`,
    onSuccess: () => {
      void navigate({ to: "/projects" });
    },
  });

  return (
    <DestructiveDeleteDialog
      open={open}
      onClose={onClose}
      onConfirm={(selected) => remove.mutate(selected)}
      title="Delete application?"
      resourceName={app.name}
      resourceLabel="Application name"
      baseAction="Permanently delete this application container and its configuration."
      loading={remove.isPending}
      options={resourceCleanupOptions()}
    />
  );
}
