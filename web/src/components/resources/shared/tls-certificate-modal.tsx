import { TriangleAlert } from "lucide-react";
import { formatDate } from "@/lib/api";
import { Button } from "@/components/ui/button";
import { Modal } from "@/components/ui/modal";
import { cn } from "@/lib/utils";
import type { DomainCertificate } from "@/lib/types";

function DetailRow({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex items-baseline justify-between gap-4 py-1">
      <span className="text-muted">{label}</span>
      <span className="truncate font-mono text-[12px] text-ink">{value}</span>
    </div>
  );
}

/**
 * Live TLS certificate inspector shared by application and managed-service
 * domains: shows exactly what the proxy presents on host:443, whether the
 * chain is trusted and whether hostname/dates are valid.
 */
export function TlsCertificateModal({
  open,
  onClose,
  certificate,
}: {
  open: boolean;
  onClose: () => void;
  certificate: DomainCertificate | null;
}) {
  return (
    <Modal
      open={open}
      onClose={onClose}
      title="TLS certificate"
      description={
        certificate
          ? `Live certificate presented by ${certificate.host}:443`
          : "Live TLS inspection"
      }
      footer={
        <Button variant="primary" onClick={onClose}>
          Close
        </Button>
      }
    >
      {certificate && (
        <div className="space-y-3 text-[11.5px]">
          {certificate.error ? (
            <div className="flex items-start gap-2 rounded-md border border-danger/30 bg-danger/10 px-3 py-2 text-danger">
              <TriangleAlert className="mt-0.5 h-3.5 w-3.5 shrink-0" />
              <span>{certificate.error}</span>
            </div>
          ) : (
            <>
              <div className="flex items-center gap-2">
                <span
                  className={cn(
                    "inline-flex items-center gap-1.5 rounded-full px-2 py-0.5 text-[10.5px] font-medium",
                    certificate.trusted && certificate.valid
                      ? "bg-ok/10 text-ok"
                      : "bg-warn/10 text-warn",
                  )}
                >
                  <span className="h-1.5 w-1.5 rounded-full bg-current" />
                  {certificate.trusted && certificate.valid
                    ? "Trusted certificate"
                    : certificate.valid
                      ? "Untrusted certificate"
                      : "Invalid certificate"}
                </span>
                <span className="text-faint">
                  {certificate.valid ? "Hostname and dates are valid" : "Check DNS and proxy logs"}
                </span>
              </div>
              <div className="divide-y divide-line/50 rounded-lg border border-line/70 bg-recessed/40 px-3 py-2">
                <DetailRow label="Host" value={certificate.host} />
                <DetailRow
                  label="Issuer"
                  value={certificate.issuerCommonName || certificate.issuer || "-"}
                />
                <DetailRow label="Subject" value={certificate.subject || "-"} />
                <DetailRow label="Valid from" value={formatDate(certificate.notBefore)} />
                <DetailRow label="Valid until" value={formatDate(certificate.notAfter)} />
                <DetailRow
                  label="DNS names"
                  value={(certificate.dnsNames ?? []).join(", ") || "-"}
                />
              </div>
              {!certificate.trusted && (
                <div className="flex items-start gap-2 rounded-lg border border-warn/30 bg-warn/10 px-3 py-2 text-warn">
                  <TriangleAlert className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                  <span>
                    Browsers will not trust this certificate. The proxy may still be serving its
                    fallback certificate, or Let&apos;s Encrypt has not finished issuing one yet.
                    {certificate.verifyError ? ` ${certificate.verifyError}` : ""}
                  </span>
                </div>
              )}
            </>
          )}
        </div>
      )}
    </Modal>
  );
}
