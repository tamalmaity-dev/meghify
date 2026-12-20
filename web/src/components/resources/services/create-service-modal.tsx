import { useEffect, useState } from "react";
import { Eye, EyeOff } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input, Select } from "@/components/ui/input";
import { Modal } from "@/components/ui/modal";
import { FormField } from "@/shared/ui/form-field";
import { useApiMutation } from "@/shared/api/use-api-mutation";
import type { Node as ServerNode, Service } from "@/lib/types";
import { serviceKeys, servicesApi, useServiceCatalog } from "./api";

export interface ServiceFormDraft {
  kind: string;
  name: string;
  description: string;
  endpointHost: string;
  nodeId: string;
}

/**
 * Reusable, schema-driven managed service creation modal.
 * Any service-specific inputs (e.g. Directus/PocketBase admin email or
 * optional password) are loaded dynamically from `GET /api/services/catalog`
 * so adding a new service requires zero per-service frontend form code.
 *
 * Services are created inside the project in `idle` state (`deploy: false`)
 * so the operator stays on the project page and clicks Deploy when ready.
 */
export function CreateServiceModal({
  value,
  title,
  environmentId,
  nodes,
  onChange,
  onClose,
  onCreated,
}: {
  value: ServiceFormDraft | null;
  title: string;
  environmentId: string;
  nodes: ServerNode[];
  onChange: (next: ServiceFormDraft) => void;
  onClose: () => void;
  onCreated: (service: Service) => void;
}) {
  const catalogQuery = useServiceCatalog();
  const [configValues, setConfigValues] = useState<Record<string, string>>({});
  const [showPasswords, setShowPasswords] = useState<Record<string, boolean>>({});

  const entry = catalogQuery.data?.find((item) => item.kind === value?.kind);
  const fields = entry?.configFields ?? [];

  useEffect(() => {
    if (!value) {
      setConfigValues({});
      setShowPasswords({});
      return;
    }
    const defaults: Record<string, string> = {};
    for (const field of fields) {
      if (field.default) defaults[field.key] = field.default;
    }
    setConfigValues(defaults);
    setShowPasswords({});
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [value?.kind, value !== null, catalogQuery.data]);

  const missingRequired = fields.some(
    (field) => field.required && !(configValues[field.key] ?? "").trim(),
  );

  const create = useApiMutation<void, Service>({
    mutationFn: () => {
      if (!value) throw new Error("No service selected");
      const config: Record<string, string> = {};
      for (const field of fields) {
        const raw = (configValues[field.key] ?? "").trim();
        if (raw) config[field.key] = raw;
      }
      return servicesApi.create({
        environmentId,
        kind: value.kind,
        name: value.name.trim(),
        nodeId: value.nodeId,
        endpointHost: value.endpointHost.trim(),
        description: value.description.trim(),
        config: Object.keys(config).length > 0 ? config : undefined,
        deploy: false,
      });
    },
    invalidates: [serviceKeys.all],
    success: (created) => `${created.name} added — open it and click Deploy when ready`,
    onSuccess: (created) => {
      onClose();
      onCreated(created);
    },
  });

  return (
    <Modal
      open={value !== null}
      onClose={onClose}
      title={`Configure ${entry?.label ?? title}`}
      description="Meghify prepares the stack definition, config files and credentials inside this project. Open the service and click Deploy whenever you are ready."
      footer={
        <>
          <Button variant="ghost" onClick={onClose} disabled={create.isPending}>
            Cancel
          </Button>
          <Button
            loading={create.isPending}
            variant="primary"
            disabled={
              !value ||
              value.name.trim() === "" ||
              environmentId === "" ||
              missingRequired ||
              create.isPending
            }
            onClick={() => create.mutate()}
          >
            {create.isPending ? "Creating…" : "Create service"}
          </Button>
        </>
      }
    >
      {value && (
        <div className="space-y-3">
          <FormField label="Name" htmlFor="service-name">
            <Input
              id="service-name"
              value={value.name}
              onChange={(event) => onChange({ ...value, name: event.target.value })}
              placeholder={value.kind}
              autoFocus
            />
          </FormField>

          {fields.map((field) => {
            const isPassword = field.type === "password";
            const visible = isPassword && Boolean(showPasswords[field.key]);
            return (
              <FormField
                key={field.key}
                label={field.required ? `${field.label} *` : field.label}
                htmlFor={`service-cfg-${field.key}`}
                hint={field.hint}
              >
                <div className="relative">
                  <Input
                    id={`service-cfg-${field.key}`}
                    type={isPassword ? (visible ? "text" : "password") : field.type}
                    value={configValues[field.key] ?? ""}
                    onChange={(event) =>
                      setConfigValues((prev) => ({
                        ...prev,
                        [field.key]: event.target.value,
                      }))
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
                        setShowPasswords((prev) => ({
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

          <FormField label="Description" htmlFor="service-description">
            <Input
              id="service-description"
              value={value.description}
              onChange={(event) => onChange({ ...value, description: event.target.value })}
              placeholder="Optional"
            />
          </FormField>

          <FormField
            label="Public hostname (optional)"
            htmlFor="service-endpoint-host"
            hint="Leave empty to auto-generate a hostname from the panel domain or the server's public IP via sslip.io. You can edit it later on the service page."
          >
            <Input
              id="service-endpoint-host"
              value={value.endpointHost}
              onChange={(event) => onChange({ ...value, endpointHost: event.target.value })}
              placeholder="auto-generated (panel domain or sslip.io)"
              className="font-mono"
              spellCheck={false}
            />
          </FormField>

          <FormField
            label="Server"
            htmlFor="service-node"
            hint="The server cannot be changed after deployment. Managed services run several containers and may require Docker socket access for their bundled components."
          >
            <Select
              id="service-node"
              value={value.nodeId}
              onChange={(event) => onChange({ ...value, nodeId: event.target.value })}
            >
              <option value="">This server</option>
              {nodes
                .filter((node) => node.id !== "local")
                .map((node) => (
                  <option key={node.id} value={node.id}>
                    {node.name}
                    {node.address ? ` (${node.address})` : ""}
                  </option>
                ))}
            </Select>
          </FormField>
        </div>
      )}
    </Modal>
  );
}
