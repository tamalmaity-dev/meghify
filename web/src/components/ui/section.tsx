import type { ReactNode } from "react";
import { cn } from "@/lib/utils";

/**
 * Section heading used between card groups on a page (e.g. "Machine",
 * "Docker storage"). Keeps title weight, meta text and actions consistent.
 */
export function SectionHeading({
  title,
  meta,
  action,
  className,
}: {
  title: ReactNode;
  meta?: ReactNode;
  action?: ReactNode;
  className?: string;
}) {
  return (
    <div
      className={cn(
        "mb-2.5 flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1",
        className,
      )}
    >
      <h2 className="text-[13px] font-semibold tracking-tight text-ink">{title}</h2>
      <div className="flex flex-wrap items-center gap-2 text-[11px] text-faint">
        {meta}
        {action}
      </div>
    </div>
  );
}
