import { useEffect, useState } from "react";
import { Copy, KeyRound, Send } from "lucide-react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";
import { toast } from "sonner";
import { api } from "@/lib/api";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import { Input, Label, Select, Switch } from "@/components/ui/input";
import { useInstanceSettings } from "@/lib/instance";
import type { EmailSettings } from "@/lib/types";

async function copyText(value: string, label: string) {
  try {
    await navigator.clipboard.writeText(value);
    toast.success(`${label} copied`);
  } catch {
    toast.error("Clipboard is unavailable. Select the value and copy it manually.");
  }
}

interface EmailForm {
  enabled: boolean;
  mode: string;
  directDomain: string;
  dkimSelector: string;
  host: string;
  port: number;
  encryption: string;
  username: string;
  password: string;
  clearPassword: boolean;
  fromAddress: string;
  fromName: string;
  recipientsText: string;
  notifyDeploymentSuccess: boolean;
  notifyDeploymentFailure: boolean;
  notifyResourceGuard: boolean;
  notifyMalwareFindings: boolean;
}

function formFromSettings(s: EmailSettings): EmailForm {
  return {
    enabled: s.enabled,
    mode: s.mode || "provider",
    directDomain: s.directDomain,
    dkimSelector: s.dkimSelector || "meghify",
    host: s.host,
    port: s.port || 587,
    encryption: s.encryption || "starttls",
    username: s.username,
    password: "",
    clearPassword: false,
    fromAddress: s.fromAddress,
    fromName: s.fromName,
    recipientsText: s.recipients.join("\n"),
    notifyDeploymentSuccess: s.notifyDeploymentSuccess,
    notifyDeploymentFailure: s.notifyDeploymentFailure,
    notifyResourceGuard: s.notifyResourceGuard,
    notifyMalwareFindings: s.notifyMalwareFindings,
  };
}

const SMTP_PRESETS = {
  custom: null,
  gmail: {
    host: "smtp.gmail.com",
    port: 587,
    encryption: "starttls",
    hint: "Gmail: turn on 2-Step Verification on your Google account, then create an App Password at myaccount.google.com/apppasswords and paste it as the password below (your normal Gmail password will not work). Username and sender address must be your Gmail address — and you can simply send notifications to that same address.",
  },
  outlook: {
    host: "smtp.office365.com",
    port: 587,
    encryption: "starttls",
    hint: "Outlook / Microsoft 365: username and sender are your Microsoft email address. With two-step verification on, Microsoft requires an app password instead of your account password.",
  },
} as const;

type PresetKey = keyof typeof SMTP_PRESETS;

function DnsRecordRow({ label, value }: { label: string; value: string }) {
  return (
    <div>
      <div className="flex items-center justify-between gap-2">
        <span className="text-[11px] font-medium text-muted">{label}</span>
        <Button
          variant="ghost"
          size="icon"
          className="h-6 w-6 shrink-0"
          title="Copy DNS record"
          aria-label="Copy DNS record"
          onClick={() => void copyText(value, "DNS record")}
        >
          <Copy className="h-3.5 w-3.5" />
        </Button>
      </div>
      <div className="mt-1 rounded-md border border-line/70 bg-recessed px-2 py-1.5 font-mono text-[11px] break-all text-ink">
        {value}
      </div>
    </div>
  );
}

function EmailPage() {
  const queryClient = useQueryClient();
  const settings = useQuery({
    queryKey: ["email-settings"],
    queryFn: () => api.get<EmailSettings>("/settings/email"),
    retry: false,
  });
  const [form, setForm] = useState<EmailForm | null>(null);
  const [preset, setPreset] = useState<PresetKey>("custom");

  const applyPreset = (key: PresetKey) => {
    setPreset(key);
    const p = SMTP_PRESETS[key];
    if (p) {
      patch({ host: p.host, port: p.port, encryption: p.encryption });
    }
  };

  useEffect(() => {
    if (settings.data && form === null) {
      setForm(formFromSettings(settings.data));
    }
  }, [settings.data, form]);

  const patch = (partial: Partial<EmailForm>) =>
    setForm((prev) => (prev ? { ...prev, ...partial } : prev));

  // Dirty = differs from the synced snapshot (password fields are
  // write-only, so a typed/cleared password also counts as a change).
  const isDirty = Boolean(
    form &&
      settings.data &&
      (form.password !== "" ||
        form.clearPassword ||
        JSON.stringify({ ...formFromSettings(settings.data), password: "", clearPassword: false }) !==
          JSON.stringify({ ...form, password: "", clearPassword: false })),
  );

  const save = useMutation({
    // Map the form onto the API shape: the textarea holds recipientsText,
    // the API expects a recipients array.
    mutationFn: (body: EmailForm) =>
      api.put<EmailSettings>("/settings/email", {
        enabled: body.enabled,
        mode: body.mode,
        directDomain: body.directDomain,
        dkimSelector: body.dkimSelector,
        host: body.host,
        port: body.port,
        encryption: body.encryption,
        username: body.username,
        password: body.password,
        clearPassword: body.clearPassword,
        fromAddress: body.fromAddress,
        fromName: body.fromName,
        recipients: body.recipientsText
          .split(/[\n,;]+/)
          .map((part) => part.trim())
          .filter(Boolean),
        notifyDeploymentSuccess: body.notifyDeploymentSuccess,
        notifyDeploymentFailure: body.notifyDeploymentFailure,
        notifyResourceGuard: body.notifyResourceGuard,
        notifyMalwareFindings: body.notifyMalwareFindings,
      }),
    onSuccess: async (saved) => {
      setForm(formFromSettings(saved));
      await queryClient.invalidateQueries({ queryKey: ["email-settings"] });
      toast.success("Email settings saved");
    },
    onError: (error) => toast.error(error instanceof Error ? error.message : "Could not save email settings"),
  });

  const test = useMutation({
    mutationFn: () => api.post<{ status: string }>("/settings/email/test"),
    onSuccess: () => toast.success("Test email sent — check your inbox (and spam folder)"),
    onError: (error) => toast.error(error instanceof Error ? error.message : "Test email failed"),
  });

  const instance = useInstanceSettings();
  const [dkimRecord, setDkimRecord] = useState<{
    dnsName: string;
    dnsValue: string;
    spfValue: string;
    spfName: string;
  } | null>(null);

  const generateDKIM = useMutation({
    mutationFn: () =>
      api.post<{ domain: string; selector: string; dnsName: string; dnsValue: string; spfValue: string; spfName: string }>(
        "/settings/email/dkim",
        { domain: form?.directDomain ?? "", selector: form?.dkimSelector ?? "meghify" },
      ),
    onSuccess: async (data) => {
      setDkimRecord(data);
      patch({ directDomain: data.domain, dkimSelector: data.selector });
      await queryClient.invalidateQueries({ queryKey: ["email-settings"] });
      toast.success("DKIM key generated — publish the DNS records below");
    },
    onError: (error) => toast.error(error instanceof Error ? error.message : "Could not generate the DKIM key"),
  });

  if (settings.isLoading) {
    return (
      <Card>
        <CardContent className="py-8 text-center text-[12px] text-muted">Loading email settings…</CardContent>
      </Card>
    );
  }
  if (settings.isError || !form) {
    return (
      <Card>
        <CardContent className="py-8 text-center text-[12px] text-danger">
          Could not load email settings. Only administrators can change them.
        </CardContent>
      </Card>
    );
  }

  const toggles: { key: keyof EmailForm; label: string; hint: string }[] = [
    {
      key: "notifyDeploymentSuccess",
      label: "Deployment succeeded",
      hint: "Email when a deployment finishes successfully.",
    },
    {
      key: "notifyDeploymentFailure",
      label: "Deployment failed",
      hint: "Email when a deployment fails or times out, with the error.",
    },
    {
      key: "notifyResourceGuard",
      label: "Resource guard stops",
      hint: "Email when the resource guard stops a workload for sustained CPU/memory pressure.",
    },
    {
      key: "notifyMalwareFindings",
      label: "Malware scan findings",
      hint: "Email when a malware scan reports critical or high findings.",
    },
  ];

  return (
    <Card>
      <CardHeader>
        <CardTitle>Email notifications</CardTitle>
        <span
          className={
            form.enabled
              ? "inline-flex items-center gap-1.5 rounded-full border border-ok/25 bg-ok/12 px-2 py-0.5 text-[10px] font-medium text-ok"
              : "inline-flex items-center gap-1.5 rounded-full border border-line/70 bg-subtle/75 px-2 py-0.5 text-[10px] font-medium text-muted"
          }
        >
          {form.enabled ? "Sending" : "Off"}
        </span>
      </CardHeader>
      <CardContent className="space-y-4">
        <div className="flex items-start justify-between gap-4">
          <div>
            <p className="text-[13px] font-medium text-ink">Email me about deployments and errors</p>
            <p className="mt-0.5 text-[11.5px] leading-relaxed text-muted">
              Give your email below and Meghify will send deployment results, resource-guard stops
              and critical malware findings to your inbox via your own SMTP server.
            </p>
          </div>
          <Switch
            checked={form.enabled}
            onChange={() => patch({ enabled: !form.enabled })}
            aria-label="Enable email notifications"
          />
        </div>

        <div className="border-t border-line/60 pt-4">
          <Label htmlFor="email-mode">Sending method</Label>
          <Select
            id="email-mode"
            value={form.mode}
            onChange={(event) => patch({ mode: event.target.value })}
          >
            <option value="provider">Through an SMTP provider (Gmail, Outlook, custom)</option>
            <option value="direct">Directly from this server (built-in sender, no provider account)</option>
          </Select>
          <p className="mt-1.5 text-[11px] leading-relaxed text-faint">
            {form.mode === "direct"
              ? "Meghify delivers straight to your recipients' mail servers and signs with DKIM. You only need a domain you control DNS for — no Gmail/provider password."
              : "Use your existing mail account's SMTP server (Gmail app password, Outlook, Brevo, SES…)."}
          </p>
        </div>

        {form.mode !== "direct" && (
        <div className="border-t border-line/60 pt-4">
          <Label htmlFor="email-preset">Mail provider</Label>
          <Select
            id="email-preset"
            value={preset}
            onChange={(event) => applyPreset(event.target.value as PresetKey)}
          >
            <option value="custom">Custom SMTP server (Brevo, SES, your own mail server…)</option>
            <option value="gmail">Gmail</option>
            <option value="outlook">Outlook / Microsoft 365</option>
          </Select>
          {SMTP_PRESETS[preset] && (
            <p className="mt-1.5 text-[11px] leading-relaxed text-faint">{SMTP_PRESETS[preset].hint}</p>
          )}
          <p className="mt-1 text-[11px] leading-relaxed text-faint">
            Meghify can't send mail by itself — like a post office, the SMTP server delivers it.
            Your email address below is only the destination. Pick a preset (or Custom) and add
            that provider's server + your account password; then put your email as a recipient.
          </p>
        </div>
        )}

        <div className="grid gap-3 sm:grid-cols-2">
          {form.mode !== "direct" && (
            <>
          <div className="sm:col-span-2">
            <Label htmlFor="email-host">SMTP server</Label>
            <Input
              id="email-host"
              value={form.host}
              placeholder="smtp.example.com"
              autoComplete="off"
              spellCheck={false}
              onChange={(event) => patch({ host: event.target.value })}
            />
          </div>
          <div>
            <Label htmlFor="email-port">Port</Label>
            <Input
              id="email-port"
              type="number"
              min={1}
              max={65535}
              value={form.port || ""}
              placeholder="587"
              onChange={(event) => patch({ port: Number(event.target.value) || 0 })}
            />
          </div>
          <div>
            <Label htmlFor="email-encryption">Encryption</Label>
            <Select
              id="email-encryption"
              value={form.encryption}
              onChange={(event) => patch({ encryption: event.target.value })}
            >
              <option value="starttls">STARTTLS (587)</option>
              <option value="tls">TLS / SSL (465)</option>
              <option value="none">None (25 / internal relay)</option>
            </Select>
          </div>
          <div>
            <Label htmlFor="email-username">Username</Label>
            <Input
              id="email-username"
              value={form.username}
              placeholder="panel@example.com"
              autoComplete="off"
              onChange={(event) => patch({ username: event.target.value })}
            />
          </div>
          <div>
            <Label htmlFor="email-password">
              Password{settings.data?.passwordSet ? " (saved — leave blank to keep)" : ""}
            </Label>
            <Input
              id="email-password"
              type="password"
              value={form.password}
              placeholder={settings.data?.passwordSet ? "•••••••• saved" : "SMTP password"}
              autoComplete="new-password"
              onChange={(event) => patch({ password: event.target.value, clearPassword: false })}
            />
            {settings.data?.passwordSet && (
              <label className="mt-1.5 flex items-center gap-2 text-[11.5px] text-muted">
                <input
                  type="checkbox"
                  checked={form.clearPassword}
                  onChange={(event) => patch({ clearPassword: event.target.checked, password: "" })}
                />
                Remove the saved password
              </label>
            )}
          </div>
            </>
          )}
          <div>
            <Label htmlFor="email-from">Sender address</Label>
            <Input
              id="email-from"
              type="email"
              value={form.fromAddress}
              placeholder="panel@example.com"
              autoComplete="off"
              onChange={(event) => patch({ fromAddress: event.target.value })}
            />
          </div>
          <div>
            <Label htmlFor="email-from-name">Sender name (optional)</Label>
            <Input
              id="email-from-name"
              value={form.fromName}
              placeholder="Meghify"
              autoComplete="off"
              onChange={(event) => patch({ fromName: event.target.value })}
            />
          </div>
        </div>

        {form.mode === "direct" && (
          <div className="space-y-3 rounded-lg border border-brand/20 bg-brand/8 p-3.5">
            <p className="text-[11.5px] leading-relaxed text-muted">
              Built-in sender: Meghify delivers straight to your recipients' mail servers on port
              25 and signs each email with DKIM. You need <span className="font-medium text-ink">a domain you control DNS for</span> (your
              sender address above must end with it), the two DNS records below, and outbound
              port 25 open on this server. New domains often land in Spam at first until
              reputation builds.
            </p>
            <div className="grid gap-3 sm:grid-cols-2">
              <div>
                <Label htmlFor="email-direct-domain">Sending domain</Label>
                <Input
                  id="email-direct-domain"
                  value={form.directDomain}
                  placeholder="example.com"
                  autoComplete="off"
                  spellCheck={false}
                  onChange={(event) => patch({ directDomain: event.target.value })}
                />
              </div>
              <div>
                <Label htmlFor="email-dkim-selector">DKIM selector</Label>
                <Input
                  id="email-dkim-selector"
                  value={form.dkimSelector}
                  placeholder="meghify"
                  autoComplete="off"
                  spellCheck={false}
                  onChange={(event) => patch({ dkimSelector: event.target.value })}
                />
              </div>
            </div>
            {form.directDomain &&
              form.fromAddress &&
              !form.fromAddress.toLowerCase().endsWith(`@${form.directDomain.toLowerCase()}`) && (
                <p className="text-[11.5px] font-medium text-warn">
                  Your sender address must end with @{form.directDomain} for direct sending.
                </p>
              )}
            {(dkimRecord ||settings.data?.hasDkimKey) && (
              <div className="space-y-2.5">
                <DnsRecordRow
                  label={`DKIM TXT record · ${dkimRecord?.dnsName ?? settings.data?.dkimDnsName ?? ""}`}
                  value={dkimRecord?.dnsValue ?? settings.data?.dkimDnsValue ?? ""}
                />
                <DnsRecordRow
                  label={`SPF TXT record · ${dkimRecord?.spfName ?? form.directDomain}`}
                  value={
                    dkimRecord?.spfValue ??
                    `v=spf1${instance.data?.publicIpv4 ? ` ip4:${instance.data.publicIpv4}` : ""}${instance.data?.publicIpv6 ? ` ip6:${instance.data.publicIpv6}` : ""} -all`
                  }
                />
                <DnsRecordRow
                  label={`DMARC TXT record · _dmarc.${form.directDomain}`}
                  value="v=DMARC1; p=none"
                />
                <p className="text-[11px] leading-relaxed text-faint">
                  DMARC at p=none asks receivers to report authentication results without rejecting
                  mail. It helps long-term inbox placement as your domain builds reputation (new
                  senders often land in Spam at first — mark “Not spam” once).
                </p>
                <p className="text-[11px] text-faint">
                  Add both records at your domain's DNS provider, then send a test email. DNS can
                  take a few minutes to propagate.
                </p>
              </div>
            )}
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-[11.5px] text-muted">
                {settings.data?.hasDkimKey
                  ? "DKIM key active. Regenerating creates a new key — re-publish the DKIM record after."
                  : "No DKIM key yet — generate one, then publish the records above."}
              </span>
              <Button
                variant="neutral"
                size="sm"
                disabled={generateDKIM.isPending || !form.directDomain.trim()}
                onClick={() => generateDKIM.mutate()}
              >
                <KeyRound className="h-3.5 w-3.5" />
                {generateDKIM.isPending
                  ? "Generating…"
                  : settings.data?.hasDkimKey
                    ? "Regenerate DKIM key"
                    : "Generate DKIM key"}
              </Button>
            </div>
            <p className="text-[11px] leading-relaxed text-faint">
              Many VPS providers block outbound port 25 by default — if the test email fails with a
              connection error, ask your provider to unblock it, or use provider mode instead.
            </p>
          </div>
        )}

        <div>
          <Label htmlFor="email-recipients">Send notifications to</Label>
          <textarea
            id="email-recipients"
            value={form.recipientsText}
            rows={3}
            placeholder={"you@example.com\nops@example.com"}
            className="w-full rounded-lg bg-recessed px-2.5 py-2 font-mono text-[12px] text-ink border border-line/85 outline-none focus:border-brand focus:ring-2 focus:ring-brand/25"
            onChange={(event) => patch({ recipientsText: event.target.value })}
          />
          <p className="mt-1 text-[11px] text-faint">
            One email address per line (commas also work). The SMTP password is stored encrypted
            and never shown again.
          </p>
        </div>

        <div className="space-y-2 border-t border-line/60 pt-4">
          <h3 className="text-[13px] font-medium text-ink">Notify me when</h3>
          {toggles.map((toggle) => (
            <label key={toggle.key} className="flex cursor-pointer items-start gap-2 text-[12.5px]">
              <input
                type="checkbox"
                className="mt-0.5"
                checked={Boolean(form[toggle.key])}
                onChange={(event) => patch({ [toggle.key]: event.target.checked } as Partial<EmailForm>)}
              />
              <span>
                <span className="font-medium text-ink">{toggle.label}</span>
                <span className="block text-[11.5px] text-muted">{toggle.hint}</span>
              </span>
            </label>
          ))}
        </div>

        <div className="flex flex-wrap items-center justify-between gap-2 border-t border-line/60 pt-3">
          <Button
            variant="neutral"
            disabled={test.isPending || isDirty}
            title={isDirty ? "Save your settings first" : "Send a test email to the recipients above"}
            onClick={() => test.mutate()}
          >
            <Send className="h-3.5 w-3.5" />
            {test.isPending ? "Sending…" : "Send test email"}
          </Button>
          <span className="flex items-center gap-2">
            {isDirty && <span className="text-[11px] font-medium text-warn">Unsaved changes</span>}
            <Button
              variant="primary"
              disabled={!isDirty || save.isPending}
              onClick={() => save.mutate(form)}
            >
              {save.isPending ? "Saving…" : "Save email settings"}
            </Button>
          </span>
        </div>
      </CardContent>
    </Card>
  );
}

export const Route = createFileRoute("/settings/email")({
  component: EmailPage,
});
