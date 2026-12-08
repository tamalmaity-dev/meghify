import { useEffect, useState } from "react";
import {
  ArrowUpCircle,
  Copy,
  KeyRound,
  Monitor,
  Moon,
  Palette,
  Server,
  ShieldCheck,
  Sun,
  User,
} from "lucide-react";
import { toast } from "sonner";
import { api } from "@/lib/api";
import { useTheme, type ThemePreference } from "@/lib/theme";
import { PageHeader } from "@/components/app-shell";
import { UpdateCard } from "@/components/update-card";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import { Input, Label } from "@/components/ui/input";
import {
  useChangePassword,
  useSession,
  useTotpConfirm,
  useTotpDisable,
  useTotpEnroll,
} from "@/lib/session";
import { cn } from "@/lib/utils";
import { useUpdateCheck } from "@/lib/update";
import { createFileRoute } from "@tanstack/react-router";

async function copyText(value: string, label: string) {
  try {
    await navigator.clipboard.writeText(value);
    toast.success(`${label} copied`);
  } catch {
    toast.error("Clipboard is unavailable. Select the value and copy it manually.");
  }
}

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

const SETTINGS_SECTIONS = [
  { id: "appearance", label: "Appearance", icon: Palette },
  { id: "account", label: "Account", icon: User },
  { id: "panel", label: "Panel", icon: Server },
  { id: "update", label: "Updates", icon: ArrowUpCircle },
  { id: "security", label: "Security", icon: ShieldCheck },
  { id: "api", label: "API access", icon: KeyRound },
] as const;

type SettingsSectionId = (typeof SETTINGS_SECTIONS)[number]["id"];

function SettingsNav({
  active,
  onSelect,
  updateAvailable,
  variant,
}: {
  active: SettingsSectionId;
  onSelect: (id: SettingsSectionId) => void;
  updateAvailable: boolean;
  variant: "desktop" | "mobile";
}) {
  const buttons = SETTINGS_SECTIONS.map((section) => {
    const Icon = section.icon;
    const isActive = active === section.id;
    const showDot = section.id === "update" && updateAvailable;
    return (
      <button
        key={section.id}
        type="button"
        onClick={() => onSelect(section.id)}
        aria-current={isActive ? "true" : undefined}
        className={
          variant === "desktop"
            ? cn(
                "flex w-full items-center gap-2.5 rounded-lg px-2.5 py-2 text-left text-[12.5px] transition-colors cursor-pointer",
                isActive
                  ? "bg-brand/12 font-medium text-brand"
                  : "text-muted hover:bg-recessed hover:text-ink",
              )
            : cn(
                "flex shrink-0 items-center gap-1.5 rounded-full border px-3 py-1.5 text-[12px] transition-colors cursor-pointer",
                isActive
                  ? "border-brand bg-brand/12 font-medium text-brand"
                  : "border-line/70 bg-base text-muted hover:text-ink",
              )
        }
      >
        <Icon className="h-4 w-4 shrink-0" />
        {section.label}
        {showDot && (
          <span
            className="ml-auto h-1.5 w-1.5 shrink-0 rounded-full bg-brand"
            title="A new version is available"
          />
        )}
      </button>
    );
  });

  if (variant === "mobile") {
    return (
      <div className="mb-3 flex gap-1.5 overflow-x-auto pb-1 md:hidden" aria-label="Settings sections">
        {buttons}
      </div>
    );
  }
  return (
    <aside className="sticky top-4 hidden w-52 shrink-0 md:block" aria-label="Settings sections">
      <div className="space-y-0.5 rounded-xl border border-line/70 bg-surface p-2">{buttons}</div>
    </aside>
  );
}

export function SettingsPage() {
  const { user, version } = useSession();
  const { theme, setTheme } = useTheme();
  const changePassword = useChangePassword();
  const enroll = useTotpEnroll();
  const confirmTotp = useTotpConfirm();
  const disableTotp = useTotpDisable();

  const [current, setCurrent] = useState("");
  const [next, setNext] = useState("");
  const [confirm, setConfirm] = useState("");

  const [totpUri, setTotpUri] = useState("");
  const [totpSecret, setTotpSecret] = useState("");
  const [totpCode, setTotpCode] = useState("");
  const [disablePassword, setDisablePassword] = useState("");

  const [issuedToken, setIssuedToken] = useState("");

  const [activeSection, setActiveSection] = useState<SettingsSectionId>("appearance");
  const updateCheck = useUpdateCheck();
  const updateAvailable = updateCheck.data?.available === true;

  // Scroll-spy + deep links: opening /settings#update (e.g. from the
  // dashboard banner) lands on that section; scrolling moves the highlight.
  useEffect(() => {
    const ids = SETTINGS_SECTIONS.map((section) => section.id);
    const hash = window.location.hash.replace("#", "");
    if ((ids as readonly string[]).includes(hash)) {
      setActiveSection(hash as SettingsSectionId);
      requestAnimationFrame(() =>
        document.getElementById(hash)?.scrollIntoView({ behavior: "smooth", block: "start" }),
      );
    }
    const observer = new IntersectionObserver(
      (entries) => {
        for (const entry of entries) {
          if (entry.isIntersecting) {
            setActiveSection(entry.target.id as SettingsSectionId);
          }
        }
      },
      { rootMargin: "-25% 0px -65% 0px" },
    );
    for (const id of ids) {
      const el = document.getElementById(id);
      if (el) observer.observe(el);
    }
    return () => observer.disconnect();
  }, []);

  const selectSection = (id: SettingsSectionId) => {
    setActiveSection(id);
    document.getElementById(id)?.scrollIntoView({ behavior: "smooth", block: "start" });
    window.history.replaceState(null, "", `#${id}`);
  };

  const submit = () => {
    if (next !== confirm) {
      toast.error("New passwords do not match");
      return;
    }
    changePassword.mutate(
      { currentPassword: current, newPassword: next },
      {
        onSuccess: () => {
          toast.success("Password updated. Other sessions were signed out.");
          setCurrent("");
          setNext("");
          setConfirm("");
        },
        onError: (error) => toast.error(error.message),
      },
    );
  };

  const startEnrollment = () => {
    enroll.mutate(undefined, {
      onSuccess: (data) => {
        setTotpUri(data.uri);
        setTotpSecret(data.secret);
        setTotpCode("");
      },
      onError: (error) => toast.error(error.message),
    });
  };

  const confirmEnrollment = () => {
    confirmTotp.mutate(totpCode.trim(), {
      onSuccess: () => {
        toast.success("Two-factor authentication enabled");
        setTotpUri("");
        setTotpSecret("");
        setTotpCode("");
      },
      onError: (error) => toast.error(error.message),
    });
  };

  const disable = () => {
    disableTotp.mutate(disablePassword, {
      onSuccess: () => {
        toast.success("Two-factor authentication disabled");
        setDisablePassword("");
      },
      onError: (error) => toast.error(error.message),
    });
  };

  const createToken = async () => {
    try {
      const result = await api.post<{ token: string }>("/tokens", {
        name: "pipeline",
        scopes: ["read", "write", "deploy"],
      });
      setIssuedToken(result.token);
      await copyText(result.token, "Token");
    } catch (error) {
      toast.error(error instanceof Error ? error.message : "Could not create token");
    }
  };

  return (
    <>
      <PageHeader title="Settings" description="Instance, appearance, and account configuration." />

      <SettingsNav
        variant="mobile"
        active={activeSection}
        onSelect={selectSection}
        updateAvailable={updateAvailable}
      />

      <div className="flex items-start gap-5">
        <SettingsNav
          variant="desktop"
          active={activeSection}
          onSelect={selectSection}
          updateAvailable={updateAvailable}
        />

        <div className="min-w-0 flex-1">
          <div className="space-y-3">
      <section id="appearance" className="scroll-mt-4">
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
      </section>

      <section id="account" className="scroll-mt-4">
        <Card>
          <CardHeader>
            <CardTitle>Account</CardTitle>
          </CardHeader>
          <CardContent className="space-y-2 text-[12px]">
            <div className="flex items-baseline justify-between gap-4">
              <span className="text-muted">Email</span>
              <span className="font-mono text-ink">{user?.email}</span>
            </div>
            <div className="flex items-baseline justify-between gap-4">
              <span className="text-muted">Role</span>
              <span className="font-mono text-ink">{user?.role}</span>
            </div>
            <div className="flex items-baseline justify-between gap-4">
              <span className="text-muted">Two-factor</span>
              <span className="font-mono text-ink">{user?.totpEnabled ? "enabled" : "off"}</span>
            </div>
          </CardContent>
        </Card>

      </section>

      <section id="panel" className="scroll-mt-4">
        <Card>
          <CardHeader>
            <CardTitle>Panel</CardTitle>
          </CardHeader>
          <CardContent className="space-y-2 text-[12px]">
            <div className="flex items-baseline justify-between gap-4">
              <span className="text-muted">Version</span>
              <span className="font-mono text-ink">{version ?? "dev"}</span>
            </div>
            <div className="flex items-baseline justify-between gap-4">
              <span className="text-muted">Database</span>
              <span className="font-mono text-ink">SQLite (WAL)</span>
            </div>
            <div className="flex items-baseline justify-between gap-4">
              <span className="text-muted">Queue</span>
              <span className="font-mono text-ink">database backed</span>
            </div>
            <p className="pt-1 text-[11px] text-faint">
              Settings are read from environment variables at boot. AUTH_SECRET, DB_DSN,
              DATA_DIR and DOCKER_HOST drive behaviour.
            </p>
          </CardContent>
        </Card>

      </section>

      <section id="update" className="scroll-mt-4">
        <UpdateCard currentVersion={version} canUpdate={user?.role === "admin"} />
      </section>

      <section id="security" className="scroll-mt-4 space-y-3">

        <Card>
          <CardHeader>
            <CardTitle>Two-factor authentication</CardTitle>
          </CardHeader>
          <CardContent className="space-y-3">
            {user?.totpEnabled ? (
              <>
                <div className="flex items-center gap-2 rounded-lg border border-ok/25 bg-ok/10 px-3 py-2 text-[12px] font-medium text-ok">
                  <ShieldCheck className="h-4 w-4" />
                  TOTP is protecting this account.
                </div>
                <div>
                  <Label htmlFor="disable-totp-password">Confirm your password</Label>
                  <Input
                    id="disable-totp-password"
                    type="password"
                    value={disablePassword}
                    onChange={(event) => setDisablePassword(event.target.value)}
                  />
                </div>
                <Button
                  variant="danger"
                  disabled={!disablePassword || disableTotp.isPending}
                  onClick={disable}
                >
                  Disable two-factor authentication
                </Button>
              </>
            ) : totpSecret ? (
              <>
                <p className="text-[11.5px] text-muted">
                  Add this account to your authenticator app, then enter the six-digit code.
                  The secret is shown only while you finish enrolment.
                </p>
                <div>
                  <Label>Secret</Label>
                  <div className="flex gap-2">
                    <Input readOnly value={totpSecret} className="font-mono" />
                    <Button
                      variant="neutral"
                      onClick={() => copyText(totpSecret, "Secret")}
                      title="Copy secret"
                    >
                      <Copy className="h-4 w-4" />
                    </Button>
                  </div>
                </div>
                <div>
                  <Label>otpauth URI</Label>
                  <Input readOnly value={totpUri} className="font-mono text-[11px]" />
                </div>
                <div>
                  <Label htmlFor="totp-code">Verification code</Label>
                  <Input
                    id="totp-code"
                    inputMode="numeric"
                    autoComplete="one-time-code"
                    maxLength={6}
                    value={totpCode}
                    onChange={(event) => setTotpCode(event.target.value.replace(/\D/g, ""))}
                  />
                </div>
                <div className="flex gap-2">
                  <Button
                    variant="primary"
                    disabled={totpCode.length !== 6 || confirmTotp.isPending}
                    onClick={confirmEnrollment}
                  >
                    Enable two-factor
                  </Button>
                  <Button
                    variant="neutral"
                    onClick={() => {
                      setTotpSecret("");
                      setTotpUri("");
                      setTotpCode("");
                    }}
                  >
                    Cancel
                  </Button>
                </div>
              </>
            ) : (
              <>
                <p className="text-[11.5px] text-muted">
                  Require a code from an authenticator app in addition to your password.
                </p>
                <Button
                  variant="neutral"
                  disabled={enroll.isPending}
                  onClick={startEnrollment}
                >
                  <KeyRound className="h-4 w-4" />
                  Set up two-factor authentication
                </Button>
              </>
            )}
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle>Change password</CardTitle>
          </CardHeader>
          <CardContent className="space-y-3">
            <div>
              <Label htmlFor="current-password">Current password</Label>
              <Input
                id="current-password"
                type="password"
                value={current}
                onChange={(event) => setCurrent(event.target.value)}
              />
            </div>
            <div>
              <Label htmlFor="new-password">New password</Label>
              <Input
                id="new-password"
                type="password"
                value={next}
                onChange={(event) => setNext(event.target.value)}
              />
            </div>
            <div>
              <Label htmlFor="confirm-password">Confirm new password</Label>
              <Input
                id="confirm-password"
                type="password"
                value={confirm}
                onChange={(event) => setConfirm(event.target.value)}
              />
            </div>
            <Button
              variant="primary"
              disabled={!current || !next || changePassword.isPending}
              onClick={submit}
            >
              Update password
            </Button>
          </CardContent>
        </Card>

      </section>

      <section id="api" className="scroll-mt-4">
        <Card>
          <CardHeader>
            <CardTitle>API access</CardTitle>
          </CardHeader>
          <CardContent className="space-y-3">
            <p className="text-[11.5px] text-muted">
              Issue a scoped token to automate deployments from a pipeline. Tokens are shown
              once and stored only as a hash.
            </p>
            <Button variant="neutral" onClick={createToken}>
              <Copy className="h-4 w-4" />
              Create token
            </Button>
            {issuedToken && (
              <div>
                <Label>New token (copy it now)</Label>
                <div className="flex gap-2">
                  <Input readOnly value={issuedToken} className="font-mono" />
                  <Button
                    variant="neutral"
                    onClick={() => copyText(issuedToken, "Token")}
                    title="Copy token"
                  >
                    <Copy className="h-4 w-4" />
                  </Button>
                </div>
              </div>
            )}
          </CardContent>
        </Card>
      </section>
          </div>
        </div>
      </div>
    </>
  );
}

export const Route = createFileRoute("/settings")({
  component: SettingsPage,
});
