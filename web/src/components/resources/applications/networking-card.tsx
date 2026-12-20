import { useEffect, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input, Label } from "@/components/ui/input";
import { useApiMutation } from "@/shared/api/use-api-mutation";
import { KeyValueRow } from "@/shared/ui/key-value-row";
import { api } from "@/lib/api";
import type { Application } from "@/lib/types";
import { applicationKeys } from "./api";
import { applicationPayload, containerName, networkName } from "./helpers";

/** Networking card: container port, host port mappings, and live Traefik routing. */
export function NetworkingCard({ app, applicationId }: { app: Application; applicationId: string }) {
  const [port, setPort] = useState(String(app.port));
  const [mappings, setMappings] = useState(app.portMappings);

  useEffect(() => {
    setPort(String(app.port));
    setMappings(app.portMappings);
  }, [app.id, app.port, app.portMappings]);

  const labels = useQuery({
    queryKey: ["application-labels", applicationId],
    queryFn: () => api.get<string[]>(`/applications/${applicationId}/labels`),
  });

  const save = useApiMutation({
    mutationFn: () =>
      api.put<Application>(
        `/applications/${applicationId}`,
        applicationPayload(app, { port: Number(port) || 0, portMappings: mappings.trim() }),
      ),
    invalidates: [applicationKeys.detail(applicationId), ["application-labels", applicationId]],
    success: "Networking saved — redeploy to apply",
  });

  return (
    <div className="space-y-3">
      <Card>
        <CardHeader>
          <CardTitle>Networking</CardTitle>
          <Link to="/help" className="text-[11px] font-medium text-brand hover:underline">
            Port binding help
          </Link>
        </CardHeader>
        <CardContent className="space-y-3">
          <div className="grid gap-3 sm:grid-cols-2">
            <div>
              <Label htmlFor="net-port">Container port</Label>
              <Input
                id="net-port"
                type="number"
                value={port}
                onChange={(event) => setPort(event.target.value)}
              />
              <p className="mt-1 text-[10.5px] text-faint">
                The port the application listens on inside the container; the proxy routes to it.
                Meghify passes this as <code className="font-mono text-ink">PORT</code> unless the
                app already defines it. Containers have isolated networks, so different apps can
                both use 3000.
              </p>
            </div>
            <div>
              <Label htmlFor="net-mappings">Port mappings</Label>
              <Input
                id="net-mappings"
                value={mappings}
                onChange={(event) => setMappings(event.target.value)}
                placeholder="8085:3000"
              />
              <p className="mt-1 text-[10.5px] text-faint">
                Publish container ports on the host: hostPort:containerPort, comma separated.
              </p>
            </div>
          </div>
          <div className="divide-y divide-line/40 rounded-lg border border-line/60 bg-recessed/35 px-3 py-1">
            <KeyValueRow label="Container name">{containerName(app)}</KeyValueRow>
            <KeyValueRow label="Docker network">{networkName(app)}</KeyValueRow>
            <KeyValueRow label="Network alias">{containerName(app)}</KeyValueRow>
          </div>
          <div className="flex justify-end border-t border-line/50 pt-3">
            <Button
              variant="primary"
              size="sm"
              loading={save.isPending}
              onClick={() => save.mutate()}
            >
              Save changes
            </Button>
          </div>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>Proxy routing</CardTitle>
          <span className="text-[11px] text-faint">
            the config Traefik serves now — domain edits apply instantly
          </span>
        </CardHeader>
        <CardContent>
          {labels.isLoading ? (
            <p className="text-[12px] text-muted">Loading routing…</p>
          ) : (
            <pre className="max-h-72 overflow-auto rounded-lg border border-line/70 bg-[#0f1117] p-3.5 font-mono text-[11px] leading-relaxed text-zinc-200">
              {(labels.data ?? []).join("\n") || "no routing"}
            </pre>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
