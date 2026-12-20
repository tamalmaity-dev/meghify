import type { ReactNode } from "react";
import { cn } from "@/lib/utils";

/** Compact two-column metadata row reused across detail cards. */
export function KeyValueRow({
  label,
  children,
  className,
}: {
  label: string;
  children: ReactNode;
  className?: string;
}) {
  return (
    <div className={cn("flex items-center justify-between gap-3 py-1.5 text-[12px]", className)}>
      <span className="shrink-0 text-muted">{label}</span>
      <span className="min-w-0 truncate text-right font-mono text-ink">{children}</span>
    </div>
  );
}
