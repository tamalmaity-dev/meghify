import { api } from "@/lib/api";
import type { Database } from "@/lib/types";

export const databaseKeys = {
  all: ["databases"] as const,
  list: () => ["databases"] as const,
  detail: (id: string) => ["database", id] as const,
  credentials: (id: string) => ["database-credentials", id] as const,
  backups: (id: string) => ["database-backups", id] as const,
};

export const databasesApi = {
  list: () => api.get<Database[]>("/databases"),
  get: (id: string) => api.get<Database>(`/databases/${id}`),
  start: (id: string) => api.post(`/databases/${id}/start`),
  stop: (id: string) => api.post(`/databases/${id}/stop`),
  restart: (id: string) => api.post(`/databases/${id}/restart`),
};
