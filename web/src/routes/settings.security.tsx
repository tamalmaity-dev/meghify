import { useState } from "react";
import { Check, Copy, Eye, EyeOff, KeyRound, ShieldCheck } from "lucide-react";
import { QRCodeSVG } from "qrcode.react";
import { createFileRoute } from "@tanstack/react-router";
import { toast } from "sonner";
import { copyToClipboard } from "@/lib/utils";
import { useSession, useTotpConfirm, useTotpDisable, useTotpEnroll } from "@/lib/session";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import { Input, Label } from "@/components/ui/input";

function SecurityPage() {
  const { user } = useSession();
  const enroll = useTotpEnroll();
  const confirmTotp = useTotpConfirm();
  const disableTotp = useTotpDisable();

  const [totpUri, setTotpUri] = useState("");
  const [totpSecret, setTotpSecret] = useState("");
  const [totpCode, setTotpCode] = useState("");
  const [disablePassword, setDisablePassword] = useState("");
  const [showDisablePassword, setShowDisablePassword] = useState(false);
  const [copiedKey, setCopiedKey] = useState<"secret" | "uri" | null>(null);

  const copyField = async (value: string, key: "secret" | "uri", label: string) => {
    if (await copyToClipboard(value)) {
      setCopiedKey(key);
      window.setTimeout(() => setCopiedKey(null), 1500);
      toast.success(`${label} copied`);
    } else {
      toast.error("Could not copy to clipboard");
    }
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
        setShowDisablePassword(false);
      },
      onError: (error) => toast.error(error.message),
    });
  };

  return (
    <Card>
      <CardHeader>
        <CardTitle>
          <span className="inline-flex items-center gap-2">
            <ShieldCheck className="h-4 w-4 text-brand" />
            Two-factor authentication
          </span>
        </CardTitle>
        {user?.totpEnabled ? (
          <Badge className="border-ok/25 bg-ok/10 text-ok">Enabled</Badge>
        ) : (
          <Badge>Off</Badge>
        )}
      </CardHeader>
      <CardContent className="space-y-4">
        {user?.totpEnabled ? (
          <>
            <div className="flex items-center gap-2 rounded-xl border border-ok/25 bg-ok/10 px-3.5 py-2.5 text-[12px] font-medium text-ok">
              <ShieldCheck className="h-4 w-4 shrink-0" />
              TOTP authenticator protection is active on this account.
            </div>
            <div>
              <Label htmlFor="disable-totp-password">Confirm your password to disable 2FA</Label>
              <div className="relative max-w-sm">
                <Input
                  id="disable-totp-password"
                  type={showDisablePassword ? "text" : "password"}
                  value={disablePassword}
                  onChange={(event) => setDisablePassword(event.target.value)}
                  placeholder="Enter your password"
                  className="pr-9"
                  onKeyDown={(event) => {
                    if (event.key === "Enter" && disablePassword && !disableTotp.isPending) {
                      disable();
                    }
                  }}
                />
                <button
                  type="button"
                  onClick={() => setShowDisablePassword((prev) => !prev)}
                  aria-label={showDisablePassword ? "Hide password" : "Show password"}
                  className="absolute top-1/2 right-2 -translate-y-1/2 cursor-pointer rounded p-1 text-faint transition hover:bg-subtle hover:text-ink"
                >
                  {showDisablePassword ? (
                    <EyeOff className="h-3.5 w-3.5" />
                  ) : (
                    <Eye className="h-3.5 w-3.5" />
                  )}
                </button>
              </div>
            </div>
            <Button loading={disableTotp.isPending}
              variant="danger"
              size="sm"
              disabled={!disablePassword || disableTotp.isPending}
              onClick={disable}
            >
              {disableTotp.isPending ? "Disabling…" : "Disable two-factor authentication"}
            </Button>
          </>
        ) : totpSecret ? (
          <div className="space-y-4">
            <p className="text-[12px] leading-relaxed text-muted">
              Scan this QR code with Google Authenticator, Authy, 1Password, or any TOTP app — or
              enter the secret key manually — then confirm with the 6-digit code.
            </p>

            <div className="grid gap-5 sm:grid-cols-[auto_1fr] sm:items-start">
              {/* Always white background for reliable scanning in dark and light themes */}
              <div className="flex flex-col items-center gap-2">
                <div className="rounded-xl border border-line/60 bg-white p-3 shadow-xs">
                  <QRCodeSVG value={totpUri} size={172} level="M" includeMargin={false} />
                </div>
                <span className="text-[10.5px] text-faint">Scan with authenticator app</span>
              </div>

              <div className="min-w-0 space-y-3.5">
                <div>
                  <Label>Secret key (manual entry)</Label>
                  <div className="flex gap-1.5">
                    <Input readOnly value={totpSecret} className="font-mono text-[12px]" />
                    <Button
                      variant="neutral"
                      size="icon"
                      onClick={() => void copyField(totpSecret, "secret", "Secret key")}
                      title="Copy secret key"
                      aria-label="Copy secret key"
                      className="shrink-0"
                    >
                      {copiedKey === "secret" ? (
                        <Check className="h-3.5 w-3.5 text-ok" />
                      ) : (
                        <Copy className="h-3.5 w-3.5" />
                      )}
                    </Button>
                  </div>
                </div>

                <div>
                  <Label>otpauth URI</Label>
                  <div className="flex gap-1.5">
                    <Input readOnly value={totpUri} className="font-mono text-[11px] text-muted" />
                    <Button
                      variant="neutral"
                      size="icon"
                      onClick={() => void copyField(totpUri, "uri", "otpauth URI")}
                      title="Copy otpauth URI"
                      aria-label="Copy otpauth URI"
                      className="shrink-0"
                    >
                      {copiedKey === "uri" ? (
                        <Check className="h-3.5 w-3.5 text-ok" />
                      ) : (
                        <Copy className="h-3.5 w-3.5" />
                      )}
                    </Button>
                  </div>
                </div>

                <div>
                  <Label htmlFor="totp-code">6-digit verification code</Label>
                  <Input
                    id="totp-code"
                    inputMode="numeric"
                    autoComplete="one-time-code"
                    maxLength={6}
                    placeholder="000000"
                    value={totpCode}
                    onChange={(event) => setTotpCode(event.target.value.replace(/\D/g, ""))}
                    className="max-w-44 font-mono text-[15px] tracking-[0.28em]"
                    autoFocus
                    onKeyDown={(event) => {
                      if (event.key === "Enter" && totpCode.length === 6 && !confirmTotp.isPending) {
                        confirmEnrollment();
                      }
                    }}
                  />
                </div>
              </div>
            </div>

            <div className="flex flex-wrap gap-2 border-t border-line/50 pt-3">
              <Button loading={confirmTotp.isPending}
                variant="primary"
                size="sm"
                disabled={totpCode.length !== 6 || confirmTotp.isPending}
                onClick={confirmEnrollment}
              >
                {confirmTotp.isPending ? "Enabling…" : "Enable two-factor"}
              </Button>
              <Button
                variant="neutral"
                size="sm"
                onClick={() => {
                  setTotpSecret("");
                  setTotpUri("");
                  setTotpCode("");
                }}
              >
                Cancel
              </Button>
            </div>
          </div>
        ) : (
          <>
            <p className="text-[12px] leading-relaxed text-muted">
              Require a 6-digit code from an authenticator app in addition to your password when
              signing in.
            </p>
            <Button loading={enroll.isPending} variant="primary" size="sm" disabled={enroll.isPending} onClick={startEnrollment}>
              <KeyRound className="h-3.5 w-3.5" />
              {enroll.isPending ? "Preparing QR code…" : "Set up two-factor authentication"}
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
