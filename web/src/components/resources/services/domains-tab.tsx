import { Globe } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input, Label } from "@/components/ui/input";
import { LiveIndicator } from "@/components/ui/badge";
import type { Service } from "@/lib/types";
import type { ServiceFormState } from "./helpers";
import { EndpointRow } from "./shared-rows";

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
            network. Saving a new hostname re-renders the stack configuration.
          </p>
        </div>

        <div className="space-y-2.5 rounded-xl border border-line/60 bg-recessed/35 p-3.5">
          <EndpointRow
            label="Console URL"
            value={service.consoleUrl ?? ""}
            href={service.consoleUrl}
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
