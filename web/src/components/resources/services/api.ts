import { useQuery } from "@tanstack/react-query";
import { api } from "@/lib/api";
import type { Service, ServiceCredentials } from "@/lib/types";

export interface ServiceConfigField {
  key: string;
  label: string;
  type: "text" | "email" | "password";
  placeholder?: string;
  hint?: string;
  default?: string;
  required?: boolean;
}

export interface ServiceCatalogEntry {
  kind: string;
  label: string;
  imageHint: string;
  description: string;
  configFields?: ServiceConfigField[];
}

export const serviceKeys = {
  all: ["services"] as const,
  catalog: () => ["services", "catalog"] as const,
  list: () => ["services"] as const,
  detail: (id: string) => ["service", id] as const,
  compose: (id: string) => ["service-compose", id] as const,
  credentials: (id: string) => ["service-credentials", id] as const,
  deployLog: (id: string) => ["service-deploy-log", id] as const,
};

export const servicesApi = {
  catalog: () => api.get<ServiceCatalogEntry[]>("/services/catalog"),
  list: () => api.get<Service[]>("/services"),
  get: (id: string) => api.get<Service>(`/services/${id}`),
  create: (body: {
    environmentId: string;
    kind: string;
    name: string;
    nodeId: string;
    endpointHost: string;
    description: string;
    config?: Record<string, string>;
    deploy?: boolean;
  }) => api.post<Service>("/services", body),
  update: (id: string, body: Record<string, unknown>) =>
    api.put<Service>(`/services/${id}`, body),
  deploy: (id: string) => api.post<Service>(`/services/${id}/deploy`),
  stop: (id: string) => api.post<Service>(`/services/${id}/stop`),
  compose: (id: string) => api.get<{ compose: string }>(`/services/${id}/compose`),
  credentials: (id: string) => api.get<ServiceCredentials>(`/services/${id}/credentials`),
  deployLog: (id: string) => api.get<{ log: string }>(`/services/${id}/deploy-log`),
};

export function useServiceCatalog() {
  return useQuery({
    queryKey: serviceKeys.catalog(),
    queryFn: () => servicesApi.catalog(),
    staleTime: 5 * 60_000,
  });
}
