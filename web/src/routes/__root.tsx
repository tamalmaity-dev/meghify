import { createRootRoute, Outlet, useRouterState } from "@tanstack/react-router";
import { AppShell } from "@/components/app-shell";

export function RootLayout() {
  const pathname = useRouterState({ select: (state) => state.location.pathname });
  // The login / first-run setup screen is a standalone full-screen page, not
  // part of the authenticated sidebar shell.
  if (pathname === "/login") return <Outlet />;
  return <AppShell />;
}

export const Route = createRootRoute({ component: RootLayout });
