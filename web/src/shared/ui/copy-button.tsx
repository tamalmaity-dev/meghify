import { Copy } from "lucide-react";
import { Button } from "@/components/ui/button";
import { useCopy } from "@/shared/hooks/use-copy";

export function CopyButton({
  value,
  label = "Value",
  title,
  className,
}: {
  value: string;
  label?: string;
  title?: string;
  className?: string;
}) {
  const copy = useCopy();
  return (
    <Button
      type="button"
      variant="ghost"
      size="icon"
      className={className}
      title={title ?? `Copy ${label}`}
      onClick={() => void copy(value, label)}
    >
      <Copy className="h-3.5 w-3.5" />
    </Button>
  );
}
