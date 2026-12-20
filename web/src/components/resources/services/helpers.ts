import {
  Activity,
  Cpu,
  FileText,
  Globe,
  HardDrive,
  History,
  KeyRound,
  Settings,
  ShieldAlert,
  TerminalSquare,
  Variable,
} from "lucide-react";
import { copyWithToast } from "@/shared/hooks/use-copy";

export const errorText = (error: unknown) =>
  error instanceof Error ? error.message : String(error);

export const SECTIONS = [
  { key: "general", label: "General", icon: Settings },
  { key: "domains", label: "Domains", icon: Globe },
  { key: "env", label: "Environment variables", icon: Variable },
  { key: "resources", label: "Resources", icon: Cpu },
  { key: "metrics", label: "Metrics", icon: Activity },
  { key: "terminal", label: "Terminal", icon: TerminalSquare },
  { key: "storage", label: "Persistent storage", icon: HardDrive },
  { key: "credentials", label: "Credentials", icon: KeyRound },
  { key: "deploymentLogs", label: "Deployment log", icon: History },
  { key: "runtimeLogs", label: "Runtime logs", icon: FileText },
  { key: "danger", label: "Danger zone", icon: ShieldAlert },
] as const;

export type Section = (typeof SECTIONS)[number]["key"];

export const KIND_LABELS: Record<string, string> = {
  appwrite: "Appwrite",
  supabase: "Supabase",
  directus: "Directus",
  pocketbase: "PocketBase",
  compose: "Docker Compose",
};

export const KIND_MONOGRAMS: Record<string, string> = {
  appwrite: "Aw",
  supabase: "Sb",
  directus: "Di",
  pocketbase: "Pb",
  compose: "Dc",
};

export function kindTileClass(kind: string): string {
  switch (kind) {
    case "appwrite":
      return "bg-pink-500/15 text-pink-600 dark:text-pink-300";
    case "supabase":
      return "bg-emerald-500/15 text-emerald-600 dark:text-emerald-300";
    case "directus":
      return "bg-violet-500/15 text-violet-600 dark:text-violet-300";
    case "pocketbase":
      return "bg-amber-500/15 text-amber-600 dark:text-amber-300";
    default:
      return "bg-brand/15 text-brand";
  }
}

export function defaultLogRole(kind: string): string {
  switch (kind) {
    case "supabase":
      return "envoy";
    case "directus":
      return "directus";
    case "pocketbase":
      return "pocketbase";
    default:
      return "api";
  }
}

export async function copyText(label: string, value: string): Promise<void> {
  await copyWithToast(value, label);
}

export interface ServiceFormState {
  name: string;
  description: string;
  endpointHost: string;
}
