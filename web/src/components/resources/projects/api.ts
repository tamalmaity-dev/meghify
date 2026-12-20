import { api } from "@/lib/api";
import type { Project } from "@/lib/types";

export const projectKeys = {
  all: ["projects"] as const,
  list: () => ["projects"] as const,
  detail: (id: string) => ["project", id] as const,
};

export const projectsApi = {
  list: () => api.get<Project[]>("/projects"),
  get: (id: string) => api.get<Project>(`/projects/${id}`),
};
