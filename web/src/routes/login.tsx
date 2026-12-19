import { useEffect, useState } from "react";
import { useNavigate } from "@tanstack/react-router";
import { ApiError } from "@/lib/api";
import { BrandMark, ThemeToggle } from "@/components/app-shell";
import { DatabaseSetupPage } from "@/components/database-setup";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input, Label } from "@/components/ui/input";
import { useBootstrap, useLogin, useSession } from "@/lib/session";
import { createFileRoute } from "@tanstack/react-router";

type Mode = "login" | "bootstrap";

/**
 * One screen for both first-run setup and daily sign-in. When the instance has no
 * users the form becomes a bootstrap flow and creates the first admin.
 */
export function LoginPage() {
  const { version, needsBootstrap, needsSetup } = useSession();
  const navigate = useNavigate();
  const login = useLogin();
  const bootstrap = useBootstrap();

  const [mode, setMode] = useState<Mode>("login");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [name, setName] = useState("");
  const [code, setCode] = useState("");
  const [needsCode, setNeedsCode] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    if (!needsSetup && needsBootstrap) setMode("bootstrap");
  }, [needsBootstrap, needsSetup]);

  const submit = async () => {
    setError("");
    try {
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
              <h1 className="text-[18px] font-semibold tracking-tight text-ink">
                {mode === "bootstrap" ? "Create the first admin" : "Sign in"}
              </h1>
              <p className="mt-1 text-[12px] leading-relaxed text-muted">
                {mode === "bootstrap"
                  ? "This instance has no accounts yet. The first user becomes the owner."
                  : "Use an account with access to this panel."}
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

            <div>
              <Label htmlFor="email">Email</Label>
              <Input
                id="email"
                type="email"
                value={email}
                onChange={(event) => setEmail(event.target.value)}
                placeholder="ada@example.com"
                autoFocus
              />
            </div>

            <div>
              <Label htmlFor="password">Password</Label>
              <Input
                id="password"
                type="password"
                value={password}
                onChange={(event) => setPassword(event.target.value)}
                onKeyDown={(event) => event.key === "Enter" && submit()}
              />
            </div>

            {needsCode && (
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

            {error && (
              <p className="rounded-lg border border-danger/25 bg-danger/10 px-3 py-2 text-[11.5px] text-danger">
                {error}
              </p>
            )}

            <Button
              variant="primary"
              className="w-full"
              disabled={!email || !password || (mode === "bootstrap" && !name)}
              onClick={submit}
            >
              {mode === "bootstrap" ? "Create admin account" : "Sign in"}
            </Button>

            <div className="border-t border-line/50 pt-3 text-center">
              <button
                type="button"
                className="text-[11.5px] text-muted transition-colors hover:text-ink hover:underline"
                onClick={() => {
                  setError("");
                  setMode(mode === "login" ? "bootstrap" : "login");
                }}
              >
                {mode === "login"
                  ? "First run? Create the owner account."
                  : "Already bootstrapped? Sign in instead."}
              </button>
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
