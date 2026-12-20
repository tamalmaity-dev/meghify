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
 * Lightweight managed service creation modal.
 * Service-specific fields (e.g. Directus/PocketBase admin email & optional
 * password) are edited inside the **Service configuration** card on the
 * service detail page once created (`deploy: false`), keeping one unified
 * schema-driven editor across every managed service.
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
  const entry = catalogQuery.data?.find((item) => item.kind === value?.kind);

  const create = useApiMutation<void, Service>({
    mutationFn: () => {
      if (!value) throw new Error("No service selected");
      return servicesApi.create({
        environmentId,
        kind: value.kind,
        name: value.name.trim(),
        nodeId: value.nodeId,
        endpointHost: value.endpointHost.trim(),
        description: value.description.trim(),
        deploy: false,
      });
    },
    invalidates: [serviceKeys.all],
    success: (created) =>
      `${created.name} created — review Service configuration and click Deploy when ready`,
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
      description="Meghify prepares the stack definition, config files and auto-generated credentials, then opens the service page so you can complete configuration and click Deploy."
      footer={
        <>
          <Button variant="ghost" onClick={onClose} disabled={create.isPending}>
            Cancel
          </Button>
          <Button
            loading={create.isPending}
            variant="primary"
            disabled={
              !value || value.name.trim() === "" || environmentId === "" || create.isPending
            }
            onClick={() => create.mutate()}
          >
            {create.isPending ? "Creating…" : "Create & configure"}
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
