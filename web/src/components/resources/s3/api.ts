import { api } from "@/lib/api";
import type { S3Storage } from "@/lib/types";

export const storageKeys = {
  all: ["s3-storages"] as const,
  list: () => ["s3-storages"] as const,
  detail: (id: string) => ["s3-storage", id] as const,
  buckets: (id: string) => ["s3-buckets", id] as const,
};

export const storageApi = {
  list: () => api.get<S3Storage[]>("/s3-storages"),
  get: (id: string) => api.get<S3Storage>(`/s3-storages/${id}`),
  start: (id: string) => api.post(`/s3-storages/${id}/start`),
  stop: (id: string) => api.post(`/s3-storages/${id}/stop`),
  restart: (id: string) => api.post(`/s3-storages/${id}/restart`),
};
