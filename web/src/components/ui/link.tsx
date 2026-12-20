import * as React from "react";
import { cn } from "@/lib/utils";

export interface LinkProps extends React.AnchorHTMLAttributes<HTMLAnchorElement> {
  /** Opens in a new tab with safe rel defaults (explicit props win). */
  external?: boolean;
}

/**
 * The panel's reusable text link: brand color, medium weight, underline on
 * hover. Use for external/anchor links everywhere instead of hand-rolled
 * `<a className="...text-brand hover:underline">` (router navigation stays
 * on TanStack's `<Link>`).
 */
export const Link = React.forwardRef<HTMLAnchorElement, LinkProps>(
  ({ className, external = false, target, rel, ...props }, ref) => (
    <a
      ref={ref}
      target={target ?? (external ? "_blank" : undefined)}
      rel={rel ?? (external ? "noreferrer" : undefined)}
      className={cn("font-medium text-brand hover:underline", className)}
      {...props}
    />
  ),
);
Link.displayName = "Link";
