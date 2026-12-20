import { Copy, ExternalLink } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Link } from "@/components/ui/link";
import { cn } from "@/lib/utils";
import { copyText } from "./helpers";

export function EndpointRow({
  label,
  value,
  href,
  note,
}: {
  label: string;
  value: string;
  href?: string;
  note?: string;
}) {
  return (
    <div className="flex items-center gap-2">
      <span className="w-48 shrink-0 text-[12px] text-muted">{label}</span>
      <span className="min-w-0 flex-1">
        {href ? (
          <Link
            href={href}
            target="_blank"
            rel="noreferrer"
            className="inline-flex max-w-full items-center gap-1 font-mono text-[12px] text-brand underline decoration-brand/35 underline-offset-2 hover:text-brand/80"
            title={value}
          >
            <span className="truncate">{value}</span>
            <ExternalLink className="h-3 w-3 shrink-0" />
          </Link>
        ) : (
          <span className="block truncate font-mono text-[12px] text-ink" title={value}>
            {value || "-"}
          </span>
        )}
        {note && <span className="mt-0.5 block text-[11px] text-faint">{note}</span>}
      </span>
      {value && (
        <Button
          variant="ghost"
          size="icon"
          title={`Copy ${label}`}
          onClick={() => void copyText(label, value)}
        >
          <Copy className="h-3.5 w-3.5" />
        </Button>
      )}
    </div>
  );
}

export function CredentialRow({
  label,
  value,
  multiline,
}: {
  label: string;
  value?: string;
  multiline?: boolean;
}) {
  if (!value) return null;
  return (
    <div className="flex items-start gap-2 rounded-lg border border-line/60 bg-recessed/35 px-3 py-2">
      <div className="min-w-0 flex-1">
        <div className="text-[10.5px] font-medium tracking-wide text-faint uppercase">{label}</div>
        <div
          className={cn(
            "mt-0.5 font-mono text-[12px] break-all text-ink",
            multiline && "whitespace-pre-wrap",
          )}
        >
          {value}
        </div>
      </div>
      <Button
        variant="ghost"
        size="icon"
        title={`Copy ${label}`}
        onClick={() => void copyText(label, value)}
      >
        <Copy className="h-3.5 w-3.5" />
      </Button>
    </div>
  );
}
