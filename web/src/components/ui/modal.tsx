import * as React from "react";
import { AlertCircle, AlertTriangle, Check, Copy, Eye, EyeOff, Lock, X } from "lucide-react";
import { toast } from "sonner";
import { api } from "@/lib/api";
import { Button } from "./button";
import { Input, Label } from "./input";
import { cn, copyToClipboard } from "@/lib/utils";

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
 * Reusable confirmation dialog replacing `window.confirm`. Supports optional
 * type-to-confirm (`requireText`) and password verification (`requirePassword`)
 * for destructive delete actions.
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
  requirePassword = false,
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
  requirePassword?: boolean;
  loading?: boolean;
  confirmDisabled?: boolean;
  children?: React.ReactNode;
}) {
  const [typed, setTyped] = React.useState("");
  const [password, setPassword] = React.useState("");
  const [showPassword, setShowPassword] = React.useState(false);
  const [verifying, setVerifying] = React.useState(false);
  const [passwordError, setPasswordError] = React.useState("");

  React.useEffect(() => {
    if (open) {
      setTyped("");
      setPassword("");
      setShowPassword(false);
      setPasswordError("");
      setVerifying(false);
    }
  }, [open]);

  const needsPassword = requirePassword && !confirmDisabled;
  const blocked =
    loading ||
    verifying ||
    confirmDisabled ||
    (requireText ? typed.trim() !== requireText : false) ||
    (needsPassword ? password.length === 0 : false);

  const handleConfirm = async () => {
    if (needsPassword) {
      setPasswordError("");
      setVerifying(true);
      try {
        await api.post("/me/verify-password", { password });
      } catch (err) {
        setPasswordError(err instanceof Error ? err.message : "Incorrect password");
        return;
      } finally {
        setVerifying(false);
      }
    }
    onConfirm();
  };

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
          <Button variant="ghost" onClick={onClose} disabled={loading || verifying}>
            {cancelLabel}
          </Button>
          <Button
            variant={variant}
            disabled={blocked}
            loading={verifying || loading}
            onClick={() => void handleConfirm()}
          >
            {verifying ? "Verifying…" : confirmLabel}
          </Button>
        </>
      }
    >
      <div className="space-y-3">
        {children}
        {requireText && !confirmDisabled && (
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
        {needsPassword && (
          <div>
            <Label htmlFor="confirm-dialog-password">
              <span className="inline-flex items-center gap-1.5">
                <Lock className="h-3 w-3 text-faint" />
                Enter your password to confirm
              </span>
            </Label>
            <div className="relative">
              <Input
                id="confirm-dialog-password"
                type={showPassword ? "text" : "password"}
                value={password}
                onChange={(event) => {
                  setPassword(event.target.value);
                  if (passwordError) setPasswordError("");
                }}
                placeholder="Your account password"
                autoComplete="current-password"
                className="pr-9"
                autoFocus={!requireText}
                onKeyDown={(event) => {
                  if (event.key === "Enter" && !blocked) void handleConfirm();
                }}
              />
              <Button
                type="button"
                variant="ghost"
                size="icon"
                onClick={() => setShowPassword((prev) => !prev)}
                aria-label={showPassword ? "Hide password" : "Show password"}
                className="absolute top-1/2 right-1 h-6 w-6 -translate-y-1/2"
              >
                {showPassword ? <EyeOff className="h-3.5 w-3.5" /> : <Eye className="h-3.5 w-3.5" />}
              </Button>
            </div>
            {passwordError && (
              <p className="mt-1 text-[11px] text-danger">{passwordError}</p>
            )}
          </div>
        )}
      </div>
    </Modal>
  );
}

export interface DestructiveOption {
  key: string;
  label: string;
  defaultChecked: boolean;
  /** Line shown in Step 2 warning list when checked. */
  whenChecked: string;
  /** Optional line shown in Step 2 warning list when unchecked. */
  whenUnchecked?: string;
}

/**
 * The standard data-cleanup option set shared by every resource delete
 * dialog (applications, databases, services, S3 storages), mirroring the
 * engine resources the teardown can touch. Data options default on; backups
 * default off because they are kept for manual recovery unless deleted here.
 * Backends honour the options they support and ignore the rest.
 */
export function resourceCleanupOptions(): DestructiveOption[] {
  return [
    {
      key: "volumes",
      label: "Permanently delete all volumes associated with this resource.",
      defaultChecked: true,
      whenChecked: "Permanently delete all volumes associated with this resource.",
      whenUnchecked: "Data volumes will remain on the server.",
    },
    {
      key: "networks",
      label: "Permanently delete all non-predefined networks associated with this resource.",
      defaultChecked: true,
      whenChecked: "Permanently delete all non-predefined networks associated with this resource.",
    },
    {
      key: "config",
      label: "Permanently delete all configuration files from the server.",
      defaultChecked: true,
      whenChecked: "Permanently delete all configuration files from the server.",
    },
    {
      key: "cleanup",
      label: "Run Docker Cleanup (remove unused images and builder cache).",
      defaultChecked: true,
      whenChecked: "Run Docker Cleanup (remove unused images and builder cache).",
    },
    {
      key: "backups",
      label: "Permanently delete all database and storage backups of this resource, on the server and on S3.",
      defaultChecked: false,
      whenChecked:
        "Permanently delete all database and storage backups of this resource, on the server and on S3.",
      whenUnchecked:
        "The database and storage backups of this resource stay on the server and on S3. They are no longer managed, so you must delete them yourself.",
    },
  ];
}

/**
 * Reusable Coolify-style multi-step destructive confirmation dialog:
 *   Step 1 (optional): cleanup checkboxes
 *   Step 2: Warning banner + action list + copyable resource name confirmation
 *   Step 3: Final Confirmation — account password verified via POST /api/me/verify-password
 */
export function DestructiveDeleteDialog({
  open,
  onClose,
  onConfirm,
  title,
  resourceName,
  resourceLabel = "Resource name",
  options,
  baseAction,
  loading = false,
  confirmDisabled = false,
  blockedContent,
}: {
  open: boolean;
  onClose: () => void;
  onConfirm: (selectedOptions: Record<string, boolean>) => void;
  title: string;
  resourceName: string;
  resourceLabel?: string;
  options?: DestructiveOption[];
  baseAction?: string;
  loading?: boolean;
  confirmDisabled?: boolean;
  blockedContent?: React.ReactNode;
}) {
  const hasOptions = Boolean(options && options.length > 0) && !confirmDisabled;
  const initialStep = hasOptions ? 0 : 1;

  const [step, setStep] = React.useState<0 | 1 | 2>(initialStep);
  const [checked, setChecked] = React.useState<Record<string, boolean>>({});
  const [typed, setTyped] = React.useState("");
  const [copied, setCopied] = React.useState(false);
  const [password, setPassword] = React.useState("");
  const [showPassword, setShowPassword] = React.useState(false);
  const [verifying, setVerifying] = React.useState(false);
  const [passwordError, setPasswordError] = React.useState("");

  React.useEffect(() => {
    if (!open) return;
    setStep(hasOptions ? 0 : 1);
    const defaults: Record<string, boolean> = {};
    for (const opt of options ?? []) {
      defaults[opt.key] = opt.defaultChecked;
    }
    setChecked(defaults);
    setTyped("");
    setCopied(false);
    setPassword("");
    setShowPassword(false);
    setVerifying(false);
    setPasswordError("");
  }, [open, hasOptions]);

  const copyResourceName = async () => {
    if (await copyToClipboard(resourceName)) {
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1500);
      toast.success(`${resourceLabel} copied`);
    } else {
      toast.error("Could not access clipboard");
    }
  };

  const actionLines = React.useMemo(() => {
    const lines: string[] = [];
    if (baseAction) lines.push(baseAction);
    for (const opt of options ?? []) {
      if (checked[opt.key]) lines.push(opt.whenChecked);
      else if (opt.whenUnchecked) lines.push(opt.whenUnchecked);
    }
    return lines;
  }, [baseAction, options, checked]);

  const handleFinalConfirm = async () => {
    setPasswordError("");
    setVerifying(true);
    try {
      await api.post("/me/verify-password", { password });
    } catch (err) {
      setPasswordError(err instanceof Error ? err.message : "Incorrect password");
      return;
    } finally {
      setVerifying(false);
    }
    onConfirm(checked);
  };

  const nameMatches = typed.trim() === resourceName && resourceName.length > 0;

  return (
    <Modal
      open={open}
      onClose={onClose}
      title={title}
      size={step === 2 ? "sm" : "md"}
      tone="danger"
      footer={
        step === 0 ? (
          <>
            <Button variant="ghost" onClick={onClose}>
              Cancel
            </Button>
            <Button variant="danger" onClick={() => setStep(1)}>
              Continue
            </Button>
          </>
        ) : step === 1 ? (
          <>
            <Button
              variant="neutral"
              onClick={() => (hasOptions ? setStep(0) : onClose())}
            >
              {hasOptions ? "Back" : "Cancel"}
            </Button>
            <Button
              variant="danger"
              disabled={confirmDisabled || !nameMatches}
              onClick={() => setStep(2)}
            >
              Continue
            </Button>
          </>
        ) : (
          <>
            <Button
              variant="neutral"
              disabled={loading || verifying}
              onClick={() => {
                setPasswordError("");
                setStep(1);
              }}
            >
              Back
            </Button>
            <Button
              variant="danger"
              disabled={loading || verifying || password.length === 0}
              loading={loading || verifying}
              onClick={() => void handleFinalConfirm()}
            >
              {verifying ? "Verifying…" : loading ? "Deleting…" : "Confirm"}
            </Button>
          </>
        )
      }
    >
      {confirmDisabled && blockedContent ? (
        <div className="space-y-3">
          <div className="flex items-start gap-2.5 rounded-xl border border-danger/30 bg-danger/10 px-3.5 py-3 text-[12px] text-danger">
            <AlertCircle className="mt-0.5 h-4 w-4 shrink-0" />
            <div>
              <p className="font-semibold">Cannot delete yet</p>
              <p className="mt-0.5 text-danger/85">
                Remove all resources inside before proceeding with deletion.
              </p>
            </div>
          </div>
          {blockedContent}
        </div>
      ) : step === 0 ? (
        <div className="space-y-2.5">
          {(options ?? []).map((opt) => (
            <label
              key={opt.key}
              className="flex cursor-pointer items-center justify-between gap-4 rounded-xl border border-line/65 bg-recessed/40 px-3.5 py-2.5 transition hover:border-line"
            >
              <span className="text-[12.5px] leading-snug text-ink">{opt.label}</span>
              <input
                type="checkbox"
                checked={Boolean(checked[opt.key])}
                onChange={(event) =>
                  setChecked((prev) => ({ ...prev, [opt.key]: event.target.checked }))
                }
                className="h-4 w-4 shrink-0 cursor-pointer rounded accent-[var(--brand-solid)]"
              />
            </label>
          ))}
        </div>
      ) : step === 1 ? (
        <div className="space-y-4">
          <div className="flex items-start gap-2.5 rounded-xl border border-danger/35 bg-danger/10 px-3.5 py-3 text-[12px] leading-relaxed text-danger">
            <AlertCircle className="mt-0.5 h-4 w-4 shrink-0" />
            <div>
              <p className="font-semibold">Warning</p>
              <p className="mt-0.5 opacity-90">
                This operation is permanent and cannot be undone. Please think again before
                proceeding!
              </p>
            </div>
          </div>

          {actionLines.length > 0 && (
            <div className="space-y-1.5">
              <p className="text-[12px] text-muted">The following actions will be performed:</p>
              <ul className="space-y-1 text-[12px] leading-relaxed text-danger">
                {actionLines.map((line, idx) => (
                  <li key={idx} className="flex items-start gap-2">
                    <span className="select-none">-</span>
                    <span>{line}</span>
                  </li>
                ))}
              </ul>
            </div>
          )}

          <div className="space-y-2.5">
            <div>
              <p className="text-[13px] font-semibold text-ink">Confirm actions</p>
              <p className="mt-0.5 text-[11.5px] text-muted">
                Enter the {resourceLabel.toLowerCase()} below to confirm permanent deletion:
              </p>
            </div>

            <div className="flex items-center gap-2 rounded-lg border border-line/70 bg-recessed px-3 py-2">
              <span className="min-w-0 flex-1 select-all truncate font-mono text-[12.5px] text-ink">
                {resourceName}
              </span>
              <Button
                type="button"
                variant="ghost"
                size="icon"
                onClick={() => void copyResourceName()}
                title={`Copy ${resourceLabel.toLowerCase()}`}
                aria-label={`Copy ${resourceLabel.toLowerCase()}`}
                className="h-6 w-6 shrink-0"
              >
                {copied ? <Check className="h-3.5 w-3.5 text-ok" /> : <Copy className="h-3.5 w-3.5" />}
              </Button>
            </div>

            <div>
              <Label htmlFor="destructive-name-input">{resourceLabel}</Label>
              <Input
                id="destructive-name-input"
                value={typed}
                onChange={(event) => setTyped(event.target.value)}
                placeholder={resourceName}
                autoComplete="off"
                spellCheck={false}
                autoFocus
                onKeyDown={(event) => {
                  if (event.key === "Enter" && nameMatches) setStep(2);
                }}
              />
            </div>
          </div>
        </div>
      ) : (
        <div className="space-y-3.5">
          <div className="flex items-start gap-2.5 rounded-xl border border-danger/35 bg-danger/10 px-3.5 py-3 text-[12px] leading-relaxed text-danger">
            <AlertCircle className="mt-0.5 h-4 w-4 shrink-0" />
            <div>
              <p className="font-semibold">Final Confirmation</p>
              <p className="mt-0.5 opacity-90">
                Please enter your password to confirm this destructive action.
              </p>
            </div>
          </div>

          <div>
            <Label htmlFor="destructive-password-input">
              <span className="inline-flex items-center gap-1.5">
                <Lock className="h-3 w-3 text-faint" />
                Your Password
              </span>
            </Label>
            <div className="relative">
              <Input
                id="destructive-password-input"
                type={showPassword ? "text" : "password"}
                value={password}
                onChange={(event) => {
                  setPassword(event.target.value);
                  if (passwordError) setPasswordError("");
                }}
                placeholder="Enter your password"
                autoComplete="current-password"
                className="pr-9"
                autoFocus
                onKeyDown={(event) => {
                  if (event.key === "Enter" && password.length > 0 && !loading && !verifying) {
                    void handleFinalConfirm();
                  }
                }}
              />
              <Button
                type="button"
                variant="ghost"
                size="icon"
                onClick={() => setShowPassword((prev) => !prev)}
                aria-label={showPassword ? "Hide password" : "Show password"}
                className="absolute top-1/2 right-1 h-6 w-6 -translate-y-1/2"
              >
                {showPassword ? <EyeOff className="h-3.5 w-3.5" /> : <Eye className="h-3.5 w-3.5" />}
              </Button>
            </div>
            {passwordError && (
              <p className="mt-1 text-[11px] text-danger">{passwordError}</p>
            )}
          </div>
        </div>
      )}
    </Modal>
  );
}
