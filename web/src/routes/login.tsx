import { useEffect, useState } from "react";
import { useNavigate } from "@tanstack/react-router";
import { ArrowLeft, CheckCircle2, Copy, Eye, EyeOff, KeyRound, Mail, Terminal } from "lucide-react";
import { toast } from "sonner";
import { api, ApiError } from "@/lib/api";
import { copyToClipboard } from "@/lib/utils";
import { BrandMark, ThemeToggle } from "@/components/app-shell";
import { DatabaseSetupPage } from "@/components/resources/databases/setup";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input, Label } from "@/components/ui/input";
import { useBootstrap, useLogin, useSession } from "@/lib/session";
import { createFileRoute } from "@tanstack/react-router";

type Mode = "login" | "bootstrap" | "forgot" | "reset";

/**
 * One screen for first-run setup, daily sign-in, forgot-password requests,
 * and email-link password resets (`?reset_token=...`).
 */
export function LoginPage() {
  const { version, needsBootstrap, needsSetup } = useSession();
  const navigate = useNavigate();
  const login = useLogin();
  const bootstrap = useBootstrap();

  const [resetToken, setResetToken] = useState(() => {
    try {
      return new URLSearchParams(window.location.search).get("reset_token") ?? "";
    } catch {
      return "";
    }
  });
  const [mode, setMode] = useState<Mode>(() => (resetToken ? "reset" : "login"));
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [confirmPassword, setConfirmPassword] = useState("");
  const [showPassword, setShowPassword] = useState(false);
  const [name, setName] = useState("");
  const [code, setCode] = useState("");
  const [needsCode, setNeedsCode] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [submitting, setSubmitting] = useState(false);

  useEffect(() => {
    if (!resetToken && !needsSetup && needsBootstrap) setMode("bootstrap");
  }, [needsBootstrap, needsSetup, resetToken]);

  const submit = async () => {
    setError("");
    setNotice("");
    setSubmitting(true);
    try {
      if (mode === "forgot") {
        const res = await api.post<{ message?: string }>("/auth/forgot-password", { email });
        setNotice(
          res.message ??
            "If an account exists with that email and email delivery is enabled, a password reset link has been sent.",
        );
        return;
      }
      if (mode === "reset") {
        if (password.length < 8) {
          setError("Password must be at least 8 characters.");
          return;
        }
        if (password !== confirmPassword) {
          setError("Passwords do not match.");
          return;
        }
        await api.post("/auth/reset-password", { token: resetToken, newPassword: password });
        toast.success("Password reset successfully. Sign in with your new password.");
        setResetToken("");
        setPassword("");
        setConfirmPassword("");
        setMode("login");
        window.history.replaceState({}, "", "/login");
        return;
      }
      if (mode === "bootstrap") {
        await bootstrap.mutateAsync({ email, password, name });
      } else {
        await login.mutateAsync({ email, password, code: code || undefined });
      }
      navigate({ to: "/" });
    } catch (err) {
      const message = err instanceof Error ? err.message : String(err);
      if (err instanceof ApiError && err.code === "totp_required") {
        setNeedsCode(true);
        setError("Enter the code from your authenticator app.");
        return;
      }
      if (needsCode) setError(message || "That code was not accepted.");
      else setError(message);
    } finally {
      setSubmitting(false);
    }
  };

  // A fresh install has no database yet; show the first-run database chooser
  // before the admin bootstrap form.
  if (needsSetup) return <DatabaseSetupPage />;

  return (
    <div className="relative flex min-h-screen items-center justify-center overflow-hidden bg-app p-4 text-ink">
      <div
        aria-hidden
        className="pointer-events-none absolute -top-40 left-1/2 h-80 w-[42rem] -translate-x-1/2 rounded-full bg-brand/10 blur-3xl"
      />

      <div className="fixed top-4 right-4 z-10">
        <ThemeToggle />
      </div>

      <div className="relative z-10 w-full max-w-sm">
        <div className="mb-5 flex items-center gap-2.5">
          <BrandMark className="h-8 w-8" />
          <div>
            <div className="text-[16px] font-semibold tracking-tight text-ink">Meghify</div>
            <div className="text-[11.5px] text-muted">
              {version ? `v${version}` : "Self-hosted PaaS"}
            </div>
          </div>
        </div>

        <Card>
          <CardContent className="space-y-4 p-5">
            <div>
              <h1 className="flex items-center gap-2 text-[18px] font-semibold tracking-tight text-ink">
                {mode === "bootstrap" && "Create the first admin"}
                {mode === "login" && "Sign in"}
                {mode === "forgot" && (
                  <>
                    <Mail className="h-4.5 w-4.5 text-brand" />
                    Reset password
                  </>
                )}
                {mode === "reset" && (
                  <>
                    <KeyRound className="h-4.5 w-4.5 text-brand" />
                    Set a new password
                  </>
                )}
              </h1>
              <p className="mt-1 text-[12px] leading-relaxed text-muted">
                {mode === "bootstrap" &&
                  "This instance has no accounts yet. The first user becomes the owner."}
                {mode === "login" && "Use an account with access to this panel."}
                {mode === "forgot" &&
                  "Enter your account email and we will send a reset link if email delivery is enabled."}
                {mode === "reset" &&
                  "Choose a new password. All existing sessions will be signed out."}
              </p>
            </div>

            {mode === "bootstrap" && (
              <div>
                <Label htmlFor="name">Name</Label>
                <Input
                  id="name"
                  value={name}
                  onChange={(event) => setName(event.target.value)}
                  placeholder="Ada Lovelace"
                />
              </div>
            )}

            {(mode === "login" || mode === "bootstrap" || mode === "forgot") && (
              <div>
                <Label htmlFor="email">Email</Label>
                <Input
                  id="email"
                  type="email"
                  value={email}
                  onChange={(event) => setEmail(event.target.value)}
                  placeholder="ada@example.com"
                  autoFocus
                  onKeyDown={(event) => mode === "forgot" && event.key === "Enter" && submit()}
                />
              </div>
            )}

            {(mode === "login" || mode === "bootstrap" || mode === "reset") && (
              <div>
                <div className="mb-1 flex items-center justify-between">
                  <Label htmlFor="password" className="mb-0">
                    {mode === "reset" ? "New password" : "Password"}
                  </Label>
                  {mode === "login" && (
                    <button
                      type="button"
                      className="cursor-pointer text-[11px] font-medium text-brand hover:underline"
                      onClick={() => {
                        setError("");
                        setNotice("");
                        setMode("forgot");
                      }}
                    >
                      Forgot password?
                    </button>
                  )}
                </div>
                <div className="relative">
                  <Input
                    id="password"
                    type={showPassword ? "text" : "password"}
                    value={password}
                    onChange={(event) => setPassword(event.target.value)}
                    placeholder={mode === "reset" ? "At least 8 characters" : undefined}
                    className="pr-9"
                    autoFocus={mode === "reset"}
                    onKeyDown={(event) =>
                      (mode === "login" || mode === "bootstrap") &&
                      event.key === "Enter" &&
                      submit()
                    }
                  />
                  <button
                    type="button"
                    onClick={() => setShowPassword((prev) => !prev)}
                    aria-label={showPassword ? "Hide password" : "Show password"}
                    className="absolute top-1/2 right-2 -translate-y-1/2 cursor-pointer rounded p-1 text-faint transition hover:bg-subtle hover:text-ink"
                  >
                    {showPassword ? <EyeOff className="h-3.5 w-3.5" /> : <Eye className="h-3.5 w-3.5" />}
                  </button>
                </div>
              </div>
            )}

            {mode === "reset" && (
              <div>
                <Label htmlFor="confirm-password">Confirm new password</Label>
                <Input
                  id="confirm-password"
                  type={showPassword ? "text" : "password"}
                  value={confirmPassword}
                  onChange={(event) => setConfirmPassword(event.target.value)}
                  placeholder="Re-enter new password"
                  onKeyDown={(event) => event.key === "Enter" && submit()}
                />
              </div>
            )}

            {mode === "login" && needsCode && (
              <div>
                <Label htmlFor="code">Authenticator code</Label>
                <Input
                  id="code"
                  value={code}
                  onChange={(event) => setCode(event.target.value)}
                  placeholder="000000"
                  className="font-mono tracking-[0.3em]"
                  onKeyDown={(event) => event.key === "Enter" && submit()}
                />
              </div>
            )}

            {mode === "forgot" && (
              <div className="rounded-xl border border-line/70 bg-recessed/55 p-3 text-[11px] leading-relaxed text-muted">
                <div className="flex items-center gap-1.5 font-medium text-ink">
                  <Terminal className="h-3.5 w-3.5 text-brand" />
                  Email not configured? Reset via VPS CLI
                </div>
                <p className="mt-1 text-faint">
                  SSH into your server and run:
                </p>
                <div className="mt-1.5 flex items-center gap-1.5 rounded-lg border border-line/70 bg-base px-2.5 py-1.5">
                  <code className="min-w-0 flex-1 truncate font-mono text-[10.5px] text-ink">
                    meghify reset-password --email {email.trim() || "admin@example.com"}
                  </code>
                  <button
                    type="button"
                    aria-label="Copy CLI reset command"
                    onClick={async () => {
                      const cmd = `meghify reset-password --email ${email.trim() || "admin@example.com"}`;
                      if (await copyToClipboard(cmd)) toast.success("Command copied");
                      else toast.error("Could not copy command");
                    }}
                    className="shrink-0 cursor-pointer rounded p-1 text-faint transition hover:bg-subtle hover:text-ink"
                  >
                    <Copy className="h-3 w-3" />
                  </button>
                </div>
              </div>
            )}

            {notice && (
              <div className="flex items-start gap-2 rounded-lg border border-ok/25 bg-ok/10 px-3 py-2 text-[11.5px] leading-relaxed text-ok">
                <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0" />
                <span>{notice}</span>
              </div>
            )}

            {error && (
              <p className="rounded-lg border border-danger/25 bg-danger/10 px-3 py-2 text-[11.5px] text-danger">
                {error}
              </p>
            )}

            <Button
              variant="primary"
              className="w-full"
              disabled={
                submitting ||
                (mode === "forgot"
                  ? !email.trim()
                  : mode === "reset"
                    ? !password || !confirmPassword
                    : !email || !password || (mode === "bootstrap" && !name))
              }
              onClick={submit}
            >
              {submitting
                ? "Please wait…"
                : mode === "bootstrap"
                  ? "Create admin account"
                  : mode === "forgot"
                    ? "Send reset link"
                    : mode === "reset"
                      ? "Update password"
                      : "Sign in"}
            </Button>

            <div className="border-t border-line/50 pt-3 text-center">
              {mode === "forgot" || mode === "reset" ? (
                <button
                  type="button"
                  className="inline-flex cursor-pointer items-center gap-1 text-[11.5px] text-muted transition-colors hover:text-ink hover:underline"
                  onClick={() => {
                    setError("");
                    setNotice("");
                    setMode("login");
                    if (resetToken) {
                      setResetToken("");
                      window.history.replaceState({}, "", "/login");
                    }
                  }}
                >
                  <ArrowLeft className="h-3.5 w-3.5" />
                  Back to sign in
                </button>
              ) : (
                <button
                  type="button"
                  className="cursor-pointer text-[11.5px] text-muted transition-colors hover:text-ink hover:underline"
                  onClick={() => {
                    setError("");
                    setNotice("");
                    setMode(mode === "login" ? "bootstrap" : "login");
                  }}
                >
                  {mode === "login"
                    ? "First run? Create the owner account."
                    : "Already bootstrapped? Sign in instead."}
                </button>
              )}
            </div>
          </CardContent>
        </Card>

        <p className="mt-4 text-center text-[11px] leading-relaxed text-faint">
          The panel is in early development. Treat any instance holding your credentials
          as sensitive infrastructure.
        </p>
      </div>
    </div>
  );
}

export const Route = createFileRoute("/login")({
  component: LoginPage,
});
