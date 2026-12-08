import { Navigate, createFileRoute } from "@tanstack/react-router";

/** /settings lands on the General section, like the sidebar's first item. */
export const Route = createFileRoute("/settings/")({
  component: () => <Navigate to="/settings/general" />,
});
