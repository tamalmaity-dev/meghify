import { CheckCircle2, Download, RefreshCw, ShieldCheck } from "lucide-react";
import { createFileRoute } from "@tanstack/react-router";
import { useSession } from "@/lib/session";
import { UpdateCard, WhatsNewCard } from "@/components/update-card";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";

function UpdatePage() {
  const { user, version } = useSession();
  return (
    <div className="space-y-3">
      <UpdateCard currentVersion={version} canUpdate={user?.role === "admin"} />

      <WhatsNewCard />

      <Card>
        <CardHeader>
          <CardTitle>How updating works</CardTitle>
        </CardHeader>
        <CardContent className="space-y-3 text-[12px] leading-relaxed text-muted">
          <div className="flex items-start gap-2.5">
            <Download className="mt-0.5 h-4 w-4 shrink-0 text-brand" />
            <p>
              <span className="font-medium text-ink">Download.</span> The updater downloads the
              matching release binary for this server's architecture and shows the percentage
              here and in the progress banner on every page.
            </p>
          </div>
          <div className="flex items-start gap-2.5">
            <ShieldCheck className="mt-0.5 h-4 w-4 shrink-0 text-brand" />
            <p>
              <span className="font-medium text-ink">Install &amp; health-check.</span> The binary
              is swapped and the panel restarted. If the new version doesn't answer its health
              check, the previous binary is restored automatically — your data is never touched.
            </p>
          </div>
          <div className="flex items-start gap-2.5">
            <RefreshCw className="mt-0.5 h-4 w-4 shrink-0 text-brand" />
            <p>
              <span className="font-medium text-ink">Migrations run on boot.</span> Database
              migrations for the new version apply automatically the first time the updated panel
              starts; existing settings, applications and data are preserved.
            </p>
          </div>
          <div className="flex items-start gap-2.5">
            <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0 text-ok" />
            <p>
              <span className="font-medium text-ink">Then it just works.</span> Once the new
              version answers, the banner turns green with a <span className="font-medium text-ink">Refresh page</span> button
              so you can load the updated interface cleanly.
              Docker installs update from the host with <code className="rounded border border-line/70 bg-recessed px-1 py-0.5 font-mono text-[11px] text-ink">meghify update</code> instead.
            </p>
          </div>
        </CardContent>
      </Card>
    </div>
  );
}

export const Route = createFileRoute("/settings/update")({
  component: UpdatePage,
});
