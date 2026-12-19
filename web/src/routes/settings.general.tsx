import { useEffect, useState } from "react";
import { Copy, Eye, EyeOff, Radar } from "lucide-react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { createFileRoute } from "@tanstack/react-router";
import { toast } from "sonner";
import { api } from "@/lib/api";
import { copyToClipboard } from "@/lib/utils";
import { useSession } from "@/lib/session";
import { useInstanceSettings } from "@/lib/instance";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import { Input, Label } from "@/components/ui/input";
import type { InstanceSettings, PanelBackupList } from "@/lib/types";

async function copyText(value: string, label: string) {
  if (await copyToClipboard(value)) {
    toast.success(`${label} copied`);
  } else {
    toast.error("Clipboard is unavailable. Select the value and copy it manually.");
  }
}

/** A network-address field masked by default, with show/hide and copy. */
function MaskedIPField({
  id,
  label,
  value,
  onChange,
  visible,
  onToggleVisible,
}: {
  id: string;
  label: string;
  value: string;
  onChange: (value: string) => void;
  visible: boolean;
  onToggleVisible: () => void;
}) {
  return (
    <div>
      <Label htmlFor={id}>{label}</Label>
      <div className="flex gap-1.5">
        <Input
          id={id}
          type={visible ? "text" : "password"}
          value={value}
          autoComplete="off"
          spellCheck={false}
          className="font-mono"
          placeholder="Not set — use Detect or type it"
          onChange={(event) => onChange(event.target.value)}
        />
        <Button
          variant="neutral"
          size="icon"
          title={visible ? "Hide address" : "Show address"}
          aria-label={visible ? "Hide address" : "Show address"}
          onClick={onToggleVisible}
          className="shrink-0"
        >
          {visible ? <EyeOff className="h-4 w-4" /> : <Eye className="h-4 w-4" />}
        </Button>
        <Button
          variant="neutral"
          size="icon"
          title="Copy address"
          aria-label="Copy address"
          disabled={!value}
          onClick={() => void copyText(value, "Address")}
          className="shrink-0"
        >
          <Copy className="h-4 w-4" />
        </Button>
      </div>
    </div>
  );
}

type GeneralForm = Pick<InstanceSettings, "publicUrl" | "instanceName" | "publicIpv4" | "publicIpv6">;

function GeneralPage() {
  const { user, version } = useSession();
  const queryClient = useQueryClient();
  const isAdmin = user?.role === "admin";
  const instance = useInstanceSettings(isAdmin);
  const backups = useQuery({
    queryKey: ["panel-backups"],
    queryFn: () => api.get<PanelBackupList>("/panel-backups"),
    enabled: isAdmin,
    staleTime: 60_000,
  });
  const driver = backups.data?.driver;
  const databaseLabel =
    driver === "postgres"
      ? "PostgreSQL"
      : driver === "sqlite"
        ? "SQLite (WAL)"
        : "database";
  const [generalForm, setGeneralForm] = useState<GeneralForm | null>(null);
  const [showIPv4, setShowIPv4] = useState(false);
  const [showIPv6, setShowIPv6] = useState(false);

  // The form syncs once from the loaded snapshot and then owns its edits
  // until saved.
  useEffect(() => {
    if (instance.data && generalForm === null) {
      setGeneralForm({
        publicUrl: instance.data.publicUrl,
        instanceName: instance.data.instanceName,
        publicIpv4: instance.data.publicIpv4 ?? "",
        publicIpv6: instance.data.publicIpv6 ?? "",
      });
    }
  }, [instance.data, generalForm]);

  const generalDirty = Boolean(
    generalForm &&
      instance.data &&
      (generalForm.publicUrl !== instance.data.publicUrl ||
        generalForm.instanceName !== instance.data.instanceName ||
        generalForm.publicIpv4 !== (instance.data.publicIpv4 ?? "") ||
        generalForm.publicIpv6 !== (instance.data.publicIpv6 ?? "")),
  );

  const saveGeneral = useMutation({
    mutationFn: (body: GeneralForm) => api.put<InstanceSettings>("/settings/general", body),
    onSuccess: async (saved) => {
      setGeneralForm({
        publicUrl: saved.publicUrl,
        instanceName: saved.instanceName,
        publicIpv4: saved.publicIpv4 ?? "",
        publicIpv6: saved.publicIpv6 ?? "",
      });
      await queryClient.invalidateQueries({ queryKey: ["instance-settings"] });
      toast.success("General settings saved");
    },
    onError: (error) => toast.error(error instanceof Error ? error.message : "Could not save settings"),
  });

  const detectNetwork = useMutation({
    mutationFn: () => api.post<{ ipv4: string; ipv6: string }>("/settings/network/detect"),
    onSuccess: (data) => {
      setGeneralForm((prev) =>
        prev
          ? {
              ...prev,
              publicIpv4: data.ipv4 || prev.publicIpv4,
              publicIpv6: data.ipv6 || prev.publicIpv6,
            }
          : prev,
      );
      toast.success(
        data.ipv4 && data.ipv6
          ? "Detected public IPv4 and IPv6 — review and save"
          : "Detected public addresses — review and save",
      );
    },
    onError: (error) => toast.error(error instanceof Error ? error.message : "Detection failed"),
  });

  const patchGeneral = (partial: Partial<GeneralForm>) =>
    setGeneralForm((prev) => (prev ? { ...prev, ...partial } : prev));

  return (
    <Card>
      <CardHeader>
        <CardTitle>General</CardTitle>
      </CardHeader>
      <CardContent className="space-y-4">
        <div className="space-y-2 text-[12px]">
          <div className="flex items-baseline justify-between gap-4">
            <span className="text-muted">Version</span>
            <span className="font-mono text-ink">{version ?? "dev"}</span>
          </div>
          <div className="flex items-baseline justify-between gap-4">
            <span className="text-muted">Database</span>
            <span className="font-mono text-ink">{databaseLabel}</span>
          </div>
          <div className="flex items-baseline justify-between gap-4">
            <span className="text-muted">Queue</span>
            <span className="font-mono text-ink">database backed</span>
          </div>
        </div>

        {isAdmin && generalForm ? (
          <>
            <div className="border-t border-line/60 pt-4">
              <Label htmlFor="instance-url">Instance URL</Label>
              <Input
                id="instance-url"
                type="url"
                value={generalForm.publicUrl}
                placeholder={instance.data?.envPublicUrl || "https://panel.example.com"}
                autoComplete="off"
                spellCheck={false}
                onChange={(event) => patchGeneral({ publicUrl: event.target.value })}
              />
              <p className="mt-1.5 text-[11px] leading-relaxed text-faint">
                The public address where this panel is reachable. Point your domain's DNS and
                HTTPS proxy here; Meghify uses this URL for GitHub webhooks, redirects and the
                Secure session cookie. Leave empty to use the environment value
                {instance.data?.envPublicUrl ? (
                  <>
                    {" "}
                    (<span className="font-mono">{instance.data.envPublicUrl}</span>)
                  </>
                ) : null}
                {instance.data?.publicUrlOverride ? " — a custom URL is currently active." : "."}
              </p>
            </div>

            <div>
              <Label htmlFor="instance-name">Instance name</Label>
              <Input
                id="instance-name"
                value={generalForm.instanceName}
                placeholder="Meghify"
                maxLength={40}
                autoComplete="off"
                onChange={(event) => patchGeneral({ instanceName: event.target.value })}
              />
              <p className="mt-1.5 text-[11px] text-faint">
                Shown in the sidebar instead of “Meghify” when set.
              </p>
            </div>

            <div className="border-t border-line/60 pt-4">
              <div className="mb-3 flex items-center justify-between gap-3">
                <h3 className="text-[13px] font-medium text-ink">Network addresses</h3>
                <Button loading={detectNetwork.isPending}
                  variant="neutral"
                  size="sm"
                  disabled={detectNetwork.isPending}
                  onClick={() => detectNetwork.mutate()}
                >
                  <Radar className="h-3.5 w-3.5" />
                  {detectNetwork.isPending ? "Detecting…" : "Detect"}
                </Button>
              </div>
              <div className="grid gap-3 sm:grid-cols-2">
                <MaskedIPField
                  id="instance-ipv4"
                  label="Instance public IPv4"
                  value={generalForm.publicIpv4 ?? ""}
                  onChange={(value) => patchGeneral({ publicIpv4: value })}
                  visible={showIPv4}
                  onToggleVisible={() => setShowIPv4((v) => !v)}
                />
                <MaskedIPField
                  id="instance-ipv6"
                  label="Instance public IPv6"
                  value={generalForm.publicIpv6 ?? ""}
                  onChange={(value) => patchGeneral({ publicIpv6: value })}
                  visible={showIPv6}
                  onToggleVisible={() => setShowIPv6((v) => !v)}
                />
              </div>
              <p className="mt-1.5 text-[11px] leading-relaxed text-faint">
                Detect asks public IP-echo services what this server egresses from. Review,
                adjust if needed, then save — detection alone changes nothing.
              </p>
            </div>

            <div className="flex items-center justify-end gap-2 border-t border-line/60 pt-3">
              {generalDirty && <span className="text-[11px] font-medium text-warn">Unsaved changes</span>}
              <Button loading={saveGeneral.isPending}
                variant="primary"
                disabled={!generalDirty || saveGeneral.isPending}
                onClick={() => generalForm && saveGeneral.mutate(generalForm)}
              >
                {saveGeneral.isPending ? "Saving…" : "Save general settings"}
              </Button>
            </div>
          </>
        ) : isAdmin ? (
          <p className="border-t border-line/60 pt-3 text-[11.5px] text-muted">Loading instance settings…</p>
        ) : (
          <p className="border-t border-line/60 pt-3 text-[11.5px] text-muted">
            Only administrators can change the instance URL and network addresses. Other
            settings are read from environment variables at boot.
          </p>
        )}
      </CardContent>
    </Card>
  );
}

export const Route = createFileRoute("/settings/general")({
  component: GeneralPage,
});
