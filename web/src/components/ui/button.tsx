import * as React from "react";
import { cva, type VariantProps } from "class-variance-authority";
import { Loader2 } from "lucide-react";
import { cn } from "@/lib/utils";

/**
 * Compact 32px control with crisp elevation in both light and dark modes.
 * Primary actions use the solid brand surface so main CTAs read immediately;
 * neutral and danger actions pair subtle surfaces with tactile border depth.
 */
const buttonVariants = cva(
  cn(
    "inline-flex items-center justify-center gap-1.5 whitespace-nowrap rounded-lg text-[13px] font-medium cursor-pointer select-none",
    "transition-[transform,box-shadow,background-color,border-color,color,filter] duration-120 ease-out",
    "outline-none focus-visible:ring-2 focus-visible:ring-brand/35 focus-visible:ring-offset-1 focus-visible:ring-offset-base",
    "disabled:pointer-events-none disabled:opacity-45",
    "active:translate-y-px",
  ),
  {
    variants: {
      variant: {
        primary: cn(
          "bg-brand-solid text-white border border-brand-solid shadow-xs",
          "hover:brightness-110",
        ),
        neutral: cn(
          "bg-base text-ink border border-line/90 shadow-xs",
          "hover:bg-recessed hover:border-line",
        ),
        outline: cn(
          "bg-transparent text-ink border border-line/85",
          "hover:bg-subtle/60 hover:border-line",
        ),
        danger: cn(
          "bg-danger/10 text-danger border border-danger/25",
          "hover:bg-danger/18 hover:border-danger/40",
        ),
        ghost: cn(
          "bg-transparent text-muted border border-transparent",
          "hover:bg-subtle/70 hover:text-ink",
        ),
        link: cn(
          "bg-transparent text-brand border border-transparent p-0 h-auto shadow-none",
          "hover:underline underline-offset-4",
        ),
      },
      size: {
        default: "h-8 px-3",
        sm: "h-7 px-2.5 text-[12px]",
        icon: "h-8 w-8 p-0",
      },
    },
    defaultVariants: { variant: "neutral", size: "default" },
  },
);

export interface ButtonProps
  extends React.ButtonHTMLAttributes<HTMLButtonElement>,
    VariantProps<typeof buttonVariants> {
  /**
   * Shows a circular spinner in front of the label and disables the button
   * while an action is in flight. The label stays visible, so long-running
   * actions keep their meaning ("Deleting…" + spinner).
   */
  loading?: boolean;
}

export const Button = React.forwardRef<HTMLButtonElement, ButtonProps>(
  ({ className, variant, size, loading = false, disabled, children, ...props }, ref) => (
    <button
      ref={ref}
      disabled={disabled || loading}
      aria-busy={loading || undefined}
      className={cn(buttonVariants({ variant, size }), className)}
      {...props}
    >
      {loading && <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin" aria-hidden />}
      {children}
    </button>
  ),
);
Button.displayName = "Button";

export { buttonVariants };
