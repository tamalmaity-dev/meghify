import type { ReactNode } from "react";
import { cn } from "@/lib/utils";

/**
 * Lightweight hover/focus tooltip (no portal): the label sits above (or
 * below) the trigger on group-hover and group-focus-within. Keep labels
 * short — this is for explaining badges, disabled controls and icons at
 * the point of use, not for long-form help text.
 */
export function Tooltip({
  label,
  side = "top",
  className,
  children,
}: {
  label: string;
  side?: "top" | "bottom";
  className?: string;
  children: ReactNode;
}) {
  return (
    <span className={cn("group/tooltip relative inline-flex", className)}>
      {children}
      <span
        role="tooltip"
        className={cn(
          "pointer-events-none invisible absolute left-1/2 z-[60] w-max max-w-56 -translate-x-1/2 scale-95 rounded-md border border-line/85 bg-base px-2 py-1 text-center text-[10.5px] font-medium leading-snug whitespace-normal text-ink opacity-0 shadow-[var(--shadow-dropdown)] transition-[opacity,transform,visibility] duration-120 group-focus-within/tooltip:visible group-focus-within/tooltip:scale-100 group-focus-within/tooltip:opacity-100 group-hover/tooltip:visible group-hover/tooltip:scale-100 group-hover/tooltip:opacity-100",
          side === "top" ? "bottom-full mb-1.5" : "top-full mt-1.5",
        )}
      >
        {label}
      </span>
    </span>
  );
}
