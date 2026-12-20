import {
  Activity,
  Cpu,
  FileText,
  FolderOpen,
  Globe,
  HardDrive,
  History,
  KeyRound,
  Network,
  ScrollText,
  Settings,
  ShieldAlert,
  Terminal,
} from "lucide-react";
import type { Application } from "@/lib/types";

export const SECTIONS = [
  { key: "general", label: "General", icon: Settings },
  { key: "domains", label: "Domains", icon: Globe },
  { key: "build", label: "Build & deploy", icon: ScrollText },
  { key: "env", label: "Environment variables", icon: KeyRound },
  { key: "storage", label: "Persistent storage", icon: HardDrive },
  { key: "networking", label: "Networking", icon: Network },
  { key: "runtime", label: "Runtime & limits", icon: Cpu },
  { key: "metrics", label: "Metrics", icon: Activity },
  { key: "deployments", label: "Deployments", icon: History },
  { key: "logs", label: "Deployment log", icon: FileText },
  { key: "runtimeLogs", label: "Runtime logs", icon: FileText },
  { key: "files", label: "Files", icon: FolderOpen },
  { key: "terminal", label: "Terminal", icon: Terminal },
  { key: "danger", label: "Danger zone", icon: ShieldAlert },
] as const;

export type Section = (typeof SECTIONS)[number]["key"];

export const errorText = (error: unknown) =>
  error instanceof Error ? error.message : String(error);

export function sanitizeName(name: string): string {
  let out = "";
  for (const char of name.trim().toLowerCase()) {
    out += /[a-z0-9_-]/.test(char) ? char : "-";
  }
  out = out.replace(/^-+|-+$/g, "");
  return out || "app";
}

export const containerName = (app: Application) => `meghify-app-${sanitizeName(app.id)}`;
export const networkName = (app: Application) => `meghify-net-${sanitizeName(app.id)}`;

/**
 * Sends the full mutable application record with targeted overrides because
 * `PUT /applications/:id` validates and replaces the resource payload.
 */
export function applicationPayload(app: Application, overrides: Record<string, unknown>) {
  return {
    name: app.name,
    description: app.description,
    gitRepository: app.gitRepository,
    gitBranch: app.gitBranch,
    buildPack: app.buildPack,
    dockerfile: app.dockerfile,
    baseDirectory: app.baseDirectory,
    port: app.port,
    healthCheck: app.healthCheck,
    nodeId: app.nodeId,
    autoDeploy: app.autoDeploy,
    portMappings: app.portMappings,
    redirectHttps: app.redirectHttps,
    cpuLimit: app.cpuLimit,
    memoryLimit: app.memoryLimit,
    cpuShares: app.cpuShares,
    cpusetCpus: app.cpusetCpus,
    memoryReservationBytes: app.memoryReservationBytes,
    memorySwapBytes: app.memorySwapBytes,
    swappiness: app.swappiness,
    resourceGuardEnabled: app.resourceGuardEnabled,
    resourceGuardCpuAction: app.resourceGuardCpuAction,
    resourceGuardMemoryAction: app.resourceGuardMemoryAction,
    resourceGuardCpuPercent: app.resourceGuardCpuPercent,
    resourceGuardMemoryPercent: app.resourceGuardMemoryPercent,
    preDeployCommand: app.preDeployCommand,
    postDeployCommand: app.postDeployCommand,
    installCommand: app.installCommand,
    buildCommand: app.buildCommand,
    startCommand: app.startCommand,
    ...overrides,
  };
}
