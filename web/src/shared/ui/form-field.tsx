import type { ReactNode } from "react";
import { Label } from "@/components/ui/input";
import { cn } from "@/lib/utils";

/** Reusable form field wrapper with label, optional hint, and validation error. */
export function FormField({
  label,
  htmlFor,
  hint,
  error,
  action,
  className,
  children,
}: {
  label: string;
  htmlFor?: string;
  hint?: ReactNode;
  error?: string;
  action?: ReactNode;
  className?: string;
  children: ReactNode;
}) {
  return (
    <div className={cn("space-y-1", className)}>
      <div className="flex items-center justify-between gap-2">
        <Label htmlFor={htmlFor} className="mb-0">
          {label}
        </Label>
        {action}
      </div>
      {children}
      {error ? (
        <p className="text-[11px] text-danger">{error}</p>
      ) : hint ? (
        <p className="text-[11px] leading-relaxed text-faint">{hint}</p>
      ) : null}
    </div>
  );
}
