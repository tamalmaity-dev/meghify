import {
  Archive,
  ArrowUpCircle,
  ChevronLeft,
  KeyRound,
  Mail,
  Palette,
  Server,
  ShieldCheck,
  User,
} from "lucide-react";
import { Link, Outlet, createFileRoute } from "@tanstack/react-router";
import { PageHeader } from "@/components/app-shell";
import { useUpdateCheck } from "@/lib/update";

/**
 * Settings layout: a section sidebar (like Coolify's Settings nav) with
 * each section as its own routed page — /settings/general,
 * /settings/appearance, /settings/account, /settings/security,
 * /settings/update, /settings/api. The index route redirects to General.
 * The Updates item carries a dot while a new release is available.
 */
const SETTINGS_SECTIONS = [
  { to: "/settings/general", label: "General", icon: Server },
  { to: "/settings/appearance", label: "Appearance", icon: Palette },
  { to: "/settings/account", label: "Account", icon: User },
  { to: "/settings/security", label: "Security", icon: ShieldCheck },
  { to: "/settings/update", label: "Updates", icon: ArrowUpCircle },
  { to: "/settings/email", label: "Email", icon: Mail },
  { to: "/settings/backups", label: "Backups", icon: Archive },
  { to: "/settings/api", label: "API access", icon: KeyRound },
] as const;

export function SettingsLayout() {
  const updateCheck = useUpdateCheck();
  const updateAvailable = updateCheck.data?.available === true;

  const linkClass = (variant: "desktop" | "mobile") =>
    variant === "desktop"
      ? "flex w-full items-center gap-2.5 rounded-lg px-2.5 py-2 text-left text-[12.5px] transition-colors"
      : "flex shrink-0 items-center gap-1.5 rounded-full border px-3 py-1.5 text-[12px] transition-colors";

  const renderLinks = (variant: "desktop" | "mobile") =>
    SETTINGS_SECTIONS.map((section) => {
      const Icon = section.icon;
      const showDot = section.to === "/settings/update" && updateAvailable;
      return (
        <Link
          key={section.to}
          to={section.to}
          className={linkClass(variant)}
          activeProps={{
            className:
              variant === "desktop"
                ? "bg-brand/12 font-medium text-brand"
                : "border-brand bg-brand/12 font-medium text-brand",
          }}
          inactiveProps={{
            className:
              variant === "desktop"
                ? "text-muted hover:bg-recessed hover:text-ink"
                : "border-line/70 bg-base text-muted hover:text-ink",
          }}
        >
          <Icon className="h-4 w-4 shrink-0" />
          {section.label}
          {showDot && (
            <span
              className="ml-auto h-1.5 w-1.5 shrink-0 rounded-full bg-brand"
              title="A new version is available"
            />
          )}
        </Link>
      );
    });

  return (
    <>
      <PageHeader title="Settings" description="Instance, appearance, and account configuration." />

      <div className="mb-3 flex gap-1.5 overflow-x-auto pb-1 md:hidden" aria-label="Settings sections">
        {renderLinks("mobile")}
      </div>

      <div className="flex items-start gap-5">
        <aside className="sticky top-4 hidden w-52 shrink-0 md:block" aria-label="Settings sections">
          <div className="rounded-xl border border-line/70 bg-surface p-2">
            <Link
              to="/"
              className="mb-1 flex items-center gap-1 rounded-lg px-2 py-1.5 text-[12px] font-medium text-muted transition-colors hover:bg-recessed hover:text-ink"
            >
              <ChevronLeft className="h-4 w-4" />
              Back to dashboard
            </Link>
            <div className="space-y-0.5 border-t border-line/60 pt-2">{renderLinks("desktop")}</div>
          </div>
        </aside>

        <div className="min-w-0 flex-1">
          <Outlet />
        </div>
      </div>
    </>
  );
}

export const Route = createFileRoute("/settings")({
  component: SettingsLayout,
});
