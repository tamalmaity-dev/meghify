import {
  memo,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { createPortal } from "react-dom";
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
  /** Minimum menu width in px (defaults to matching the trigger width). */
  minMenuWidth?: number;
  searchable?: boolean;
  searchPlaceholder?: string;
  disabled?: boolean;
}

interface MenuCoords {
  top: number;
  left: number;
  width: number;
  maxHeight: number;
  side: "top" | "bottom";
}

const VIEWPORT_PAD = 8;
const MENU_OFFSET = 5;
const MAX_MENU_HEIGHT = 288;

const DropdownItem = memo(function DropdownItem<T extends string>({
  option,
  selected,
  highlighted,
  onSelect,
  onHighlight,
}: {
  option: DropdownOption<T>;
  selected: boolean;
  highlighted: boolean;
  onSelect: (value: T) => void;
  onHighlight: () => void;
}) {
  return (
    <button
      type="button"
      role="option"
      aria-selected={selected}
      data-highlighted={highlighted || undefined}
      disabled={option.disabled}
      onMouseMove={onHighlight}
      onClick={() => onSelect(option.value)}
      className={cn(
        "relative flex w-full cursor-pointer items-center justify-between gap-3 rounded-md px-2.5 py-1.5 text-left text-[12.5px] transition-colors outline-none select-none",
        highlighted
          ? "bg-subtle/85 text-ink"
          : selected
            ? "text-ink"
            : "text-ink/90 hover:bg-subtle/70",
        option.disabled && "pointer-events-none opacity-45",
      )}
    >
      <span className="flex min-w-0 items-center gap-2">
        {option.dotClass && (
          <span className={cn("h-1.5 w-1.5 shrink-0 rounded-full", option.dotClass)} />
        )}
        <span className="min-w-0">
          <span className={cn("block truncate", selected && "font-medium")}>{option.label}</span>
          {option.description ? (
            <span className="block truncate text-[10.5px] font-normal text-faint">
              {option.description}
            </span>
          ) : null}
        </span>
      </span>
      {selected ? <Check className="h-3.5 w-3.5 shrink-0 text-brand" /> : null}
    </button>
  );
}) as <T extends string>(props: {
  option: DropdownOption<T>;
  selected: boolean;
  highlighted: boolean;
  onSelect: (value: T) => void;
  onHighlight: () => void;
}) => ReactNode;

/**
 * shadcn-style accessible Dropdown / Select rendered in a portal with exact
 * DOM-measured collision-aware positioning (never leaves a gap when flipping
 * above the trigger), full keyboard navigation, and optional live search.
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
  align = "left",
  size = "default",
  minMenuWidth,
  searchable = false,
  searchPlaceholder = "Search…",
  disabled,
}: DropdownProps<T>) {
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const [highlightIndex, setHighlightIndex] = useState(-1);
  const [coords, setCoords] = useState<MenuCoords | null>(null);
  const rootRef = useRef<HTMLDivElement>(null);
  const buttonRef = useRef<HTMLButtonElement>(null);
  const menuRef = useRef<HTMLDivElement>(null);
  const searchRef = useRef<HTMLInputElement>(null);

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

  const computePosition = useCallback(() => {
    const trigger = buttonRef.current;
    if (!trigger) return;
    const rect = trigger.getBoundingClientRect();
    const desiredWidth = minMenuWidth ? Math.max(rect.width, minMenuWidth) : rect.width;
    const width = Math.min(Math.max(desiredWidth, 120), window.innerWidth - VIEWPORT_PAD * 2);

    const rawLeft = align === "right" ? rect.right - width : rect.left;
    const left = Math.min(
      Math.max(rawLeft, VIEWPORT_PAD),
      Math.max(VIEWPORT_PAD, window.innerWidth - width - VIEWPORT_PAD),
    );

    const spaceBelow = window.innerHeight - rect.bottom - MENU_OFFSET - VIEWPORT_PAD;
    const spaceAbove = rect.top - MENU_OFFSET - VIEWPORT_PAD;
    const measuredHeight = menuRef.current?.scrollHeight ?? 0;
    const naturalHeight = measuredHeight > 0 ? Math.min(measuredHeight, MAX_MENU_HEIGHT) : 160;

    // Flip above only when below cannot fit AND above has more room.
    const openAbove = spaceBelow < naturalHeight && spaceAbove > spaceBelow;
    const maxHeight = Math.max(
      96,
      Math.min(MAX_MENU_HEIGHT, openAbove ? spaceAbove : spaceBelow),
    );
    const renderedHeight =
      measuredHeight > 0 ? Math.min(measuredHeight, maxHeight) : Math.min(naturalHeight, maxHeight);
    const top = openAbove
      ? Math.max(VIEWPORT_PAD, rect.top - MENU_OFFSET - renderedHeight)
      : rect.bottom + MENU_OFFSET;

    setCoords({
      top,
      left,
      width,
      maxHeight,
      side: openAbove ? "top" : "bottom",
    });
  }, [align, minMenuWidth]);

  // Measure immediately before paint and re-measure whenever filtered options change height.
  useLayoutEffect(() => {
    if (!open) return;
    computePosition();
  }, [open, filtered.length, computePosition]);

  // Reset state & highlight active option on open/close.
  useEffect(() => {
    if (!open) {
      setQuery("");
      setCoords(null);
      setHighlightIndex(-1);
      return;
    }
    const idx = filtered.findIndex((o) => o.value === value && !o.disabled);
    setHighlightIndex(idx >= 0 ? idx : filtered.findIndex((o) => !o.disabled));
    if (searchable) {
      requestAnimationFrame(() => searchRef.current?.focus());
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);

  const closeMenu = useCallback((returnFocus = false) => {
    setOpen(false);
    if (returnFocus) {
      requestAnimationFrame(() => buttonRef.current?.focus());
    }
  }, []);

  const handleSelect = useCallback(
    (next: T) => {
      onChange(next);
      closeMenu(true);
    },
    [onChange, closeMenu],
  );

  // Close on outside click, Escape (capturing so wrapping Modals stay open), and viewport changes.
  useEffect(() => {
    if (!open) return;
    const onPointerDown = (event: MouseEvent) => {
      const target = event.target as Node;
      if (!rootRef.current?.contains(target) && !menuRef.current?.contains(target)) {
        closeMenu(false);
      }
    };
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        event.preventDefault();
        event.stopPropagation();
        closeMenu(true);
      }
    };
    const onViewportChange = () => computePosition();
    document.addEventListener("mousedown", onPointerDown);
    document.addEventListener("keydown", onKeyDown, true);
    window.addEventListener("resize", onViewportChange);
    window.addEventListener("scroll", onViewportChange, true);
    return () => {
      document.removeEventListener("mousedown", onPointerDown);
      document.removeEventListener("keydown", onKeyDown, true);
      window.removeEventListener("resize", onViewportChange);
      window.removeEventListener("scroll", onViewportChange, true);
    };
  }, [open, closeMenu, computePosition]);

  const moveHighlight = useCallback(
    (delta: number) => {
      if (filtered.length === 0) return;
      let next = highlightIndex;
      for (let step = 0; step < filtered.length; step++) {
        next = (next + delta + filtered.length) % filtered.length;
        if (!filtered[next]?.disabled) {
          setHighlightIndex(next);
          return;
        }
      }
    },
    [filtered, highlightIndex],
  );

  const onTriggerKeyDown = (event: React.KeyboardEvent<HTMLButtonElement>) => {
    if (disabled) return;
    if (!open && (event.key === "ArrowDown" || event.key === "ArrowUp")) {
      event.preventDefault();
      setOpen(true);
      return;
    }
    if (open) {
      if (event.key === "ArrowDown") {
        event.preventDefault();
        moveHighlight(1);
      } else if (event.key === "ArrowUp") {
        event.preventDefault();
        moveHighlight(-1);
      } else if (event.key === "Home") {
        event.preventDefault();
        setHighlightIndex(filtered.findIndex((o) => !o.disabled));
      } else if (event.key === "End") {
        event.preventDefault();
        for (let i = filtered.length - 1; i >= 0; i--) {
          if (!filtered[i].disabled) {
            setHighlightIndex(i);
            break;
          }
        }
      } else if (event.key === "Enter" || event.key === " ") {
        if (highlightIndex >= 0 && filtered[highlightIndex] && !filtered[highlightIndex].disabled) {
          event.preventDefault();
          handleSelect(filtered[highlightIndex].value);
        }
      }
    }
  };

  const active = options.find((option) => option.value === value);

  return (
    <div ref={rootRef} className={cn("relative inline-block", className)}>
      <button
        ref={buttonRef}
        type="button"
        id={id}
        disabled={disabled}
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-label={ariaLabel}
        onClick={() => setOpen((current) => !current)}
        onKeyDown={onTriggerKeyDown}
        className={cn(
          "inline-flex w-full cursor-pointer items-center justify-between gap-2 rounded-lg border border-line/85 bg-recessed px-2.5 shadow-[inset_0_1px_0_rgb(0_0_0/0.04)]",
          size === "sm" ? "h-7 text-[12px]" : "h-8 text-[13px]",
          "text-left text-ink outline-none transition-[border-color,box-shadow,background-color] duration-120",
          "hover:border-line hover:bg-recessed/80",
          "focus-visible:border-brand focus-visible:ring-2 focus-visible:ring-brand/25",
          open && "border-brand ring-2 ring-brand/20",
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
            open && "rotate-180 text-muted",
          )}
        />
      </button>

      {open &&
        createPortal(
          <div
            ref={menuRef}
            role="listbox"
            aria-label={ariaLabel}
            data-side={coords?.side ?? "bottom"}
            style={{
              top: coords?.top ?? -9999,
              left: coords?.left ?? -9999,
              width: coords?.width,
              maxHeight: coords?.maxHeight ?? MAX_MENU_HEIGHT,
              transformOrigin: coords?.side === "top" ? "bottom center" : "top center",
              visibility: coords ? "visible" : "hidden",
            }}
            className="animate-popover-in fixed z-[70] flex flex-col overflow-hidden rounded-lg border border-line/85 bg-base shadow-[var(--shadow-dropdown)]"
          >
            {searchable && (
              <div className="shrink-0 border-b border-line/55 bg-recessed/40 p-1.5">
                <div className="relative">
                  <Search className="pointer-events-none absolute top-1/2 left-2 h-3.5 w-3.5 -translate-y-1/2 text-faint" />
                  <input
                    ref={searchRef}
                    value={query}
                    onChange={(event) => {
                      setQuery(event.target.value);
                      setHighlightIndex(0);
                    }}
                    onKeyDown={(event) => {
                      if (event.key === "ArrowDown") {
                        event.preventDefault();
                        moveHighlight(1);
                      } else if (event.key === "ArrowUp") {
                        event.preventDefault();
                        moveHighlight(-1);
                      } else if (event.key === "Enter" && highlightIndex >= 0 && filtered[highlightIndex] && !filtered[highlightIndex].disabled) {
                        event.preventDefault();
                        handleSelect(filtered[highlightIndex].value);
                      }
                    }}
                    placeholder={searchPlaceholder}
                    className="h-7 w-full rounded-md border border-line/70 bg-base pr-2 pl-7 text-[12px] text-ink outline-none placeholder:text-faint focus:border-brand focus:ring-1 focus:ring-brand/25"
                  />
                </div>
              </div>
            )}
            <div className="min-h-0 flex-1 overflow-y-auto p-1">
              {filtered.length === 0 ? (
                <div className="px-2.5 py-3 text-center text-[11.5px] text-faint">
                  No matches found
                </div>
              ) : (
                filtered.map((option, idx) => (
                  <DropdownItem
                    key={option.value}
                    option={option}
                    selected={option.value === value}
                    highlighted={idx === highlightIndex}
                    onSelect={handleSelect}
                    onHighlight={() => setHighlightIndex(idx)}
                  />
                ))
              )}
            </div>
          </div>,
          document.body,
        )}
    </div>
  );
}
