import { useState } from "react";
import { Copy, KeyRound, ShieldCheck } from "lucide-react";
import { createFileRoute } from "@tanstack/react-router";
import { toast } from "sonner";
import { useSession, useTotpConfirm, useTotpDisable, useTotpEnroll } from "@/lib/session";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import { Input, Label } from "@/components/ui/input";

async function copyText(value: string, label: string) {
  try {
    await navigator.clipboard.writeText(value);
    toast.success(`${label} copied`);
  } catch {
    toast.error("Clipboard is unavailable. Select the value and copy it manually.");
  }
}

function SecurityPage() {
  const { user } = useSession();
  const enroll = useTotpEnroll();
  const confirmTotp = useTotpConfirm();
  const disableTotp = useTotpDisable();

  const [totpUri, setTotpUri] = useState("");
  const [totpSecret, setTotpSecret] = useState("");
  const [totpCode, setTotpCode] = useState("");
  const [disablePassword, setDisablePassword] = useState("");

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

  return (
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
            <Button variant="neutral" disabled={enroll.isPending} onClick={startEnrollment}>
              <KeyRound className="h-4 w-4" />
              Set up two-factor authentication
            </Button>
          </>
        )}
      </CardContent>
    </Card>
  );
}

export const Route = createFileRoute("/settings/security")({
  component: SecurityPage,
});
