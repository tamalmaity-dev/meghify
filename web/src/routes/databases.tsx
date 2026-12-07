import { Outlet, createFileRoute } from "@tanstack/react-router";

/**
 * The /databases branch. The fleet list lives at the index route and each
 * database gets a detail page. This layout must render an Outlet — without
 * it the $databaseId child route matches but never displays (the original
 * "clicking a database does nothing" bug).
 */
export const Route = createFileRoute("/databases")({
  component: () => <Outlet />,
});
