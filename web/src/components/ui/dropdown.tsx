import { useEffect, useRef, useState, type ReactNode } from "react";
import { Check, ChevronDown } from "lucide-react";
import { cn } from "@/lib/utils";

export interface DropdownOption<T extends string = string> {
  value: T;
  label: ReactNode;
  description?: string;
  disabled?: boolean;
}

export interface DropdownProps<T extends string = string> {
  value: T;
  options: readonly DropdownOption<T>[];
  onChange: (value: T) => void;
  placeholder?: string;
  ariaLabel?: string;
  className?: string;
  buttonClassName?: string;
  /** Leading icon rendered before the selected value. */
  icon?: ReactNode;
  align?: "left" | "right";
  size?: "sm" | "default";
  disabled?: boolean;
}

/**
 * The panel's reusable custom dropdown: a compact trigger with a checkmarked
 * option list. Closes on outside click and Escape, exposes listbox semantics
 * for assistive tech, and matches the Input/Select control height.
 */
export function Dropdown<T extends string = string>({
  value,
  options,
  onChange,
  placeholder,
  ariaLabel,
  className,
  buttonClassName,
  icon,
  align = "right",
  size = "default",
  disabled,
}: DropdownProps<T>) {
  const [open, setOpen] = useState(false);
  const rootRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!open) return;
    const onPointerDown = (event: MouseEvent) => {
      if (!rootRef.current?.contains(event.target as Node)) setOpen(false);
    };
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") setOpen(false);
    };
    document.addEventListener("mousedown", onPointerDown);
    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("mousedown", onPointerDown);
      document.removeEventListener("keydown", onKeyDown);
    };
  }, [open]);

  const active = options.find((option) => option.value === value);

  return (
    <div ref={rootRef} className={cn("relative inline-block", className)}>
      <button
        type="button"
        disabled={disabled}
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-label={ariaLabel}
        onClick={() => setOpen((current) => !current)}
        className={cn(
          "inline-flex w-full cursor-pointer items-center justify-between gap-2 rounded-lg border border-line/85 bg-recessed px-2.5",
          size === "sm" ? "h-7 text-[12px]" : "h-8 text-[13px]",
          "text-left text-ink outline-none transition-[border-color,box-shadow]",
          "hover:border-line focus:border-brand focus:ring-2 focus:ring-brand/25",
          "disabled:cursor-not-allowed disabled:opacity-50",
          buttonClassName,
        )}
      >
        <span className="flex min-w-0 items-center gap-2">
          {icon ? <span className="shrink-0 text-muted">{icon}</span> : null}
          <span className={cn("truncate", !active && placeholder && "text-faint")}>
            {active?.label ?? (placeholder || value)}
          </span>
        </span>
        <ChevronDown
          className={cn(
            "h-3.5 w-3.5 shrink-0 text-faint transition-transform duration-150",
            open && "rotate-180",
          )}
        />
      </button>
      {open && (
        <div
          role="listbox"
          aria-label={ariaLabel}
          className={cn(
            "absolute z-40 mt-1.5 max-h-72 w-full min-w-48 overflow-auto rounded-xl border border-line/80",
            "bg-base p-1 shadow-lg",
            align === "right" ? "right-0" : "left-0",
          )}
        >
          {options.map((option) => {
            const selected = option.value === value;
            return (
              <button
                key={option.value}
                type="button"
                role="option"
                aria-selected={selected}
                disabled={option.disabled}
                onClick={() => {
                  onChange(option.value);
                  setOpen(false);
                }}
                className={cn(
                  "flex w-full items-center justify-between gap-3 rounded-lg px-2.5 py-1.5 text-left transition-colors",
                  selected
                    ? "bg-brand/10 font-medium text-brand"
                    : "text-ink hover:bg-subtle/70",
                  option.disabled && "pointer-events-none opacity-45",
                )}
              >
                <span className="min-w-0">
                  <span className="block truncate text-[12.5px]">{option.label}</span>
                  {option.description ? (
                    <span className="block truncate text-[10.5px] text-faint">
                      {option.description}
                    </span>
                  ) : null}
                </span>
                {selected ? <Check className="h-3.5 w-3.5 shrink-0" /> : null}
              </button>
            );
          })}
        </div>
      )}
    </div>
  );
}
