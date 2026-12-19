import { useState } from "react";
import { createFileRoute } from "@tanstack/react-router";
import { Eye, EyeOff, KeyRound, ShieldCheck, User as UserIcon } from "lucide-react";
import { toast } from "sonner";
import { useChangePassword, useSession } from "@/lib/session";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import { Input, Label } from "@/components/ui/input";
import { cn } from "@/lib/utils";

function PasswordInput({
  id,
  value,
  onChange,
  placeholder,
  autoComplete,
}: {
  id: string;
  value: string;
  onChange: (value: string) => void;
  placeholder?: string;
  autoComplete?: string;
}) {
  const [visible, setVisible] = useState(false);
  return (
    <div className="relative">
      <Input
        id={id}
        type={visible ? "text" : "password"}
        value={value}
        onChange={(event) => onChange(event.target.value)}
        placeholder={placeholder}
        autoComplete={autoComplete}
        className="pr-9"
      />
      <button
        type="button"
        onClick={() => setVisible((prev) => !prev)}
        aria-label={visible ? "Hide password" : "Show password"}
        title={visible ? "Hide password" : "Show password"}
        className="absolute top-1/2 right-2 -translate-y-1/2 cursor-pointer rounded p-1 text-faint transition hover:bg-subtle hover:text-ink"
      >
        {visible ? <EyeOff className="h-3.5 w-3.5" /> : <Eye className="h-3.5 w-3.5" />}
      </button>
    </div>
  );
}

function passwordStrength(password: string): { score: number; label: string; tone: string } {
  if (!password) return { score: 0, label: "", tone: "" };
  let score = 0;
  if (password.length >= 8) score += 1;
  if (password.length >= 12) score += 1;
  if (/[A-Z]/.test(password) && /[a-z]/.test(password)) score += 1;
  if (/\d/.test(password) || /[^A-Za-z0-9]/.test(password)) score += 1;
  if (score <= 1) return { score: 25, label: "Weak", tone: "bg-danger" };
  if (score === 2) return { score: 50, label: "Fair", tone: "bg-warn" };
  if (score === 3) return { score: 75, label: "Good", tone: "bg-info" };
  return { score: 100, label: "Strong", tone: "bg-ok" };
}

function AccountPage() {
  const { user } = useSession();
  const changePassword = useChangePassword();
  const [current, setCurrent] = useState("");
  const [next, setNext] = useState("");
  const [confirm, setConfirm] = useState("");

  const mismatch = confirm.length > 0 && next !== confirm;
  const tooShort = next.length > 0 && next.length < 8;
  const strength = passwordStrength(next);

  const submit = () => {
    if (next.length < 8) {
      toast.error("New password must be at least 8 characters");
      return;
    }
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

  return (
    <div className="space-y-4">
      <Card>
        <CardHeader>
          <CardTitle>
            <span className="inline-flex items-center gap-2">
              <UserIcon className="h-4 w-4 text-brand" />
              Account
            </span>
          </CardTitle>
          {user?.role && <Badge className="capitalize">{user.role}</Badge>}
        </CardHeader>
        <CardContent className="space-y-3 text-[12px]">
          <div className="grid gap-3 sm:grid-cols-3">
            <div className="rounded-lg border border-line/65 bg-recessed/50 px-3 py-2">
              <div className="text-[10.5px] font-medium uppercase tracking-wider text-faint">
                Email
              </div>
              <div className="mt-0.5 truncate font-mono text-[12.5px] text-ink">
                {user?.email || "—"}
              </div>
            </div>
            <div className="rounded-lg border border-line/65 bg-recessed/50 px-3 py-2">
              <div className="text-[10.5px] font-medium uppercase tracking-wider text-faint">
                Role
              </div>
              <div className="mt-0.5 font-mono text-[12.5px] capitalize text-ink">
                {user?.role || "—"}
              </div>
            </div>
            <div className="rounded-lg border border-line/65 bg-recessed/50 px-3 py-2">
              <div className="text-[10.5px] font-medium uppercase tracking-wider text-faint">
                Two-factor auth
              </div>
              <div className="mt-0.5 flex items-center gap-1.5 font-mono text-[12.5px] text-ink">
                <ShieldCheck
                  className={cn("h-3.5 w-3.5", user?.totpEnabled ? "text-ok" : "text-faint")}
                />
                {user?.totpEnabled ? "Enabled" : "Off"}
              </div>
            </div>
          </div>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>
            <span className="inline-flex items-center gap-2">
              <KeyRound className="h-4 w-4 text-muted" />
              Change password
            </span>
          </CardTitle>
        </CardHeader>
        <CardContent className="space-y-3.5">
          <div>
            <Label htmlFor="current-password">Current password</Label>
            <PasswordInput
              id="current-password"
              value={current}
              onChange={setCurrent}
              placeholder="Enter current password"
              autoComplete="current-password"
            />
          </div>
          <div>
            <Label htmlFor="new-password">New password</Label>
            <PasswordInput
              id="new-password"
              value={next}
              onChange={setNext}
              placeholder="At least 8 characters"
              autoComplete="new-password"
            />
            {next && (
              <div className="mt-2 flex items-center gap-2.5">
                <div className="h-1.5 flex-1 overflow-hidden rounded-full bg-subtle">
                  <div
                    className={cn("h-full rounded-full transition-all duration-300", strength.tone)}
                    style={{ width: `${strength.score}%` }}
                  />
                </div>
                <span className="text-[11px] font-medium text-muted">{strength.label}</span>
              </div>
            )}
            {tooShort && (
              <p className="mt-1 text-[11px] text-danger">
                Password must be at least 8 characters long.
              </p>
            )}
          </div>
          <div>
            <Label htmlFor="confirm-password">Confirm new password</Label>
            <PasswordInput
              id="confirm-password"
              value={confirm}
              onChange={setConfirm}
              placeholder="Re-enter new password"
              autoComplete="new-password"
            />
            {mismatch && (
              <p className="mt-1 text-[11px] text-danger">New passwords do not match.</p>
            )}
          </div>
          <div className="flex flex-wrap items-center justify-between gap-2 border-t border-line/50 pt-3">
            <span className="text-[11.5px] text-faint">
              Updating your password signs out all other active sessions. Forgot it? Use{" "}
              <span className="font-medium text-muted">Forgot password?</span> on sign-in or{" "}
              <code className="rounded bg-subtle px-1 py-0.5 text-[10.5px] text-ink">
                meghify reset-password
              </code>{" "}
              over SSH.
            </span>
            <Button loading={changePassword.isPending}
              variant="primary"
              size="sm"
              disabled={!current || !next || !confirm || mismatch || tooShort || changePassword.isPending}
              onClick={submit}
            >
              {changePassword.isPending ? "Updating…" : "Update password"}
            </Button>
          </div>
        </CardContent>
      </Card>
    </div>
  );
}

export const Route = createFileRoute("/settings/account")({
  component: AccountPage,
});
