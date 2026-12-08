import { useQuery } from "@tanstack/react-query";
import { api } from "@/lib/api";
import type { InstanceSettings } from "@/lib/types";

/**
 * Instance (General) settings: public URL, instance name and public
 * network addresses. Admin-only on the server; pass enabled=false for
 * non-admins so the shell doesn't spend a request on a 403.
 */
export function useInstanceSettings(enabled = true) {
  return useQuery({
    queryKey: ["instance-settings"],
    queryFn: () => api.get<InstanceSettings>("/settings/general"),
    enabled,
    retry: false,
    staleTime: 5 * 60_000,
  });
}
