import { ShieldCheck } from "lucide-react";
import { useSession } from "@/lib/session";

/** DNS check outcome pill shared by application and service domains. */
export function DnsStatusPill({
  status,
  checkedAt,
}: {
  status?: string;
  checkedAt?: string;
}) {
  if (status === "matches") {
    return (
      <span
        title={checkedAt ? `Checked ${new Date(checkedAt).toLocaleString()}` : undefined}
        className="inline-flex items-center gap-1.5 rounded-full border border-ok/25 bg-ok/12 px-2 py-0.5 text-[10.5px] font-medium text-ok"
      >
        <span className="h-1.5 w-1.5 rounded-full bg-ok" />
        DNS matches
      </span>
    );
  }
  if (status === "mismatch") {
    return (
      <span
        title={checkedAt ? `Checked ${new Date(checkedAt).toLocaleString()}` : undefined}
        className="inline-flex items-center gap-1.5 rounded-full border border-danger/25 bg-danger/12 px-2 py-0.5 text-[10.5px] font-medium text-danger"
      >
        <span className="h-1.5 w-1.5 rounded-full bg-danger" />
        DNS mismatch
      </span>
    );
  }
  return (
    <span className="inline-flex items-center gap-1.5 rounded-full border border-line/70 bg-subtle/75 px-2 py-0.5 text-[10.5px] font-medium text-muted">
      <span className="h-1.5 w-1.5 rounded-full bg-faint" />
      Not checked
    </span>
  );
}

/**
 * Let's Encrypt account strip above domain tables: explains automatic
 * certificate issuance and which ACME address the proxy uses.
 */
export function AcmeInfoBanner() {
  const { acmeEmail } = useSession();
  return (
    <div className="flex items-start gap-2 border-b border-line/50 bg-recessed/35 px-3.5 py-2 text-[10.5px] leading-5 text-muted">
      <ShieldCheck className="mt-0.5 h-3.5 w-3.5 shrink-0 text-ok" />
      <span>
        HTTPS certificates are requested automatically once DNS matches. Let&apos;s Encrypt
        account:{" "}
        <span className="font-mono text-[10px] text-ink">{acmeEmail || "not configured"}</span>.
        The panel uses <code className="font-mono text-[10px] text-ink">ACME_EMAIL</code> when
        set, otherwise the first admin&apos;s signup email. Ports 80/443 must be open.
      </span>
    </div>
  );
}
