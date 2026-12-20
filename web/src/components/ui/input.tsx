import * as React from "react";
import { cn } from "@/lib/utils";
import { Dropdown, type DropdownOption } from "./dropdown";

/** A compact 32px control, matching every other input in the panel. */
export const Input = React.forwardRef<HTMLInputElement, React.ComponentProps<"input">>(
  ({ className, ...props }, ref) => (
    <input
      ref={ref}
      className={cn(
        "h-8 w-full rounded-lg bg-recessed px-2.5 text-[13px] text-ink shadow-[inset_0_1px_0_rgb(0_0_0/0.04)]",
        "border border-line/85 placeholder:text-faint",
        "transition-[border-color,box-shadow,background-color] duration-120 outline-none",
        "hover:border-line focus-visible:border-brand focus-visible:ring-2 focus-visible:ring-brand/25",
        "disabled:cursor-not-allowed disabled:opacity-50",
        className,
      )}
      {...props}
    />
  ),
);
Input.displayName = "Input";

export const Textarea = React.forwardRef<
  HTMLTextAreaElement,
  React.ComponentProps<"textarea">
>(({ className, ...props }, ref) => (
  <textarea
    ref={ref}
    className={cn(
      "w-full rounded-lg bg-recessed px-2.5 py-2 font-mono text-[12px] text-ink shadow-[inset_0_1px_0_rgb(0_0_0/0.04)]",
      "border border-line/85 placeholder:text-faint",
      "transition-[border-color,box-shadow,background-color] duration-120 outline-none",
      "hover:border-line focus-visible:border-brand focus-visible:ring-2 focus-visible:ring-brand/25",
      "disabled:cursor-not-allowed disabled:opacity-50",
      className,
    )}
    {...props}
  />
));
Textarea.displayName = "Textarea";

// Select is the legacy <select> API kept for its ~40 call sites, rendered by
// the shared Dropdown so every dropdown in the panel looks and behaves the
// same. onChange receives a select-shaped event (target.value) so existing
// handlers keep working unchanged.
type SelectProps = Omit<
  React.ComponentProps<"select">,
  "onChange" | "multiple" | "size"
> & {
  onChange?: (event: { target: { value: string } }) => void;
};

/** Flattens <option> children (through fragments and arrays) into dropdown options. */
function selectOptionsFromChildren(children: React.ReactNode): DropdownOption[] {
  const options: DropdownOption[] = [];
  React.Children.forEach(children, (child) => {
    if (!React.isValidElement(child)) return;
    if (child.type === React.Fragment) {
      options.push(
        ...selectOptionsFromChildren((child.props as { children?: React.ReactNode }).children),
      );
      return;
    }
    if (child.type !== "option") return;
    const props = child.props as React.OptionHTMLAttributes<HTMLOptionElement>;
    const label = props.children;
    const value =
      props.value != null ? String(props.value) : typeof label === "string" ? label : "";
    options.push({ value, label, disabled: props.disabled });
  });
  return options;
}

export const Select = ({
  className,
  children,
  onChange,
  value,
  disabled,
  id,
  ...props
}: SelectProps) => {
  const options = React.useMemo(() => selectOptionsFromChildren(children), [children]);
  const ariaLabel =
    (props["aria-label"] as string | undefined) ?? (props.title as string | undefined);
  return (
    <Dropdown
      id={id}
      className={cn("w-full", className)}
      value={value == null ? "" : String(value)}
      options={options}
      onChange={(next) => onChange?.({ target: { value: next } })}
      disabled={disabled}
      ariaLabel={ariaLabel}
      align="left"
    />
  );
};
Select.displayName = "Select";

export const Label = React.forwardRef<
  HTMLLabelElement,
  React.ComponentProps<"label">
>(({ className, ...props }, ref) => (
  <label
    ref={ref}
    className={cn("mb-1 block text-[11.5px] font-medium text-muted", className)}
    {...props}
  />
));
Label.displayName = "Label";

export const Switch = React.forwardRef<
  HTMLButtonElement,
  React.ComponentProps<"button"> & { checked: boolean }
>(({ checked, className, onChange, onClick, ...props }, ref) => (
  <button
    ref={ref}
    type="button"
    role="switch"
    aria-checked={checked}
    onClick={(event) => {
      onClick?.(event);
      onChange?.({ target: { value: !checked } } as never);
    }}
    className={cn(
      "relative h-5 w-8.5 shrink-0 cursor-pointer rounded-full border transition-colors",
      checked
        ? "border-brand-solid bg-brand-solid"
        : "border-line bg-subtle",
      "disabled:cursor-not-allowed disabled:opacity-50",
      className,
    )}
    {...props}
  >
    <span
      className={cn(
        "absolute top-0.5 left-0.5 h-3.5 w-3.5 rounded-full bg-white shadow-xs transition-transform",
        checked && "translate-x-3.5",
      )}
    />
  </button>
));
Switch.displayName = "Switch";
