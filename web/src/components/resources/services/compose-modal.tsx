import { useEffect, useRef, useState } from "react";
import { Copy, HardDrive } from "lucide-react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Modal } from "@/components/ui/modal";
import { copyText, errorText } from "./helpers";

export function ServiceComposeModal({
  open,
  onClose,
  isAdmin,
  compose,
  isLoading,
  isError,
  error,
  hasData,
  onSave,
}: {
  open: boolean;
  onClose: () => void;
  isAdmin: boolean;
  compose: string;
  isLoading: boolean;
  isError: boolean;
  error: unknown;
  hasData: boolean;
  onSave: (nextCompose: string) => Promise<boolean>;
}) {
  const [draft, setDraft] = useState("");
  const [saving, setSaving] = useState(false);
  const gutterRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (open) {
      setDraft(compose);
    }
  }, [open, compose]);

  const handleSave = async () => {
    setSaving(true);
    const ok = await onSave(draft);
    setSaving(false);
    if (ok) {
      toast.success("Compose saved — redeploy to apply");
      onClose();
    }
  };

  return (
    <Modal
      open={open}
      onClose={onClose}
      title="Docker Compose"
      description="The generated definition this service deploys from, with credentials and public host applied. Config files are materialized from the stored asset bundle at deploy time."
      size="xl"
      footer={
        <>
          <Button
            variant="neutral"
            onClick={() => void copyText("Compose file", draft)}
            disabled={!draft}
          >
            <Copy className="h-3.5 w-3.5" /> Copy
          </Button>
          <Button variant="ghost" onClick={onClose}>
            Cancel
          </Button>
          <Button
            variant="primary"
            loading={saving}
            disabled={!isAdmin || !hasData || draft === compose}
            onClick={() => void handleSave()}
          >
            {saving ? "Saving…" : "Save Changes"}
          </Button>
        </>
      }
    >
      {isLoading ? (
        <p className="py-6 text-center text-[12px] text-muted">Loading compose...</p>
      ) : isError ? (
        <p className="text-[12px] text-danger">{errorText(error)}</p>
      ) : (
        <div className="space-y-2.5">
          <p className="flex items-start gap-2 rounded-lg border border-line/70 bg-recessed/50 px-3 py-2 text-[11.5px] leading-relaxed text-muted">
            <HardDrive className="mt-0.5 h-3.5 w-3.5 shrink-0 text-faint" />
            <span>
              Volume names already carry this service&apos;s unique prefix — keep them unique to
              this service when you edit, so other stacks do not collide. Saved changes apply on
              the next deploy.
            </span>
          </p>
          <div className="flex overflow-hidden rounded-lg border border-line bg-[#0f1117]">
            <div
              ref={gutterRef}
              aria-hidden
              className="h-[52vh] shrink-0 overflow-hidden py-3.5 pr-2.5 pl-3 text-right font-mono text-[11px] leading-relaxed whitespace-pre text-zinc-500 select-none"
            >
              {draft
                .split("\n")
                .map((_, idx) => idx + 1)
                .join("\n")}
            </div>
            <textarea
              value={draft}
              onChange={(event) => setDraft(event.target.value)}
              onScroll={(event) => {
                if (gutterRef.current) {
                  gutterRef.current.scrollTop = event.currentTarget.scrollTop;
                }
              }}
              onKeyDown={(event) => {
                if (event.key !== "Tab") return;
                event.preventDefault();
                const target = event.currentTarget;
                const { selectionStart, selectionEnd } = target;
                const next = draft.slice(0, selectionStart) + "  " + draft.slice(selectionEnd);
                setDraft(next);
                requestAnimationFrame(() => {
                  target.selectionStart = target.selectionEnd = selectionStart + 2;
                });
              }}
              spellCheck={false}
              readOnly={!isAdmin}
              aria-label="Docker Compose definition"
              className="h-[52vh] min-w-0 flex-1 resize-none overflow-auto bg-transparent py-3.5 pr-3.5 pl-2 font-mono text-[11px] leading-relaxed whitespace-pre text-zinc-200 outline-none"
            />
          </div>
        </div>
      )}
    </Modal>
  );
}
