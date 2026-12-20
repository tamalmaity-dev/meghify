import { Dropdown } from "@/components/ui/dropdown";
import { Input, Label } from "@/components/ui/input";

/**
 * The reusable domain field set shared by every resource's domain editor
 * (applications, managed services, S3 storages): protocol, domain, port,
 * path, search indexing and www redirect — Coolify-style, one implementation.
 * Callers own persistence; this component is fully controlled.
 */
export interface DomainFieldValues {
  protocol: string; // "https" | "http"
  domain: string;
  port: string;
  path: string;
  searchIndexing: boolean;
  wwwRedirect: string; // "" | "www" | "non-www"
  redirectHttps?: boolean;
}

export function DomainFields({
  value,
  onChange,
  disabled = false,
  protocolEditable = true,
  portEditable = true,
  pathEditable = true,
  showRedirectHttps = false,
  portPlaceholder,
  domainPlaceholder = "app.example.com",
}: {
  value: DomainFieldValues;
  onChange: (next: DomainFieldValues) => void;
  disabled?: boolean;
  protocolEditable?: boolean;
  portEditable?: boolean;
  pathEditable?: boolean;
  showRedirectHttps?: boolean;
  portPlaceholder?: string;
  domainPlaceholder?: string;
}) {
  const set = (patch: Partial<DomainFieldValues>) => onChange({ ...value, ...patch });

  return (
    <div className="space-y-3">
      <div className="grid gap-3 sm:grid-cols-[130px_minmax(0,1fr)_96px]">
        <div>
          <Label htmlFor="domain-protocol">Protocol</Label>
          <Dropdown
            id="domain-protocol"
            value={value.protocol}
            options={[
              { value: "https", label: "https" },
              ...(protocolEditable
                ? [{ value: "http", label: "http" }]
                : [{ value: "http", label: "http", description: "Redirects to https", disabled: true }]),
            ]}
            onChange={(protocol) => set({ protocol })}
            disabled={disabled || !protocolEditable}
            ariaLabel="Protocol"
            align="left"
            className="w-full"
          />
        </div>
        <div>
          <Label htmlFor="domain-host">Domain *</Label>
          <Input
            id="domain-host"
            value={value.domain}
            disabled={disabled}
            onChange={(event) => set({ domain: event.target.value })}
            placeholder={domainPlaceholder}
            className="font-mono text-[12px]"
            spellCheck={false}
          />
        </div>
        <div>
          <Label htmlFor="domain-port">Port</Label>
          <Input
            id="domain-port"
            value={value.port}
            disabled={disabled || !portEditable}
            onChange={(event) => set({ port: event.target.value })}
            placeholder={portPlaceholder}
            className="font-mono text-[12px]"
          />
        </div>
      </div>

      <div>
        <Label htmlFor="domain-path">Path</Label>
        <Input
          id="domain-path"
          value={value.path}
          disabled={disabled || !pathEditable}
          onChange={(event) => set({ path: event.target.value })}
          placeholder="/api/v3"
          className="font-mono text-[12px]"
        />
        <p className="mt-1 text-[10.5px] text-faint">
          Optional path, query, or fragment appended after the domain and port.
        </p>
      </div>

      <div className={`grid gap-3 ${showRedirectHttps ? "sm:grid-cols-3" : "sm:grid-cols-2"}`}>
        <div>
          <Label htmlFor="domain-indexing">Search engine indexing</Label>
          <Dropdown
            id="domain-indexing"
            value={value.searchIndexing ? "enabled" : "disabled"}
            options={[
              { value: "enabled", label: "Indexable" },
              { value: "disabled", label: "No index" },
            ]}
            onChange={(v) => set({ searchIndexing: v === "enabled" })}
            disabled={disabled}
            ariaLabel="Search engine indexing"
            align="left"
            className="w-full"
          />
        </div>
        <div>
          <Label htmlFor="domain-www">WWW redirect</Label>
          <Dropdown
            id="domain-www"
            value={value.wwwRedirect}
            options={[
              { value: "", label: "No redirect" },
              { value: "www", label: "Redirect to www" },
              { value: "non-www", label: "Redirect to non-www" },
            ]}
            onChange={(wwwRedirect) => set({ wwwRedirect })}
            disabled={disabled}
            ariaLabel="WWW redirect"
            align="left"
            className="w-full"
          />
          <p className="mt-1 text-[10.5px] text-faint">Both names must resolve to this server.</p>
        </div>
        {showRedirectHttps && (
          <div>
            <Label htmlFor="domain-https">HTTP → HTTPS</Label>
            <Dropdown
              id="domain-https"
              value={value.redirectHttps ? "enabled" : "disabled"}
              options={[
                { value: "enabled", label: "Enabled" },
                { value: "disabled", label: "Disabled" },
              ]}
              onChange={(v) => set({ redirectHttps: v === "enabled" })}
              disabled={disabled}
              ariaLabel="HTTP to HTTPS redirect"
              align="left"
              className="w-full"
            />
          </div>
        )}
      </div>
    </div>
  );
}
