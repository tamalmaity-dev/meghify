import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import {
  Globe,
  LayoutGrid,
  RefreshCw,
  Search,
  Settings2,
  ShieldCheck,
} from "lucide-react";
import { toast } from "sonner";
import { api } from "@/lib/api";
import { servicesApi } from "./api";
import { errorText } from "./helpers";
import { Button } from "@/components/ui/button";
import { Link } from "@/components/ui/link";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input, Label, Select } from "@/components/ui/input";
import { LiveIndicator } from "@/components/ui/badge";
import { Table, TableToolbar, Td, Th, Tr } from "@/components/ui/table";
import { cn } from "@/lib/utils";
import type { DomainCertificate, ExposedRoute, Service } from "@/lib/types";
import type { ServiceFormState } from "./helpers";
import { EndpointRow } from "./shared-rows";
import { applyServiceRename, humanizeServiceName } from "./compose";
import { DomainSettingsDialog } from "@/components/resources/shared/domain-settings-dialog";
import { AcmeInfoBanner, DnsStatusPill } from "@/components/resources/shared/domain-status";
import { TlsCertificateModal } from "@/components/resources/shared/tls-certificate-modal";

/**
 * Domains tab. Managed services publish one hostname through Traefik with a
 * path route per exposed compose service; the table mirrors the application
 * Domains card (search, Check All DNS, HTTP->HTTPS redirect, ACME banner,
 * DNS status, live TLS certificate inspection, domain settings). Raw compose
 * services without published routes keep the simple single-host form.
 */
export function ServiceDomainsTab({
  service,
  form,
  onFormChange,
  isAdmin,
  dirty,
  saving,
  onSave,
}: {
  service: Service;
  form: ServiceFormState;
  onFormChange: (updater: (current: ServiceFormState) => ServiceFormState) => void;
  isAdmin: boolean;
  dirty: boolean;
  saving: boolean;
  onSave: () => void;
}) {
  const queryClient = useQueryClient();
  const [query, setQuery] = useState("");
  const [selectedRoute, setSelectedRoute] = useState<ExposedRoute | null>(null);
  const [certificate, setCertificate] = useState<DomainCertificate | null>(null);
  const [certificateOpen, setCertificateOpen] = useState(false);
  const routes = service.exposedServices ?? [];

  const invalidate = async () => {
    await queryClient.invalidateQueries({ queryKey: ["service", service.id] });
    await queryClient.invalidateQueries({ queryKey: ["services"] });
  };

  const checkDns = useMutation({
    mutationFn: () => api.post<Service>(`/services/${service.id}/check-domain`),
    onSuccess: async () => {
      toast.success("DNS checked");
      await invalidate();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const checkCertificate = useMutation({
    mutationFn: () => api.post<DomainCertificate>(`/services/${service.id}/certificate`),
    onSuccess: (result) => {
      setCertificate(result);
      setCertificateOpen(true);
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const toggleRedirect = useMutation({
    mutationFn: (enabled: boolean) => servicesApi.update(service.id, { redirectHttps: enabled }),
    onSuccess: async () => {
      toast.success("Redirect setting saved — applied to the proxy immediately");
      await invalidate();
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const toggleIndexing = useMutation({
    mutationFn: (enabled: boolean) => servicesApi.update(service.id, { searchIndexing: enabled }),
    onSuccess: invalidate,
    onError: (error) => toast.error(errorText(error)),
  });

  if (routes.length > 0) {
    const needle = query.trim().toLowerCase();
    const list = needle
      ? routes.filter((route) =>
          [route.service, humanizeServiceName(route.service), route.path, String(route.port)]
            .join(" ")
            .toLowerCase()
            .includes(needle),
        )
      : routes;
    const origin = service.publicUrl ?? (service.endpointHost ? `https://${service.endpointHost}` : "");
    const tlsOn = service.tlsEnabled !== false;
    const redirectOn = service.redirectHttps !== false;
    const indexingOn = service.searchIndexing !== false;

    return (
      <>
        <Card>
          <CardHeader>
            <CardTitle>
              <span className="inline-flex items-center gap-2">
                <Globe className="h-4 w-4 text-muted" />
                Domains
              </span>
            </CardTitle>
            <span className="text-[11px] text-faint">
              {routes.length === 1 ? "1 route" : `${routes.length} routes`}
            </span>
          </CardHeader>
          <CardContent className="p-0">
            <TableToolbar
              left={
                <div className="relative max-w-sm">
                  <Search className="pointer-events-none absolute top-1/2 left-2.5 h-3.5 w-3.5 -translate-y-1/2 text-faint" />
                  <Input
                    value={query}
                    onChange={(event) => setQuery(event.target.value)}
                    placeholder="Search domains"
                    className="pl-8"
                  />
                </div>
              }
              right={
                <>
                  <Button
                    loading={checkDns.isPending}
                    variant="neutral"
                    size="sm"
                    onClick={() => checkDns.mutate()}
                    disabled={checkDns.isPending || !service.endpointHost}
                  >
                    <RefreshCw
                      className={checkDns.isPending ? "h-3.5 w-3.5 animate-spin" : "h-3.5 w-3.5"}
                    />
                    Check All DNS
                  </Button>
                  <Button
                    variant="primary"
                    size="sm"
                    onClick={() => setSelectedRoute(routes[0])}
                  >
                    <Settings2 className="h-3.5 w-3.5" />
                    Domain settings
                  </Button>
                </>
              }
            />
            <div className="flex items-center justify-end gap-2 border-b border-line/50 px-3.5 py-2">
              <span className="text-[11px] text-muted">Redirect HTTP to HTTPS</span>
              <Select
                value={redirectOn ? "enabled" : "disabled"}
                onChange={(event) => toggleRedirect.mutate(event.target.value === "enabled")}
                disabled={!isAdmin || toggleRedirect.isPending}
                className="w-36"
              >
                <option value="enabled">Enabled</option>
                <option value="disabled">Disabled</option>
              </Select>
            </div>
            <AcmeInfoBanner />

            {list.length === 0 ? (
              <p className="px-4 py-6 text-center text-[12px] text-muted">
                No domain matches that search.
              </p>
            ) : (
              <Table
                head={
                  <>
                    <Th>Domain</Th>
                    <Th>Service application</Th>
                    <Th>Path</Th>
                    <Th>Port</Th>
                    <Th>Protocol redirect</Th>
                    <Th>WWW redirect</Th>
                    <Th>Search indexing</Th>
                    <Th>DNS status</Th>
                    <Th align="right">Actions</Th>
                  </>
                }
              >
                {list.map((route) => (
                  <Tr key={route.service} onClick={() => setSelectedRoute(route)}>
                    <Td className="max-w-[24rem]">
                      {origin ? (
                        <span className="flex min-w-0 items-center gap-2">
                          <Globe className="h-3.5 w-3.5 shrink-0 text-faint" />
                          <Link
                            href={origin}
                            external
                            title={origin}
                            onClick={(event) => event.stopPropagation()}
                            className="inline-flex min-w-0 max-w-full items-center font-mono text-[12px]"
                          >
                            <span className="truncate">{origin}</span>
                          </Link>
                        </span>
                      ) : (
                        <span className="text-faint">not set</span>
                      )}
                    </Td>
                    <Td>
                      <span className="flex items-center gap-2.5">
                        <span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-lg bg-subtle/80 text-muted">
                          <LayoutGrid className="h-3.5 w-3.5" />
                        </span>
                        <span className="text-[12.5px] font-medium text-ink">
                          {humanizeServiceName(route.service)}
                        </span>
                      </span>
                    </Td>
                    <Td className="font-mono text-[11.5px] text-muted">{route.path}</Td>
                    <Td className="font-mono text-[11.5px] text-muted">{route.port}</Td>
                    <Td>
                      {tlsOn ? (
                        redirectOn ? (
                          <span className="text-[11.5px] font-medium text-ok">
                            HTTP → HTTPS
                          </span>
                        ) : (
                          <span className="text-[11.5px] text-muted">Disabled</span>
                        )
                      ) : (
                        <span className="text-[11.5px] text-muted">Disabled</span>
                      )}
                    </Td>
                    <Td className="text-[11.5px] text-muted">
                      {service.wwwRedirect === "www"
                        ? "→ www"
                        : service.wwwRedirect === "non-www"
                          ? "→ non-www"
                          : "Disabled"}
                    </Td>
                    <Td>
                      <input
                        type="checkbox"
                        checked={indexingOn}
                        disabled={!isAdmin || toggleIndexing.isPending}
                        onChange={() => toggleIndexing.mutate(!indexingOn)}
                        onClick={(event) => event.stopPropagation()}
                        title="Allow crawlers to index this domain"
                      />
                    </Td>
                    <Td>
                      <DnsStatusPill
                        status={service.dnsStatus}
                        checkedAt={service.dnsCheckedAt}
                      />
                    </Td>
                    <Td align="right">
                      <div
                        className="flex items-center justify-end gap-1"
                        onClick={(event) => event.stopPropagation()}
                      >
                        <Button
                          variant="ghost"
                          size="icon"
                          title="Check DNS"
                          onClick={() => checkDns.mutate()}
                          disabled={checkDns.isPending || !service.endpointHost}
                        >
                          <RefreshCw
                            className={cn(
                              "h-3.5 w-3.5",
                              checkDns.isPending && "animate-spin",
                            )}
                          />
                        </Button>
                        <Button
                          variant="ghost"
                          size="icon"
                          title="Inspect TLS certificate"
                          onClick={() => checkCertificate.mutate()}
                          disabled={checkCertificate.isPending || !service.endpointHost}
                        >
                          <ShieldCheck className="h-3.5 w-3.5" />
                        </Button>
                        <Button
                          variant="ghost"
                          size="icon"
                          title="Domain settings"
                          onClick={() => setSelectedRoute(route)}
                        >
                          <Settings2 className="h-3.5 w-3.5" />
                        </Button>
                      </div>
                    </Td>
                  </Tr>
                ))}
              </Table>
            )}
          </CardContent>
        </Card>
        <p className="text-[11.5px] leading-relaxed text-faint">
          One hostname serves every route above through Traefik with HTTPS. Open a row to set a
          custom domain or regenerate the autogenerated hostname — saving applies the new
          hostname through the proxy right away; the stack redeploys automatically only when its
          configuration embeds the URL.
        </p>

        {selectedRoute && (
          <DomainSettingsDialog
            open={selectedRoute !== null}
            onClose={() => setSelectedRoute(null)}
            serviceLabel={selectedRoute.service}
            serviceLabelEditable
            serviceHint="Compose service key — renaming it rewrites the definition (depends_on references included) and applies on the next deploy. One hostname serves every route of this service."
            values={{
              protocol: service.tlsEnabled === false ? "http" : "https",
              domain: service.endpointHost ?? "",
              port: String(selectedRoute.port),
              path: selectedRoute.path,
              searchIndexing: service.searchIndexing ?? true,
              wwwRedirect: service.wwwRedirect ?? "",
            }}
            isAdmin={isAdmin}
            portEditable={false}
            pathEditable={false}
            onRegenerate={async () => {
              try {
                const data = await api.post<{ endpointHost: string }>(
                  `/services/${service.id}/regenerate-host`,
                );
                return data.endpointHost;
              } catch {
                toast.error("Could not regenerate hostname");
                return null;
              }
            }}
            onSave={async (values) => {
              try {
                const hostChanged = values.domain.trim() !== (service.endpointHost ?? "");
                await servicesApi.update(service.id, {
                  endpointHost: values.domain.trim(),
                  searchIndexing: values.searchIndexing,
                  wwwRedirect: values.wwwRedirect,
                  tlsEnabled: values.protocol === "https",
                });
                const newName = values.serviceLabel.trim();
                if (newName && newName !== selectedRoute.service) {
                  // After the settings PUT (which may re-render on host
                  // change), rewrite the key on the fresh definition.
                  const { compose: fresh } = await servicesApi.compose(service.id);
                  const renamed = applyServiceRename(fresh, selectedRoute.service, newName);
                  if (renamed !== fresh) {
                    await servicesApi.update(service.id, { compose: renamed });
                  }
                }
                toast.success(
                  hostChanged
                    ? "Hostname saved — service reconnecting on the new domain"
                    : "Domain settings saved — redeploy to apply",
                );
                await queryClient.invalidateQueries({ queryKey: ["service", service.id] });
                await queryClient.invalidateQueries({ queryKey: ["service-compose", service.id] });
                await queryClient.invalidateQueries({ queryKey: ["services"] });
                return true;
              } catch (error) {
                toast.error(error instanceof Error ? error.message : "Could not save domain");
                return false;
              }
            }}
          />
        )}

        <TlsCertificateModal
          open={certificateOpen}
          onClose={() => setCertificateOpen(false)}
          certificate={certificate}
        />
      </>
    );
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle>
          <span className="inline-flex items-center gap-2">
            <Globe className="h-4 w-4 text-muted" />
            Domains &amp; routing
          </span>
        </CardTitle>
        {service.publicUrl && <LiveIndicator label="HTTPS active" />}
      </CardHeader>
      <CardContent className="space-y-4">
        <div>
          <div className="flex items-center justify-between gap-2">
            <Label htmlFor="service-domain-host" className="mb-1">
              Public endpoint host
            </Label>
            {service.suggestedEndpointHost &&
              form.endpointHost.trim() !== service.suggestedEndpointHost && (
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  onClick={() =>
                    onFormChange((current) => ({
                      ...current,
                      endpointHost: service.suggestedEndpointHost ?? "",
                    }))
                  }
                  className="h-auto px-0 text-[11px] font-medium text-brand hover:bg-transparent hover:text-brand hover:underline"
                >
                  Use suggested ({service.suggestedEndpointHost})
                </Button>
              )}
          </div>
          <Input
            id="service-domain-host"
            value={form.endpointHost}
            onChange={(event) =>
              onFormChange((current) => ({ ...current, endpointHost: event.target.value }))
            }
            placeholder={service.suggestedEndpointHost || "service.example.com"}
            className="font-mono"
            disabled={!isAdmin}
          />
          <p className="mt-1.5 text-[11.5px] leading-relaxed text-faint">
            Traefik routes HTTPS traffic for this hostname to the service gateway on the shared
            network. Saving a new hostname applies it through the proxy right away.
          </p>
        </div>

        <div className="space-y-2.5 rounded-xl border border-line/60 bg-recessed/35 p-3.5">
          <EndpointRow
            label="Console URL"
            value={service.consoleUrl ?? service.publicUrl ?? ""}
            href={service.consoleUrl ?? service.publicUrl}
          />
          <EndpointRow
            label="API endpoint"
            value={service.apiUrl ?? ""}
            href={service.apiUrl}
          />
          <EndpointRow
            label="Public URL"
            value={service.publicUrl ?? ""}
            href={service.publicUrl}
          />
        </div>

        {isAdmin && (
          <div className="flex justify-end border-t border-line/50 pt-3">
            <Button
              variant="primary"
              size="sm"
              loading={saving}
              disabled={!dirty || !form.name.trim()}
              onClick={onSave}
            >
              {saving ? "Saving…" : "Save domain"}
            </Button>
          </div>
        )}
      </CardContent>
    </Card>
  );
}
