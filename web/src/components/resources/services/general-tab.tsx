import { useState } from "react";
import { Copy, Eye, EyeOff } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input, Label } from "@/components/ui/input";
import { Table, Td, Th, Tr } from "@/components/ui/table";
import { FormField } from "@/shared/ui/form-field";
import { cn } from "@/lib/utils";
import type { Service } from "@/lib/types";
import type { DatabaseCredItem } from "./compose";
import { copyText, kindTileClass, type ServiceFormState } from "./helpers";
import { EndpointRow } from "./shared-rows";

export function ServiceGeneralTab({
  service,
  form,
  onFormChange,
  configDraft,
  onConfigChange,
  isAdmin,
  label,
  monogram,
  deploying,
  dirty,
  saving,
  dbCreds,
  onSave,
  onOpenCompose,
}: {
  service: Service;
  form: ServiceFormState;
  onFormChange: (next: ServiceFormState) => void;
  configDraft: Record<string, string>;
  onConfigChange: (next: Record<string, string>) => void;
  isAdmin: boolean;
  label: string;
  monogram: string;
  deploying: boolean;
  dirty: boolean;
  saving: boolean;
  dbCreds: DatabaseCredItem[];
  onSave: () => void;
  onOpenCompose: () => void;
}) {
  const [revealedDbCreds, setRevealedDbCreds] = useState<Record<string, boolean>>({});
  const [revealedConfigKeys, setRevealedConfigKeys] = useState<Record<string, boolean>>({});
  const containers = service.containers ?? [];
  const configFields = service.configFields ?? [];
  const showServiceConfig = isAdmin && (configFields.length > 0 || dbCreds.length > 0);

  return (
    <>
      {service.status === "error" && service.lastOperationLog && (
        <div className="rounded-lg border border-danger/30 bg-danger/8 px-3.5 py-3 text-[12px] text-danger">
          <div className="font-medium">Last operation failed</div>
          <p className="mt-1 break-words whitespace-pre-wrap">{service.lastOperationLog}</p>
        </div>
      )}

      <Card>
        <CardHeader>
          <CardTitle className="inline-flex items-center gap-2">
            <span
              className={cn(
                "flex h-7 w-7 items-center justify-center rounded-lg text-[11px] font-bold",
                kindTileClass(service.kind),
              )}
            >
              {monogram}
            </span>
            Service details
          </CardTitle>
        </CardHeader>
        <CardContent className="space-y-3">
          <div className="grid gap-3 sm:grid-cols-2">
            <div>
              <Label htmlFor="service-name">Name *</Label>
              <Input
                id="service-name"
                value={form.name}
                disabled={!isAdmin}
                onChange={(event) => onFormChange({ ...form, name: event.target.value })}
              />
            </div>
            <div>
              <Label htmlFor="service-desc">Description</Label>
              <Input
                id="service-desc"
                value={form.description}
                disabled={!isAdmin}
                onChange={(event) => onFormChange({ ...form, description: event.target.value })}
                placeholder="Optional"
              />
            </div>
          </div>
          <div className="grid gap-3 sm:grid-cols-2">
            <div>
              <Label>Service type</Label>
              <Input value={label} disabled readOnly />
            </div>
            <div>
              <Label>Server</Label>
              <Input
                value={
                  service.nodeId && service.nodeId !== "local" ? service.nodeId : "This server"
                }
                disabled
                readOnly
              />
            </div>
          </div>
          <div>
            <Label htmlFor="service-endpoint-host">Public endpoint host</Label>
            <Input
              id="service-endpoint-host"
              value={form.endpointHost}
              disabled={!isAdmin}
              onChange={(event) => onFormChange({ ...form, endpointHost: event.target.value })}
              placeholder={service.suggestedEndpointHost || `${service.kind}.example.com`}
              className="font-mono"
              spellCheck={false}
            />
            <p className="mt-1 text-[11px] text-faint">
              Hostname routed through the proxy with HTTPS. Leave empty to derive it from the panel
              domain or the server&apos;s public IP. Changing it re-renders the service
              configuration and redeploys the stack without rotating credentials.
            </p>
          </div>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>Endpoints</CardTitle>
        </CardHeader>
        <CardContent className="space-y-2">
          {service.endpointHost ? (
            <>
              {service.kind === "appwrite" ? (
                <>
                  <EndpointRow
                    label="Console URL"
                    value={service.consoleUrl ?? service.publicUrl ?? ""}
                    href={service.consoleUrl ?? service.publicUrl}
                  />
                  <EndpointRow
                    label="API endpoint"
                    value={service.apiUrl ?? ""}
                    href={service.apiUrl}
                    note="Use this URL as the endpoint in Appwrite SDKs and the console."
                  />
                </>
              ) : (
                <EndpointRow
                  label="Dashboard & API URL"
                  value={service.publicUrl ?? ""}
                  href={service.publicUrl}
                  note="Studio and the API gateway share this URL."
                />
              )}
            </>
          ) : (
            <p className="text-[12px] text-muted">
              No public hostname is configured yet.
              {service.suggestedEndpointHost
                ? ` Suggested host: ${service.suggestedEndpointHost}.`
                : ""}
            </p>
          )}
          <EndpointRow label="Compose project" value={`meghify-svc-${service.id}`} />
          <p className="pt-1 text-[11px] leading-relaxed text-faint">
            Traefik terminates TLS for the public hostname and forwards requests to the service
            containers over the shared <span className="font-mono">meghify</span> network.
          </p>
        </CardContent>
      </Card>

      {showServiceConfig && (
        <Card>
          <CardHeader>
            <CardTitle>Service configuration</CardTitle>
            <span className="text-[11px] text-faint">
              Saved to the database &amp; applied to Docker Compose on deploy
            </span>
          </CardHeader>
          <CardContent className="space-y-4">
            {configFields.length > 0 && (
              <div className="grid gap-3 sm:grid-cols-2">
                {configFields.map((field) => {
                  const isPassword = field.type === "password";
                  const visible = isPassword && Boolean(revealedConfigKeys[field.key]);
                  return (
                    <FormField
                      key={field.key}
                      label={field.required ? `${field.label} *` : field.label}
                      htmlFor={`svc-cfg-${field.key}`}
                      hint={field.hint}
                    >
                      <div className="relative">
                        <Input
                          id={`svc-cfg-${field.key}`}
                          type={isPassword ? (visible ? "text" : "password") : field.type}
                          value={configDraft[field.key] ?? ""}
                          disabled={!isAdmin}
                          onChange={(event) =>
                            onConfigChange({
                              ...configDraft,
                              [field.key]: event.target.value,
                            })
                          }
                          placeholder={field.placeholder}
                          className={isPassword ? "pr-9" : undefined}
                          autoComplete="off"
                        />
                        {isPassword && (
                          <Button
                            type="button"
                            variant="ghost"
                            size="icon"
                            className="absolute top-1/2 right-1 h-7 w-7 -translate-y-1/2"
                            title={visible ? "Hide password" : "Show password"}
                            onClick={() =>
                              setRevealedConfigKeys((prev) => ({
                                ...prev,
                                [field.key]: !prev[field.key],
                              }))
                            }
                          >
                            {visible ? (
                              <EyeOff className="h-3.5 w-3.5" />
                            ) : (
                              <Eye className="h-3.5 w-3.5" />
                            )}
                          </Button>
                        )}
                      </div>
                    </FormField>
                  );
                })}
              </div>
            )}

            {dbCreds.length > 0 && (
              <div
                className={cn(
                  "grid gap-3 sm:grid-cols-2",
                  configFields.length > 0 && "border-t border-line/50 pt-4",
                )}
              >
                {dbCreds.map((item) => {
                  const shown = !item.secret || Boolean(revealedDbCreds[item.id]);
                  return (
                    <div key={item.id} className="space-y-1.5">
                      <Label>{item.label}</Label>
                      <div className="flex items-center gap-1.5 rounded-[var(--radius-sm)] border border-line bg-recessed px-2.5 py-1.5">
                        <span
                          className={cn(
                            "min-w-0 flex-1 truncate font-mono text-[12px]",
                            shown ? "text-ink" : "tracking-wider text-faint",
                          )}
                        >
                          {shown ? item.value : "••••••••••••••••"}
                        </span>
                        {item.secret && (
                          <Button
                            variant="ghost"
                            size="icon"
                            className="h-6 w-6 shrink-0"
                            title={shown ? "Hide value" : "Reveal value"}
                            onClick={() =>
                              setRevealedDbCreds((prev) => ({
                                ...prev,
                                [item.id]: !prev[item.id],
                              }))
                            }
                          >
                            {shown ? (
                              <EyeOff className="h-3.5 w-3.5" />
                            ) : (
                              <Eye className="h-3.5 w-3.5" />
                            )}
                          </Button>
                        )}
                        <Button
                          variant="ghost"
                          size="icon"
                          className="h-6 w-6 shrink-0"
                          title={`Copy ${item.label}`}
                          onClick={() => void copyText(item.label, item.value)}
                        >
                          <Copy className="h-3.5 w-3.5" />
                        </Button>
                      </div>
                    </div>
                  );
                })}
              </div>
            )}
          </CardContent>
        </Card>
      )}

      <Card>
        <CardHeader>
          <CardTitle>Containers</CardTitle>
          {isAdmin && (
            <Button variant="neutral" size="sm" onClick={onOpenCompose}>
              View compose file
            </Button>
          )}
        </CardHeader>
        <CardContent className="p-0">
          {containers.length === 0 ? (
            <p className="px-4 py-8 text-center text-[12px] text-muted">
              {deploying
                ? "Containers are being created..."
                : "No containers were found for this service stack yet."}
            </p>
          ) : (
            <Table
              head={
                <>
                  <Th>Container</Th>
                  <Th>Compose service</Th>
                  <Th>Image</Th>
                  <Th>Status</Th>
                </>
              }
            >
              {containers.map((container) => (
                <Tr key={container.name}>
                  <Td className="font-mono text-[11.5px] text-ink">{container.name}</Td>
                  <Td className="text-ink">{container.service}</Td>
                  <Td className="max-w-64 truncate font-mono text-[11.5px] text-muted">
                    {container.image}
                  </Td>
                  <Td>
                    <span className="inline-flex items-center gap-1.5 text-[12px] text-muted">
                      <span
                        className={cn(
                          "h-2 w-2 rounded-full",
                          container.state === "running" && "bg-ok",
                          container.state === "exited" && "bg-faint",
                          container.state !== "running" &&
                            container.state !== "exited" &&
                            container.state !== "created" &&
                            "bg-danger",
                          container.state === "created" && "bg-warn",
                        )}
                      />
                      {container.state || "unknown"}
                    </span>
                  </Td>
                </Tr>
              ))}
            </Table>
          )}
        </CardContent>
      </Card>

      <div className="flex justify-end">
        <Button
          variant="primary"
          loading={saving}
          disabled={!isAdmin || !dirty || form.name.trim() === ""}
          onClick={onSave}
        >
          {saving ? "Saving..." : "Save changes"}
        </Button>
      </div>
    </>
  );
}
