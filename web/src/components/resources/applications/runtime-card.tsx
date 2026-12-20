import { useEffect, useState } from "react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input, Label, Textarea } from "@/components/ui/input";
import { useApiMutation } from "@/shared/api/use-api-mutation";
import { parseSize } from "@/shared/lib/format";
import { api } from "@/lib/api";
import type { Application } from "@/lib/types";
import { applicationKeys } from "./api";
import { applicationPayload } from "./helpers";

/** Runtime card: container CPU/memory limits and deployment lifecycle hooks. */
export function RuntimeCard({ app, applicationId }: { app: Application; applicationId: string }) {
  const [cpu, setCpu] = useState(app.cpuLimit ? String(app.cpuLimit) : "");
  const [memory, setMemory] = useState(app.memoryLimit ? String(app.memoryLimit) : "");
  const [pre, setPre] = useState(app.preDeployCommand);
  const [post, setPost] = useState(app.postDeployCommand);

  useEffect(() => {
    setCpu(app.cpuLimit ? String(app.cpuLimit) : "");
    setMemory(app.memoryLimit ? String(app.memoryLimit) : "");
    setPre(app.preDeployCommand);
    setPost(app.postDeployCommand);
  }, [app.id, app.cpuLimit, app.memoryLimit, app.preDeployCommand, app.postDeployCommand]);

  const save = useApiMutation({
    mutationFn: () =>
      api.put<Application>(
        `/applications/${applicationId}`,
        applicationPayload(app, {
          cpuLimit: Number(cpu) || 0,
          memoryLimit: parseSize(memory) ?? 0,
          preDeployCommand: pre.trim(),
          postDeployCommand: post.trim(),
        }),
      ),
    invalidates: [applicationKeys.detail(applicationId)],
    success: "Runtime saved — live limits updated where the container is running",
  });

  const apply = useApiMutation({
    mutationFn: () => api.post<Application>(`/applications/${applicationId}/apply-limits`),
    success: "Saved CPU and memory limits applied to the running container",
  });

  return (
    <div className="space-y-3">
      <Card>
        <CardHeader>
          <CardTitle>Runtime</CardTitle>
        </CardHeader>
        <CardContent className="space-y-3">
          <div className="grid gap-3 sm:grid-cols-2">
            <div>
              <Label htmlFor="rt-cpu">CPU limit</Label>
              <Input
                id="rt-cpu"
                value={cpu}
                onChange={(event) => setCpu(event.target.value)}
                placeholder="unlimited"
              />
              <p className="mt-1 text-[10.5px] text-faint">
                Fraction of one core, e.g. 1.5. Empty keeps the engine default.
              </p>
              <div className="mt-2 flex flex-wrap gap-1.5">
                {["0.5", "1", "2"].map((preset) => (
                  <button
                    key={preset}
                    type="button"
                    onClick={() => setCpu(preset)}
                    className="rounded-full border border-line/70 bg-recessed/70 px-2.5 py-0.5 text-[10.5px] font-medium text-muted transition-colors hover:bg-subtle hover:text-ink"
                  >
                    {preset} core{preset === "1" ? "" : "s"}
                  </button>
                ))}
              </div>
            </div>
            <div>
              <Label htmlFor="rt-memory">Memory limit</Label>
              <Input
                id="rt-memory"
                value={memory}
                onChange={(event) => setMemory(event.target.value)}
                placeholder="512m · 2g · bytes"
              />
              <p className="mt-1 text-[10.5px] text-faint">
                Accepts 512m, 2g or a plain byte count. Empty keeps the engine default.
              </p>
              <div className="mt-2 flex flex-wrap gap-1.5">
                {["256m", "512m", "1g", "2g"].map((preset) => (
                  <button
                    key={preset}
                    type="button"
                    onClick={() => setMemory(preset)}
                    className="rounded-full border border-line/70 bg-recessed/70 px-2.5 py-0.5 text-[10.5px] font-medium text-muted transition-colors hover:bg-subtle hover:text-ink"
                  >
                    {preset}
                  </button>
                ))}
              </div>
            </div>
          </div>

          <p className="rounded-lg border border-line/60 bg-recessed/55 px-3 py-2 text-[11px] leading-relaxed text-muted">
            Saved limits are pushed to the running container immediately when the engine is
            reachable. They also apply to every future deployment.
          </p>

          <div className="grid gap-3 sm:grid-cols-2">
            <div>
              <Label htmlFor="rt-pre">Pre-deployment command</Label>
              <Textarea
                id="rt-pre"
                rows={2}
                value={pre}
                onChange={(event) => setPre(event.target.value)}
                placeholder="php artisan down"
              />
              <p className="mt-1 text-[10.5px] text-faint">
                Runs in the previous container before the swap; a failure aborts the deployment.
              </p>
            </div>
            <div>
              <Label htmlFor="rt-post">Post-deployment command</Label>
              <Textarea
                id="rt-post"
                rows={2}
                value={post}
                onChange={(event) => setPost(event.target.value)}
                placeholder="php artisan migrate --force"
              />
              <p className="mt-1 text-[10.5px] text-faint">
                Runs in the new container once it is live; a failure marks the deployment failed.
              </p>
            </div>
          </div>

          <div className="flex flex-wrap items-center justify-between gap-2 border-t border-line/50 pt-3">
            <p className="text-[10.5px] text-faint">
              Applying limits also clears a temporary resource-guard CPU throttle.
            </p>
            <div className="flex items-center gap-2">
              <Button
                loading={apply.isPending}
                variant="neutral"
                size="sm"
                disabled={apply.isPending}
                onClick={() => apply.mutate()}
              >
                {apply.isPending ? "Applying…" : "Apply limits now"}
              </Button>
              <Button
                variant="primary"
                size="sm"
                loading={save.isPending}
                onClick={() => save.mutate()}
              >
                Save changes
              </Button>
            </div>
          </div>
        </CardContent>
      </Card>
    </div>
  );
}
