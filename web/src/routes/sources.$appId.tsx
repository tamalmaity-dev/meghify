import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  Check,
  ChevronLeft,
  Copy,
  ExternalLink,
  Eye,
  EyeOff,
  Github,
  Loader2,
  Lock,
  RefreshCw,
  Trash2,
} from "lucide-react";
import { useState } from "react";
import { toast } from "sonner";
import { Link, useNavigate, useParams } from "@tanstack/react-router";
import { api } from "@/lib/api";
import { copyToClipboard, displayHost } from "@/lib/utils";
import { PageHeader } from "@/components/app-shell";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Link as UiLink } from "@/components/ui/link";
import { Button } from "@/components/ui/button";
import { Input, Label, Textarea } from "@/components/ui/input";
import { ConfirmDialog, Modal } from "@/components/ui/modal";
import { LiveIndicator } from "@/components/ui/badge";
import type { GitHubApp, GitHubInstallation, GitHubManifest } from "@/lib/types";
import { createFileRoute } from "@tanstack/react-router";

const errorText = (error: unknown) => (error instanceof Error ? error.message : String(error));

const webBase = (app: GitHubApp) => app.baseUrl || "https://github.com";

const PERMISSIONS = [
  { name: "Contents", access: "read", why: "clone the repository, including private ones" },
  { name: "Metadata", access: "read", why: "read basic repository information" },
  { name: "Email addresses", access: "read", why: "attribute commits to their authors" },
];

export function SourceDetailPage() {
  const { appId } = useParams({ from: "/sources/$appId" });
  const queryClient = useQueryClient();
  const navigate = useNavigate();

  const [manualOpen, setManualOpen] = useState(false);
  const [removeOpen, setRemoveOpen] = useState(false);
  const [showWebhookSecret, setShowWebhookSecret] = useState(false);
  const [showPrivateKey, setShowPrivateKey] = useState(false);
  const [copiedField, setCopiedField] = useState<"webhook" | "key" | "endpoint" | null>(null);
  const [secrets, setSecrets] = useState<{ webhookSecret: string; privateKey: string } | null>(null);
  const [secretsLoading, setSecretsLoading] = useState(false);
  const [manual, setManual] = useState({
    appId: "",
    slug: "",
    privateKey: "",
    webhookSecret: "",
    clientId: "",
    clientSecret: "",
  });

  const app = useQuery({
    queryKey: ["github-apps", appId],
    queryFn: () => api.get<GitHubApp>(`/github/apps/${appId}`),
  });
  const manifest = useQuery({
    queryKey: ["github-manifest", appId],
    queryFn: () => api.get<GitHubManifest>(`/github/apps/${appId}/manifest`),
    enabled: app.data ? !app.data.configured : false,
  });
  const installations = useQuery({
    queryKey: ["github-installations"],
    queryFn: () => api.get<GitHubInstallation[]>("/github/installations"),
    enabled: app.data?.configured ?? false,
  });

  const saveManual = useMutation({
    mutationFn: () =>
      api.post<GitHubApp>(`/github/apps/${appId}/credentials`, {
        appId: Number(manual.appId),
        slug: manual.slug.trim(),
        privateKey: manual.privateKey,
        webhookSecret: manual.webhookSecret.trim(),
        clientId: manual.clientId.trim(),
        clientSecret: manual.clientSecret,
      }),
    onSuccess: async () => {
      toast.success("GitHub App connected");
      setManualOpen(false);
      await queryClient.invalidateQueries({ queryKey: ["github-apps", appId] });
      await queryClient.invalidateQueries({ queryKey: ["github-apps"] });
    },
  });

  const sync = useMutation({
    mutationFn: () => api.post<GitHubInstallation[]>(`/github/apps/${appId}/sync`),
    onSuccess: async () => {
      toast.success("Installations refreshed");
      await queryClient.invalidateQueries({ queryKey: ["github-installations"] });
    },
    onError: (error) => toast.error(errorText(error)),
  });

  const revealSecret = async (field: "webhook" | "key") => {
    const currentlyShown = field === "webhook" ? showWebhookSecret : showPrivateKey;
    if (currentlyShown) {
      if (field === "webhook") setShowWebhookSecret(false);
      else setShowPrivateKey(false);
      return;
    }
    if (!secrets) {
      setSecretsLoading(true);
      try {
        const res = await api.get<{ webhookSecret: string; privateKey: string }>(
          `/github/apps/${appId}/secrets`,
        );
        setSecrets(res);
      } catch (error) {
        toast.error(errorText(error));
        return;
      } finally {
        setSecretsLoading(false);
      }
    }
    if (field === "webhook") setShowWebhookSecret(true);
    else setShowPrivateKey(true);
  };

  const copyText = async (value: string, field: "webhook" | "key" | "endpoint", label: string) => {
    if (await copyToClipboard(value)) {
      setCopiedField(field);
      window.setTimeout(() => setCopiedField(null), 1500);
      toast.success(`${label} copied`);
    } else {
      toast.error("Could not access clipboard");
    }
  };

  const remove = useMutation({
    mutationFn: () => api.delete(`/github/apps/${appId}`),
    onSuccess: async () => {
      toast.success("Source removed");
      await queryClient.invalidateQueries({ queryKey: ["github-apps"] });
      navigate({ to: "/sources" });
    },
    onError: (error) => toast.error(errorText(error)),
  });

  if (!app.data) {
    return (
      <>
        <Link className="mb-2 inline-flex items-center gap-1 text-[11.5px] text-muted hover:text-ink" to="/sources">
          <ChevronLeft className="h-3.5 w-3.5" />
          All sources
        </Link>
        <Card>
          <CardContent className="py-8 text-center text-[12px] text-muted">
            {app.isError ? errorText(app.error) : "Loading source…"}
          </CardContent>
        </Card>
      </>
    );
  }

  const source = app.data;
  const base = webBase(source);
  const installUrl = `${base}/apps/${source.slug}/installations/new?state=${source.id}`;
  const attached = (installations.data ?? []).filter(
    (installation) => installation.githubAppId === source.id,
  );

  return (
    <>
      <button
        className="mb-2 inline-flex items-center gap-1 text-[11.5px] text-muted transition-colors hover:text-ink"
        onClick={() => navigate({ to: "/sources" })}
      >
        <ChevronLeft className="h-3.5 w-3.5" />
        All sources
      </button>

      <PageHeader
        title={source.name}
        description={
          source.configured
            ? `GitHub App ${source.appId} · ${displayHost(base)}/apps/${source.slug}`
            : "Setup incomplete — confirm the app on GitHub to finish connecting it."
        }
        actions={
          source.configured ? (
            <>
              {attached.length > 0 && <LiveIndicator label="Connected" />}
              <Button loading={sync.isPending} variant="neutral" onClick={() => sync.mutate()} disabled={sync.isPending}>
                <RefreshCw className={sync.isPending ? "h-4 w-4 animate-spin" : "h-4 w-4"} />
                Refresh
              </Button>
              <Button
                variant="danger"
                disabled={remove.isPending}
                onClick={() => setRemoveOpen(true)}
              >
                <Trash2 className="h-4 w-4" />
                Remove
              </Button>
            </>
          ) : undefined
        }
      />

      {!source.configured ? (
        <div className="grid gap-3 lg:grid-cols-2">
          <Card>
            <CardHeader>
              <CardTitle>Automated installation</CardTitle>
              <span className="rounded-full border border-ok/25 bg-ok/12 px-2 py-0.5 text-[10px] font-medium text-ok">
                Recommended
              </span>
            </CardHeader>
            <CardContent className="space-y-4 text-[12px]">
              <div>
                <Label>Webhook endpoint</Label>
                <div className="mt-1 flex items-center gap-2 rounded-lg border border-line/75 bg-recessed px-2.5 py-1.5">
                  <span className="min-w-0 flex-1 truncate font-mono text-[11.5px] text-ink">
                    {manifest.data?.webhookUrl ?? "Loading endpoint…"}
                  </span>
                  {manifest.data?.webhookUrl && (
                    <button
                      type="button"
                      onClick={() =>
                        void copyText(manifest.data!.webhookUrl, "endpoint", "Webhook URL")
                      }
                      aria-label="Copy webhook URL"
                      className="cursor-pointer rounded p-1 text-muted transition hover:bg-subtle hover:text-ink"
                    >
                      {copiedField === "endpoint" ? (
                        <Check className="h-3.5 w-3.5 text-ok" />
                      ) : (
                        <Copy className="h-3.5 w-3.5" />
                      )}
                    </button>
                  )}
                </div>
                <p className="mt-1 text-[10.5px] text-faint">
                  GitHub sends a push event here every time code lands on a tracked branch.
                </p>
              </div>

              <div>
                <Label>Mandatory permissions</Label>
                <div className="mt-1 overflow-hidden rounded-lg border border-line/70 bg-recessed/40">
                  {PERMISSIONS.map((permission) => (
                    <div
                      key={permission.name}
                      className="flex items-center justify-between gap-3 border-b border-line/45 px-3 py-2 last:border-b-0"
                    >
                      <span className="font-medium text-ink">{permission.name}</span>
                      <span className="text-[10.5px] text-muted">{permission.why}</span>
                      <span className="rounded-full border border-line/60 bg-subtle/75 px-1.5 py-0.5 font-mono text-[10px] text-muted">
                        {permission.access}
                      </span>
                    </div>
                  ))}
                </div>
              </div>

              {manifest.data ? (
                <form method="post" action={manifest.data.postUrl}>
                  <input
                    type="hidden"
                    name="manifest"
                    value={JSON.stringify(manifest.data.manifest)}
                  />
                  <Button type="submit" variant="primary" className="w-full">
                    <Github className="h-4 w-4" />
                    Register With GitHub
                  </Button>
                </form>
              ) : (
                <Button variant="primary" className="w-full" disabled>
                  {manifest.isError ? errorText(manifest.error) : "Preparing manifest…"}
                </Button>
              )}
              <p className="text-[10.5px] leading-relaxed text-faint">
                GitHub opens a confirmation page showing these permissions, creates the app under
                your account, then returns you here with its credentials.
              </p>
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <CardTitle>Manual installation</CardTitle>
              <span className="rounded-full border border-line/60 bg-subtle/75 px-2 py-0.5 text-[10px] font-medium text-muted">
                Advanced
              </span>
            </CardHeader>
            <CardContent className="space-y-3 text-[12px]">
              <p className="leading-relaxed text-muted">
                Already created the app on GitHub yourself? Paste its credentials and Meghify will
                verify the private key before storing it.
              </p>
              <ul className="list-inside list-disc space-y-1 text-[11px] text-muted">
                <li>Webhook URL: the endpoint shown on the left</li>
                <li>Permissions: Contents (read), Metadata (read)</li>
                <li>Events: pushes</li>
              </ul>
              <Button variant="neutral" onClick={() => setManualOpen(true)}>
                Continue manually
              </Button>
            </CardContent>
          </Card>
        </div>
      ) : (
        <div className="space-y-3">
          <Card>
            <CardHeader>
              <CardTitle>General</CardTitle>
              {source.slug && (
                <UiLink
                  href={`${base}/apps/${source.slug}`}
                  target="_blank"
                  rel="noreferrer"
                  className="inline-flex items-center gap-1 text-[11px] font-medium text-brand hover:underline"
                >
                  App settings on GitHub
                  <ExternalLink className="h-3 w-3" />
                </UiLink>
              )}
            </CardHeader>
            <CardContent>
              <div className="grid gap-3 sm:grid-cols-2">
                <div>
                  <Label>Organization</Label>
                  <div className="mt-1 truncate rounded-lg border border-line/60 bg-recessed px-2.5 py-1.5 text-[11.5px] text-ink">
                    {source.organization || "Personal account"}
                  </div>
                </div>
                <div>
                  <Label>App ID</Label>
                  <div className="mt-1 truncate rounded-lg border border-line/60 bg-recessed px-2.5 py-1.5 font-mono text-[11.5px] text-ink">
                    {source.appId}
                  </div>
                </div>
                <div>
                  <Label>Installation ID</Label>
                  <div className="mt-1 truncate rounded-lg border border-line/60 bg-recessed px-2.5 py-1.5 font-mono text-[11.5px] text-ink">
                    {attached.length > 0
                      ? attached.map((installation) => installation.installationId).join(", ")
                      : "—"}
                  </div>
                </div>
                <div>
                  <Label>Client ID</Label>
                  <div className="mt-1 truncate rounded-lg border border-line/60 bg-recessed px-2.5 py-1.5 font-mono text-[11.5px] text-ink">
                    {source.clientId || "—"}
                  </div>
                </div>
                <div>
                  <Label>HTML URL</Label>
                  <div className="mt-1 truncate rounded-lg border border-line/60 bg-recessed px-2.5 py-1.5 font-mono text-[11.5px] text-ink">
                    {base}
                  </div>
                </div>
                <div>
                  <Label>API URL</Label>
                  <div className="mt-1 truncate rounded-lg border border-line/60 bg-recessed px-2.5 py-1.5 font-mono text-[11.5px] text-ink">
                    {source.baseUrl ? `${source.baseUrl}/api/v3` : "https://api.github.com"}
                  </div>
                </div>
                <div>
                  <Label>Webhook secret</Label>
                  <div className="mt-1 flex items-center gap-2 rounded-lg border border-line/70 bg-recessed px-2.5 py-1.5">
                    {showWebhookSecret && secrets ? (
                      <span className="min-w-0 flex-1 select-all truncate font-mono text-[11.5px] text-ink">
                        {secrets.webhookSecret || "—"}
                      </span>
                    ) : (
                      <span className="flex min-w-0 flex-1 items-center gap-1.5 font-mono text-[11.5px] text-muted">
                        <Lock className="h-3 w-3 shrink-0 text-faint" />
                        ••••••••••••
                        <span className="rounded bg-subtle/80 px-1.5 py-0.5 font-sans text-[10px] font-medium text-faint">
                          sealed
                        </span>
                      </span>
                    )}
                    {showWebhookSecret && secrets?.webhookSecret && (
                      <button
                        type="button"
                        onClick={() =>
                          void copyText(secrets.webhookSecret, "webhook", "Webhook secret")
                        }
                        title="Copy webhook secret"
                        aria-label="Copy webhook secret"
                        className="cursor-pointer rounded p-1 text-muted transition hover:bg-subtle hover:text-ink"
                      >
                        {copiedField === "webhook" ? (
                          <Check className="h-3.5 w-3.5 text-ok" />
                        ) : (
                          <Copy className="h-3.5 w-3.5" />
                        )}
                      </button>
                    )}
                    <button
                      type="button"
                      onClick={() => void revealSecret("webhook")}
                      disabled={secretsLoading}
                      title={showWebhookSecret ? "Hide webhook secret" : "Reveal webhook secret"}
                      aria-label={showWebhookSecret ? "Hide webhook secret" : "Reveal webhook secret"}
                      className="cursor-pointer rounded p-1 text-muted transition hover:bg-subtle hover:text-ink disabled:opacity-50"
                    >
                      {secretsLoading ? (
                        <Loader2 className="h-3.5 w-3.5 animate-spin" />
                      ) : showWebhookSecret ? (
                        <EyeOff className="h-3.5 w-3.5" />
                      ) : (
                        <Eye className="h-3.5 w-3.5" />
                      )}
                    </button>
                  </div>
                </div>
                <div className="sm:col-span-2">
                  <div className="flex items-center justify-between">
                    <Label className="mb-0">Private key</Label>
                    <div className="flex items-center gap-1">
                      {showPrivateKey && secrets?.privateKey && (
                        <button
                          type="button"
                          onClick={() =>
                            void copyText(secrets.privateKey, "key", "Private key")
                          }
                          title="Copy private key"
                          aria-label="Copy private key"
                          className="inline-flex cursor-pointer items-center gap-1 rounded px-1.5 py-0.5 text-[11px] font-medium text-muted transition hover:bg-subtle hover:text-ink"
                        >
                          {copiedField === "key" ? (
                            <>
                              <Check className="h-3 w-3 text-ok" />
                              Copied
                            </>
                          ) : (
                            <>
                              <Copy className="h-3 w-3" />
                              Copy
                            </>
                          )}
                        </button>
                      )}
                      <button
                        type="button"
                        onClick={() => void revealSecret("key")}
                        disabled={secretsLoading}
                        title={showPrivateKey ? "Hide private key" : "Reveal private key"}
                        aria-label={showPrivateKey ? "Hide private key" : "Reveal private key"}
                        className="inline-flex cursor-pointer items-center gap-1 rounded px-1.5 py-0.5 text-[11px] font-medium text-muted transition hover:bg-subtle hover:text-ink disabled:opacity-50"
                      >
                        {secretsLoading ? (
                          <Loader2 className="h-3 w-3 animate-spin" />
                        ) : showPrivateKey ? (
                          <>
                            <EyeOff className="h-3 w-3" />
                            Hide
                          </>
                        ) : (
                          <>
                            <Eye className="h-3 w-3" />
                            Reveal
                          </>
                        )}
                      </button>
                    </div>
                  </div>
                  {showPrivateKey && secrets ? (
                    <pre className="mt-1 max-h-56 overflow-auto rounded-lg border border-line/70 bg-recessed p-3 font-mono text-[11px] leading-relaxed text-ink select-all whitespace-pre-wrap break-all">
                      {secrets.privateKey || "—"}
                    </pre>
                  ) : (
                    <div className="mt-1 flex items-center gap-1.5 rounded-lg border border-line/70 bg-recessed px-2.5 py-1.5 font-mono text-[11.5px] text-muted">
                      <Lock className="h-3 w-3 shrink-0 text-faint" />
                      ••••••••••••••••••••••••
                      <span className="rounded bg-subtle/80 px-1.5 py-0.5 font-sans text-[10px] font-medium text-faint">
                        sealed
                      </span>
                    </div>
                  )}
                </div>
              </div>
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <CardTitle>Installations</CardTitle>
              <span className="text-[11px] text-faint">
                {attached.length === 0
                  ? "not installed yet"
                  : attached.length === 1
                    ? "1 account"
                    : `${attached.length} accounts`}
              </span>
            </CardHeader>
            <CardContent className="space-y-3 text-[12px]">
              {attached.length === 0 ? (
                <p className="text-muted">
                  Install the app on the GitHub account that owns your repositories. Only the
                  repositories you pick become visible to Meghify.
                </p>
              ) : (
                <div className="space-y-1.5">
                  {attached.map((installation) => (
                    <div
                      key={installation.id}
                      className="flex items-center justify-between gap-3 rounded-lg border border-line/60 bg-recessed px-3 py-2"
                    >
                      <div className="min-w-0">
                        <div className="truncate font-medium text-ink">
                          {installation.accountLogin}
                        </div>
                        <div className="text-[10.5px] text-muted">
                          {installation.accountType === "Organization" ? "Organization" : "User"}{" "}
                          ·{" "}
                          {installation.repositorySelection === "all"
                            ? "all repositories"
                            : "selected repositories"}
                        </div>
                      </div>
                    </div>
                  ))}
                </div>
              )}
              <div className="flex flex-wrap items-center gap-2 border-t border-line/50 pt-3">
                <UiLink href={installUrl} target="_blank" rel="noreferrer">
                  <Button variant="primary" size="sm">
                    <ExternalLink className="h-3.5 w-3.5" />
                    {attached.length === 0 ? "Install on GitHub" : "Manage on GitHub"}
                  </Button>
                </UiLink>
                <span className="text-[10.5px] text-faint">
                  Grant access to more repositories any time on GitHub; press Refresh afterwards.
                </span>
              </div>
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <CardTitle>Automatic deploys</CardTitle>
            </CardHeader>
            <CardContent className="text-[12px] leading-relaxed text-muted">
              Applications created from this source redeploy whenever a push lands on their tracked
              branch. Toggle it per application on its page under{" "}
              <span className="font-medium text-ink">Source → Deploy on every push</span>.
            </CardContent>
          </Card>
        </div>
      )}

      <ConfirmDialog
        open={removeOpen}
        onClose={() => setRemoveOpen(false)}
        onConfirm={() => remove.mutate()}
        title={`Remove "${source.name}"?`}
        description="Applications keep deploying, but automatic deploys on push will stop. The app on GitHub itself is not deleted."
        confirmLabel={remove.isPending ? "Removing…" : "Remove source"}
        requirePassword
        loading={remove.isPending}
      />

      <Modal
        open={manualOpen}
        onClose={() => setManualOpen(false)}
        title="Connect an existing GitHub App"
        description="Find these values on the app's settings page on GitHub. The private key is generated there under “Generate a private key”."
        footer={
          <>
            <Button variant="ghost" onClick={() => setManualOpen(false)}>
              Cancel
            </Button>
            <Button
              variant="primary"
              disabled={
                manual.appId.trim() === "" ||
                manual.privateKey.trim() === "" ||
                manual.webhookSecret.trim() === "" ||
                saveManual.isPending
              }
              onClick={() => saveManual.mutate()}
            >
              Connect
            </Button>
          </>
        }
      >
        <div className="space-y-3">
          <div className="grid grid-cols-2 gap-3">
            <div>
              <Label htmlFor="manual-app-id">App ID</Label>
              <Input
                id="manual-app-id"
                inputMode="numeric"
                value={manual.appId}
                onChange={(event) => setManual({ ...manual, appId: event.target.value })}
                placeholder="123456"
              />
            </div>
            <div>
              <Label htmlFor="manual-slug">App slug (optional)</Label>
              <Input
                id="manual-slug"
                value={manual.slug}
                onChange={(event) => setManual({ ...manual, slug: event.target.value })}
                placeholder="my-app"
              />
            </div>
          </div>
          <div>
            <Label htmlFor="manual-key">Private key (PEM)</Label>
            <Textarea
              id="manual-key"
              rows={6}
              value={manual.privateKey}
              onChange={(event) => setManual({ ...manual, privateKey: event.target.value })}
              placeholder={"-----BEGIN RSA PRIVATE KEY-----\n…"}
            />
          </div>
          <div>
            <Label htmlFor="manual-secret">Webhook secret</Label>
            <Input
              id="manual-secret"
              value={manual.webhookSecret}
              onChange={(event) => setManual({ ...manual, webhookSecret: event.target.value })}
            />
          </div>
          <div className="grid grid-cols-2 gap-3">
            <div>
              <Label htmlFor="manual-client-id">Client ID (optional)</Label>
              <Input
                id="manual-client-id"
                value={manual.clientId}
                onChange={(event) => setManual({ ...manual, clientId: event.target.value })}
              />
            </div>
            <div>
              <Label htmlFor="manual-client-secret">Client secret (optional)</Label>
              <Input
                id="manual-client-secret"
                value={manual.clientSecret}
                onChange={(event) => setManual({ ...manual, clientSecret: event.target.value })}
              />
            </div>
          </div>
          {saveManual.isError && (
            <p className="text-[11px] text-danger">{errorText(saveManual.error)}</p>
          )}
        </div>
      </Modal>
    </>
  );
}

export const Route = createFileRoute("/sources/$appId")({
  component: SourceDetailPage,
});
