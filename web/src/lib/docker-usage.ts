import { useQuery, useQueryClient } from "@tanstack/react-query";
import { api } from "@/lib/api";
import type { DockerDiskUsage } from "@/lib/types";

/**
 * Shared Docker disk-usage query. The dashboard card and the Resources page
 * both read this one cache entry so opening a page issues at most one request,
 * and the server answers immediately with its cached measurement (refreshing
 * the expensive engine scan in the background).
 */
export const DOCKER_USAGE_QUERY_KEY = ["docker-df"] as const;

const DOCKER_USAGE_POLL_MS = 15 * 60_000;

export function useDockerDiskUsage(enabled = true) {
  return useQuery({
    queryKey: DOCKER_USAGE_QUERY_KEY,
    queryFn: () => api.get<DockerDiskUsage>("/docker/df"),
    enabled,
    refetchInterval: enabled ? DOCKER_USAGE_POLL_MS : false,
  });
}

/** Forces a synchronous re-measurement and stores it in the shared cache. */
export function useRefreshDockerDiskUsage() {
  const queryClient = useQueryClient();
  return async () => {
    const fresh = await api.get<DockerDiskUsage>("/docker/df?fresh=1");
    queryClient.setQueryData(DOCKER_USAGE_QUERY_KEY, fresh);
  };
}
