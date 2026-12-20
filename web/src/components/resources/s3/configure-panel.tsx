import { useState } from "react";
import { useMutation } from "@tanstack/react-query";
import { Eye, Plus, Trash2 } from "lucide-react";
import { toast } from "sonner";
import { api } from "@/lib/api";
import { Button } from "@/components/ui/button";
import { Link } from "@/components/ui/link";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input, Label } from "@/components/ui/input";
import { Table, Td, Th, Tr } from "@/components/ui/table";
import type { S3Storage } from "@/lib/types";
import { errorText } from "./helpers";

export function ConfigurePanel({
  storage,
  isAdmin,
  onSaved,
}: {
  storage: S3Storage;
  isAdmin: boolean;
  onSaved: () => Promise<void>;
}) {
  const [endpointHost, setEndpointHost] = useState(storage.endpointHost ?? "");
  const [region, setRegion] = useState(storage.region ?? "");
  const [loopbackPort, setLoopbackPort] = useState(String(storage.loopbackPort ?? ""));
  const [forcePathStyle, setForcePathStyle] = useState(storage.forcePathStyle);
  const [extraEnv, setExtraEnv] = useState<{ key: string; value: string }[]>(
    (storage.extraEnv ?? []).map((v) => ({ ...v })),
  );

  const save = useMutation({
    mutationFn: () =>
      api.put(`/s3-storages/${storage.id}`, {
        endpointHost: endpointHost.trim(),
        region: region.trim(),
        loopbackPort: Number(loopbackPort) || 0,
        forcePathStyle,
        extraEnv: extraEnv.filter((v) => v.key.trim() !== ""),
      }),
    onSuccess: async () => {
      toast.success("Configuration saved");
      await onSaved();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const [adminCreds, setAdminCreds] = useState<{ accessKey: string; secret: string } | null>(null);
  const revealAdmin = useMutation({
    mutationFn: () =>
      api.get<{ accessKey: string; secret: string }>(`/s3-storages/${storage.id}/admin-secret`),
    onSuccess: (creds) => setAdminCreds(creds),
    onError: (error) => toast.error(errorText(error)),
  });

  const originalExtra = JSON.stringify(storage.extraEnv ?? []);
  const nextExtra = JSON.stringify(extraEnv.filter((v) => v.key.trim() !== ""));
  const dirty =
    endpointHost.trim() !== (storage.endpointHost ?? "") ||
    region.trim() !== (storage.region ?? "") ||
    (Number(loopbackPort) || 0) !== (storage.loopbackPort ?? 0) ||
    forcePathStyle !== storage.forcePathStyle ||
    nextExtra !== originalExtra;

  const publicPreview = endpointHost.trim()
    ? `https://${endpointHost.trim()}`
    : storage.internalEndpoint ?? "";

  const autoEnv: { key: string; value: string }[] = [
    { key: "S3_ENDPOINT_URL", value: storage.internalEndpoint ?? "" },
    { key: "S3_PUBLIC_ENDPOINT_URL", value: publicPreview },
    { key: "S3_REGION", value: region.trim() },
    { key: "S3_FORCE_PATH_STYLE", value: String(forcePathStyle) },
    ...(storage.engine === "garage"
      ? [{ key: "GARAGE_CONFIG_FILE", value: "/etc/meghify-s3/garage.toml" }]
      : []),
    ...(storage.engine === "seaweedfs"
      ? [
          {
            key: "SERVICE_USER_S3 (admin access key)",
            value: adminCreds ? adminCreds.accessKey : "â€¢â€¢â€¢â€¢â€¢â€¢â€¢â€¢ (reveal to view)",
          },
          {
            key: "SERVICE_PASSWORD_S3 (admin secret)",
            value: adminCreds ? adminCreds.secret : "â€¢â€¢â€¢â€¢â€¢â€¢â€¢â€¢ (reveal to view)",
          },
        ]
      : []),
  ];

  return (
    <div className="space-y-4">
      <Card>
        <CardHeader>
          <CardTitle>Endpoints &amp; ports</CardTitle>
        </CardHeader>
        <CardContent className="space-y-3">
          <div className="grid gap-3 sm:grid-cols-2">
            <div>
              <Label htmlFor="cfg-host">Public endpoint host</Label>
              <Input
                id="cfg-host"
                value={endpointHost}
                disabled={!isAdmin}
                onChange={(event) => setEndpointHost(event.target.value)}
                placeholder={storage.suggestedEndpointHost || "s3-files.example.com"}
                className="font-mono"
                spellCheck={false}
              />
              <p className="mt-1 text-[11px] text-faint">
                Routed through the proxy with HTTPS. Needs a DNS record pointing at this server.
                Empty = internal-only.
              </p>
              {isAdmin && storage.suggestedEndpointHost && endpointHost.trim() === "" && (
                <Button
                  variant="neutral"
                  size="sm"
                  className="mt-2"
                  onClick={() => setEndpointHost(storage.suggestedEndpointHost ?? "")}
                >
                  Use suggested host
                </Button>
              )}
              {isAdmin && storage.suggestedEndpointHost && endpointHost.trim() === "" && (
                <p className="mt-1 text-[11px] text-faint">
                  Suggested: <span className="font-mono text-muted">{storage.suggestedEndpointHost}</span>
                </p>
              )}
            </div>
            <div>
              <Label htmlFor="cfg-region">Region</Label>
              <Input
                id="cfg-region"
                value={region}
                disabled={!isAdmin}
                onChange={(event) => setRegion(event.target.value)}
                placeholder="us-east-1"
                className="font-mono"
                spellCheck={false}
              />
              <p className="mt-1 text-[11px] text-faint">
                Sent to clients as S3_REGION and used for signing. Garage applies it on restart.
              </p>
            </div>
          </div>
          <div className="grid gap-3 sm:grid-cols-2">
            <div>
              <Label htmlFor="cfg-loopback">Loopback port (panel)</Label>
              <Input
                id="cfg-loopback"
                type="number"
                value={loopbackPort}
                disabled={!isAdmin}
                onChange={(event) => setLoopbackPort(event.target.value)}
                placeholder="18333"
                className="font-mono"
              />
              <p className="mt-1 text-[11px] text-faint">
                Host port (127.0.0.1 only) the panel uses for its own S3 calls. Changing it
                recreates the container.
              </p>
            </div>
            <div>
              <Label>Engine port (container)</Label>
              <p className="pt-2 font-mono text-[12px] text-muted">
                {storage.enginePort} Â· internal:{" "}
                <span className="text-ink">{storage.internalEndpoint}</span>
              </p>
              {storage.engine === "seaweedfs" && (
                <p className="mt-1 text-[11px] text-faint">
                  Admin UI:{" "}
                  {storage.adminEndpoint ? (
                    <Link
                      href={storage.adminEndpoint}
                      target="_blank"
                      rel="noreferrer"
                      className="font-mono text-brand underline decoration-brand/35 underline-offset-2 hover:text-brand/80"
                    >
                      {storage.adminEndpoint}
                    </Link>
                  ) : (
                    <span className="font-mono text-muted">
                      {storage.adminLoopbackPort
                        ? `http://127.0.0.1:${storage.adminLoopbackPort}`
                        : "auto-generated when a public host is set"}
                    </span>
                  )}{" "}
                  (panel admin credentials below)
                </p>
              )}
            </div>
          </div>
          <label className="flex items-center gap-2 text-[12px] text-muted">
            <input
              type="checkbox"
              checked={forcePathStyle}
              disabled={!isAdmin}
              onChange={(event) => setForcePathStyle(event.target.checked)}
            />
            S3_FORCE_PATH_STYLE (written into attached applications)
          </label>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>Environment variables</CardTitle>
          <span className="text-[11px] text-faint">auto-set from the fields above</span>
          {isAdmin && storage.engine === "seaweedfs" && !adminCreds && (
            <Button loading={revealAdmin.isPending}
              variant="neutral"
              size="sm"
              disabled={revealAdmin.isPending}
              onClick={() => revealAdmin.mutate()}
            >
              <Eye className="h-3.5 w-3.5" />
              {revealAdmin.isPending ? "Revealingâ€¦" : "Reveal admin credentials"}
            </Button>
          )}
        </CardHeader>
        <CardContent className="space-y-3 p-0">
          <Table
            head={
              <>
                <Th>Variable</Th>
                <Th>Value</Th>
              </>
            }
          >
            {autoEnv.map((row) => (
              <Tr key={row.key}>
                <Td className="font-mono text-[12px] text-ink">{row.key}</Td>
                <Td className="font-mono text-[12px] text-muted">
                  <span title={row.value}>{row.value || "â€”"}</span>
                </Td>
              </Tr>
            ))}
          </Table>

          <div className="space-y-2 px-4 pb-4">
            <div className="flex items-center justify-between">
              <span className="text-[12px] font-medium text-ink">Extra env vars (engine container)</span>
              {isAdmin && (
                <Button
                  variant="neutral"
                  size="sm"
                  onClick={() => setExtraEnv((rows) => [...rows, { key: "", value: "" }])}
                >
                  <Plus className="h-3.5 w-3.5" /> Add variable
                </Button>
              )}
            </div>
            {extraEnv.length === 0 ? (
              <p className="py-2 text-[12px] text-faint">
                None â€” the engine runs with only the auto-set variables.
              </p>
            ) : (
              extraEnv.map((row, index) => (
                <div key={index} className="flex items-center gap-2">
                  <Input
                    value={row.key}
                    disabled={!isAdmin}
                    onChange={(event) =>
                      setExtraEnv((rows) =>
                        rows.map((r, i) => (i === index ? { ...r, key: event.target.value } : r)),
                      )
                    }
                    placeholder="VAR_NAME"
                    className="w-56 font-mono"
                    spellCheck={false}
                    aria-label={`Env var ${index + 1} name`}
                  />
                  <span className="text-faint">=</span>
                  <Input
                    value={row.value}
                    disabled={!isAdmin}
                    onChange={(event) =>
                      setExtraEnv((rows) =>
                        rows.map((r, i) => (i === index ? { ...r, value: event.target.value } : r)),
                      )
                    }
                    placeholder="value"
                    className="min-w-0 flex-1 font-mono"
                    spellCheck={false}
                    aria-label={`Env var ${index + 1} value`}
                  />
                  {isAdmin && (
                    <Button
                      variant="ghost"
                      size="icon"
                      title="Remove variable"
                      onClick={() => setExtraEnv((rows) => rows.filter((_, i) => i !== index))}
                    >
                      <Trash2 className="h-3.5 w-3.5 text-danger" />
                    </Button>
                  )}
                </div>
              ))
            )}
            <p className="text-[11px] leading-relaxed text-faint">
              Extra variables are written into the engine container on (re)create.
              GARAGE_CONFIG_FILE is managed by Meghify and cannot be overridden. Saving applies
              changes with a brief container restart/recreate when the storage is running.
            </p>
          </div>
        </CardContent>
      </Card>

      {isAdmin && (
        <div className="flex justify-end">
          <Button loading={save.isPending} variant="primary" disabled={!dirty || save.isPending} onClick={() => save.mutate()}>
            {save.isPending ? "Savingâ€¦" : "Save configuration"}
          </Button>
        </div>
      )}
    </div>
  );
}

