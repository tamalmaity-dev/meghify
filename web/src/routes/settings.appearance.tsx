import { Monitor, Moon, Sun } from "lucide-react";
import { createFileRoute } from "@tanstack/react-router";
import { useTheme, type ThemePreference } from "@/lib/theme";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { cn } from "@/lib/utils";

const THEME_OPTIONS: {
  value: ThemePreference;
  label: string;
  description: string;
  icon: typeof Sun;
}[] = [
  { value: "light", label: "Light", description: "Crisp bright surfaces", icon: Sun },
  { value: "dark", label: "Dark", description: "Low-glare dark surfaces", icon: Moon },
  { value: "system", label: "System", description: "Match OS preference", icon: Monitor },
];

function AppearancePage() {
  const { theme, setTheme } = useTheme();
  return (
    <Card>
      <CardHeader>
        <CardTitle>Appearance</CardTitle>
        <span className="text-[11px] text-faint">Stored per browser</span>
      </CardHeader>
      <CardContent>
        <div className="grid gap-2.5 sm:grid-cols-3">
          {THEME_OPTIONS.map((option) => {
            const Icon = option.icon;
            const active = theme === option.value;
            return (
              <button
                key={option.value}
                type="button"
                onClick={() => setTheme(option.value)}
                className={cn(
                  "flex items-center gap-3 rounded-lg border p-3 text-left transition-colors cursor-pointer",
                  active
                    ? "border-brand bg-brand/8 text-ink"
                    : "border-line/70 bg-recessed/50 text-muted hover:border-line hover:bg-recessed hover:text-ink",
                )}
              >
                <span
                  className={cn(
                    "flex h-8 w-8 shrink-0 items-center justify-center rounded-lg border",
                    active
                      ? "border-brand/30 bg-brand/15 text-brand"
                      : "border-line/60 bg-base text-muted",
                  )}
                >
                  <Icon className="h-4 w-4" />
                </span>
                <div className="min-w-0">
                  <div className="text-[12.5px] font-semibold text-ink">{option.label}</div>
                  <div className="text-[11px] text-faint">{option.description}</div>
                </div>
              </button>
            );
          })}
        </div>
      </CardContent>
    </Card>
  );
}

export const Route = createFileRoute("/settings/appearance")({
  component: AppearancePage,
});
