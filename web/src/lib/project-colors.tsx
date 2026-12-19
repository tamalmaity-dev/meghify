import { Check } from "lucide-react";
import { cn } from "@/lib/utils";

export interface ProjectAccent {
  key: string;
  label: string;
  swatch: string;
  badge: string;
  bar: string;
  card: string;
}

export const PROJECT_ACCENTS: readonly ProjectAccent[] = [
  {
    key: "violet",
    label: "Violet",
    swatch: "bg-violet-500",
    badge: "bg-violet-500/18 text-violet-600 dark:text-violet-300 border-violet-500/30",
    bar: "from-violet-500 to-purple-500",
    card: "border-violet-500/20 bg-gradient-to-br from-violet-500/[0.06] via-base to-base hover:border-violet-500/45",
  },
  {
    key: "sky",
    label: "Sky",
    swatch: "bg-sky-500",
    badge: "bg-sky-500/18 text-sky-600 dark:text-sky-300 border-sky-500/30",
    bar: "from-sky-500 to-blue-500",
    card: "border-sky-500/20 bg-gradient-to-br from-sky-500/[0.06] via-base to-base hover:border-sky-500/45",
  },
  {
    key: "emerald",
    label: "Emerald",
    swatch: "bg-emerald-500",
    badge: "bg-emerald-500/18 text-emerald-600 dark:text-emerald-300 border-emerald-500/30",
    bar: "from-emerald-500 to-teal-500",
    card: "border-emerald-500/20 bg-gradient-to-br from-emerald-500/[0.06] via-base to-base hover:border-emerald-500/45",
  },
  {
    key: "amber",
    label: "Amber",
    swatch: "bg-amber-500",
    badge: "bg-amber-500/18 text-amber-600 dark:text-amber-300 border-amber-500/30",
    bar: "from-amber-500 to-orange-500",
    card: "border-amber-500/20 bg-gradient-to-br from-amber-500/[0.06] via-base to-base hover:border-amber-500/45",
  },
  {
    key: "rose",
    label: "Rose",
    swatch: "bg-rose-500",
    badge: "bg-rose-500/18 text-rose-600 dark:text-rose-300 border-rose-500/30",
    bar: "from-rose-500 to-pink-500",
    card: "border-rose-500/20 bg-gradient-to-br from-rose-500/[0.06] via-base to-base hover:border-rose-500/45",
  },
  {
    key: "cyan",
    label: "Cyan",
    swatch: "bg-cyan-500",
    badge: "bg-cyan-500/18 text-cyan-600 dark:text-cyan-300 border-cyan-500/30",
    bar: "from-cyan-500 to-sky-500",
    card: "border-cyan-500/20 bg-gradient-to-br from-cyan-500/[0.06] via-base to-base hover:border-cyan-500/45",
  },
  {
    key: "indigo",
    label: "Indigo",
    swatch: "bg-indigo-500",
    badge: "bg-indigo-500/18 text-indigo-600 dark:text-indigo-300 border-indigo-500/30",
    bar: "from-indigo-500 to-violet-500",
    card: "border-indigo-500/20 bg-gradient-to-br from-indigo-500/[0.06] via-base to-base hover:border-indigo-500/45",
  },
];

const STORAGE_KEY = "meghify.project-colors";

function readColorMap(): Record<string, string> {
  try {
    const raw = window.localStorage.getItem(STORAGE_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw);
    return parsed && typeof parsed === "object" ? (parsed as Record<string, string>) : {};
  } catch {
    return {};
  }
}

export function setProjectColor(projectId: string, colorKey: string) {
  try {
    const next = { ...readColorMap(), [projectId]: colorKey };
    window.localStorage.setItem(STORAGE_KEY, JSON.stringify(next));
  } catch {
    // Ignore storage quota errors.
  }
}

export function defaultProjectColorKey(name: string): string {
  let hash = 0;
  for (let i = 0; i < name.length; i += 1) {
    hash = (hash * 31 + name.charCodeAt(i)) >>> 0;
  }
  return PROJECT_ACCENTS[hash % PROJECT_ACCENTS.length].key;
}

export function getProjectColorKey(projectId: string, name: string): string {
  const stored = readColorMap()[projectId];
  if (stored && PROJECT_ACCENTS.some((a) => a.key === stored)) {
    return stored;
  }
  return defaultProjectColorKey(name);
}

export function getProjectAccent(projectId: string, name: string): ProjectAccent {
  const key = getProjectColorKey(projectId, name);
  return PROJECT_ACCENTS.find((a) => a.key === key) ?? PROJECT_ACCENTS[0];
}

export function ProjectColorPicker({
  value,
  onChange,
}: {
  value: string;
  onChange: (key: string) => void;
}) {
  return (
    <div className="flex flex-wrap items-center gap-2 pt-0.5" role="radiogroup" aria-label="Project color">
      {PROJECT_ACCENTS.map((accent) => {
        const selected = value === accent.key;
        return (
          <button
            key={accent.key}
            type="button"
            role="radio"
            aria-checked={selected}
            aria-label={accent.label}
            title={accent.label}
            onClick={() => onChange(accent.key)}
            className={cn(
              "flex h-7 w-7 cursor-pointer items-center justify-center rounded-full text-white transition-transform",
              accent.swatch,
              selected
                ? "scale-110 ring-2 ring-ink ring-offset-2 ring-offset-base"
                : "opacity-80 hover:scale-105 hover:opacity-100",
            )}
          >
            {selected && <Check className="h-3.5 w-3.5 stroke-[2.5]" />}
          </button>
        );
      })}
    </div>
  );
}
