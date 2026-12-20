import { useCallback } from "react";
import { toast } from "sonner";
import { copyToClipboard } from "@/lib/utils";

/** Imperative copy helper with consistent HTTP-safe clipboard toast feedback. */
export async function copyWithToast(value: string, label = "Value"): Promise<boolean> {
  const ok = await copyToClipboard(value);
  if (ok) {
    toast.success(`${label} copied`);
  } else {
    toast.error("Could not access clipboard.");
  }
  return ok;
}

/** Hook returning a stable copy function with toast feedback. */
export function useCopy() {
  return useCallback(
    (value: string, label = "Value") => copyWithToast(value, label),
    [],
  );
}
