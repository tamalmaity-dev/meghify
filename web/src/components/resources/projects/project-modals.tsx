import { Pencil } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input, Label, Textarea } from "@/components/ui/input";
import { DestructiveDeleteDialog, Modal } from "@/components/ui/modal";
import { ProjectColorPicker } from "@/lib/project-colors";

export function EditProjectModal({
  open,
  onClose,
  name,
  description,
  color,
  onNameChange,
  onDescriptionChange,
  onColorChange,
  saving,
  onSave,
}: {
  open: boolean;
  onClose: () => void;
  name: string;
  description: string;
  color: string;
  onNameChange: (value: string) => void;
  onDescriptionChange: (value: string) => void;
  onColorChange: (value: string) => void;
  saving: boolean;
  onSave: () => void;
}) {
  return (
    <Modal
      open={open}
      onClose={onClose}
      title="Edit project"
      description="Update the project name and description."
      icon={<Pencil className="h-4 w-4" />}
      footer={
        <>
          <Button variant="ghost" onClick={onClose} disabled={saving}>
            Cancel
          </Button>
          <Button loading={saving} variant="primary" disabled={!name.trim() || saving} onClick={onSave}>
            {saving ? "Saving…" : "Save changes"}
          </Button>
        </>
      }
    >
      <div className="space-y-3">
        <div>
          <Label htmlFor="detail-edit-name">Name</Label>
          <Input
            id="detail-edit-name"
            value={name}
            onChange={(event) => onNameChange(event.target.value)}
            placeholder="Project name"
            autoFocus
          />
        </div>
        <div>
          <Label htmlFor="detail-edit-description">Description</Label>
          <Textarea
            id="detail-edit-description"
            rows={3}
            value={description}
            onChange={(event) => onDescriptionChange(event.target.value)}
            placeholder="What lives inside this project?"
            className="font-sans text-[13px]"
          />
        </div>
        <div>
          <Label>Card color</Label>
          <ProjectColorPicker value={color} onChange={onColorChange} />
        </div>
      </div>
    </Modal>
  );
}

export function DeleteProjectModal({
  open,
  onClose,
  onConfirm,
  projectName,
  loading,
  appCount,
  dbCount,
  s3Count,
  serviceCount,
}: {
  open: boolean;
  onClose: () => void;
  onConfirm: () => void;
  projectName: string;
  loading: boolean;
  appCount: number;
  dbCount: number;
  s3Count: number;
  serviceCount: number;
}) {
  const hasResources = appCount + dbCount + s3Count + serviceCount > 0;
  return (
    <DestructiveDeleteDialog
      open={open}
      onClose={onClose}
      onConfirm={onConfirm}
      title="Confirm Project Deletion?"
      resourceName={projectName}
      resourceLabel="Project Name"
      baseAction="This will permanently delete the selected project and its environments."
      loading={loading}
      confirmDisabled={hasResources}
      blockedContent={
        <div className="rounded-xl border border-warn/30 bg-warn/10 px-3.5 py-2.5 text-[12px] leading-relaxed text-warn">
          <p className="font-medium">Remove these resources first:</p>
          <ul className="mt-1 list-inside list-disc space-y-0.5 text-[11.5px]">
            {appCount > 0 && (
              <li>
                {appCount} application{appCount === 1 ? "" : "s"}
              </li>
            )}
            {dbCount > 0 && (
              <li>
                {dbCount} database{dbCount === 1 ? "" : "s"}
              </li>
            )}
            {s3Count > 0 && (
              <li>
                {s3Count} S3 storage{s3Count === 1 ? "" : "s"}
              </li>
            )}
            {serviceCount > 0 && (
              <li>
                {serviceCount} managed service{serviceCount === 1 ? "" : "s"}
              </li>
            )}
          </ul>
        </div>
      }
    />
  );
}
