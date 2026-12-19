import * as React from "react";
import { AlertTriangle, X } from "lucide-react";
import { Button } from "./button";
import { Input, Label } from "./input";
import { cn } from "@/lib/utils";

export type ModalSize = "sm" | "md" | "lg" | "xl";

const SIZE_CLASSES: Record<ModalSize, string> = {
  sm: "max-w-sm",
  md: "max-w-lg",
  lg: "max-w-2xl",
  xl: "max-w-4xl",
};

/**
 * Reusable dialog/modal built on the panel's layer-card anatomy: an elevated
 * header strip with optional icon & semantic tone, scrollable body, and
 * right-aligned footer actions below a divider.
 */
export function Modal({
  open,
  onClose,
  title,
  description,
  icon,
  tone = "default",
  size = "md",
  children,
  footer,
  className,
}: {
  open: boolean;
  onClose: () => void;
  title: string;
  description?: string;
  icon?: React.ReactNode;
  tone?: "default" | "danger";
  size?: ModalSize;
  children: React.ReactNode;
  footer?: React.ReactNode;
  className?: string;
}) {
  React.useEffect(() => {
    if (!open) return;
    const onKey = (event: KeyboardEvent) => {
      if (event.key === "Escape") onClose();
    };
    const prevOverflow = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    document.addEventListener("keydown", onKey);
    return () => {
      document.body.style.overflow = prevOverflow;
      document.removeEventListener("keydown", onKey);
    };
  }, [open, onClose]);

  if (!open) return null;

  return (
    <div className="fixed inset-0 z-50 flex items-start justify-center overflow-y-auto p-4 pt-[7vh] sm:pt-[9vh]">
      <div
        className="animate-backdrop-in fixed inset-0 bg-black/55 backdrop-blur-[3px] dark:bg-black/70"
        onClick={onClose}
        aria-hidden
      />
      <div
        role="dialog"
        aria-modal="true"
        aria-label={title}
        className={cn(
          "animate-dialog-in relative z-10 w-full overflow-hidden rounded-2xl bg-base text-ink shadow-[var(--shadow-modal)]",
          "border",
          tone === "danger" ? "border-danger/35" : "border-line/85",
          SIZE_CLASSES[size],
          className,
        )}
      >
        <div
          className={cn(
            "flex items-start justify-between gap-4 border-b px-5 py-3.5",
            tone === "danger"
              ? "border-danger/20 bg-danger/6"
              : "border-line/60 bg-recessed/55",
          )}
        >
          <div className="flex min-w-0 items-start gap-3">
            {icon && (
              <div
                className={cn(
                  "mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-lg border",
                  tone === "danger"
                    ? "border-danger/25 bg-danger/12 text-danger"
                    : "border-line/70 bg-base text-brand",
                )}
              >
                {icon}
              </div>
            )}
            <div className="min-w-0">
              <h2 className="text-[15px] font-semibold tracking-tight text-ink">{title}</h2>
              {description && (
                <p className="mt-0.5 text-[12px] leading-relaxed text-muted">{description}</p>
              )}
            </div>
          </div>
          <Button variant="ghost" size="icon" onClick={onClose} aria-label="Close" className="shrink-0">
            <X className="h-4 w-4" />
          </Button>
        </div>

        <div className="max-h-[70vh] overflow-y-auto px-5 py-4">{children}</div>

        {footer && (
          <div className="flex flex-wrap items-center justify-end gap-2 border-t border-line/60 bg-recessed/35 px-5 py-3">
            {footer}
          </div>
        )}
      </div>
    </div>
  );
}

/**
 * Reusable confirmation dialog replacing `window.confirm`. Optionally requires
 * typing `requireText` (e.g. a resource name) for destructive actions.
 */
export function ConfirmDialog({
  open,
  onClose,
  onConfirm,
  title,
  description,
  confirmLabel = "Confirm",
  cancelLabel = "Cancel",
  variant = "danger",
  requireText,
  requireLabel,
  loading = false,
  confirmDisabled = false,
  children,
}: {
  open: boolean;
  onClose: () => void;
  onConfirm: () => void;
  title: string;
  description?: string;
  confirmLabel?: string;
  cancelLabel?: string;
  variant?: "danger" | "primary";
  requireText?: string;
  requireLabel?: string;
  loading?: boolean;
  confirmDisabled?: boolean;
  children?: React.ReactNode;
}) {
  const [typed, setTyped] = React.useState("");

  React.useEffect(() => {
    if (open) setTyped("");
  }, [open]);

  const blocked =
    loading || confirmDisabled || (requireText ? typed.trim() !== requireText : false);

  return (
    <Modal
      open={open}
      onClose={onClose}
      title={title}
      description={description}
      size="sm"
      tone={variant === "danger" ? "danger" : "default"}
      icon={variant === "danger" ? <AlertTriangle className="h-4 w-4" /> : undefined}
      footer={
        <>
          <Button variant="ghost" onClick={onClose} disabled={loading}>
            {cancelLabel}
          </Button>
          <Button variant={variant} disabled={blocked} onClick={onConfirm}>
            {confirmLabel}
          </Button>
        </>
      }
    >
      <div className="space-y-3">
        {children}
        {requireText && (
          <div>
            <Label htmlFor="confirm-dialog-input">
              {requireLabel ?? (
                <>
                  Type <span className="font-mono font-semibold text-ink">{requireText}</span> to confirm
                </>
              )}
            </Label>
            <Input
              id="confirm-dialog-input"
              value={typed}
              onChange={(event) => setTyped(event.target.value)}
              placeholder={requireText}
              autoComplete="off"
              spellCheck={false}
              autoFocus
            />
          </div>
        )}
      </div>
    </Modal>
  );
}
