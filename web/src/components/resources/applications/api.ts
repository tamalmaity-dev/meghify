import { useQuery } from "@tanstack/react-query";
import { api } from "@/lib/api";
import { POLL } from "@/shared/lib/polling";
import type { Application, Deployment, Domain, Volume } from "@/lib/types";

/** Query-key factory for application data — eliminates typo-prone key literals. */
export const applicationKeys = {
  all: ["applications"] as const,
  list: () => ["applications"] as const,
  detail: (id: string) => ["application", id] as const,
  deployments: (id: string) => ["deployments", id] as const,
  domains: (id: string) => ["domains", id] as const,
  volumes: (id: string) => ["volumes", id] as const,
};

export const applicationsApi = {
  list: () => api.get<Application[]>("/applications"),
  get: (id: string) => api.get<Application>(`/applications/${id}`),
  update: (id: string, body: Record<string, unknown>) =>
    api.put<Application>(`/applications/${id}`, body),
  deploy: (id: string) => api.post<Deployment>(`/applications/${id}/deploy`),
  start: (id: string) => api.post(`/applications/${id}/start`),
  stop: (id: string) => api.post(`/applications/${id}/stop`),
  restart: (id: string) => api.post(`/applications/${id}/restart`),
  deployments: (id: string) => api.get<Deployment[]>(`/applications/${id}/deployments`),
  domains: (id: string) => api.get<Domain[]>(`/applications/${id}/domains`),
  volumes: (id: string) => api.get<Volume[]>(`/applications/${id}/volumes`),
};

export function useApplication(id: string) {
  return useQuery({
    queryKey: applicationKeys.detail(id),
    queryFn: () => applicationsApi.get(id),
    refetchInterval: (query) => {
      const status = query.state.data?.status;
      return status === "building" || status === "deploying" ? POLL.active : false;
    },
  });
}
