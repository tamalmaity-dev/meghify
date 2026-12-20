import { useEffect, useState } from "react";
import { Globe, ScrollText, TerminalSquare } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Link } from "@/components/ui/link";
import { Dropdown } from "@/components/ui/dropdown";
import { Input, Label } from "@/components/ui/input";
import { Modal } from "@/components/ui/modal";
import { cn } from "@/lib/utils";
import type { ServiceContainerRow } from "@/lib/types";
import { humanizeServiceName, type ComposeServiceDef } from "./compose";

const RESTART_OPTIONS = [
  { value: "no", label: "No (Compose default)" },
  { value: "unless-stopped", label: "Unless stopped" },
  { value: "always", label: "Always" },
  { value: "on-failure", label: "On failure" },
];

/**
 * Per-compose-service settings dialog (Coolify-style): identity, image and
 * restart policy for one service in the stack, plus its public-access
 * summary and shortcuts into its logs/terminal. Image and restart edits are
 * written back to the compose definition; the stack picks them up on the
 * next deploy (pending-redeploy badge).
 */
export function ContainerSettingsDialog({
  open,
  onClose,
  serviceName,
  definition,
  container,
  exposed,
  endpointHost,
  gzipEnabled = true,
  isAdmin,
  onSave,
  onSaveGzip,
  onOpenTerminal,
  onOpenLogs,
  onOpenDomains,
}: {
  open: boolean;
  onClose: () => void;
  serviceName: string;
  /** Parsed compose definition for this service (image/restart). */
  definition?: ComposeServiceDef;
  /** Representative running container, when one exists. */
  container?: ServiceContainerRow;
  exposed: boolean;
  endpointHost?: string;
  /** Service-level proxy gzip setting (only editable on exposed routes). */
  gzipEnabled?: boolean;
  isAdmin: boolean;
  onSave: (serviceName: string, settings: { image: string; restart: string }) => Promise<boolean>;
  onSaveGzip?: (enabled: boolean) => Promise<boolean>;
  onOpenTerminal: (containerName: string) => void;
  onOpenLogs: (containerName: string) => void;
  onOpenDomains: () => void;
}) {
  const [image, setImage] = useState("");
  const [restart, setRestart] = useState("no");
  const [gzip, setGzip] = useState(gzipEnabled);
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    if (!open) return;
    setImage(definition?.image ?? container?.image ?? "");
    setRestart(definition?.restart?.trim() ? definition.restart.trim() : "no");
    setGzip(gzipEnabled);
  }, [open, serviceName, definition, container, gzipEnabled]);

  const gzipDirty = Boolean(onSaveGzip) && exposed && gzip !== gzipEnabled;
  const dirty =
    image.trim() !== (definition?.image ?? container?.image ?? "") ||
    restart !== (definition?.restart?.trim() ? definition.restart.trim() : "no") ||
    gzipDirty;

  const save = async () => {
    setSaving(true);
    let ok = true;
    if (gzipDirty && onSaveGzip) {
      ok = (await onSaveGzip(gzip)) && ok;
    }
    if (ok) {
      ok = await onSave(serviceName, { image: image.trim(), restart });
    }
    setSaving(false);
    if (ok) onClose();
  };

  return (
    <Modal
      open={open}
      onClose={onClose}
      title={humanizeServiceName(serviceName)}
      description="Identity, image, and public access for this compose service."
      size="xl"
      footer={
        <>
          <div className="mr-auto flex items-center gap-2">
            <Button
              variant="neutral"
              size="sm"
              disabled={!container || container.state !== "running"}
              onClick={() => container && onOpenTerminal(container.name)}
            >
              <TerminalSquare className="h-3.5 w-3.5" /> Terminal
            </Button>
            <Button
              variant="neutral"
              size="sm"
              disabled={!container}
              onClick={() => container && onOpenLogs(container.name)}
            >
              <ScrollText className="h-3.5 w-3.5" /> Logs
            </Button>
          </div>
          <Button variant="ghost" onClick={onClose}>
            Cancel
          </Button>
          <Button
            variant="primary"
            loading={saving}
            disabled={!isAdmin || !dirty}
            onClick={() => void save()}
          >
            {saving ? "Saving…" : "Save Changes"}
          </Button>
        </>
      }
    >
      <div className="space-y-3">
        <div className="grid gap-3 sm:grid-cols-2">
          <div>
            <Label htmlFor="svc-settings-name">Name</Label>
            <Input id="svc-settings-name" value={serviceName} readOnly disabled className="font-mono" />
            <p className="mt-1 text-[10.5px] text-faint">
              Compose service key. Rename it in the Compose editor if needed.
            </p>
          </div>
          <div>
            <Label htmlFor="svc-settings-image">Image</Label>
            <Input
              id="svc-settings-image"
              value={image}
              disabled={!isAdmin}
              onChange={(event) => setImage(event.target.value)}
              placeholder="image:tag"
              className="font-mono text-[12px]"
              spellCheck={false}
            />
            <p className="mt-1 text-[10.5px] text-faint">
              Applies on the next deploy. The container is recreated with this image.
            </p>
          </div>
        </div>

        <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-line/70 bg-recessed/50 px-3 py-2.5">
          <span className="text-[12px] text-muted">
            {exposed && endpointHost ? (
              <>
                Public at{" "}
                <Link
                  className="font-mono font-medium text-brand hover:underline"
                  href={`https://${endpointHost}`}
                  target="_blank"
                  rel="noreferrer"
                >
                  {endpointHost}
                </Link>{" "}
                through the service route.
              </>
            ) : exposed ? (
              "Public through the service route."
            ) : (
              "Internal only — reachable from other containers in this stack."
            )}
          </span>
          {exposed && (
            <Button variant="neutral" size="sm" onClick={onOpenDomains}>
              <Globe className="h-3.5 w-3.5" /> Manage Domains
            </Button>
          )}
        </div>

        <div className="grid gap-3 sm:grid-cols-2">
          <div>
            <Label>Restart policy</Label>
            <Dropdown
              value={restart}
              options={RESTART_OPTIONS}
              onChange={setRestart}
              disabled={!isAdmin}
              ariaLabel="Restart policy"
              align="left"
              className="w-full"
            />
          </div>
          {exposed && onSaveGzip && (
            <div>
              <Label>Gzip compression</Label>
              <Dropdown
                value={gzip ? "enabled" : "disabled"}
                options={[
                  { value: "enabled", label: "Enabled" },
                  { value: "disabled", label: "Disabled" },
                ]}
                onChange={(v) => setGzip(v === "enabled")}
                disabled={!isAdmin}
                ariaLabel="Gzip compression"
                align="left"
                className="w-full"
              />
              <p className="mt-1 text-[10.5px] text-faint">
                Compresses responses at the proxy for this service&apos;s routes.
              </p>
            </div>
          )}
          <div>
            <Label>Service status</Label>
            <div className="flex h-8 items-center gap-2 rounded-lg border border-line/85 bg-recessed px-2.5 text-[12.5px] text-ink">
              <span
                className={cn(
                  "h-2 w-2 rounded-full",
                  container?.state === "running" && "bg-ok",
                  container?.state === "exited" && "bg-faint",
                  container?.state === "created" && "bg-warn",
                  (!container || (container.state !== "running" && container.state !== "exited" && container.state !== "created")) && "bg-danger",
                )}
              />
              {container ? container.state : "no container"}
            </div>
          </div>
        </div>

        <div>
          <Label>Container</Label>
          <Input
            value={container?.name ?? "—"}
            readOnly
            disabled
            className="font-mono text-[12px]"
          />
        </div>
      </div>
    </Modal>
  );
}
