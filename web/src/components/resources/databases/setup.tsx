import { useEffect, useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  ArrowRight,
  Check,
  CircleAlert,
  Container,
  Database,
  HardDrive,
  Loader2,
  Server,
  ShieldCheck,
} from "lucide-react";
import { BrandMark, ThemeToggle } from "@/components/app-shell";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input, Label } from "@/components/ui/input";
import { api, ApiError } from "@/lib/api";
import type {
  SetupCompleteResult,
  SetupStatus,
  SetupTestResult,
  Session,
} from "@/lib/types";
import { cn } from "@/lib/utils";

type Driver = "postgres" | "sqlite";
type PostgresMode = "local" | "external";
type BusyAction = "test" | "complete" | null;
type Phase = "choosing" | "starting";

/**
 * First-run database chooser. PostgreSQL is preselected because it is the
 * production default; SQLite stays available for single-server installs and
 * quick trials. Once the choice is submitted the panel starts its full API
 * against that database and the page waits for the transition before opening
 * the usual first-admin bootstrap screen.
 */
export function DatabaseSetupPage() {
  const status = useQuery({
    queryKey: ["setup-status"],
    queryFn: () => api.get<SetupStatus>("/setup/status"),
    retry: false,
    staleTime: 0,
  });

  const [driver, setDriver] = useState<Driver>("postgres");
  const [mode, setMode] = useState<PostgresMode>("local");
  const [dsn, setDsn] = useState("");
  const [busy, setBusy] = useState<BusyAction>(null);
  const [phase, setPhase] = useState<Phase>("choosing");
  const [error, setError] = useState("");
  const [testResult, setTestResult] = useState("");
  const [testError, setTestError] = useState("");

  const dockerAvailable = status.data?.localPostgresAvailable === true;
  const localReason = status.data?.localPostgresReason;

  useEffect(() => {
    if (status.data && !status.data.localPostgresAvailable) {
      setMode("external");
    }
  }, [status.data]);

  const selectDriver = (next: Driver) => {
    if (busy || phase === "starting") return;
    setDriver(next);
    setError("");
    setTestError("");
    setTestResult("");
  };

  const selectMode = (next: PostgresMode) => {
    if (busy || phase === "starting") return;
    setMode(next);
    setError("");
    setTestError("");
    setTestResult("");
  };

  const waitForPanel = async () => {
    setPhase("starting");
    for (let attempt = 0; attempt < 100; attempt += 1) {
      try {
        const session = await api.get<Session>("/auth/session");
        // The setup server always answers needsSetup:true. The full panel
        // omits it (or returns false) and includes the authenticated flag.
        if (session.needsSetup !== true && typeof session.authenticated === "boolean") {
          window.location.assign("/login");
          return;
        }
      } catch {
        // The listener is briefly gone while the setup server hands off to the
        // full panel. Keep polling through the restart window.
      }
      await new Promise((resolve) => window.setTimeout(resolve, 600));
    }
    setError("Meghify did not come back in time. Refresh this page in a moment.");
    setPhase("choosing");
  };

  const finish = async (body: Record<string, unknown>) => {
    setBusy("complete");
    setError("");
    setTestError("");
    try {
      await api.post<SetupCompleteResult>("/setup/complete", body);
      await waitForPanel();
    } catch (err) {
      // 409 means another tab (or an earlier request) already started this
      // setup. Wait for the panel instead of showing a dead end.
      if (err instanceof ApiError && err.status === 409) {
        await waitForPanel();
        return;
      }
      setError(errorMessage(err, "Could not initialize the database."));
    } finally {
      setBusy(null);
    }
  };

  const testConnection = async () => {
    if (!dsn.trim()) {
      setTestError("Paste a PostgreSQL connection URL first.");
      return;
    }
    setBusy("test");
    setTestError("");
    setTestResult("");
    try {
      const result = await api.post<SetupTestResult>("/setup/test", { dsn: dsn.trim() });
      setTestResult(`Connected successfully — PostgreSQL ${result.version}`);
    } catch (err) {
      setTestError(errorMessage(err, "Connection failed."));
    } finally {
      setBusy(null);
    }
  };

  const submit = async () => {
    if (driver === "sqlite") {
      await finish({ driver: "sqlite" });
      return;
    }
    if (mode === "local") {
      await finish({ driver: "postgres", mode: "local" });
      return;
    }
    if (!dsn.trim()) {
      setError("Paste the PostgreSQL connection URL to continue.");
      return;
    }
    await finish({ driver: "postgres", mode: "external", dsn: dsn.trim() });
  };

  const disabled = busy !== null || phase === "starting";
  const starting = phase === "starting";

  return (
    <div className="relative flex min-h-screen items-center justify-center overflow-hidden bg-app p-4 text-ink">
      <div
        aria-hidden
        className="pointer-events-none absolute -top-40 left-1/2 h-96 w-[52rem] -translate-x-1/2 rounded-full bg-brand/10 blur-3xl"
      />
      <div className="fixed top-4 right-4 z-10">
        <ThemeToggle />
      </div>

      <div className="relative z-10 w-full max-w-3xl py-6">
        <div className="mb-5 flex flex-wrap items-center justify-between gap-3">
          <div className="flex items-center gap-2.5">
            <BrandMark className="h-8 w-8" />
            <div>
              <div className="text-[16px] font-semibold tracking-tight text-ink">Meghify</div>
              <div className="text-[11.5px] text-muted">
                {status.data?.version ? `v${status.data.version}` : "Self-hosted PaaS"}
              </div>
            </div>
          </div>
          <div className="flex items-center gap-2 text-[11px] font-medium text-muted">
            <span className="rounded-full border border-brand/35 bg-brand/10 px-2.5 py-1 text-brand">
              1 · Database
            </span>
            <span className="text-faint">→</span>
            <span className="rounded-full border border-line/70 px-2.5 py-1 text-faint">
              2 · Admin account
            </span>
          </div>
        </div>

        <Card>
          <CardContent className="space-y-5 p-5 sm:p-6">
            <div>
              <h1 className="text-[20px] font-semibold tracking-tight text-ink">
                Choose your database
              </h1>
              <p className="mt-1 max-w-2xl text-[12.5px] leading-relaxed text-muted">
                This stores Meghify's own control-plane data — accounts, projects, deployments,
                jobs and settings. Your applications and managed databases keep using their own
                storage. The choice is saved now and used on every restart.
              </p>
            </div>

            {status.isLoading ? (
              <div className="flex items-center gap-2 rounded-lg border border-line/70 bg-recessed px-4 py-6 text-[12.5px] text-muted">
                <Loader2 className="h-4 w-4 animate-spin" />
                Checking available setup options…
              </div>
            ) : status.isError ? (
              <div className="space-y-3 rounded-lg border border-danger/25 bg-danger/10 px-4 py-4">
                <p className="flex items-center gap-2 text-[12.5px] text-danger">
                  <CircleAlert className="h-4 w-4 shrink-0" />
                  {errorMessage(status.error, "Could not load setup status.")}
                </p>
                <Button size="sm" onClick={() => status.refetch()}>
                  Try again
                </Button>
              </div>
            ) : (
              <>
                <div className="grid gap-3 md:grid-cols-2" role="radiogroup" aria-label="Database engine">
                  <DriverCard
                    selected={driver === "postgres"}
                    disabled={disabled}
                    recommended
                    icon={<Database className="h-4 w-4" />}
                    title="PostgreSQL"
                    subtitle="Recommended for production"
                    points={[
                      "Scales with concurrent users, jobs and deployments",
                      "Separate backup, replication and HA options",
                      "Runs as a managed container here or on your own server",
                    ]}
                    onClick={() => selectDriver("postgres")}
                  />
                  <DriverCard
                    selected={driver === "sqlite"}
                    disabled={disabled}
                    icon={<HardDrive className="h-4 w-4" />}
                    title="SQLite"
                    subtitle="Simple single-server storage"
                    points={[
                      "No extra container or server to manage",
                      "Stored as one local file inside DATA_DIR",
                      "Single writer — best for small teams or testing",
                    ]}
                    onClick={() => selectDriver("sqlite")}
                  />
                </div>

                {driver === "postgres" ? (
                  <PostgresPanel
                    mode={mode}
                    onModeChange={selectMode}
                    dsn={dsn}
                    onDsnChange={(value) => {
                      setDsn(value);
                      setTestError("");
                      setTestResult("");
                    }}
                    dockerAvailable={dockerAvailable}
                    localReason={localReason}
                    image={status.data?.localPostgresImage || "postgres:17-alpine"}
                    volume={status.data?.localPostgresVolume || "meghify-postgres-data"}
                    busy={busy}
                    disabled={disabled}
                    testResult={testResult}
                    testError={testError}
                    onTest={testConnection}
                  />
                ) : (
                  <SqlitePanel sqlitePath={status.data?.sqlitePath || "meghify.db"} />
                )}

                {error && (
                  <div className="flex items-start gap-2 rounded-lg border border-danger/25 bg-danger/10 px-3 py-2.5 text-[12px] leading-relaxed text-danger">
                    <CircleAlert className="mt-0.5 h-4 w-4 shrink-0" />
                    <span className="whitespace-pre-wrap break-words">{error}</span>
                  </div>
                )}

                {starting && (
                  <div className="flex items-center gap-2.5 rounded-lg border border-brand/30 bg-brand/10 px-3 py-2.5 text-[12.5px] text-brand">
                    <Loader2 className="h-4 w-4 animate-spin" />
                    Starting Meghify with the selected database. This page will continue
                    automatically…
                  </div>
                )}

                <div className="flex flex-wrap items-center justify-between gap-3 border-t border-line/50 pt-4">
                  <p className="max-w-md text-[11px] leading-relaxed text-faint">
                    {driver === "sqlite"
                      ? "You can revisit this later by editing database.json and restoring a backup of the chosen store."
                      : "Connection details are saved in DATA_DIR/database.json with owner-only permissions."}
                  </p>
                  <Button
                    variant="primary"
                    className="min-w-44"
                    disabled={
                      disabled ||
                      status.isError ||
                      (driver === "postgres" && mode === "local" && !dockerAvailable) ||
                      (driver === "postgres" && mode === "external" && !dsn.trim())
                    }
                    onClick={submit}
                  >
                    {submitLabel(driver, mode, busy, starting)}
                    {disabled ? (
                      <Loader2 className="h-3.5 w-3.5 animate-spin" />
                    ) : (
                      <ArrowRight className="h-3.5 w-3.5" />
                    )}
                  </Button>
                </div>
              </>
            )}
          </CardContent>
        </Card>

        <p className="mt-4 text-center text-[11px] leading-relaxed text-faint">
          PostgreSQL is recommended for production. SQLite keeps the panel self-contained for
          small single-server installs.
        </p>
      </div>
    </div>
  );
}

function DriverCard({
  selected,
  disabled,
  recommended,
  icon,
  title,
  subtitle,
  points,
  onClick,
}: {
  selected: boolean;
  disabled: boolean;
  recommended?: boolean;
  icon: ReactNode;
  title: string;
  subtitle: string;
  points: string[];
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      role="radio"
      aria-checked={selected}
      disabled={disabled}
      onClick={onClick}
      className={cn(
        "group relative rounded-xl border p-4 text-left transition-colors",
        "disabled:cursor-not-allowed disabled:opacity-60",
        selected
          ? "border-brand bg-brand/8 ring-2 ring-brand/20"
          : "border-line/80 bg-recessed/45 hover:border-line hover:bg-recessed",
      )}
    >
      <div className="flex items-start gap-3">
        <span
          className={cn(
            "mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-lg border",
            selected
              ? "border-brand/40 bg-brand/15 text-brand"
              : "border-line/70 bg-base text-muted",
          )}
        >
          {icon}
        </span>
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-[14px] font-semibold tracking-tight text-ink">{title}</span>
            {recommended && (
              <span className="inline-flex items-center gap-1 rounded-full border border-ok/30 bg-ok/10 px-2 py-0.5 text-[10px] font-semibold uppercase tracking-wide text-ok">
                <ShieldCheck className="h-3 w-3" />
                Recommended
              </span>
            )}
          </div>
          <div className="mt-0.5 text-[11.5px] text-muted">{subtitle}</div>
          <ul className="mt-2.5 space-y-1.5">
            {points.map((point) => (
              <li key={point} className="flex items-start gap-1.5 text-[11.5px] leading-snug text-muted">
                <Check className="mt-0.5 h-3 w-3 shrink-0 text-ok" />
                <span>{point}</span>
              </li>
            ))}
          </ul>
        </div>
        <span
          className={cn(
            "mt-1 flex h-4.5 w-4.5 shrink-0 items-center justify-center rounded-full border",
            selected ? "border-brand bg-brand text-white" : "border-line bg-base",
          )}
        >
          {selected && <Check className="h-3 w-3" strokeWidth={3} />}
        </span>
      </div>
    </button>
  );
}

function PostgresPanel({
  mode,
  onModeChange,
  dsn,
  onDsnChange,
  dockerAvailable,
  localReason,
  image,
  volume,
  busy,
  disabled,
  testResult,
  testError,
  onTest,
}: {
  mode: PostgresMode;
  onModeChange: (mode: PostgresMode) => void;
  dsn: string;
  onDsnChange: (value: string) => void;
  dockerAvailable: boolean;
  localReason?: string;
  image: string;
  volume: string;
  busy: BusyAction;
  disabled: boolean;
  testResult: string;
  testError: string;
  onTest: () => void;
}) {
  return (
    <div className="space-y-3 rounded-xl border border-line/70 bg-recessed/35 p-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="text-[12.5px] font-medium text-ink">How should PostgreSQL run?</div>
        <div className="inline-flex rounded-lg border border-line/80 bg-base p-0.5">
          <ModeButton
            active={mode === "local"}
            disabled={disabled || !dockerAvailable}
            icon={<Container className="h-3.5 w-3.5" />}
            label="Install local"
            onClick={() => onModeChange("local")}
          />
          <ModeButton
            active={mode === "external"}
            disabled={disabled}
            icon={<Server className="h-3.5 w-3.5" />}
            label="Connect existing"
            onClick={() => onModeChange("external")}
          />
        </div>
      </div>

      {mode === "local" ? (
        <div className="space-y-2.5 text-[12px] leading-relaxed text-muted">
          <p>
            Meghify will pull <span className="font-mono text-ink">{image}</span>, create a
            dedicated container and persistent volume{" "}
            <span className="font-mono text-ink">{volume}</span>, generate a strong password, run
            the schema migrations and keep it running with restart unless stopped.
          </p>
          <div className="grid gap-2 sm:grid-cols-2">
            <InfoBullet>Published only on host loopback (127.0.0.1)</InfoBullet>
            <InfoBullet>Generated 32-character password</InfoBullet>
            <InfoBullet>Data survives panel updates and restarts</InfoBullet>
            <InfoBullet>First install pulls the image (may take a minute)</InfoBullet>
          </div>
          {!dockerAvailable && (
            <div className="flex items-start gap-2 rounded-lg border border-warn/30 bg-warn/10 px-3 py-2 text-[11.5px] text-warn">
              <CircleAlert className="mt-0.5 h-3.5 w-3.5 shrink-0" />
              <span>
                Local PostgreSQL is unavailable: {localReason || "the Docker engine is not reachable"}.
                Use “Connect existing” with a PostgreSQL URL instead.
              </span>
            </div>
          )}
          <p className="text-[11px] text-faint">
            For strict network isolation, high availability or managed backups, connect an
            external PostgreSQL server instead.
          </p>
        </div>
      ) : (
        <div className="space-y-2.5">
          <div>
            <Label htmlFor="setup-pg-dsn">PostgreSQL connection URL</Label>
            <Input
              id="setup-pg-dsn"
              value={dsn}
              disabled={disabled}
              onChange={(event) => onDsnChange(event.target.value)}
              placeholder="postgres://user:password@db.example.com:5432/meghify?sslmode=require"
              className="h-9 font-mono text-[12px]"
              autoComplete="off"
              spellCheck={false}
            />
            <p className="mt-1.5 text-[11px] leading-relaxed text-faint">
              Use an empty database (or one reserved for Meghify) and an account allowed to create
              tables and indexes. SSL mode <span className="font-mono">require</span> or{" "}
              <span className="font-mono">verify-full</span> is strongly recommended for remote
              servers.
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <Button
              size="sm"
              disabled={disabled || !dsn.trim()}
              onClick={onTest}
            >
              {busy === "test" && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
              Test connection
            </Button>
            {testResult && (
              <span className="flex items-center gap-1.5 text-[11.5px] text-ok">
                <Check className="h-3.5 w-3.5" />
                {testResult}
              </span>
            )}
            {testError && (
              <span className="flex items-center gap-1.5 text-[11.5px] text-danger">
                <CircleAlert className="h-3.5 w-3.5 shrink-0" />
                <span className="break-words">{testError}</span>
              </span>
            )}
          </div>
        </div>
      )}
    </div>
  );
}

function ModeButton({
  active,
  disabled,
  icon,
  label,
  onClick,
}: {
  active: boolean;
  disabled: boolean;
  icon: ReactNode;
  label: string;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      disabled={disabled}
      onClick={onClick}
      className={cn(
        "inline-flex h-7 items-center gap-1.5 rounded-md px-2.5 text-[11.5px] font-medium transition-colors",
        "disabled:cursor-not-allowed disabled:opacity-45",
        active
          ? "bg-brand/15 text-brand"
          : "text-muted hover:bg-recessed hover:text-ink",
      )}
    >
      {icon}
      {label}
    </button>
  );
}

function InfoBullet({ children }: { children: ReactNode }) {
  return (
    <div className="flex items-start gap-1.5 text-[11.5px] leading-snug text-muted">
      <Check className="mt-0.5 h-3 w-3 shrink-0 text-ok" />
      <span>{children}</span>
    </div>
  );
}

function SqlitePanel({ sqlitePath }: { sqlitePath: string }) {
  return (
    <div className="space-y-2.5 rounded-xl border border-line/70 bg-recessed/35 p-4 text-[12px] leading-relaxed text-muted">
      <p>
        Meghify will create a local SQLite database with WAL mode and foreign keys enabled. No
        container, server or extra configuration is required.
      </p>
      <div className="rounded-lg border border-line/70 bg-base px-3 py-2 font-mono text-[11.5px] text-ink">
        {sqlitePath}
      </div>
      <div className="flex items-start gap-2 rounded-lg border border-warn/30 bg-warn/10 px-3 py-2 text-[11.5px] text-warn">
        <CircleAlert className="mt-0.5 h-3.5 w-3.5 shrink-0" />
        <span>
          SQLite allows one writer at a time and works on a single panel server only. Choose
          PostgreSQL if this instance will serve a team, heavy deployments or production
          workloads.
        </span>
      </div>
    </div>
  );
}

function submitLabel(
  driver: Driver,
  mode: PostgresMode,
  busy: BusyAction,
  starting: boolean,
): string {
  if (starting) return "Starting Meghify";
  if (driver === "sqlite") {
    return busy === "complete" ? "Creating database…" : "Use SQLite & continue";
  }
  if (mode === "local") {
    return busy === "complete" ? "Installing PostgreSQL…" : "Install PostgreSQL & continue";
  }
  return busy === "complete" ? "Initializing database…" : "Use PostgreSQL & continue";
}

function errorMessage(err: unknown, fallback: string): string {
  if (err instanceof ApiError) return err.message;
  if (err instanceof Error && err.message) return err.message;
  return fallback;
}
