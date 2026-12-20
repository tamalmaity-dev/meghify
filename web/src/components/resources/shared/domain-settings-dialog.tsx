import { useEffect, useRef, useState } from "react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Input, Label } from "@/components/ui/input";
import { Modal } from "@/components/ui/modal";
import { DomainFields, type DomainFieldValues } from "./domain-fields";

/**
 * Shared domain settings dialog used across resources (managed services
 * today; applications/S3 storages adopt the fields component in their own
 * modals). The caller owns persistence via onSave; onRegenerate optionally
 * supplies a freshly generated hostname to fill the Domain field.
 */
export function DomainSettingsDialog({
  open,
  onClose,
  serviceLabel,
  serviceLabelEditable = false,
  serviceHint,
  values,
  isAdmin,
  portEditable = true,
  pathEditable = true,
  protocolEditable = true,
  portPlaceholder,
  onRegenerate,
  onSave,
}: {
  open: boolean;
  onClose: () => void;
  serviceLabel: string;
  /** Lets the operator rename the application (compose service key). */
  serviceLabelEditable?: boolean;
  serviceHint?: string;
  values: DomainFieldValues;
  isAdmin: boolean;
  portEditable?: boolean;
  pathEditable?: boolean;
  protocolEditable?: boolean;
  portPlaceholder?: string;
  onRegenerate?: () => Promise<string | null>;
  onSave: (values: DomainFieldValues & { serviceLabel: string }) => Promise<boolean>;
}) {
  const [draft, setDraft] = useState<DomainFieldValues>(values);
  const [labelDraft, setLabelDraft] = useState(serviceLabel);
  const [saving, setSaving] = useState(false);
  const [regenerating, setRegenerating] = useState(false);
  const wasOpen = useRef(false);

  // Seed the draft only when the dialog opens. `values` is an inline object
  // rebuilt on every parent render, so syncing on every change would wipe a
  // freshly regenerated hostname (or any in-progress edit) whenever the
  // service query refetches in the background — e.g. the 2.5s deploy poll.
  useEffect(() => {
    if (open && !wasOpen.current) {
      setDraft(values);
      setLabelDraft(serviceLabel);
    }
    wasOpen.current = open;
  }, [open, values, serviceLabel]);

  const labelValid =
    !serviceLabelEditable ||
    (/^[A-Za-z0-9_-]+$/.test(labelDraft.trim()) && labelDraft.trim() !== "");
  const dirty =
    JSON.stringify(draft) !== JSON.stringify(values) ||
    (serviceLabelEditable && labelDraft.trim() !== serviceLabel);

  const save = async () => {
    setSaving(true);
    const ok = await onSave({ ...draft, serviceLabel: labelDraft.trim() });
    setSaving(false);
    if (ok) onClose();
  };

  const regenerate = async () => {
    if (!onRegenerate) return;
    setRegenerating(true);
    const host = await onRegenerate();
    setRegenerating(false);
    if (host) {
      setDraft((prev) => ({ ...prev, domain: host }));
      toast.success("New hostname generated — Save to apply it");
    }
  };

  return (
    <Modal
      open={open}
      onClose={onClose}
      title="Domain settings"
      size="lg"
      footer={
        <>
          {onRegenerate && (
            <Button
              variant="neutral"
              onClick={() => void regenerate()}
              loading={regenerating}
              disabled={!isAdmin}
              className="mr-auto"
            >
              Regenerate Hostname
            </Button>
          )}
          <Button variant="ghost" onClick={onClose}>
            Cancel
          </Button>
          <Button
            variant="primary"
            loading={saving}
            disabled={!isAdmin || !dirty || !labelValid || draft.domain.trim() === ""}
            onClick={() => void save()}
          >
            {saving ? "Saving…" : "Save"}
          </Button>
        </>
      }
    >
      <div className="space-y-3">
        <div>
          <Label htmlFor="domain-service-label">Service application</Label>
          <Input
            id="domain-service-label"
            value={labelDraft}
            readOnly={!serviceLabelEditable}
            disabled={!isAdmin || !serviceLabelEditable}
            onChange={(event) => setLabelDraft(event.target.value)}
            className={serviceLabelEditable ? "font-mono text-[12px]" : undefined}
            spellCheck={false}
          />
          <p className="mt-1 text-[10.5px] text-faint">
            {serviceHint ??
              "Domains stay on the service they were added to. Remove and re-add to move."}
          </p>
          {serviceLabelEditable && !labelValid && (
            <p className="mt-1 text-[10.5px] text-danger">
              Use letters, numbers, dashes or underscores only.
            </p>
          )}
        </div>
        <DomainFields
          value={draft}
          onChange={setDraft}
          disabled={!isAdmin}
          portEditable={portEditable}
          pathEditable={pathEditable}
          protocolEditable={protocolEditable}
          portPlaceholder={portPlaceholder}
        />
      </div>
    </Modal>
  );
}
