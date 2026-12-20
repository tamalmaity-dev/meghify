import { useSession } from "@/lib/session";

/** Centralized role/permission check derived from the current session. */
export function usePermission() {
  const { user } = useSession();
  const role = user?.role ?? null;
  const isAdmin = role === "admin";
  return {
    user,
    role,
    isAdmin,
    isAuthenticated: Boolean(user),
    canManage: isAdmin,
  };
}
