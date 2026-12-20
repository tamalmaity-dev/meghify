import { useEffect, useState } from "react";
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
  serviceHint?: string;
  values: DomainFieldValues;
  isAdmin: boolean;
  portEditable?: boolean;
  pathEditable?: boolean;
  protocolEditable?: boolean;
  portPlaceholder?: string;
  onRegenerate?: () => Promise<string | null>;
  onSave: (values: DomainFieldValues) => Promise<boolean>;
}) {
  const [draft, setDraft] = useState<DomainFieldValues>(values);
  const [saving, setSaving] = useState(false);
  const [regenerating, setRegenerating] = useState(false);

  useEffect(() => {
    if (open) setDraft(values);
  }, [open, values]);

  const dirty = JSON.stringify(draft) !== JSON.stringify(values);

  const save = async () => {
    setSaving(true);
    const ok = await onSave(draft);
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
            disabled={!isAdmin || !dirty || draft.domain.trim() === ""}
            onClick={() => void save()}
          >
            {saving ? "Saving…" : "Save"}
          </Button>
        </>
      }
    >
      <div className="space-y-3">
        <div>
          <Label>Service application</Label>
          <Input value={serviceLabel} readOnly disabled />
          <p className="mt-1 text-[10.5px] text-faint">
            {serviceHint ?? "Domains stay on the service they were added to. Remove and re-add to move."}
          </p>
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
