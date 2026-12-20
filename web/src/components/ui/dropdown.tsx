import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { Check, ChevronDown, Search } from "lucide-react";
import { cn } from "@/lib/utils";

export interface DropdownOption<T extends string = string> {
  value: T;
  label: ReactNode;
  /** Optional plain-text string matched when `searchable` is enabled. */
  searchText?: string;
  description?: string;
  /** Optional status dot Tailwind class (e.g. `bg-ok` or `bg-faint`). */
  dotClass?: string;
  disabled?: boolean;
}

export interface DropdownProps<T extends string = string> {
  value: T;
  options: readonly DropdownOption<T>[];
  onChange: (value: T) => void;
  /** Id applied to the trigger, so an external <Label htmlFor> associates. */
  id?: string;
  placeholder?: string;
  ariaLabel?: string;
  className?: string;
  buttonClassName?: string;
  /** Leading icon rendered before the selected value. */
  icon?: ReactNode;
  align?: "left" | "right";
  size?: "sm" | "default";
  searchable?: boolean;
  searchPlaceholder?: string;
  disabled?: boolean;
}

/**
 * The panel's reusable custom dropdown: compact trigger with optional status
 * dots, live search filter, and checkmarked option list. Closes on outside
 * click and Escape.
 */
export function Dropdown<T extends string = string>({
  value,
  options,
  onChange,
  id,
  placeholder,
  ariaLabel,
  className,
  buttonClassName,
  icon,
  align = "right",
  size = "default",
  searchable = false,
  searchPlaceholder = "Search…",
  disabled,
}: DropdownProps<T>) {
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const rootRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!open) {
      setQuery("");
      return;
    }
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
  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!searchable || !q) return options;
    return options.filter((option) => {
      const hay = (
        option.searchText ??
        (typeof option.label === "string" ? option.label : option.value)
      ).toLowerCase();
      return hay.includes(q) || (option.description?.toLowerCase().includes(q) ?? false);
    });
  }, [options, query, searchable]);

  return (
    <div ref={rootRef} className={cn("relative inline-block", className)}>
      <button
        type="button"
        id={id}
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
          {active?.dotClass ? (
            <span className={cn("h-2 w-2 shrink-0 rounded-full", active.dotClass)} />
          ) : icon ? (
            <span className="shrink-0 text-muted">{icon}</span>
          ) : null}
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
            // Width follows content (at least the trigger's), capped to the
            // viewport — a fixed min-width made small triggers (line-count
            // pickers, icon-adjacent selects) overflow their containers.
            "absolute z-40 mt-1.5 w-auto min-w-full max-w-[calc(100vw-2rem)] overflow-hidden rounded-xl border border-line/80",
            "bg-base shadow-[var(--shadow-dropdown)]",
            align === "right" ? "right-0" : "left-0",
          )}
        >
          {searchable && (
            <div className="border-b border-line/50 p-1.5">
              <div className="relative">
                <Search className="pointer-events-none absolute top-1/2 left-2 h-3.5 w-3.5 -translate-y-1/2 text-faint" />
                <input
                  value={query}
                  onChange={(event) => setQuery(event.target.value)}
                  placeholder={searchPlaceholder}
                  autoFocus
                  className="h-7 w-full rounded-md border border-line/70 bg-recessed pl-7 pr-2 text-[12px] text-ink outline-none placeholder:text-faint focus:border-brand focus:ring-1 focus:ring-brand/25"
                />
              </div>
            </div>
          )}
          <div className="max-h-72 overflow-auto p-1">
            {filtered.length === 0 ? (
              <div className="px-2.5 py-3 text-center text-[11.5px] text-faint">
                No matches found
              </div>
            ) : (
              filtered.map((option) => {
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
                      "flex w-full cursor-pointer items-center justify-between gap-3 rounded-lg px-2.5 py-1.5 text-left transition-colors",
                      selected
                        ? "bg-brand/10 font-medium text-brand"
                        : "text-ink hover:bg-subtle/70",
                      option.disabled && "pointer-events-none opacity-45",
                    )}
                  >
                    <span className="flex min-w-0 items-center gap-2">
                      {option.dotClass && (
                        <span className={cn("h-1.5 w-1.5 shrink-0 rounded-full", option.dotClass)} />
                      )}
                      <span className="min-w-0">
                        <span className="block truncate text-[12.5px]">{option.label}</span>
                        {option.description ? (
                          <span className="block truncate text-[10.5px] text-faint">
                            {option.description}
                          </span>
                        ) : null}
                      </span>
                    </span>
                    {selected ? <Check className="h-3.5 w-3.5 shrink-0" /> : null}
                  </button>
                );
              })
            )}
          </div>
        </div>
      )}
    </div>
  );
}
